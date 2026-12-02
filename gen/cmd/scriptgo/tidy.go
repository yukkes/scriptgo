package main

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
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
	return b.Bytes(), nil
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
				if b, ok := p.X.(*ast.BinaryExpr); ok && (b.Op == token.EQL || b.Op == token.NEQ) {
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
			for i := range x.Args {
				x.Args[i] = strip(x.Args[i], notFuncType, inHeader)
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

func isUnary(x ast.Expr) bool {
	u, ok := x.(*ast.UnaryExpr)
	return ok && u.Op != token.ARROW
}

func hasCompositeLit(x ast.Expr) bool {
	found := false
	ast.Inspect(x, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.CompositeLit:
			found = true
		case *ast.FuncLit:
			return false
		}
		return !found
	})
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
