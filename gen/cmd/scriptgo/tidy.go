package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"sort"
)

// formatGo formats generated Go source after dropping the parentheses the
// emitter writes defensively where Go's precedence makes them redundant
// (!(x), ((a && b) && c), return (x)): the same program, easier to read.
func formatGo(src []byte) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return format.Source(src)
	}
	unparen(f, true)
	var b bytes.Buffer
	if err := format.Node(&b, fset, f); err != nil {
		return format.Source(src)
	}
	out := b.Bytes()
	// Long lines: one argument per line, a few rounds for nested calls.
	for range 5 {
		wrapped, changed := wrapLongLines(out)
		if !changed {
			break
		}
		formatted, err := format.Source(wrapped)
		if err != nil {
			break
		}
		out = formatted
	}
	return out, nil
}

// maxLine is the width (tabs as 4) past which a call's arguments go one
// per line.
const maxLine = 150

// wrapLongLines puts, on lines wider than maxLine, either the elements of
// the widest call/composite literal on the line (pairing key/value args for
// rt.NewObject, and handling calls whose last arg spans multiple lines) or
// the operands of a long && / || chain onto separate lines. Positions come
// from the syntax tree, so strings and blocks are never split.
func wrapLongLines(src []byte) ([]byte, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return src, false
	}
	file := fset.File(f.Pos())
	lines := bytes.Split(src, []byte("\n"))
	long := map[int]bool{} // 1-based line numbers
	for i, l := range lines {
		if width(l) > maxLine {
			long[i+1] = true
		}
	}
	if len(long) == 0 {
		return src, false
	}
	type wrapCand struct {
		span   int
		open   int   // offset of ( or { when breaking a list (-1 for logical chain)
		close  int   // offset of ) or } (-1 when closing is on a later line or logical chain)
		ends   []int // offsets past each element (for lists)
		breaks []int // exact byte offsets to insert "\n" (for logical chains)
		paired bool  // rt.NewObject key/value pairs: break every 2 args
	}
	best := map[int]wrapCand{}
	isNewObjectCall := func(c *ast.CallExpr) bool {
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "NewObject" {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		return ok && id.Name == "rt"
	}
	seenBin := map[*ast.BinaryExpr]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if b, ok := n.(*ast.BinaryExpr); ok && (b.Op == token.LOR || b.Op == token.LAND) && !seenBin[b] {
			// Collect maximal same-operator chain and group breaks per long line
			// (also catches chains starting on an earlier line, e.g. after `}()`).
			op := b.Op
			byLine := map[int][]int{}
			var collect func(e ast.Expr)
			collect = func(e ast.Expr) {
				if sub, ok := e.(*ast.BinaryExpr); ok && sub.Op == op {
					seenBin[sub] = true
					collect(sub.X)
					ln := file.Line(sub.OpPos)
					byLine[ln] = append(byLine[ln], file.Offset(sub.OpPos)+2)
					collect(sub.Y)
				}
			}
			collect(b)
			for line, ops := range byLine {
				if !long[line] || len(ops) < 2 {
					continue
				}
				span := len(lines[line-1])
				if file.Line(b.Pos()) == line && file.Line(b.End()) == line {
					span = file.Offset(b.End()) - file.Offset(b.Pos())
				}
				if span >= 80 {
					if prev, ok := best[line]; !ok || span > prev.span {
						best[line] = wrapCand{span: span, open: -1, close: -1, breaks: ops}
					}
				}
			}
			return true
		}
		var openPos, closePos token.Pos
		var elems []ast.Expr
		paired := false
		switch x := n.(type) {
		case *ast.CallExpr:
			if !x.Lparen.IsValid() || !x.Rparen.IsValid() {
				return true
			}
			openPos, closePos, elems = x.Lparen, x.Rparen, x.Args
			if isNewObjectCall(x) && len(elems) >= 4 && len(elems)%2 == 0 {
				paired = true
			}
		case *ast.CompositeLit:
			if !x.Lbrace.IsValid() || !x.Rbrace.IsValid() {
				return true
			}
			openPos, closePos, elems = x.Lbrace, x.Rbrace, x.Elts
		case *ast.FieldList:
			// A parameter list (not a struct's or interface's braces).
			if !x.Opening.IsValid() || !x.Closing.IsValid() || src[file.Offset(x.Opening)] != '(' {
				return true
			}
			openPos, closePos = x.Opening, x.Closing
			for _, fld := range x.List {
				elems = append(elems, fld.Type) // End of the field is its type's
			}
		default:
			return true
		}
		line := file.Line(openPos)
		if !long[line] || len(elems) < 2 {
			return true
		}
		openOff := file.Offset(openPos)
		closeOff := file.Offset(closePos)
		sameLine := file.Line(closePos) == line
		if sameLine {
			span := closeOff - openOff
			if span < 40 {
				return true
			}
			if prev, ok := best[line]; ok && prev.span >= span {
				return true
			}
			ends := make([]int, len(elems))
			for i, e := range elems {
				ends[i] = file.Offset(e.End())
			}
			if c, ok := n.(*ast.CallExpr); ok && c.Ellipsis.IsValid() {
				ends[len(ends)-1] = file.Offset(c.Ellipsis) + len("...")
			}
			best[line] = wrapCand{span: span, open: openOff, close: closeOff, ends: ends, paired: paired}
			return true
		}
		// Multi-line call/literal whose header on `line` packs multiple args
		// (e.g. rt.NewObject("a", 1, "b", 2, "fn", func() {\n...\n})).
		if _, isFields := n.(*ast.FieldList); isFields {
			return true
		}
		onLine := 0
		lastOnLineEnd := openOff
		for _, e := range elems {
			if file.Line(e.Pos()) != line {
				break
			}
			onLine++
			if file.Line(e.End()) == line {
				lastOnLineEnd = file.Offset(e.End())
			} else {
				break
			}
		}
		if onLine < 2 || lastOnLineEnd-openOff < 40 {
			return true
		}
		span := lastOnLineEnd - openOff
		if prev, ok := best[line]; ok && prev.span >= span {
			return true
		}
		var ends []int
		for i, e := range elems {
			if i >= onLine {
				break
			}
			if file.Line(e.End()) == line {
				ends = append(ends, file.Offset(e.End()))
			}
		}
		if len(ends) == 0 {
			return true
		}
		best[line] = wrapCand{span: span, open: openOff, close: -1, ends: ends, paired: paired}
		return true
	})
	if len(best) == 0 {
		return src, false
	}
	// Insertions, applied from the end so offsets stay valid.
	type ins struct {
		at   int
		text string
	}
	var all []ins
	for _, cand := range best {
		if cand.open < 0 {
			for _, pos := range cand.breaks {
				all = append(all, ins{pos, "\n"})
			}
			continue
		}
		all = append(all, ins{cand.open + 1, "\n"})
		limit := len(src)
		if cand.close >= 0 {
			limit = cand.close
		}
		for k, end := range cand.ends {
			if cand.paired && k%2 == 0 {
				continue // keep "key", value on the same line
			}
			// Past the comma that follows the element (the last may have none).
			c := end
			for c < limit && src[c] != ',' {
				c++
			}
			if c < limit {
				all = append(all, ins{c + 1, "\n"})
			} else if cand.close >= 0 {
				all = append(all, ins{end, ",\n"})
			}
		}
	}
	sort.Slice(all, func(a, b int) bool { return all[a].at > all[b].at })
	out := append([]byte(nil), src...)
	for _, in := range all {
		out = append(out[:in.at], append([]byte(in.text), out[in.at:]...)...)
	}
	return out, true
}

