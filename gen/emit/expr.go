package emit

import (
	"math"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/jsnum"
	"github.com/microsoft/typescript-go/internal/scanner"
)

func hasPrefix(s, p string) bool { return strings.HasPrefix(s, p) }

func nilable(t string) bool {
	return hasPrefix(t, "*") || hasPrefix(t, "func(") || isClassInterface(t)
}

// isClassInterface reports whether t is the interface of a class in a
// hierarchy (<Class>Like).
func isClassInterface(t string) bool {
	return strings.HasSuffix(t, "Like") && !strings.ContainsAny(t, "*[]().")
}

// coerce converts x to the Go type want.
func (e *Emitter) coerce(x expr, want string, n *ast.Node) string {
	switch {
	case want == "" || x.t == want:
		return x.c
	case want == Dyn:
		if x.t == "" {
			e.fail(n, "void value used")
		}
		return x.c
	case isClassInterface(want) && (isClassPointer(x.t) || isClassInterface(x.t)):
		// Go converts a class struct pointer, or a derived class's interface,
		// to a base class's interface implicitly.
		return x.c
	case x.t == "nil":
		return "nil"
	case x.t == Dyn:
		switch want {
		case "float64":
			return "rt.ToNumber(" + x.c + ")"
		case "string":
			return "rt.ToString(" + x.c + ")"
		case "bool":
			return "rt.Truthy(" + x.c + ")"
		}
		return x.c + ".(" + want + ")"
	}
	e.fail(n, "conversion from "+x.t+" to "+want)
	return ""
}

func (e *Emitter) condition(n *ast.Node) string { return e.truthy(e.expr(n), n) }

func (e *Emitter) truthy(v expr, n *ast.Node) string {
	switch {
	case v.t == "bool":
		return v.c
	case v.t == "float64":
		return "(" + v.c + " != 0 && " + v.c + " == " + v.c + ")"
	case v.t == "string":
		return "(" + v.c + ` != "")`
	case nilable(v.t):
		return "(" + v.c + " != nil)"
	case v.t == Dyn:
		return "rt.Truthy(" + v.c + ")"
	}
	e.fail(n, "truthiness of "+v.t)
	return ""
}

func (e *Emitter) toStringCode(v expr) string {
	switch v.t {
	case "string":
		return v.c
	case "float64":
		return "rt.NumberToString(" + v.c + ")"
	}
	return "rt.ToString(" + v.c + ")"
}

