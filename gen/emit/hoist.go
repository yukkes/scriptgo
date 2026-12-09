package emit

import (
	"strings"
	"unicode"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

// Hoisting: a conditional, &&/||/?? or optional chain used as an argument
// (f(a, c ? x : y)) would be a function literal called in place. When
// everything the statement evaluates before it has no effects (names,
// literals, plain property reads), it is computed first, as if statements
// into a variable named after the parameter, and the statement uses that:
//
//	var label12 string
//	if c { label12 = x } else { label12 = y }
//	f(a, label12)
//
// If emitting the statement translates any part of a hoisted expression
// again (a path that reads the syntax rather than the value), the hoisting
// is undone and the statement written as before, so nothing is evaluated
// twice.

type hoistState struct {
	nodes    map[*ast.Node]bool // the hoisted expressions
	used     map[*ast.Node]bool // presets read while emitting the statement
	violated bool               // part of a hoisted expression translated again
	comments []int              // source comments written meanwhile
}

// withHoisting emits a statement through emit, first hoisting what roots
// (the statement's expressions, in evaluation order) allow.
func (e *Emitter) withHoisting(roots []*ast.Node, emit func()) {
	e.hoistIn(roots, true, emit)
}

// withHoistingCond is withHoisting for an if statement's condition, which
// itself may be computed first (it is the first thing the statement runs).
func (e *Emitter) withHoistingCond(cond *ast.Node, emit func()) {
	// a && b as a condition is Go's && on each side's truthiness already:
	// only its left side may move, like a statement's.
	c := ast.SkipParentheses(cond)
	// ident?.prop (and !ident?.prop) is lowered inline by optChainCondition
	// into `ident != nil && truthy(ident.Prop)`: don't hoist it to a temp var.
	inner := c
	if ast.IsPrefixUnaryExpression(inner) && inner.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken {
		inner = ast.SkipParentheses(inner.AsPrefixUnaryExpression().Operand)
	}
	if ast.IsOptionalChain(inner) && ast.IsOptionalChainRoot(inner) && ast.IsPropertyAccessExpression(inner) {
		before := len(e.lines)
		im, al := e.snapshotImports()
		_, ok := e.optChainCondition(inner)
		e.lines = e.lines[:before]
		e.imports, e.importAliases = im, al
		if ok {
			emit()
			return
		}
	}
	e.hoistIn([]*ast.Node{cond}, isLogicalExpr(c) && !ast.IsOptionalChain(c), emit)
}

func (e *Emitter) hoistIn(roots []*ast.Node, rootsAreStatement bool, emit func()) {
	outer := e.hoist
	defer func() { e.hoist = outer }()
	e.hoist = nil
	type cand struct {
		node *ast.Node
		hint string
	}
	var cands []cand
	pure := true
	var visit func(n *ast.Node, hint string, root bool)
	visit = func(n *ast.Node, hint string, root bool) {
		if n == nil || !pure {
			return
		}
		n = ast.SkipParentheses(n)
		switch {
		case !root && e.lowersToIf(n) && e.armsDifferInFuncType(n):
			// Left in place: the wanted type converts each arm (coerce).
			pure = false
		case !root && e.lowersToIf(n):
			cands = append(cands, cand{n, hint})
		case ast.IsIdentifier(n), n.Kind == ast.KindThisKeyword, ast.IsStringLiteral(n), ast.IsNumericLiteral(n),
			n.Kind == ast.KindTrueKeyword, n.Kind == ast.KindFalseKeyword, n.Kind == ast.KindNullKeyword,
			ast.IsNoSubstitutionTemplateLiteral(n), ast.IsArrowFunction(n), ast.IsFunctionExpression(n):
		case ast.IsPropertyAccessExpression(n) && !ast.IsOptionalChain(n):
			visit(n.Expression(), "", false)
			if s := e.c.GetSymbolAtLocation(n.Name()); s == nil || s.Flags&ast.SymbolFlagsGetAccessor != 0 {
				pure = false // a getter may do anything
			}
		case ast.IsCallExpression(n) && !ast.IsOptionalChain(n), ast.IsNewExpression(n):
			callee := n.Expression()
			if ast.IsPropertyAccessExpression(callee) {
				visit(callee.Expression(), "", false)
			} else {
				visit(callee, "", false)
			}
			var params []*ast.Symbol
			if sig := e.c.GetResolvedSignature(n); sig != nil {
				params = sig.Parameters()
			}
			if n.Arguments() == nil {
				pure = false
				return
			}
			for i, a := range n.Arguments() {
				h := ""
				if i < len(params) {
					h = params[i].Name
				}
				visit(a, h, false)
			}
			pure = false // the call itself
		case ast.IsArrayLiteralExpression(n):
			for _, el := range n.AsArrayLiteralExpression().Elements.Nodes {
				if ast.IsSpreadElement(el) {
					pure = false
					return
				}
				visit(el, "item", false)
			}
		case ast.IsObjectLiteralExpression(n):
			for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
				if !ast.IsPropertyAssignment(p) {
					if !ast.IsShorthandPropertyAssignment(p) {
						pure = false
						return
					}
					continue
				}
				if ast.IsComputedPropertyName(p.Name()) {
					pure = false
					return
				}
				visit(p.Initializer(), propertyNameText(p.Name()), false)
			}
		case ast.IsTemplateExpression(n):
			for _, sp := range n.AsTemplateExpression().TemplateSpans.Nodes {
				visit(sp.Expression(), "part", false)
			}
		case ast.IsAwaitExpression(n):
			visit(n.Expression(), "", false)
			pure = false
		case ast.IsBinaryExpression(n):
			be := n.AsBinaryExpression()
			if be.OperatorToken.Kind == ast.KindEqualsToken {
				if !ast.IsIdentifier(be.Left) {
					pure = false
					return
				}
				if root && e.lowersToIf(be.Right) {
					return // written as an if statement already
				}
				visit(be.Right, be.Left.Text(), false)
				pure = false
				return
			}
			if ast.IsAssignmentOperator(be.OperatorToken.Kind) || be.OperatorToken.Kind == ast.KindCommaToken {
				pure = false
				return
			}
			// The left side of a condition's && / || is a condition too
			// (only its truthiness counts), not a value to hoist.
			visit(be.Left, "", root && isLogicalExpr(n))
			if isLogicalExpr(n) {
				// The right side runs only sometimes: nothing in it moves.
				pure = false
				return
			}
			visit(be.Right, "", false)
		default:
			pure = false
		}
	}
	for _, r := range roots {
		visit(r, "", rootsAreStatement)
	}
	if len(cands) == 0 {
		e.hoist = outer
		emit()
		return
	}
	mark := len(e.lines)
	imports, aliases := e.snapshotImports()
	st := &hoistState{nodes: map[*ast.Node]bool{}, used: map[*ast.Node]bool{}}
	for _, c := range cands {
		if c.hint == "" {
			c.hint = valueHint(c.node)
		}
		before := len(e.lines)
		im, al := e.snapshotImports()
		probe := e.expr(c.node) // its Go type
		e.lines = e.lines[:before]
		e.imports, e.importAliases = im, al
		if probe.t == "" || !hasPrefix(probe.c, "func() ") || hasPrefix(probe.c, "func() {") {
			continue // only what would be a function literal called in place
		}
		name := e.fresh(hoistName(c.hint))
		e.line("var %s %s", name, probe.t)
		e.assignLoweredTo(name, probe.t, c.node, true)
		e.chain.preset[c.node] = expr{c: name, t: probe.t}
		st.nodes[c.node] = true
	}
	stmtStart := len(e.lines)
	e.hoist = st
	emit()
	e.hoist = outer
	for n := range st.nodes {
		delete(e.chain.preset, n)
	}
	ok := !st.violated
	for n := range st.nodes {
		ok = ok && st.used[n]
	}
	if !ok {
		e.lines = e.lines[:mark]
		e.imports, e.importAliases = imports, aliases
		for _, c := range st.comments {
			delete(e.commented, c)
		}
		e.hoist = outer
		emit()
		return
	}
	if outer != nil {
		outer.comments = append(outer.comments, st.comments...)
	}
	_ = stmtStart
}