func width(l []byte) int {
	n := 0
	for _, r := range string(l) {
		if r == '\t' {
			n += 4
		} else {
			n++
		}
	}
	return n
}

// unparen removes redundant parentheses throughout f.
func unparen(f *ast.File, flip bool) {
	negated := map[*ast.UnaryExpr]*ast.BinaryExpr{}
	if flip {
		defer replaceNegated(f, negated)
	}
	// inHeader counts the if/for/switch headers being walked: there a
	// composite literal must stay parenthesized.
	var walk func(n ast.Node, inHeader bool)
	strip := func(e ast.Expr, ok func(x ast.Expr) bool, inHeader bool) ast.Expr {
		for {
			p, isParen := e.(*ast.ParenExpr)
			if !isParen || !ok(p.X) || inHeader && hasCompositeLit(p.X) {
				return e
			}
			e = p.X
		}
	}
	always := func(ast.Expr) bool { return true }
	operand := func(x ast.Expr) bool { return isOperand(x) }
	walk = func(n ast.Node, inHeader bool) {
		if n == nil {
			return
		}
		switch x := n.(type) {
		case *ast.UnaryExpr:
			x.X = strip(x.X, operand, inHeader)
			if p, ok := x.X.(*ast.ParenExpr); ok && x.Op == token.NOT && flip {
				// !(a != b) is a == b, !(a == b) is a != b (NaN included).
				inner := p.X
				for p2, ok := inner.(*ast.ParenExpr); ok; p2, ok = inner.(*ast.ParenExpr) {
					inner = p2.X
				}
				if b, ok := inner.(*ast.BinaryExpr); ok && (b.Op == token.EQL || b.Op == token.NEQ) {
					if b.Op == token.EQL {
						b.Op = token.NEQ
					} else {
						b.Op = token.EQL
					}
					negated[x] = b
				}
			}
		case *ast.BinaryExpr:
			prec := x.Op.Precedence()
			x.X = strip(x.X, func(e ast.Expr) bool {
				if b, ok := e.(*ast.BinaryExpr); ok {
					return b.Op.Precedence() >= prec
				}
				return isOperand(e) || isUnary(e)
			}, inHeader)
			x.Y = strip(x.Y, func(e ast.Expr) bool {
				if b, ok := e.(*ast.BinaryExpr); ok {
					// a && (b && c) is the same; a - (b - c) is not.
					return b.Op.Precedence() > prec || b.Op == x.Op && (x.Op == token.LAND || x.Op == token.LOR)
				}
				return isOperand(e) || isUnary(e)
			}, inHeader)
			// a && (b && c) as (a && b) && c: the same evaluation, printed
			// without parentheses.
			for x.Op == token.LAND || x.Op == token.LOR {
				y, ok := x.Y.(*ast.BinaryExpr)
				if !ok || y.Op != x.Op {
					break
				}
				x.X = &ast.BinaryExpr{X: x.X, Op: x.Op, OpPos: x.OpPos, Y: y.X}
				x.Y = y.Y
			}
		case *ast.ReturnStmt:
			for i := range x.Results {
				x.Results[i] = strip(x.Results[i], notFuncType, inHeader)
			}
		case *ast.AssignStmt:
			for i := range x.Rhs {
				x.Rhs[i] = strip(x.Rhs[i], notFuncType, inHeader)
			}
		case *ast.CallExpr:
			x.Fun = strip(x.Fun, isIdentOrSelector, inHeader)
			for i := range x.Args {
				x.Args[i] = strip(x.Args[i], notFuncType, inHeader)
			}
		case *ast.SelectorExpr:
			x.X = strip(x.X, isSelectorOperand, inHeader)
		case *ast.IndexExpr:
			x.X = strip(x.X, isSelectorOperand, inHeader)
			x.Index = strip(x.Index, notFuncType, inHeader)
		case *ast.SliceExpr:
			x.X = strip(x.X, isSelectorOperand, inHeader)
			if x.Low != nil {
				x.Low = strip(x.Low, notFuncType, inHeader)
			}
			if x.High != nil {
				x.High = strip(x.High, notFuncType, inHeader)
			}
			if x.Max != nil {
				x.Max = strip(x.Max, notFuncType, inHeader)
			}
		case *ast.TypeAssertExpr:
			x.X = strip(x.X, isSelectorOperand, inHeader)
		case *ast.ValueSpec:
			for i := range x.Values {
				x.Values[i] = strip(x.Values[i], notFuncType, false)
			}
		case *ast.KeyValueExpr:
			x.Value = strip(x.Value, notFuncType, inHeader)
		case *ast.CompositeLit:
			for i := range x.Elts {
				x.Elts[i] = strip(x.Elts[i], notFuncType, inHeader)
			}
		case *ast.IfStmt:
			x.Cond = strip(x.Cond, always, true)
			walk(x.Init, true)
			walk(x.Cond, true)
			walk(x.Body, false)
			walk(x.Else, false)
			return
		case *ast.ForStmt:
			if x.Cond != nil {
				x.Cond = strip(x.Cond, always, true)
			}
			walk(x.Init, true)
			walk(x.Cond, true)
			walk(x.Post, true)
			walk(x.Body, false)
			return
		case *ast.RangeStmt:
			walk(x.Key, true)
			walk(x.Value, true)
			walk(x.X, true)
			walk(x.Body, false)
			return
		case *ast.TypeSwitchStmt:
			walk(x.Init, true)
			walk(x.Assign, true)
			walk(x.Body, false)
			return
		case *ast.SwitchStmt:
			walk(x.Init, true)
			walk(x.Tag, true)
			walk(x.Body, false)
			return
		case *ast.FuncLit:
			// A function literal's body is outside any header.
			walk(x.Type, false)
			walk(x.Body, false)
			return
		}
		ast.Inspect(n, func(c ast.Node) bool {
			if c == n {
				return true
			}
			walk(c, inHeader)
			return false
		})
	}
	walk(f, false)
}