func (e *Emitter) numberCode(k float64) string {
	switch {
	case math.IsNaN(k):
		e.use("math")
		return "math.NaN()"
	case math.IsInf(k, 1):
		e.use("math")
		return "math.Inf(1)"
	case math.IsInf(k, -1):
		e.use("math")
		return "math.Inf(-1)"
	case k == 0 && math.Signbit(k):
		e.use("math")
		return "math.Copysign(0, -1)"
	}
	s := jsnum.Number(k).String()
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

func num(k float64) expr { return expr{t: "float64", k: &k} }

func (e *Emitter) expr(n *ast.Node) expr {
	if x, ok := e.preset[n]; ok {
		return x
	}
	if ast.IsOptionalChain(n) && ast.IsOutermostOptionalChain(n) && !e.inChain[n] {
		return e.optionalChain(n)
	}
	switch {
	case ast.IsParenthesizedExpression(n):
		inner := e.expr(n.Expression())
		return expr{c: "(" + inner.c + ")", t: inner.t, k: inner.k}
	case ast.IsAsExpression(n) || ast.IsNonNullExpression(n) || ast.IsSatisfiesExpression(n) || ast.IsTypeAssertion(n):
		inner := e.expr(n.Expression())
		want := e.goTypeOf(n)
		if inner.t == Dyn && want != "" && want != Dyn {
			return expr{c: e.coerce(inner, want, n), t: want}
		}
		return inner
	case n.Kind == ast.KindNumericLiteral:
		k := float64(jsnum.FromString(strings.ReplaceAll(n.Text(), "_", "")))
		x := num(k)
		x.c = e.numberCode(k)
		return x
	case n.Kind == ast.KindStringLiteral || n.Kind == ast.KindNoSubstitutionTemplateLiteral:
		return expr{c: strconv.Quote(n.Text()), t: "string"}
	case n.Kind == ast.KindRegularExpressionLiteral:
		text := n.Text()
		end := strings.LastIndexByte(text, '/')
		return expr{c: "rt.NewRegExp(" + strconv.Quote(text[1:end]) + ", " + strconv.Quote(text[end+1:]) + ")", t: "*rt.RegExp"}
	case n.Kind == ast.KindTrueKeyword:
		return expr{c: "true", t: "bool"}
	case n.Kind == ast.KindFalseKeyword:
		return expr{c: "false", t: "bool"}
	case n.Kind == ast.KindNullKeyword:
		return expr{c: "rt.Null", t: Dyn}
	case n.Kind == ast.KindThisKeyword:
		// In a class's own methods, this is the struct pointer the method
		// receives, even when the class is held through its interface.
		if cls := enclosingClass(n); cls != nil && e.plan.classes[cls] != "" && len(cls.TypeParameters()) == 0 {
			return expr{c: "this", t: "*" + e.plan.classes[cls]}
		}
		return expr{c: "this", t: e.goTypeOf(n)}
	case ast.IsIdentifier(n):
		return e.identifier(n)
	case ast.IsTemplateExpression(n):
		te := n.AsTemplateExpression()
		var parts []string
		if h := te.Head.Text(); h != "" {
			parts = append(parts, strconv.Quote(h))
		}
		for _, span := range te.TemplateSpans.Nodes {
			sp := span.AsTemplateSpan()
			parts = append(parts, e.toStringCode(e.expr(sp.Expression)))
			if lit := sp.Literal.Text(); lit != "" {
				parts = append(parts, strconv.Quote(lit))
			}
		}
		if len(parts) == 0 {
			return expr{c: `""`, t: "string"}
		}
		return expr{c: strings.Join(parts, " + "), t: "string"}
	case ast.IsArrayLiteralExpression(n):
		return e.arrayLiteral(n)
	case ast.IsObjectLiteralExpression(n):
		return e.objectLiteral(n)
	case ast.IsPrefixUnaryExpression(n):
		return e.prefixUnary(n)
	case ast.IsPostfixUnaryExpression(n):
		e.fail(n, "update expression used as a value")
	case ast.IsBinaryExpression(n):
		if ast.IsAssignmentOperator(n.AsBinaryExpression().OperatorToken.Kind) {
			e.fail(n, "assignment used as a value")
		}
		return e.binary(n)
	case ast.IsConditionalExpression(n):
		ce := n.AsConditionalExpression()
		t := e.goTypeOf(n)
		if t == "" {
			t = Dyn
		}
		cond := e.condition(ce.Condition)
		a := e.coerce(e.expr(ce.WhenTrue), t, ce.WhenTrue)
		b := e.coerce(e.expr(ce.WhenFalse), t, ce.WhenFalse)
		return expr{c: "func() " + t + " { if " + cond + " { return " + a + " }; return " + b + " }()", t: t}
	case ast.IsCallExpression(n):
		return e.call(n)
	case ast.IsNewExpression(n):
		return e.newExpression(n)
	case ast.IsPropertyAccessExpression(n):
		return e.propertyAccess(n)
	case ast.IsElementAccessExpression(n):
		return e.elementAccess(n)
	case ast.IsArrowFunction(n) || ast.IsFunctionExpression(n):
		return e.functionLiteral(n, -1)
	case ast.IsTaggedTemplateExpression(n):
		return e.taggedTemplate(n)
	case n.Kind == ast.KindDeleteExpression:
		return e.deleteExpr(n)
	case n.Kind == ast.KindTypeOfExpression:
		return expr{c: "rt.TypeOf(" + e.expr(n.Expression()).c + ")", t: "string"}
	case n.Kind == ast.KindAwaitExpression:
		e.fail(n, "await")
	}
	e.fail(n, n.Kind.String())
	return expr{}
}

func (e *Emitter) identifier(n *ast.Node) expr {
	switch n.Text() {
	case "undefined":
		if want := e.contextualGoType(n); nilable(want) {
			return expr{c: "nil", t: want}
		}
		return expr{c: "rt.Undefined", t: Dyn}
	case "NaN":
		return expr{c: e.numberCode(math.NaN()), t: "float64"}
	case "Infinity":
		return expr{c: e.numberCode(math.Inf(1)), t: "float64"}
	}
	t := e.goTypeOf(n)
	name := GoName(n.Text())
	s := e.c.GetSymbolAtLocation(n)
	if d := e.plan.declarationOf(s); d != nil {
		if top := e.plan.nameOf(d); top != "" {
			name = top
		} else if e.plan.external(d) {
			e.fail(n, "value from a package or Node module")
		}
	}
	if d := e.plan.declarationOf(s); d != nil {
		if (ast.IsVariableDeclaration(d) || ast.IsParameterDeclaration(d)) && ast.IsIdentifier(d.Name()) {
			// The Go variable keeps its declared type; narrowing does not change it.
			t = e.m.goType(e.c.GetTypeAtLocation(d.Name()))
			if t == "" {
				t = Dyn
			}
			if d.Parent != nil && ast.IsCatchClause(d.Parent) {
				t = Dyn
			}
		}
		if ast.IsFunctionDeclaration(d) {
			t = e.m.goType(e.c.GetTypeOfSymbolAtLocation(s, n))
		}
	}
	return expr{c: name, t: t}
}

func (e *Emitter) contextualGoType(n *ast.Node) string {
	if ctx := e.c.GetContextualType(n, checker.ContextFlagsNone); ctx != nil {
		return e.m.goType(ctx)
	}
	return Dyn
}

func (e *Emitter) arrayLiteral(n *ast.Node) expr {
	elements := n.AsArrayLiteralExpression().Elements.Nodes
	t := e.goTypeOf(n)
	if len(elements) == 0 || t == "*rt.Array["+Dyn+"]" {
		if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Array[") {
			t = ctx
		}
	}
	if !hasPrefix(t, "*rt.Array[") {
		e.fail(n, "array literal of type "+t)
	}
	el := t[len("*rt.Array[") : len(t)-1]
	var items, parts []string
	spread := false
	flush := func() {
		if len(items) > 0 {
			parts = append(parts, "[]"+el+"{"+strings.Join(items, ", ")+"}")
			items = nil
		}
	}
	for _, x := range elements {
		if !ast.IsSpreadElement(x) {
			items = append(items, e.coerce(e.expr(x), el, x))
			continue
		}
		spread = true
		flush()
		src := e.expr(x.Expression())
		switch {
		case src.t == t:
			parts = append(parts, src.c+".Items")
		case src.t == "*rt.OrderedSet["+el+"]":
			parts = append(parts, src.c+".Values()")
		case src.t == "*rt.Segments" && el == "*rt.SegmentData":
			parts = append(parts, src.c+".Items")
		case src.t == "*rt.Segments" && el == Dyn:
			parts = append(parts, "rt.ToValues("+src.c+".Items)")
		default:
			e.fail(x, "spread of "+src.t+" into "+t)
		}
	}
	if !spread {
		return expr{c: "rt.NewArray[" + el + "](" + strings.Join(items, ", ") + ")", t: t}
	}
	flush()
	return expr{c: "rt.Concat[" + el + "](" + strings.Join(parts, ", ") + ")", t: t}
}

func (e *Emitter) objectLiteral(n *ast.Node) expr {
	t := e.goTypeOf(n)
	if !hasPrefix(t, "*rt.Record[") {
		if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Record[") {
			t = ctx
		}
	}
	if hasPrefix(t, "*rt.Record[") {
		return e.recordLiteral(n, t)
	}
	var parts []string
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		switch {
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			parts = append(parts, strconv.Quote(p.Name().Text()), e.expr(p.Initializer()).c)
		case ast.IsShorthandPropertyAssignment(p):
			parts = append(parts, strconv.Quote(p.Name().Text()), GoName(p.Name().Text()))
		default:
			e.fail(p, "object literal member")
		}
	}
	return expr{c: "rt.NewObject(" + strings.Join(parts, ", ") + ")", t: Dyn}
}