// noteExpr records, while a hoisted statement is emitted, the use of a
// hoisted value or a translation of part of a hoisted expression.
func (e *Emitter) noteExpr(n *ast.Node) {
	st := e.hoist
	if st == nil {
		return
	}
	if st.nodes[n] {
		st.used[n] = true
		return
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if st.nodes[p] {
			st.violated = true
			return
		}
		if ast.IsStatement(p) {
			return
		}
	}
}

// hoistName is a Go variable name from a parameter or property name.
func hoistName(hint string) string {
	hint = namePart(hint)
	if hint == "" || !unicode.IsLetter(rune(hint[0])) {
		return "arg"
	}
	r := []rune(hint)
	r[0] = unicode.ToLower(r[0])
	name := string(r)
	if goKeywords[name] || strings.ContainsFunc(name, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) }) {
		return "arg"
	}
	return name
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true, "defer": true,
	"else": true, "fallthrough": true, "for": true, "func": true, "go": true, "goto": true, "if": true,
	"import": true, "interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true, "rt": true,
}

var _ = checker.ContextFlagsNone

// snapshotImports copies the imports noted so far, to undo emission.
func (e *Emitter) snapshotImports() (map[string]bool, map[string]string) {
	im := make(map[string]bool, len(e.imports))
	for k, v := range e.imports {
		im[k] = v
	}
	al := make(map[string]string, len(e.importAliases))
	for k, v := range e.importAliases {
		al[k] = v
	}
	return im, al
}

// valueHint names the value of x from its last property or call
// (signal?.aborted is aborted, getModel()?.id is id).
func valueHint(x *ast.Node) string {
	for x != nil {
		switch {
		case ast.IsPropertyAccessExpression(x):
			return x.Name().Text()
		case ast.IsCallExpression(x):
			x = x.Expression()
		case ast.IsBinaryExpression(x):
			x = x.AsBinaryExpression().Left
		case ast.IsParenthesizedExpression(x) || ast.IsNonNullExpression(x):
			x = x.Expression()
		case ast.IsIdentifier(x):
			return x.Text()
		default:
			return ""
		}
	}
	return ""
}

// armsDifferInFuncType reports a conditional expression whose arms are
// functions of different Go types: its own type is one arm's, so it is not
// stored in a temporary of that type (coerce converts each arm instead).
func (e *Emitter) armsDifferInFuncType(n *ast.Node) bool {
	if !ast.IsConditionalExpression(n) {
		return false
	}
	c := n.AsConditionalExpression()
	a, b := e.m.goType(e.typeOf(c.WhenTrue)), e.m.goType(e.typeOf(c.WhenFalse))
	return a != b && hasPrefix(a, "func(") && hasPrefix(b, "func(")
}