// notFuncType keeps (func(...))(x) and (*T)(x) conversions, whose
// parentheses are part of the type.
func notFuncType(x ast.Expr) bool {
	switch x.(type) {
	case *ast.FuncType, *ast.StarExpr, *ast.ChanType, *ast.ArrayType, *ast.MapType, *ast.InterfaceType:
		return false
	}
	return true
}

// isOperand reports an operand that binds tighter than any operator.
func isOperand(x ast.Expr) bool {
	switch x.(type) {
	case *ast.Ident, *ast.BasicLit, *ast.SelectorExpr, *ast.CallExpr, *ast.IndexExpr, *ast.IndexListExpr,
		*ast.SliceExpr, *ast.TypeAssertExpr, *ast.CompositeLit:
		return true
	}
	return false
}

func isSelectorOperand(x ast.Expr) bool {
	if _, isLit := x.(*ast.BasicLit); isLit {
		return false
	}
	return isOperand(x)
}

func isIdentOrSelector(x ast.Expr) bool {
	switch x.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return true
	}
	return false
}

func isUnary(x ast.Expr) bool {
	u, ok := x.(*ast.UnaryExpr)
	return ok && u.Op != token.ARROW
}

func hasCompositeLit(x ast.Expr) bool {
	found := false
	var walk func(n ast.Node) bool
	walk = func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		switch v := n.(type) {
		case *ast.CompositeLit:
			found = true
			return false
		case *ast.FuncLit, *ast.ParenExpr:
			return false
		case *ast.CallExpr:
			ast.Inspect(v.Fun, walk)
			return false
		case *ast.IndexExpr:
			ast.Inspect(v.X, walk)
			return false
		case *ast.IndexListExpr:
			ast.Inspect(v.X, walk)
			return false
		case *ast.SliceExpr:
			ast.Inspect(v.X, walk)
			return false
		}
		return true
	}
	ast.Inspect(x, walk)
	return found
}