func (e *Emitter) prefixUnary(n *ast.Node) expr {
	pu := n.AsPrefixUnaryExpression()
	v := e.expr(pu.Operand)
	switch pu.Operator {
	case ast.KindExclamationToken:
		return expr{c: "!" + e.truthy(v, pu.Operand), t: "bool"}
	case ast.KindMinusToken:
		if v.k != nil {
			x := num(-*v.k)
			x.c = e.numberCode(-*v.k)
			return x
		}
		return expr{c: "-" + e.coerce(v, "float64", pu.Operand), t: "float64"}
	case ast.KindPlusToken:
		return expr{c: e.coerce(v, "float64", pu.Operand), t: "float64"}
	case ast.KindTildeToken:
		return expr{c: "float64(^rt.ToInt32(" + e.coerce(v, "float64", pu.Operand) + "))", t: "float64"}
	}
	e.fail(n, "prefix "+pu.Operator.String())
	return expr{}
}

func (e *Emitter) binary(n *ast.Node) expr {
	be := n.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	switch kind {
	case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken, ast.KindQuestionQuestionToken:
		return e.logical(n)
	case ast.KindInKeyword:
		obj := e.expr(be.Right)
		key := e.coerce(e.expr(be.Left), "string", be.Left)
		switch {
		case hasPrefix(obj.t, "*rt.Record["):
			return expr{c: obj.c + ".Has(" + key + ")", t: "bool"}
		case obj.t == Dyn:
			return expr{c: "rt.HasProp(" + obj.c + ", " + key + ")", t: "bool"}
		}
		e.fail(n, "in on "+obj.t)
	case ast.KindInstanceOfKeyword:
		v := e.expr(be.Left)
		s := e.c.GetSymbolAtLocation(be.Right)
		if s == nil {
			e.fail(be.Right, "instanceof target")
		}
		var target string
		switch cls := e.plan.classType(s); {
		case cls != "":
			target = cls
		case s.Name == "Error" && e.isLib(s):
			target = "*rt.Error"
		default:
			e.fail(be.Right, "instanceof target")
		}
		return expr{c: "func() bool { _, ok := any(" + v.c + ").(" + target + "); return ok }()", t: "bool"}
	}
	isNullishLit := func(x *ast.Node) bool {
		return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
	}
	var left, right expr
	switch kind {
	case ast.KindEqualsEqualsEqualsToken, ast.KindExclamationEqualsEqualsToken, ast.KindEqualsEqualsToken, ast.KindExclamationEqualsToken:
		if isNullishLit(be.Right) {
			left, right = e.maybeMissing(be.Left), e.expr(be.Right)
		} else if isNullishLit(be.Left) {
			left, right = e.expr(be.Left), e.maybeMissing(be.Right)
		}
	}
	if left.c == "" {
		left, right = e.expr(be.Left), e.expr(be.Right)
	}
	op := scanner.TokenToString(kind)
	if left.k != nil && right.k != nil {
		if k, ok := foldNumber(op, *left.k, *right.k); ok {
			x := num(k)
			x.c = e.numberCode(k)
			return x
		}
	}
	return expr{c: e.binaryCode(op, left, right, be.Left, be.Right, n), t: binaryResultType(op, left, right)}
}

func (e *Emitter) binaryCode(op string, left, right expr, ln, rn, n *ast.Node) string {
	numc := func(v expr, x *ast.Node) string { return e.coerce(v, "float64", x) }
	switch op {
	case "+":
		if left.t == "float64" && right.t == "float64" {
			return left.c + " + " + right.c
		}
		if left.t == "string" || right.t == "string" {
			return e.toStringCode(left) + " + " + e.toStringCode(right)
		}
		return "rt.Add(" + left.c + ", " + right.c + ")"
	case "-", "*", "/":
		return numc(left, ln) + " " + op + " " + numc(right, rn)
	case "%":
		return "rt.Mod(" + numc(left, ln) + ", " + numc(right, rn) + ")"
	case "**":
		e.use("math")
		return "math.Pow(" + numc(left, ln) + ", " + numc(right, rn) + ")"
	case "<", ">", "<=", ">=":
		if left.t == "string" && right.t == "string" {
			return left.c + " " + op + " " + right.c
		}
		return numc(left, ln) + " " + op + " " + numc(right, rn)
	case "===", "!==", "==", "!=":
		negate, loose := op[0] == '!', len(op) == 2
		isNullishLit := func(x *ast.Node) bool {
			return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
		}
		var other *expr
		if isNullishLit(rn) {
			other = &left
		} else if isNullishLit(ln) {
			other = &right
		}
		eq, ne := "==", "!="
		if negate {
			eq, ne = ne, eq
		}
		_ = ne
		if other != nil && nilable(other.t) {
			return other.c + " " + eq + " nil"
		}
		bang := ""
		if negate {
			bang = "!"
		}
		if other != nil && loose {
			return bang + "rt.IsNullish(" + other.c + ")"
		}
		if left.t == right.t && left.t != Dyn && left.t != "" {
			return left.c + " " + eq + " " + right.c
		}
		f := "rt.StrictEquals"
		if loose {
			f = "rt.LooseEquals"
		}
		return bang + f + "(" + left.c + ", " + right.c + ")"
	case "&", "|", "^":
		return "float64(rt.ToInt32(" + numc(left, ln) + ") " + op + " rt.ToInt32(" + numc(right, rn) + "))"
	case "<<", ">>":
		return "float64(rt.ToInt32(" + numc(left, ln) + ") " + op + " (rt.ToUint32(" + numc(right, rn) + ") & 31))"
	case ">>>":
		return "float64(rt.ToUint32(" + numc(left, ln) + ") >> (rt.ToUint32(" + numc(right, rn) + ") & 31))"
	}
	e.fail(n, "operator "+op)
	return ""
}