// replaceNegated puts each flipped comparison, parenthesized, in place of
// the ! around it; unparen then drops the parentheses where precedence
// allows (not under another comparison: c == !(a == b) is c == (a != b)).
func replaceNegated(f *ast.File, negated map[*ast.UnaryExpr]*ast.BinaryExpr) {
	if len(negated) == 0 {
		return
	}
	replaced := map[*ast.UnaryExpr]bool{}
	sub := func(e ast.Expr) ast.Expr {
		if u, ok := e.(*ast.UnaryExpr); ok {
			if b, ok := negated[u]; ok {
				replaced[u] = true
				return &ast.ParenExpr{X: b}
			}
		}
		return e
	}
	revert := func() {
		// A ! in a place not listed below keeps its comparison as it was.
		for u, b := range negated {
			if !replaced[u] {
				if b.Op == token.EQL {
					b.Op = token.NEQ
				} else {
					b.Op = token.EQL
				}
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			x.X, x.Y = sub(x.X), sub(x.Y)
		case *ast.UnaryExpr:
			x.X = sub(x.X)
		case *ast.ParenExpr:
			x.X = sub(x.X)
		case *ast.IfStmt:
			x.Cond = sub(x.Cond)
		case *ast.ForStmt:
			if x.Cond != nil {
				x.Cond = sub(x.Cond)
			}
		case *ast.ReturnStmt:
			for i := range x.Results {
				x.Results[i] = sub(x.Results[i])
			}
		case *ast.AssignStmt:
			for i := range x.Rhs {
				x.Rhs[i] = sub(x.Rhs[i])
			}
		case *ast.ValueSpec:
			for i := range x.Values {
				x.Values[i] = sub(x.Values[i])
			}
		case *ast.CallExpr:
			for i := range x.Args {
				x.Args[i] = sub(x.Args[i])
			}
		case *ast.KeyValueExpr:
			x.Value = sub(x.Value)
		case *ast.CompositeLit:
			for i := range x.Elts {
				x.Elts[i] = sub(x.Elts[i])
			}
		case *ast.ExprStmt:
			x.X = sub(x.X)
		case *ast.SendStmt:
			x.Value = sub(x.Value)
		case *ast.CaseClause:
			for i := range x.List {
				x.List[i] = sub(x.List[i])
			}
		}
		return true
	})
	revert()
	unparen(f, false)
}