func binaryResultType(op string, left, right expr) string {
	switch op {
	case "<", ">", "<=", ">=", "===", "!==", "==", "!=":
		return "bool"
	case "+":
		if left.t == "float64" && right.t == "float64" {
			return "float64"
		}
		if left.t == "string" || right.t == "string" {
			return "string"
		}
		return Dyn
	}
	return "float64"
}

func foldNumber(op string, a, b float64) (float64, bool) {
	x, y := jsnum.Number(a), jsnum.Number(b)
	switch op {
	case "+":
		return a + b, true
	case "-":
		return a - b, true
	case "*":
		return a * b, true
	case "/":
		return a / b, true
	case "%":
		return float64(x.Remainder(y)), true
	case "**":
		return float64(x.Exponentiate(y)), true
	case "&":
		return float64(x.BitwiseAND(y)), true
	case "|":
		return float64(x.BitwiseOR(y)), true
	case "^":
		return float64(x.BitwiseXOR(y)), true
	case "<<":
		return float64(x.LeftShift(y)), true
	case ">>":
		return float64(x.SignedRightShift(y)), true
	case ">>>":
		return float64(x.UnsignedRightShift(y)), true
	}
	return 0, false
}

func (e *Emitter) logical(n *ast.Node) expr {
	be := n.AsBinaryExpression()
	kind := be.OperatorToken.Kind
	left := e.expr(be.Left)
	if kind == ast.KindQuestionQuestionToken {
		left = e.maybeMissing(be.Left)
	}
	t := e.goTypeOf(n)
	if t == "" {
		t = Dyn
	}
	if kind != ast.KindQuestionQuestionToken && t == "bool" && left.t == "bool" {
		right := e.coerce(e.expr(be.Right), "bool", be.Right)
		op := "||"
		if kind == ast.KindAmpersandAmpersandToken {
			op = "&&"
		}
		return expr{c: left.c + " " + op + " " + right, t: "bool"}
	}
	rightExpr := e.expr(be.Right)
	if kind == ast.KindQuestionQuestionToken && t != Dyn && !canCoerce(rightExpr.t, t) {
		if isEmptyArrayLiteral(be.Right) && hasPrefix(t, "*rt.Array[") {
			el := t[len("*rt.Array[") : len(t)-1]
			rightExpr = expr{c: "rt.NewArray[" + el + "]()", t: t}
		} else {
			t = Dyn
		}
	}
	v := e.fresh("v")
	lv := expr{c: v, t: left.t}
	var test string
	switch kind {
	case ast.KindQuestionQuestionToken:
		switch {
		case nilable(left.t):
			test = v + " != nil"
		case left.t == Dyn:
			test = "!rt.IsNullish(" + v + ")"
		default:
			test = "true"
		}
	case ast.KindBarBarToken:
		test = e.truthy(lv, be.Left)
	default:
		test = "!" + e.truthy(lv, be.Left)
	}
	keep := e.coerce(lv, t, be.Left)
	right := e.coerce(rightExpr, t, be.Right)
	return expr{c: "func() " + t + " { if " + v + " := " + left.c + "; " + test + " { return " + keep + " }; return " + right + " }()", t: t}
}

func canCoerce(from, want string) bool {
	return want == "" || from == want || want == Dyn || from == "nil" || from == Dyn ||
		(isClassInterface(want) && (isClassPointer(from) || isClassInterface(from)))
}

func isEmptyArrayLiteral(n *ast.Node) bool {
	for ast.IsParenthesizedExpression(n) {
		n = n.Expression()
	}
	return ast.IsArrayLiteralExpression(n) && len(n.AsArrayLiteralExpression().Elements.Nodes) == 0
}

// functionLiteral translates an arrow function or function expression.
// arity, when not -1, pads the parameters with unused float64 indexes:
// array method callbacks always receive (value, index).
func (e *Emitter) functionLiteral(n *ast.Node, arity int, wantRet ...string) expr {
	if ast.HasSyntacticModifier(n, ast.ModifierFlagsAsync) {
		e.fail(n, "async function")
	}
	if ast.IsFunctionExpression(n) && containsThis(n.Body()) {
		e.fail(n, "function expression using this")
	}
	sig := e.signature(n)
	if len(wantRet) > 0 && wantRet[0] != "" {
		sig.ret = wantRet[0]
	}
	params, types := sig.params, append([]string(nil), sig.types...)
	if arity >= 0 {
		for i := len(sig.names); i < arity; i++ {
			if params != "" {
				params += ", "
			}
			params += "_ float64"
			types = append(types, "float64")
		}
	}
	saved, indent := e.lines, e.indent
	e.lines, e.indent = nil, 0
	body := n.Body()
	if ast.IsBlock(body) {
		e.functionBody(body, sig)
	} else {
		if len(sig.prologue) > 0 || len(sig.patterns) > 0 {
			e.fail(n, "rest or destructured parameter of an arrow function with an expression body")
		}
		e.returnType = append(e.returnType, sig.ret)
		savedTry := e.tryStack
		e.tryStack = nil
		e.indent++
		if sig.ret == "bool" {
			e.line("return %s", e.truthy(e.expr(body), body))
		} else if sig.ret != "" {
			e.line("return %s", e.coerce(e.expr(body), sig.ret, body))
		} else {
			e.line("%s", e.simpleStatement(body))
		}
		e.indent--
		e.tryStack = savedTry
		e.returnType = e.returnType[:len(e.returnType)-1]
	}
	inner := e.lines
	e.lines, e.indent = saved, indent
	pad := strings.Repeat("\t", indent)
	var b strings.Builder
	b.WriteString("func(" + params + ")" + retSuffix(sig.ret) + " {\n")
	for _, l := range inner {
		b.WriteString(pad + l + "\n")
	}
	b.WriteString(pad + "}")
	return expr{c: b.String(), t: "func(" + strings.Join(types, ", ") + ")" + retSuffix(sig.ret)}
}

func containsThis(root *ast.Node) bool {
	found := false
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if found {
			return true
		}
		if n.Kind == ast.KindThisKeyword {
			found = true
			return true
		}
		if ast.IsFunctionDeclaration(n) || ast.IsFunctionExpression(n) {
			return false
		}
		n.ForEachChild(visit)
		return false
	}
	root.ForEachChild(visit)
	return found
}

// optionalChain translates a chain such as a?.b.c or a?.m(): when the object
// of the `?.` nearest the chain's end is undefined or null, the whole chain is
// undefined. A `?.` further in is its own chain: (a?.b)?.c reads the same.
func (e *Emitter) optionalChain(n *ast.Node) expr {
	root := n
	for !ast.IsOptionalChainRoot(root) {
		root = root.Expression()
	}
	object := root.Expression()
	var obj expr
	if ast.IsOptionalChain(object) {
		obj = e.optionalChain(object)
	} else {
		obj = e.maybeMissing(object)
	}
	v := e.fresh("v")
	var test string
	switch {
	case nilable(obj.t):
		test = v + " == nil"
	case obj.t == Dyn:
		test = "rt.IsNullish(" + v + ")"
	}
	// The checker narrows: a chain whose type has no undefined cannot
	// short-circuit here, whatever the Go type of its object.
	if _, nullish := e.m.withoutNullish(e.typeOf(n)); !nullish && e.typeOf(n).Flags()&(checker.TypeFlagsAny|checker.TypeFlagsUnknown) == 0 {
		test = ""
	}
	e.preset[object] = expr{c: v, t: obj.t}
	e.plainRoot[root] = true
	e.inChain[n] = true
	inner := e.expr(n)
	delete(e.preset, object)
	delete(e.plainRoot, root)
	delete(e.inChain, n)
	if test == "" {
		// The object cannot be undefined: the chain reads as a plain access.
		return expr{c: "func() " + orDyn(inner.t) + " { " + v + " := " + obj.c + "; return " + inner.c + " }()", t: orDyn(inner.t)}
	}
	t := orDyn(e.goTypeOf(n))
	body := "return " + e.coerce(inner, t, n)
	if inner.t == "" {
		t, body = "", inner.c
	}
	ret := ""
	if t != "" {
		ret = " " + t
	}
	zero := ""
	if t != "" {
		zero = " " + zeroOf(t)
	}
	return expr{c: "func()" + ret + " { " + v + " := " + obj.c + "; if " + test + " { return" + zero + " }; " + body + " }()", t: t}
}

func orDyn(t string) string {
	if t == "" {
		return Dyn
	}
	return t
}

// maybeMissing translates an operand whose undefined-ness the program tests.
// A typed array element would read as Go's zero value past the end, so it
// is read through rt.ArrayElem, which yields undefined there.
func (e *Emitter) maybeMissing(n *ast.Node) expr {
	x := n
	for ast.IsParenthesizedExpression(x) {
		x = x.Expression()
	}
	if ast.IsElementAccessExpression(x) && !ast.IsOptionalChain(x) {
		obj := e.expr(x.Expression())
		arg := x.AsElementAccessExpression().ArgumentExpression
		if hasPrefix(obj.t, "*rt.Array[") {
			return expr{c: "rt.ArrayElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
		}
		if hasPrefix(obj.t, "*rt.Record[") {
			return expr{c: obj.c + ".Elem(" + e.coerce(e.expr(arg), "string", arg) + ")", t: Dyn}
		}
	}
	if ast.IsPropertyAccessExpression(x) && !ast.IsOptionalChain(x) {
		if obj := e.expr(x.Expression()); hasPrefix(obj.t, "*rt.Record[") {
			return expr{c: obj.c + ".Elem(" + strconv.Quote(x.Name().Text()) + ")", t: Dyn}
		}
	}
	return e.expr(n)
}

// recordLiteral builds a dictionary record from an object literal.
func (e *Emitter) recordLiteral(n *ast.Node, t string) expr {
	v := t[len("*rt.Record[") : len(t)-1]
	var keys, values []string
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		switch {
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			keys = append(keys, strconv.Quote(p.Name().Text()))
			values = append(values, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
		case ast.IsShorthandPropertyAssignment(p):
			keys = append(keys, strconv.Quote(p.Name().Text()))
			values = append(values, e.coerce(e.identifier(p.Name()), v, p))
		default:
			e.fail(p, "record literal member")
		}
	}
	return expr{c: "rt.NewRecord[" + v + "]([]string{" + strings.Join(keys, ", ") + "}, []" + v + "{" + strings.Join(values, ", ") + "})", t: t}
}

func (e *Emitter) deleteExpr(n *ast.Node) expr {
	target := n.Expression()
	switch {
	case ast.IsElementAccessExpression(target):
		obj := e.expr(target.Expression())
		arg := target.AsElementAccessExpression().ArgumentExpression
		key := e.coerce(e.expr(arg), "string", arg)
		if hasPrefix(obj.t, "*rt.Record[") {
			return expr{c: obj.c + ".Delete(" + key + ")", t: "bool"}
		}
		if obj.t == Dyn {
			return expr{c: "rt.DeleteProp(" + obj.c + ", " + key + ")", t: "bool"}
		}
	case ast.IsPropertyAccessExpression(target):
		obj := e.expr(target.Expression())
		key := strconv.Quote(target.Name().Text())
		if hasPrefix(obj.t, "*rt.Record[") {
			return expr{c: obj.c + ".Delete(" + key + ")", t: "bool"}
		}
		if obj.t == Dyn {
			return expr{c: "rt.DeleteProp(" + obj.c + ", " + key + ")", t: "bool"}
		}
	}
	e.fail(n, "delete of this target")
	return expr{}
}

func (e *Emitter) taggedTemplate(n *ast.Node) expr {
	tt := n.AsTaggedTemplateExpression()
	var parts []string
	var exprArgs []*ast.Node
	if tt.Template.Kind == ast.KindNoSubstitutionTemplateLiteral {
		parts = append(parts, strconv.Quote(tt.Template.Text()))
	} else if ast.IsTemplateExpression(tt.Template) {
		te := tt.Template.AsTemplateExpression()
		parts = append(parts, strconv.Quote(te.Head.Text()))
		for _, span := range te.TemplateSpans.Nodes {
			sp := span.AsTemplateSpan()
			exprArgs = append(exprArgs, sp.Expression)
			parts = append(parts, strconv.Quote(sp.Literal.Text()))
		}
	} else {
		e.fail(n, "tagged template")
	}
	tag := e.expr(tt.Tag)
	if !hasPrefix(tag.t, "func(") {
		e.fail(n, "tagged template with tag of type "+tag.t)
	}
	sig := e.c.GetResolvedSignature(n)
	if sig == nil {
		e.fail(n, "unresolved tagged template")
	}
	callArgs := []string{"rt.NewArray[string](" + strings.Join(parts, ", ") + ")"}
	params := sig.Parameters()
	for i := 1; i < len(params); i++ {
		decl := params[i].ValueDeclaration
		if decl != nil && ast.IsParameterDeclaration(decl) && decl.AsParameterDeclaration().DotDotDotToken != nil {
			t := e.paramType(decl)
			el := t[len("*rt.Array[") : len(t)-1]
			for _, a := range exprArgs[min(i-1, len(exprArgs)):] {
				callArgs = append(callArgs, e.coerce(e.expr(a), el, a))
			}
			break
		}
		if i-1 < len(exprArgs) {
			t := e.m.goType(e.c.GetTypeOfSymbol(params[i]))
			if t == "" {
				t = Dyn
			}
			callArgs = append(callArgs, e.coerce(e.expr(exprArgs[i-1]), t, exprArgs[i-1]))
		}
	}
	return expr{c: tag.c + "(" + strings.Join(callArgs, ", ") + ")", t: e.goTypeOf(n)}
}
