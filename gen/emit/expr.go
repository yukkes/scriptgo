package emit

import (
	"fmt"
	"math"
	"path/filepath"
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
// hierarchy (<Class>Like or <Class>Like[T]).
func isClassInterface(t string) bool {
	base := t
	if i := strings.IndexByte(t, '['); i > 0 && strings.HasSuffix(t, "]") {
		base = t[:i]
	}
	// A class interface of another workspace package is "ws_pkg.NameLike".
	if alias, local, ok := strings.Cut(base, "."); ok && strings.HasPrefix(alias, "ws_") {
		base = local
	}
	return strings.HasSuffix(base, "Like") && !strings.ContainsAny(base, "*[]().")
}

// isTypeParamName reports whether t is a bare Go generic type parameter identifier
// (not a primitive, pointer, func, union, or class interface).
func (e *Emitter) isTypeParamName(t string) bool {
	if t == "" || t == "string" || t == "float64" || t == "bool" || t == Dyn || t == "rt.Void" || t == "nil" {
		return false
	}
	if strings.ContainsAny(t, "*[](). ") || isClassInterface(t) || e.plan.unionOf(t) != nil {
		return false
	}
	return true
}

// coerce converts x to the Go type want.
func (e *Emitter) coerce(x expr, want string, n *ast.Node) string {
	switch {
	case want == "" || x.t == want:
		return x.c
	case x.c == "nil" && (nilable(want) || e.plan.unionOf(want) != nil):
		return "nil"
	case want == Dyn && (x.c == "node_process.Stdin" || x.c == "node_process.Stdout" || x.c == "node_process.Stderr"):
		// process.stdin held as a value goes through the process object, so a
		// replacement (vi.spyOn(process, "stdin", "get")) is what code gets.
		return "node_process.Stream(" + strconv.Quote(strings.ToLower(strings.TrimPrefix(x.c, "node_process."))) + ")"
	case want == "rt.Void" && x.t == "":
		return "func() rt.Void { " + x.c + "; return rt.Void{} }()"
	case want == "rt.Void":
		if x.c == "rt.Undefined" || x.c == "rt.Null" {
			return "rt.Void{}"
		}
		return "func() rt.Void { _ = " + x.c + "; return rt.Void{} }()"
	case want == Dyn:
		if x.t == "" {
			return "func() rt.Value { " + x.c + "; return rt.Undefined }()"
		}
		if x.c == "rt.NewArray[rt.Void]()" {
			return "rt.NewArray[rt.Value]()"
		}
		if isClassPointer(x.t) || isClassInterface(x.t) {
			e.plan.markDynClass(x.t)
		}
		if _, ok := isOptType(x.t); ok {
			return x.c + ".OptValue()"
		}
		if strings.HasPrefix(x.t, "*") && n != nil && nullNotUndefined(e.typeOf(n)) {
			// T | null is a pointer, nil for null: as a dynamic value a nil
			// pointer reads as undefined.
			return "rt.NilAsNull(" + x.c + ")"
		}
		return x.c
	case isClassInterface(want) && (isClassPointer(x.t) || isClassInterface(x.t)):
		// Go converts a class struct pointer, or a derived class's interface,
		// to a base class's interface implicitly.
		return x.c
	case e.plan.unionOf(want) != nil && e.plan.structOf(x.t) != nil:
		u := e.plan.unionOf(want)
		st := e.plan.structOf(x.t)
		for _, v := range u.variants {
			if v == st {
				return x.c
			}
		}
		return e.plan.unionFromDyn(u) + "(" + x.c + ")"
	case e.plan.unionOf(want) != nil:
		return e.plan.unionFromDyn(e.plan.unionOf(want)) + "(" + e.coerce(x, Dyn, n) + ")"
	case e.plan.unionOf(x.t) != nil:
		if toSt := e.plan.structOf(want); toSt != nil {
			return e.plan.structFromDyn(toSt) + "(" + x.c + ")"
		}
		if hasPrefix(want, "*rt.Record[") {
			valT := want[len("*rt.Record[") : len(want)-1]
			return "rt.RecordFromDyn[" + valT + "](" + x.c + ", func(_v rt.Value) " + valT + " { return " + e.coerce(expr{c: "_v", t: Dyn}, valT, n) + " })"
		}
		return e.coerce(expr{c: "rt.Value(" + x.c + ")", t: Dyn}, want, n)
	case x.t == "nil":
		if _, ok := isOptType(want); ok {
			return want + "{}"
		}
		return "nil"
	case x.t == "*node_url.URL" && want == "string":
		return x.c + ".ToString()"
	case x.t == "*rt.BigInt" && want == "float64":
		return x.c + ".ToNumber()"
	case x.t == "string" && want == "float64":
		return "rt.StringToNumber(" + x.c + ")"
	case x.t == "float64" && want == "string":
		return "rt.NumberToString(" + x.c + ")"
	case hasPrefix(want, "*rt.AsyncGenerator[") && (isClassPointer(x.t) || isClassInterface(x.t)):
		// The object stays reachable from its iterator: an AsyncIterable
		// parameter is still the object (its result(), its other members).
		e.plan.markDynClass(x.t)
		return "rt.IterOf[" + want[len("*rt.AsyncGenerator["):len(want)-1] + "](" + x.c + ")"
	}
	if hasPrefix(x.t, "*rt.OrderedSet[") && hasPrefix(want, "*rt.OrderedSet[") {
		toEl := want[len("*rt.OrderedSet[") : len(want)-1]
		return "rt.NewSet[" + toEl + "](rt.IterToSlice[" + toEl + "](" + x.c + ", func(_v rt.Value) " + toEl + " { return " + e.coerce(expr{c: "_v", t: Dyn}, toEl, n) + " })...)"
	}
	if inner, ok := isOptType(want); ok {
		switch {
		case x.t == inner:
			return "rt.Some[" + inner + "](" + x.c + ")"
		case x.c == "rt.Undefined" || x.c == "nil":
			return want + "{}"
		case x.t == Dyn && e.plan.structOf(inner) == nil && !hasPrefix(inner, "*rt.Array[") && !hasPrefix(inner, "*rt.Record["):
			return "rt.OptFrom[" + inner + "](" + x.c + ")"
		default:
			if _, isOpt := isOptType(x.t); !isOpt && x.t != "" && inner != Dyn && (nilable(inner) || e.plan.structOf(inner) != nil) {
				// A present value converted to the inner type (nil stays absent).
				v := e.fresh("v")
				return "func(" + v + " " + inner + ") " + want + " { if " + v + " == nil { return " + want + "{} }; return rt.Some[" + inner + "](" + v + ") }(" + e.coerce(x, inner, n) + ")"
			}
			return "rt.OptFrom[" + inner + "](" + e.coerce(x, Dyn, n) + ")"
		}
	}
	if inner, ok := isOptType(x.t); ok {
		if want == inner {
			return x.c + ".V"
		}
		if want == "bool" {
			return e.truthy(x, n)
		}
		return e.coerce(expr{c: x.c + ".OptValue()", t: Dyn}, want, n)
	}
	if fromSt, toSt := e.plan.structOf(x.t), e.plan.structOf(want); fromSt != nil && toSt != nil {
		return e.plan.structConv(fromSt, toSt) + "(" + x.c + ")"
	}
	if hasPrefix(x.t, "*rt.Array[") && hasPrefix(want, "*rt.Array[") {
		fromEl := x.t[len("*rt.Array[") : len(x.t)-1]
		toEl := want[len("*rt.Array[") : len(want)-1]
		if x.c == "rt.NewArray["+fromEl+"]()" {
			return "rt.NewArray[" + toEl + "]()"
		}
		if fromEl == Dyn {
			return "rt.Map[rt.Value, " + toEl + "](" + x.c + ", func(_e rt.Value, _ float64) " + toEl + " { return " + e.coerce(expr{c: "_e", t: Dyn}, toEl, n) + " })"
		}
		if toEl == Dyn {
			return "rt.ToValueArray(" + x.c + ")"
		}
		if fromSt, toSt := e.plan.structOf(fromEl), e.plan.structOf(toEl); fromSt != nil && toSt != nil {
			return "rt.Map[" + fromEl + ", " + toEl + "](" + x.c + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + e.plan.structConv(fromSt, toSt) + "(_e) })"
		}
		if e.canCoerce(fromEl, toEl) {
			return "rt.Map[" + fromEl + ", " + toEl + "](" + x.c + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + e.coerce(expr{c: "_e", t: fromEl}, toEl, n) + " })"
		}
	}
	if hasPrefix(x.t, "*rt.Record[") && hasPrefix(want, "*rt.Record[") {
		fromV := x.t[len("*rt.Record[") : len(x.t)-1]
		toV := want[len("*rt.Record[") : len(want)-1]
		return "func(_r " + x.t + ") " + want + " { if _r == nil { return nil }; _ks := _r.Keys().Items; _vs := make([]" + toV + ", len(_ks)); for _i, _k := range _ks { _vs[_i] = " + e.coerce(expr{c: "_r.Get(_k)", t: fromV}, toV, n) + " }; return rt.NewRecord[" + toV + "](_ks, _vs) }(" + x.c + ")"
	}
	if hasPrefix(x.t, "*rt.Promise[") && hasPrefix(want, "*rt.Promise[") {
		fromEl := x.t[len("*rt.Promise[") : len(x.t)-1]
		toEl := want[len("*rt.Promise[") : len(want)-1]
		if toEl == "rt.Void" {
			return "rt.RunAsyncVoid(func() { rt.Await(" + x.c + ") })"
		}
		if fromEl == "rt.Void" {
			return "rt.RunAsync[" + toEl + "](func() " + toEl + " { rt.Await(" + x.c + "); return " + zeroOf(toEl) + " })"
		}
		return "rt.RunAsync[" + toEl + "](func() " + toEl + " { return " + e.coerce(expr{c: "rt.Await(" + x.c + ")", t: fromEl}, toEl, n) + " })"
	}
	if strings.HasPrefix(x.t, "*") {
		if bb, ok := e.boundBase(x.t[1:]); ok && bb.goType == want {
			return x.c + "." + bb.field
		}
	}
	if hasPrefix(x.t, "func(") && hasPrefix(want, "func(") {
		if adapted, ok := e.adaptFunc(x, want, n); ok {
			return adapted
		}
	}
	if fromSt := e.plan.structOf(x.t); fromSt != nil && want == "*rt.SegmentData" {
		v := e.fresh("v")
		var fields []string
		if f, ok := fromSt.fieldMap["segment"]; ok {
			fields = append(fields, "Segment: "+e.coerce(expr{c: v + "." + f.goName, t: f.typ}, "string", n))
		}
		if f, ok := fromSt.fieldMap["index"]; ok {
			fields = append(fields, "Index: "+e.coerce(expr{c: v + "." + f.goName, t: f.typ}, "float64", n))
		}
		if f, ok := fromSt.fieldMap["input"]; ok {
			fields = append(fields, "Input: "+e.coerce(expr{c: v + "." + f.goName, t: f.typ}, "string", n))
		}
		return "func(" + v + " *" + fromSt.name + ") *rt.SegmentData { if " + v + " == nil { return nil }; return &rt.SegmentData{" + strings.Join(fields, ", ") + "} }(" + x.c + ")"
	}
	if fromSt := e.plan.structOf(x.t); fromSt != nil && hasPrefix(want, "*rt.Record[") {
		// The object's own properties as InspectFields lists them: in their
		// order, without absent optional fields, with the properties the
		// type does not declare (a spread of a wider object).
		valT := want[len("*rt.Record[") : len(want)-1]
		v := e.fresh("v")
		if valT == Dyn {
			return "func(" + v + " *" + fromSt.name + ") " + want + " { if " + v + " == nil { return nil }; _, _ks, _vs := " + v + ".InspectFields(); return rt.NewRecord[rt.Value](_ks, _vs) }(" + x.c + ")"
		}
		return "func(" + v + " *" + fromSt.name + ") " + want + " { if " + v + " == nil { return nil }; _, _ks, _dv := " + v + ".InspectFields(); _vs := make([]" + valT + ", len(_dv)); for _i, _x := range _dv { _vs[_i] = " +
			e.coerce(expr{c: "_x", t: Dyn}, valT, n) + " }; return rt.NewRecord[" + valT + "](_ks, _vs) }(" + x.c + ")"
	}
	if hasPrefix(x.t, "*rt.Record[") {
		if toSt := e.plan.structOf(want); toSt != nil {
			return e.plan.structFromDyn(toSt) + "(" + x.c + ")"
		}
	}
	if x.t == "*rt.Promise["+want+"]" {
		return "rt.Await(" + x.c + ")"
	}
	if (hasPrefix(x.t, "*rt.OrderedMap[") && hasPrefix(want, "*rt.OrderedMap[")) || (hasPrefix(x.t, "*rt.Record[") && hasPrefix(want, "*rt.Record[")) {
		return e.plan.convertFieldExpr(x.c, x.t, want)
	}
	if hasPrefix(x.t, "func(") && hasPrefix(want, "func(") {
		if adapted, ok := e.adaptFunc(x, want, n); ok {
			return adapted
		}
	}
	if x.t == Dyn {
		if (x.c == "rt.Null" || x.c == "rt.Undefined") && (nilable(want) || e.plan.unionOf(want) != nil) {
			return "nil"
		}
		if toSt := e.plan.structOf(want); toSt != nil {
			return e.plan.structFromDyn(toSt) + "(" + x.c + ")"
		}
		if u := e.plan.unionOf(want); u != nil {
			return e.plan.unionFromDyn(u) + "(" + x.c + ")"
		}
		switch want {
		case "float64":
			return "rt.ToNumber(" + x.c + ")"
		case "string":
			return "rt.ToString(" + x.c + ")"
		case "bool":
			return "rt.Truthy(" + x.c + ")"
		}
		if hasPrefix(want, "*rt.Array[") {
			el := want[len("*rt.Array[") : len(want)-1]
			return "rt.AsArray[" + el + "](" + x.c + ", func(_v rt.Value) " + el + " { return " + e.coerce(expr{c: "_v", t: Dyn}, el, n) + " })"
		}
		if hasPrefix(want, "*rt.Record[") {
			valT := want[len("*rt.Record[") : len(want)-1]
			return "rt.RecordFromDyn[" + valT + "](" + x.c + ", func(_v rt.Value) " + valT + " { return " + e.coerce(expr{c: "_v", t: Dyn}, valT, n) + " })"
		}
		if nilable(want) || e.isTypeParamName(want) {
			// (a type parameter: the value converted to its type argument,
			// a struct from a plain object)
			return "rt.As[" + want + "](" + x.c + ")"
		}
		return "any(" + x.c + ").(" + want + ")"
	}
	if e.isTypeParamName(x.t) || e.isTypeParamName(want) {
		return e.coerce(expr{c: "rt.Value(" + x.c + ")", t: Dyn}, want, n)
	}
	if e.plan.isBoundType(want) != nil || e.plan.isBoundType(x.t) != nil {
		return e.coerce(expr{c: "rt.Value(" + x.c + ")", t: Dyn}, want, n)
	}
	if x.t != "" && want != "" {
		return e.coerce(expr{c: "rt.Value(" + x.c + ")", t: Dyn}, want, n)
	}
	e.fail(n, "conversion from "+x.t+" to "+want)
	return ""
}

func (e *Emitter) condition(n *ast.Node) string {
	e.noteExpr(n)
	if x, ok := e.preset[n]; ok {
		return e.truthy(x, n)
	}
	switch {
	case ast.IsParenthesizedExpression(n):
		return e.condition(n.Expression())
	case ast.IsPrefixUnaryExpression(n) && n.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
		return "!(" + e.condition(n.AsPrefixUnaryExpression().Operand) + ")"
	case ast.IsBinaryExpression(n):
		be := n.AsBinaryExpression()
		switch be.OperatorToken.Kind {
		case ast.KindAmpersandAmpersandToken:
			l, r := e.condition(be.Left), e.condition(be.Right)
			if l == r {
				return l
			}
			if strings.HasPrefix(r, "("+l+" && ") {
				return r
			}
			return "(" + l + " && " + r + ")"
		case ast.KindBarBarToken:
			return "(" + e.condition(be.Left) + " || " + e.condition(be.Right) + ")"
		}
	}
	return e.truthy(e.expr(n), n)
}

func (e *Emitter) truthy(v expr, n *ast.Node) string {
	switch {
	case v.t == "bool":
		return v.c
	case v.t == "float64":
		return "rt.NumberTruthy(" + v.c + ")"
	case v.t == "string":
		return "(" + v.c + ` != "")`
	case hasPrefix(v.t, "func(") && strings.Contains(v.c, "."):
		return "func() bool { _f := " + v.c + "; return _f != nil }()"
	case nilable(v.t) || e.plan.unionOf(v.t) != nil:
		return "(" + v.c + " != nil)"
	case v.t == Dyn:
		return "rt.Truthy(" + v.c + ")"
	case e.isTypeParamName(v.t):
		// (whatever the type argument is: a zero pointer, "", 0 and nil
		// are falsy as their JS values are)
		return "rt.Truthy(rt.Value(" + v.c + "))"
	}
	if inner, ok := isOptType(v.t); ok {
		switch inner {
		case "bool":
			return "rt.OptTruthyBool(" + v.c + ")"
		case "string":
			return "rt.OptTruthyString(" + v.c + ")"
		case "float64":
			return "rt.OptTruthyNumber(" + v.c + ")"
		}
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
	if _, ok := isOptType(v.t); ok {
		return "rt.ToString(" + v.c + ".OptValue())"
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
	res := e.exprInner(n)
	if res.t != "" {
		if res.t == Dyn {
			e.DynExprs++
		} else {
			e.TypedExprs++
		}
	}
	return res
}

func (e *Emitter) exprInner(n *ast.Node) expr {
	e.noteExpr(n)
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
		want := e.goTypeOf(n)
		if ast.IsObjectLiteralExpression(n.Expression()) && hasPrefix(want, "*rt.Record[") {
			return e.recordLiteral(n.Expression(), want)
		}
		inner := e.expr(n.Expression())
		if ast.IsAsExpression(n) && want == Dyn && inner.t != Dyn {
			return expr{c: "rt.Value(" + e.coerce(inner, Dyn, n.Expression()) + ")", t: Dyn}
		}
		if inner.t == Dyn && isClassInterface(want) && !strings.Contains(want, "[") && ast.IsAsExpression(n) && isLooseCast(n) {
			// Another value cast to a class with subclasses: an instance
			// of the class made from it (rt.AsClass) unless it is one.
			return expr{c: "rt.AsClass[" + want + ", *" + strings.TrimSuffix(want, "Like") + "](" + inner.c + ")", t: want}
		}
		if inner.t == Dyn && want != "" && want != Dyn {
			return expr{c: e.coerce(inner, want, n), t: want}
		}
		return inner
	case n.Kind == ast.KindNumericLiteral:
		k := float64(jsnum.FromString(strings.ReplaceAll(n.Text(), "_", "")))
		x := num(k)
		x.c = e.numberCode(k)
		return x
	case n.Kind == ast.KindBigIntLiteral:
		return expr{c: "rt.NewBigInt(" + strconv.Quote(n.Text()) + ")", t: "*rt.BigInt"}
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
		// In a method of an object literal, this is the object itself.
		if lit := objectLiteralThis(n); lit != nil {
			if name, ok := e.objThis[lit]; ok {
				return expr{c: name, t: Dyn}
			}
		}
		// In a class's own methods, this is the struct pointer the method
		// receives, even when the class is held through its interface
		// (or the dynamic instance variable for a function-scoped local class).
		if cls := enclosingClass(n); cls != nil {
			if name, ok := e.objThis[cls]; ok {
				return expr{c: name, t: Dyn}
			}
			if e.plan.classes[cls] != "" && len(e.plan.classTypeParams(cls)) == 0 {
				return expr{c: "this", t: "*" + e.plan.classes[cls]}
			}
		}
		return expr{c: "this", t: e.goTypeOf(n)}
	case ast.IsClassExpression(n):
		return expr{c: e.localClassExpr(n, ""), t: Dyn}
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
		return expr{c: concatCode(parts...), t: "string"}
	case ast.IsArrayLiteralExpression(n):
		return e.arrayLiteral(n)
	case ast.IsObjectLiteralExpression(n):
		return e.objectLiteral(n)
	case ast.IsPrefixUnaryExpression(n):
		return e.prefixUnary(n)
	case ast.IsPostfixUnaryExpression(n):
		pu := n.AsPostfixUnaryExpression()
		op := "++"
		if pu.Operator == ast.KindMinusMinusToken {
			op = "--"
		}
		target := e.expr(pu.Operand)
		if target.t != "float64" {
			if c, ok := e.dynUpdate(pu.Operand, target, op, true); ok {
				return expr{c: c, t: "float64"}
			}
			e.fail(n, "update expression on "+target.t)
		}
		v := e.fresh("v")
		return expr{c: "func() float64 { " + v + " := " + target.c + "; " + target.c + op + "; return " + v + " }()", t: "float64"}
	case ast.IsBinaryExpression(n):
		if ast.IsAssignmentOperator(n.AsBinaryExpression().OperatorToken.Kind) {
			be := n.AsBinaryExpression()
			stmt := e.assignment(n)
			lhs := e.expr(be.Left)
			return expr{c: "func() " + lhs.t + " { " + stmt + "; return " + lhs.c + " }()", t: lhs.t}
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
		return e.functionLiteral(n, nil)
	case ast.IsTaggedTemplateExpression(n):
		return e.taggedTemplate(n)
	case n.Kind == ast.KindDeleteExpression:
		return e.deleteExpr(n)
	case n.Kind == ast.KindTypeOfExpression:
		if c, ok := e.typeofCastProp(n.Expression()); ok {
			return expr{c: "rt.TypeOf(" + c + ")", t: "string"}
		}
		return expr{c: "rt.TypeOf(" + e.maybeMissing(n.Expression()).c + ")", t: "string"}
	case n.Kind == ast.KindMetaProperty:
		return expr{c: "rt.NewObject(\"url\", " + strconv.Quote("file://"+e.sf.FileName()) + ", \"filename\", " + strconv.Quote(e.sf.FileName()) + ", \"dirname\", " + strconv.Quote(filepath.Dir(e.sf.FileName())) + ")", t: Dyn}
	case n.Kind == ast.KindVoidExpression:
		return expr{c: "func() rt.Value { " + e.simpleStatement(n.Expression()) + "; return rt.Undefined }()", t: Dyn}
	case n.Kind == ast.KindYieldExpression:
		ye := n.AsYieldExpression()
		el := e.genYieldType
		if el == "" {
			el = Dyn
		}
		if ye.AsteriskToken != nil {
			src := e.expr(ye.Expression)
			if e.genAsync {
				return expr{c: "rt.AsyncYieldAll[" + el + "](_yield, " + src.c + ")", t: ""}
			}
			return expr{c: "rt.YieldAll[" + el + "](_yield, " + src.c + ")", t: ""}
		}
		val := zeroOf(el)
		if ye.Expression != nil {
			val = e.coerce(e.expr(ye.Expression), el, ye.Expression)
		}
		return expr{c: "_yield(" + val + ")", t: ""}
	case n.Kind == ast.KindAwaitExpression:
		v := e.expr(n.Expression())
		if hasPrefix(v.t, "*rt.Promise[") {
			inner := v.t[len("*rt.Promise[") : len(v.t)-1]
			if inner == "rt.Void" {
				return expr{c: "rt.Await(" + v.c + ")", t: ""}
			}
			return expr{c: "rt.Await(" + v.c + ")", t: inner}
		}
		t := e.goTypeOf(n)
		raw := expr{c: "rt.AwaitValue(" + e.coerce(v, Dyn, n.Expression()) + ")", t: Dyn}
		if t != "" && t != Dyn {
			return expr{c: e.coerce(raw, t, n), t: t}
		}
		return raw
	}
	e.fail(n, n.Kind.String())
	return expr{}
}

func (e *Emitter) identifier(n *ast.Node) expr {
	switch n.Text() {
	case "undefined":
		want := e.contextualGoType(n)
		if nilable(want) || e.plan.unionOf(want) != nil {
			return expr{c: "nil", t: want}
		}
		if _, ok := isOptType(want); ok {
			return expr{c: want + "{}", t: want}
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
	if (n.Text() == "Math" || n.Text() == "JSON" || n.Text() == "Date" || n.Text() == "AbortSignal") && e.isLib(s) && e.plan.spiedGlobalObject(n.Text()) {
		// A built-in global some member of which is spied on (hooks.go).
		return expr{c: "rt.Value(rt.GlobalObject(" + strconv.Quote(n.Text()) + "))", t: Dyn}
	}
	if n.Parent != nil && ast.IsShorthandPropertyAssignment(n.Parent) {
		if vs := e.c.GetShorthandAssignmentValueSymbol(n.Parent); vs != nil {
			s = vs
		}
	}
	if ref, ok := e.plan.boundSyms[s]; ok {
		e.useAlias(ref.spec.Alias, ref.spec.Package)
		if ref.spec.ModuleObject && (ref.isNamespace ||
			ref.isDefault && ref.spec.Default == "" && len(e.c.GetSignaturesOfType(e.c.GetTypeAtLocation(n), checker.SignatureKindCall)) == 0) {
			// The module object, one per module (so a member replaced on it
			// is seen by calls through it).
			return expr{c: ref.spec.Alias + ".Module()", t: Dyn}
		}
		if ref.isNamespace {
			if strings.HasPrefix(ref.spec.Alias, "ws_") {
				return expr{c: e.namespaceObject(n), t: Dyn}
			}
			return expr{c: "rt.NewObject()", t: Dyn}
		}
		goId := ref.spec.Alias + "." + GoExportName(ref.exportName)
		if ref.isDefault && ref.spec.Default != "" {
			return expr{c: "rt.Value(" + ref.spec.Alias + "." + ref.spec.Default + ")", t: Dyn}
		}
		if strings.HasPrefix(ref.spec.Alias, "ws_") {
			// A class of another workspace package used as a value: its
			// constructor function (or static spy object when spied on).
			if target := e.c.GetAliasedSymbol(s); target != nil && target.Flags&ast.SymbolFlagsClass != 0 {
				if d := e.plan.declarationOf(target); d != nil && len(e.plan.classTypeParams(d)) == 0 {
					if e.plan.classHasStaticSpy(d) {
						return expr{c: "rt.Value(" + ref.spec.Alias + "." + ref.exportName + "_StaticObject())", t: Dyn}
					}
					return expr{c: "rt.Value(" + ref.spec.Alias + ".New" + ref.exportName + ")", t: Dyn}
				}
			}
		}
		if ref.spec.dynSet[ref.exportName] {
			return expr{c: goId, t: Dyn}
		}
		if strings.HasPrefix(ref.spec.Alias, "ws_") {
			// A variable of another workspace package declared dynamic there.
			if target := e.c.GetAliasedSymbol(s); target != nil {
				if d := e.plan.declarationOf(target); d != nil && ast.IsVariableDeclaration(d) && ast.IsIdentifier(d.Name()) && e.declaredType(d) == Dyn {
					return expr{c: goId, t: Dyn}
				}
			}
		}
		if t == "" {
			t = Dyn
		}
		if hasPrefix(t, "func(") && !strings.HasPrefix(ref.spec.Alias, "ws_") {
			// An adapter function used as a value: its Go signature is the
			// adapter's, so it is passed dynamically and adapted on use.
			return expr{c: "rt.Value(" + goId + ")", t: Dyn}
		}
		return expr{c: goId, t: t}
	}
	// A namespace import of a program module used as a value: cached module
	// namespace object with all value exports (and spy accessors if spied).
	if s != nil && len(s.Declarations) > 0 && ast.IsNamespaceImport(s.Declarations[0]) {
		return expr{c: e.namespaceObject(n), t: Dyn}
	}
	if s != nil && len(s.Declarations) > 0 {
		if ic := s.Declarations[0]; ast.IsImportClause(ic) && ic.Parent != nil && ast.IsImportDeclaration(ic.Parent) {
			if spec := ic.Parent.AsImportDeclaration().ModuleSpecifier; spec != nil {
				if jm := e.plan.moduleOf(spec); jm != nil && jm.IsJSON {
					return expr{c: jm.JSONVar, t: Dyn}
				}
			}
		}
	}
	if n.Text() == "process" && e.isLib(s) {
		e.useAlias("node_process", "scriptgo/rt/node/process")
		return expr{c: "node_process.Self()", t: Dyn}
	}
	if n.Text() == "fetch" && e.isLib(s) {
		e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
		return expr{c: "node_fetch.GlobalFetch()", t: Dyn}
	}
	if e.isLib(s) {
		switch n.Text() {
		case "encodeURIComponent", "decodeURIComponent", "encodeURI", "decodeURI":
			// A global function used as a value (e.g. arr.map(encodeURIComponent)).
			return expr{c: map[string]string{"encodeURIComponent": "rt.EncodeURIComponent", "decodeURIComponent": "rt.DecodeURIComponent", "encodeURI": "rt.EncodeURI", "decodeURI": "rt.DecodeURI"}[n.Text()], t: "func(string) string"}
		}
	}
	if (n.Text() == "__dirname" || n.Text() == "__filename") && (e.isLib(s) || s == nil || len(s.Declarations) == 0 || e.plan.external(s.Declarations[0])) {
		// CommonJS's module path globals (vitest defines them in ESM too):
		// the source file's path, as import.meta.dirname/filename.
		if n.Text() == "__dirname" {
			return expr{c: strconv.Quote(filepath.Dir(e.sf.FileName())), t: "string"}
		}
		return expr{c: strconv.Quote(e.sf.FileName()), t: "string"}
	}
	if n.Text() == "Reflect" && e.isLib(s) {
		return expr{c: "rt.Reflect", t: Dyn}
	}
	if (n.Text() == "globalThis" || n.Text() == "global") && (e.isLib(s) || s == nil || len(s.Declarations) == 0) {
		if e.plan.spiedGlobalObject("globalThis") {
			return expr{c: "rt.Value(rt.GlobalThisSpied())", t: Dyn}
		}
		return expr{c: "rt.GlobalThis", t: Dyn}
	}
	if n.Text() == "crypto" && e.isLib(s) {
		e.useAlias("node_crypto", "scriptgo/rt/node/crypto")
		return expr{c: "node_crypto.WebCrypto()", t: Dyn}
	}
	if n.Text() == "performance" && e.isLib(s) {
		e.useAlias("node_perf_hooks", "scriptgo/rt/node/perfhooks")
		return expr{c: "node_perf_hooks.Performance", t: Dyn}
	}
	if n.Text() == "console" && e.isLib(s) {
		return expr{c: "rt.ConsoleObject()", t: Dyn}
	}
	if n.Text() == "Object" && e.isLib(s) {
		return expr{c: "rt.ObjectConstructor", t: Dyn}
	}
	if n.Text() == "Array" && e.isLib(s) {
		return expr{c: "rt.ArrayConstructor", t: Dyn}
	}
	if n.Text() == "WebSocket" && e.isLib(s) {
		return expr{c: `rt.GetProp(rt.GlobalThis, "WebSocket")`, t: Dyn}
	}
	if e.isLib(s) {
		switch n.Text() {
		case "String", "Number", "Boolean", "Function", "Date", "RegExp", "Map", "Set", "WeakMap", "WeakSet",
			"Promise", "Symbol", "BigInt", "Uint8Array", "ArrayBuffer", "Error", "TypeError", "RangeError", "SyntaxError",
			"ReferenceError", "EvalError", "URIError", "AggregateError", "AbortSignal", "AbortController",
			"EventTarget", "Event", "CustomEvent", "MessageEvent", "CloseEvent", "ErrorEvent",
			"Headers", "Request", "Response", "ReadableStream", "URL", "URLSearchParams", "TextEncoder", "TextDecoder":
			// A built-in constructor used as a value (expect.any(Number),
			// toBeInstanceOf(Error)): an object naming it.
			return expr{c: "rt.Value(rt.NewObject(\"name\", " + strconv.Quote(n.Text()) + "))", t: Dyn}
		}
	}
	if d := e.plan.declarationOf(s); d != nil {
		if top := e.plan.nameOf(d); top != "" {
			name = top
		} else if e.plan.external(d) {
			e.fail(n, "value from a package or Node module")
		}
	}
	if d := e.plan.declarationOf(s); d != nil {
		if (ast.IsVariableDeclaration(d) || ast.IsParameterDeclaration(d) || ast.IsBindingElement(d)) && ast.IsIdentifier(d.Name()) {
			// The Go variable keeps its declared type; narrowing does not change it.
			declT := e.m.goType(e.c.GetTypeAtLocation(d.Name()))
			if isProxyVariable(d) || e.castWriteLocal(d) {
				declT = Dyn
			}
			if e.typeofTestedDynRead(d) {
				// Whatever the data holds, wherever it is read.
				return expr{c: name, t: Dyn}
			}
			if e.missingElementLocal(d) {
				// Undefined while it is tested for undefined; elsewhere the
				// element type TypeScript gives it.
				if e.rawMissing || declT == "" || declT == Dyn || e.optionalSlot(n) {
					return expr{c: name, t: Dyn}
				}
				return expr{c: e.coerce(expr{c: name, t: Dyn}, declT, n), t: declT}
			}
			if declT == "" {
				declT = Dyn
			}
			if d.Parent != nil && ast.IsCatchClause(d.Parent) {
				declT = Dyn
			}
			if e.plan.unionOf(declT) != nil && t != declT && e.plan.structOf(t) != nil {
				return expr{c: name + ".(" + t + ")", t: t}
			}
			if declT == "*rt.Error" && t != "*rt.Error" && isClassPointer(t) {
				// An Error variable narrowed to an Error subclass (if (err instanceof SubError)):
				// unwrap the outer subclass so subclass fields/methods (even those shadowing
				// rt.Error.Code etc.) read from the subclass.
				return expr{c: "rt.As[" + t + "](rt.ErrorOuter(" + name + "))", t: t}
			}
			t = declT
		}
		if ast.IsFunctionDeclaration(d) {
			t = e.m.goType(e.c.GetTypeOfSymbolAtLocation(s, n))
		}
		// A class used as a value (stored, passed): its constructor (or static spy object).
		if ast.IsClassDeclaration(d) && e.plan.classes[d] != "" {
			if len(e.plan.classTypeParams(d)) == 0 {
				if e.plan.classHasStaticSpy(d) {
					return expr{c: "rt.Value(" + e.plan.classes[d] + "_StaticObject())", t: Dyn}
				}
				return expr{c: "rt.Value(New" + e.plan.classes[d] + ")", t: Dyn}
			}
			return expr{c: "rt.Value(rt.NewObject(\"name\", " + strconv.Quote(d.Name().Text()) + "))", t: Dyn}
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
	if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Array[") && (len(elements) == 0 || ctx != "*rt.Array["+Dyn+"]" || !hasPrefix(t, "*rt.Array[")) {
		t = ctx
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
		case src.t == "*rt.Iter["+el+"]":
			parts = append(parts, src.c+".Values()")
		case src.t == "*rt.Generator["+el+"]":
			parts = append(parts, src.c+".ToArray().Items")
		case src.t == "*rt.Segments" && el == "*rt.SegmentData":
			parts = append(parts, src.c+".Items")
		case src.t == "*rt.Segments" && el == Dyn:
			parts = append(parts, "rt.ToValues("+src.c+".Items)")
		case src.t == "string" && el == "string":
			parts = append(parts, "rt.StrChars("+src.c+")")
		case src.t == "string" && el == Dyn:
			parts = append(parts, "rt.ToValues(rt.StrChars("+src.c+"))")
		case src.t == Dyn || hasPrefix(src.t, "*rt.Array[") || hasPrefix(src.t, "*rt.OrderedSet[") || hasPrefix(src.t, "*rt.OrderedMap[") || hasPrefix(src.t, "*rt.Iter[") || src.t == "*rt.Bytes":
			parts = append(parts, "rt.IterToSlice["+el+"]("+src.c+", func(_v rt.Value) "+el+" { return "+e.coerce(expr{c: "_v", t: Dyn}, el, x)+" })")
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

func isInsideSpreadAssignment(n *ast.Node) bool {
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		switch {
		case ast.IsSpreadAssignment(cur):
			return true
		case ast.IsParenthesizedExpression(cur), ast.IsConditionalExpression(cur),
			ast.IsBinaryExpression(cur):
			continue
		default:
			return false
		}
	}
	return false
}

func (e *Emitter) objectLiteral(n *ast.Node) expr {
	if isInsideSpreadAssignment(n) || hasAccessors(n) {
		return e.dynamicObjectLiteral(n)
	}
	ctxType := e.c.GetContextualType(n, checker.ContextFlagsNone)
	if ctxType != nil && ctxType.Flags()&(checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
		return e.dynamicObjectLiteral(n)
	}
	t := e.goTypeOf(n)
	ctx := e.contextualGoType(n)
	if ctx == Dyn && ctxType != nil {
		// A literal for a union of object types the plan has no union for
		// (`let b: TextContent | ThinkingContent | null`) is built as the
		// variant its tag names, so later conversions to a wider union
		// keep this same object rather than copy it.
		if st := e.taggedVariantLiteral(n, ctxType); st != nil {
			return e.structLiteral(n, st)
		}
		// A literal stored in a dynamic slot (an npm-declared or erased
		// type) stays a dynamic object: code may add properties to it later.
		return e.dynamicObjectLiteral(n)
	}
	if u := e.plan.unionOf(ctx); u != nil {
		if st := e.matchUnionVariant(n, u); st != nil {
			return e.structLiteral(n, st)
		}
	}
	if hasPrefix(ctx, "*rt.Record[") {
		t = ctx
	} else if e.plan.structOf(ctx) != nil {
		t = ctx
	}
	if hasPrefix(t, "*rt.Record[") {
		return e.recordLiteral(n, t)
	}
	if st := e.plan.structOf(t); st != nil {
		return e.structLiteral(n, st)
	}
	return e.dynamicObjectLiteral(n)
}

func (e *Emitter) taggedVariantLiteral(n *ast.Node, ctxType *checker.Type) *structInfo {
	if ctxType.Flags()&checker.TypeFlagsUnion == 0 {
		return nil
	}
	// Fast path: every non-nullish branch is a struct participating in a local union.
	allStructs := true
	var found *structInfo
	for _, m := range ctxType.Types() {
		if m.Flags()&(checker.TypeFlagsNull|checker.TypeFlagsUndefined) != 0 {
			continue
		}
		st := e.plan.structOf(e.m.goType(m))
		if st == nil {
			allStructs = false
			break
		}
		for _, u := range e.plan.structUnions[st.name] {
			if v := e.matchUnionVariant(n, u); v == st {
				if found != nil && found != st {
					found = nil
					allStructs = false
					break
				}
				found = st
			}
		}
	}
	if allStructs && found != nil {
		return found
	}

	// Fallback for unions that cannot form a single local unionInfo (e.g., cross-package
	// unions like AgentMessage): match a string-literal discriminant property directly
	// against the TypeScript union branches, provided every literal property belongs to
	// the uniquely matched struct.
	props := n.AsObjectLiteralExpression().Properties.Nodes
	var litTags [][2]string
	var propNames []string
	for _, p := range props {
		switch {
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			k := p.Name().Text()
			propNames = append(propNames, k)
			init := p.Initializer()
			if ast.IsStringLiteral(init) || init.Kind == ast.KindNoSubstitutionTemplateLiteral {
				litTags = append(litTags, [2]string{k, init.Text()})
			}
		case ast.IsShorthandPropertyAssignment(p):
			propNames = append(propNames, p.Name().Text())
		default:
			return nil
		}
	}
	if len(litTags) == 0 {
		return nil
	}
	for _, tag := range litTags {
		tagProp, tagVal := tag[0], tag[1]
		var matched *checker.Type
		usable := true
		for _, m := range ctxType.Types() {
			if m.Flags()&(checker.TypeFlagsNull|checker.TypeFlagsUndefined) != 0 {
				continue
			}
			prop := e.c.GetPropertyOfType(m, tagProp)
			if prop == nil {
				// Non-object primitives cannot match an object literal; any object
				// branch without this discriminant makes the tag ambiguous.
				if m.Flags()&(checker.TypeFlagsObject|checker.TypeFlagsIntersection|checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
					usable = false
					break
				}
				continue
			}
			pt := e.c.GetTypeOfSymbol(prop)
			if pt == nil {
				usable = false
				break
			}
			matchesVal, isLit := matchStringLiteralType(pt, tagVal)
			if !isLit {
				usable = false
				break
			}
			if matchesVal {
				if matched != nil {
					usable = false
					break
				}
				matched = m
			}
		}
		if !usable || matched == nil {
			continue
		}
		st := e.plan.structOf(e.m.goType(matched))
		if st == nil {
			continue
		}
		foreign := strings.Contains(st.name, ".")
		allFieldsPresent := true
		for _, k := range propNames {
			f, ok := st.fieldMap[k]
			if !ok || (foreign && (len(f.goName) == 0 || f.goName[0] < 'A' || f.goName[0] > 'Z')) {
				allFieldsPresent = false
				break
			}
		}
		if allFieldsPresent {
			return st
		}
	}
	return nil
}

// matchStringLiteralType checks whether t is a string literal (or union of string literals)
// and reports whether one of its literal values equals want.
func matchStringLiteralType(t *checker.Type, want string) (matches bool, allStringLiterals bool) {
	if t.IsStringLiteral() {
		s, ok := t.AsLiteralType().Value().(string)
		return ok && s == want, ok
	}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		for _, m := range t.Types() {
			if !m.IsStringLiteral() {
				return false, false
			}
			s, ok := m.AsLiteralType().Value().(string)
			if !ok {
				return false, false
			}
			if s == want {
				matches = true
			}
		}
		return matches, true
	}
	return false, false
}

func (e *Emitter) matchUnionVariant(n *ast.Node, u *unionInfo) *structInfo {
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		if ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())) && p.Name().Text() == u.tagProp {
			init := p.Initializer()
			if ast.IsStringLiteral(init) || init.Kind == ast.KindNoSubstitutionTemplateLiteral {
				return u.variants[init.Text()]
			}
		}
	}
	return nil
}

func (e *Emitter) dynamicObjectLiteral(n *ast.Node) expr {
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		// Methods that use this refer to the object being built.
		selfName := ""
		for _, p := range props {
			if (ast.IsMethodDeclaration(p) || ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p)) && usesObjectThis(p) {
				selfName = e.fresh("self")
				e.objThis[n] = selfName
				break
			}
		}
		var parts, accessors []string
		for _, p := range props {
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				parts = append(parts, strconv.Quote(p.Name().Text()), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
			case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				parts = append(parts, e.propertyKey(keyExpr), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
			case ast.IsShorthandPropertyAssignment(p):
				parts = append(parts, strconv.Quote(p.Name().Text()), e.coerce(e.identifier(p.Name()), Dyn, p))
			case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				fn := e.functionLiteral(p, nil)
				parts = append(parts, strconv.Quote(p.Name().Text()), fn.c)
			case ast.IsMethodDeclaration(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				fn := e.functionLiteral(p, nil)
				parts = append(parts, e.propertyKey(keyExpr), fn.c)
			case (ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p)) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				accessors = append(accessors, e.accessorDef(p))
			default:
				e.fail(p, "object literal member")
			}
		}
		obj := "rt.NewObject(" + strings.Join(parts, ", ") + ")" + strings.Join(accessors, "")
		if selfName != "" {
			obj = "func() rt.Value { var " + selfName + " rt.Value; " + selfName + " = " + obj + "; return " + selfName + " }()"
		}
		return expr{c: obj, t: Dyn}
	}
	var segments, curKV []string
	flushKV := func() {
		if len(curKV) > 0 {
			segments = append(segments, "rt.NewObject("+strings.Join(curKV, ", ")+")")
			curKV = nil
		}
	}
	for _, p := range props {
		switch {
		case ast.IsSpreadAssignment(p):
			flushKV()
			segments = append(segments, e.coerce(e.expr(p.Expression()), Dyn, p.Expression()))
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			curKV = append(curKV, strconv.Quote(p.Name().Text()), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
		case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
			keyExpr := p.Name().AsComputedPropertyName().Expression
			curKV = append(curKV, e.propertyKey(keyExpr), e.coerce(e.expr(p.Initializer()), Dyn, p.Initializer()))
		case ast.IsShorthandPropertyAssignment(p):
			curKV = append(curKV, strconv.Quote(p.Name().Text()), e.coerce(e.identifier(p.Name()), Dyn, p))
		case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			fn := e.functionLiteral(p, nil)
			curKV = append(curKV, strconv.Quote(p.Name().Text()), fn.c)
		case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			fn := e.functionLiteral(p, nil)
			curKV = append(curKV, strconv.Quote(p.Name().Text()), "("+fn.c+")()")
		case ast.IsSetAccessorDeclaration(p):
			continue
		default:
			e.fail(p, "object literal member")
		}
	}
	flushKV()
	return expr{c: "rt.SpreadObject(" + strings.Join(segments, ", ") + ")", t: Dyn}
}

func (e *Emitter) structLiteral(n *ast.Node, st *structInfo) expr {
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()) {
			dyn := e.dynamicObjectLiteral(n)
			return expr{c: e.plan.structFromDyn(st) + "(" + dyn.c + ")", t: "*" + st.name}
		}
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
		}
	}
	if !hasSpread {
		var keys []string
		for _, p := range props {
			if nm := p.Name(); nm != nil && (ast.IsIdentifier(nm) || ast.IsStringLiteral(nm)) {
				keys = append(keys, nm.Text())
			}
		}
		st.noteLiteralOrder(keys)
		var inits []string
		for _, p := range props {
			var name string
			var val expr
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				name = p.Name().Text()
				val = e.expr(p.Initializer())
			case ast.IsShorthandPropertyAssignment(p):
				name = p.Name().Text()
				val = e.identifier(p.Name())
			case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				name = p.Name().Text()
				val = e.functionLiteral(p, nil)
			case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
				name = p.Name().Text()
				fn := e.functionLiteral(p, nil)
				retT := Dyn
				if r, ok := funcReturnType(fn.t); ok && r != "" {
					retT = r
				}
				val = expr{c: "(" + fn.c + ")()", t: retT}
			case ast.IsSetAccessorDeclaration(p):
				continue
			default:
				e.fail(p, "object literal member")
			}
			f, ok := st.fieldMap[name]
			if !ok {
				continue
			}
			inits = append(inits, f.goName+": "+e.coerce(val, f.typ, p))
		}
		lit := "&" + st.name + "{" + strings.Join(inits, ", ") + "}"
		var fieldKeys []string
		for _, k := range keys {
			if _, ok := st.fieldMap[k]; ok {
				fieldKeys = append(fieldKeys, k)
			}
		}
		if len(fieldKeys) > 1 {
			// The object's keys are in the literal's order (rt/keys.go).
			lit = "rt.WithLit(" + lit + ", " + e.plan.litKeysVar(fieldKeys) + ")"
		}
		return expr{c: lit, t: "*" + st.name}
	}
	o := e.fresh("o")
	kl := e.fresh("k") // the literal's key order (rt.KeyList)
	var stmts []string
	stmts = append(stmts, o+" := &"+st.name+"{}")
	for _, p := range props {
		switch {
		case ast.IsSpreadAssignment(p):
			src := e.expr(p.Expression())
			sv := e.fresh("s")
			stmts = append(stmts, sv+" := "+src.c)
			// The spread's new properties go after those the object has
			// (rt/keys.go); those its type does not declare go to X_rest.
			start := ""
			end := "; " + kl + ".AddFrom(" + sv + ")"
			if srcSt := e.plan.structOf(src.t); srcSt != nil {
				if srcSt == st && len(stmts) == 2 { // stmts: o := ..., s := ...
					// The first spread of an object of the same type: a copy.
					stmts = append(stmts, "if "+sv+" != nil { x := *"+sv+"; x.X_rest = rt.MergeRest(nil, x.X_rest); *"+o+" = x; "+kl+".AddFrom("+sv+") }")
				} else {
					var copies []string
					for _, tf := range st.fields {
						if sf, ok := srcSt.fieldMap[tf.tsName]; ok {
							set := o + "." + tf.goName + " = " + e.plan.convertFieldExpr(sv+"."+sf.goName, sf.typ, tf.typ)
							// An absent optional property is not copied.
							if cond := presentCond(sv+"."+sf.goName, sf); cond != "" {
								set = "if " + cond + " { " + set + " }"
							}
							copies = append(copies, set)
						}
					}
					copies = append(copies, o+".X_rest = rt.MergeRest("+o+".X_rest, rt.UndeclaredProps("+sv+", "+o+"))")
					stmts = append(stmts, "if "+sv+" != nil { "+start+strings.Join(copies, "; ")+end+" }")
				}
			} else {
				var copies []string
				for _, tf := range st.fields {
					raw := "rt.GetProp(" + sv + ", " + strconv.Quote(tf.tsName) + ")"
					copies = append(copies, "if rt.HasProp("+sv+", "+strconv.Quote(tf.tsName)+") { "+o+"."+tf.goName+" = "+e.plan.convertFieldExpr(raw, Dyn, tf.typ)+" }")
				}
				copies = append(copies, o+".X_rest = rt.MergeRest("+o+".X_rest, rt.UndeclaredProps("+sv+", "+o+"))")
				stmts = append(stmts, "if !rt.IsNullish("+sv+") { "+start+strings.Join(copies, "; ")+end+" }")
			}
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				stmts = append(stmts, kl+".Add("+strconv.Quote(f.tsName)+")", o+"."+f.goName+" = "+e.coerce(e.expr(p.Initializer()), f.typ, p.Initializer()))
			}
		case ast.IsShorthandPropertyAssignment(p):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				stmts = append(stmts, kl+".Add("+strconv.Quote(f.tsName)+")", o+"."+f.goName+" = "+e.coerce(e.identifier(p.Name()), f.typ, p))
			}
		case ast.IsMethodDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				stmts = append(stmts, o+"."+f.goName+" = "+e.coerce(e.functionLiteral(p, nil), f.typ, p))
			}
		case ast.IsGetAccessorDeclaration(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name())):
			if f, ok := st.fieldMap[p.Name().Text()]; ok {
				fn := e.functionLiteral(p, nil)
				retT := Dyn
				if r, ok := funcReturnType(fn.t); ok && r != "" {
					retT = r
				}
				stmts = append(stmts, o+"."+f.goName+" = "+e.coerce(expr{c: "(" + fn.c + ")()", t: retT}, f.typ, p))
			}
		case ast.IsSetAccessorDeclaration(p):
			continue
		default:
			e.fail(p, "object literal member")
		}
	}
	stmts = append(stmts, kl+".Apply("+o+")", "return "+o)
	stmts = append([]string{"var " + kl + " rt.KeyList"}, stmts...)
	return expr{c: "func() *" + st.name + " { " + strings.Join(stmts, "; ") + " }()", t: "*" + st.name}
}

func (e *Emitter) prefixUnary(n *ast.Node) expr {
	pu := n.AsPrefixUnaryExpression()
	if pu.Operator == ast.KindExclamationToken {
		return expr{c: "!(" + e.condition(pu.Operand) + ")", t: "bool"}
	}
	if pu.Operator == ast.KindPlusPlusToken || pu.Operator == ast.KindMinusMinusToken {
		op := "++"
		if pu.Operator == ast.KindMinusMinusToken {
			op = "--"
		}
		target := e.expr(pu.Operand)
		if target.t != "float64" {
			if c, ok := e.dynUpdate(pu.Operand, target, op, false); ok {
				return expr{c: c, t: "float64"}
			}
			e.fail(n, "update expression on "+target.t)
		}
		return expr{c: "func() float64 { " + target.c + op + "; return " + target.c + " }()", t: "float64"}
	}
	v := e.expr(pu.Operand)
	switch pu.Operator {
	case ast.KindMinusToken:
		if v.t == "*rt.BigInt" {
			return expr{c: v.c + ".Neg()", t: "*rt.BigInt"}
		}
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
	case ast.KindCommaToken:
		l := e.expr(be.Left)
		r := e.expr(be.Right)
		if r.t == "" {
			if l.t == "" {
				return expr{c: "func() { " + l.c + "; " + r.c + " }()", t: ""}
			}
			return expr{c: "func() { _ = " + l.c + "; " + r.c + " }()", t: ""}
		}
		if l.t == "" {
			return expr{c: "func() " + r.t + " { " + l.c + "; return " + r.c + " }()", t: r.t}
		}
		return expr{c: "func() " + r.t + " { _ = " + l.c + "; return " + r.c + " }()", t: r.t}
	case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken, ast.KindQuestionQuestionToken:
		return e.logical(n)
	case ast.KindInKeyword:
		obj := e.expr(be.Right)
		if e.maybeSymbol(be.Left) {
			return expr{c: "rt.HasIndex(" + e.coerce(obj, Dyn, be.Right) + ", " + e.coerce(e.expr(be.Left), Dyn, be.Left) + ")", t: "bool"}
		}
		key := e.coerce(e.expr(be.Left), "string", be.Left)
		switch {
		case hasPrefix(obj.t, "*rt.Record["):
			return expr{c: obj.c + ".Has(" + key + ")", t: "bool"}
		case e.plan.structOf(obj.t) != nil || obj.t == Dyn || isClassPointer(obj.t) || isClassInterface(obj.t) || e.plan.unionOf(obj.t) != nil || e.isTypeParamName(obj.t) || obj.t == "*rt.Error" || obj.t == "*rt.Object":
			return expr{c: "rt.HasProp(" + obj.c + ", " + key + ")", t: "bool"}
		}
		e.fail(n, "in on "+obj.t)
	case ast.KindInstanceOfKeyword:
		v := e.expr(be.Left)
		if v.t == "*rt.Error" {
			// A subclass instance held as a plain Error is checked as itself.
			v = expr{c: "rt.ErrorOuter(" + v.c + ")", t: Dyn}
		}
		if ast.IsPropertyAccessExpression(be.Right) && ast.IsIdentifier(be.Right.Expression()) {
			if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(be.Right.Expression())]; ok && (ref.isNamespace || ref.isDefault) {
				e.useAlias(ref.spec.Alias, ref.spec.Package)
				clsName := be.Right.Name().Text()
				target := "*" + ref.spec.Alias + "." + GoExportName(clsName)
				if custom, ok := ref.spec.Types[clsName]; ok {
					if strings.Contains(custom, ".") {
						target = custom
					} else if strings.HasPrefix(custom, "*") {
						target = "*" + ref.spec.Alias + "." + custom[1:]
					} else {
						target = ref.spec.Alias + "." + custom
					}
				}
				return expr{c: "func() bool { _, ok := any(" + v.c + ").(" + target + "); return ok }()", t: "bool"}
			}
		}
		s := e.c.GetSymbolAtLocation(be.Right)
		if s == nil && ast.IsPropertyAccessExpression(be.Right) {
			s = e.c.GetSymbolAtLocation(be.Right.Name())
		}
		if s == nil {
			if ast.IsPropertyAccessExpression(be.Right) {
				cname := be.Right.Name().Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
			e.fail(be.Right, "instanceof target")
		}
		if ref, ok := e.plan.boundSyms[s]; ok && !ref.isNamespace {
			e.useAlias(ref.spec.Alias, ref.spec.Package)
			goName := GoExportName(ref.exportName)
			target := "*" + ref.spec.Alias + "." + goName
			if custom, ok := ref.spec.Types[ref.exportName]; ok {
				if strings.HasPrefix(custom, "*") {
					target = "*" + ref.spec.Alias + "." + custom[1:]
				} else {
					target = ref.spec.Alias + "." + custom
				}
			}
			return expr{c: "func() bool { _, ok := any(" + v.c + ").(" + target + "); return ok }()", t: "bool"}
		}
		if bi := e.plan.lookupBoundType(s); bi != nil {
			if bi.spec != nil {
				e.useAlias(bi.spec.Alias, bi.spec.Package)
			}
			return expr{c: "func() bool { _, ok := any(" + v.c + ").(" + bi.goType + "); return ok }()", t: "bool"}
		}
		if s.Flags&ast.SymbolFlagsAlias != 0 {
			if aliased := e.c.GetAliasedSymbol(s); aliased != nil && aliased != s {
				if bi := e.plan.lookupBoundType(aliased); bi != nil {
					if bi.spec != nil {
						e.useAlias(bi.spec.Alias, bi.spec.Package)
					}
					return expr{c: "func() bool { _, ok := any(" + v.c + ").(" + bi.goType + "); return ok }()", t: "bool"}
				}
			}
		}
		var target string
		switch cls := e.plan.classType(s); {
		case cls != "":
			if decl := e.plan.declarationOf(s); decl != nil && len(e.plan.classTypeParams(decl)) > 0 {
				target = "is_" + e.plan.nameOf(decl)
			} else {
				target = cls
			}
		case e.isLib(s):
			switch s.Name {
			case "Error", "AggregateError":
				return expr{c: "rt.IsError(" + v.c + ")", t: "bool"}
			case "Headers", "Request", "Response", "ReadableStream":
				e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
				target = "*node_fetch." + s.Name
			case "TypeError", "RangeError", "SyntaxError", "EvalError", "ReferenceError", "URIError":
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(s.Name) + ")", t: "bool"}
			case "Date":
				target = "*rt.Date"
			case "RegExp":
				target = "*rt.RegExp"
			case "Uint8Array", "Buffer", "ArrayBuffer":
				target = "*rt.Bytes"
			case "SharedArrayBuffer":
				target = "*rt.SharedArrayBuffer"
			case "Int32Array":
				target = "*rt.Int32Array"
			case "DataView":
				target = "*rt.DataView"
			case "AbortSignal":
				target = "*rt.AbortSignal"
			case "URL":
				e.useAlias("node_url", "scriptgo/rt/node/url")
				target = "*node_url.URL"
			case "URLSearchParams":
				e.useAlias("node_url", "scriptgo/rt/node/url")
				target = "*node_url.URLSearchParams"
			case "Array":
				return expr{c: "rt.IsArray(" + v.c + ")", t: "bool"}
			case "Map":
				return expr{c: "func() bool { _, ok := any(" + v.c + ").(interface{ KeysIter() }); return ok }()", t: "bool"}
			case "Set":
				return expr{c: "func() bool { _, ok := any(" + v.c + ").(interface{ Clear(); Size() float64 }); return ok }()", t: "bool"}
			default:
				e.fail(be.Right, "instanceof target")
			}
		default:
			// Dynamic / externally re-exported constructor target (e.g. from dynamic import or workspace subpath).
			if ast.IsPropertyAccessExpression(be.Right) {
				cname := be.Right.Name().Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
			if ast.IsIdentifier(be.Right) {
				cname := be.Right.Text()
				return expr{c: "rt.IsErrorNamed(" + v.c + ", " + strconv.Quote(cname) + ")", t: "bool"}
			}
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
	if left.t == "*rt.BigInt" || right.t == "*rt.BigInt" {
		bothBig := left.t == "*rt.BigInt" && right.t == "*rt.BigInt"
		lb := left.c
		if left.t != "*rt.BigInt" {
			lb = "rt.BigIntFrom(" + left.c + ")"
		}
		rb := right.c
		if right.t != "*rt.BigInt" {
			rb = "rt.BigIntFrom(" + right.c + ")"
		}
		switch op {
		case "+":
			return expr{c: lb + ".Add(" + rb + ")", t: "*rt.BigInt"}
		case "-":
			return expr{c: lb + ".Sub(" + rb + ")", t: "*rt.BigInt"}
		case "*":
			return expr{c: lb + ".Mul(" + rb + ")", t: "*rt.BigInt"}
		case "/":
			return expr{c: lb + ".Div(" + rb + ")", t: "*rt.BigInt"}
		case "%":
			return expr{c: lb + ".Mod(" + rb + ")", t: "*rt.BigInt"}
		case "**":
			return expr{c: lb + ".Pow(" + rb + ")", t: "*rt.BigInt"}
		case "&":
			return expr{c: lb + ".BitAnd(" + rb + ")", t: "*rt.BigInt"}
		case "|":
			return expr{c: lb + ".BitOr(" + rb + ")", t: "*rt.BigInt"}
		case "^":
			return expr{c: lb + ".BitXor(" + rb + ")", t: "*rt.BigInt"}
		case "<<":
			return expr{c: lb + ".Lsh(" + rb + ")", t: "*rt.BigInt"}
		case ">>":
			return expr{c: lb + ".Rsh(" + rb + ")", t: "*rt.BigInt"}
		case "===", "==":
			if bothBig {
				return expr{c: lb + ".Eq(" + rb + ")", t: "bool"}
			}
		case "!==", "!=":
			if bothBig {
				return expr{c: "!" + lb + ".Eq(" + rb + ")", t: "bool"}
			}
		case "<", "<=", ">", ">=":
			if bothBig {
				return expr{c: lb + ".Cmp(" + rb + ") " + op + " 0", t: "bool"}
			}
		}
	}
	return expr{c: e.binaryCode(op, left, right, be.Left, be.Right, n), t: binaryResultType(op, left, right)}
}

// concatCode is the Go for concatenating string code parts. Where two parts
// meet that may hold lone UTF-16 surrogates (a high one ending the first, a
// low one starting the second), it calls rt.StrCat, which joins such a pair;
// a string literal on either side needs no check.
func concatCode(parts ...string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		if endsWithPlainLiteral(out) || startsWithPlainLiteral(p) {
			out += " + " + p
		} else {
			out = "rt.StrCat(" + out + ", " + p + ")"
		}
	}
	return out
}

// startsWithPlainLiteral reports whether Go string code c starts with a
// quoted literal that holds no surrogate bytes (strconv.Quote shows those
// as \xed).
func startsWithPlainLiteral(c string) bool {
	return strings.HasPrefix(c, `"`) && !strings.Contains(c, `\xed`)
}

func endsWithPlainLiteral(c string) bool {
	return strings.HasSuffix(c, `"`) && !strings.Contains(c, `\xed`)
}

func (e *Emitter) binaryCode(op string, left, right expr, ln, rn, n *ast.Node) string {
	numc := func(v expr, x *ast.Node) string { return e.coerce(v, "float64", x) }
	switch op {
	case "+", "-", "*", "/", "%", "**", "<", ">", "<=", ">=":
		// An optional operand is its value or undefined (NaN in arithmetic,
		// "undefined" in concatenation).
		if _, ok := isOptType(left.t); ok {
			left = expr{c: left.c + ".OptValue()", t: Dyn}
		}
		if _, ok := isOptType(right.t); ok {
			right = expr{c: right.c + ".OptValue()", t: Dyn}
		}
	}
	switch op {
	case "+":
		if left.t == "float64" && right.t == "float64" {
			return left.c + " + " + right.c
		}
		if e.m.isNumber(e.typeOf(ln)) && e.m.isNumber(e.typeOf(rn)) {
			return numc(left, ln) + " + " + numc(right, rn)
		}
		if left.t == "string" || right.t == "string" || e.m.isString(e.typeOf(ln)) || e.m.isString(e.typeOf(rn)) {
			return concatCode(e.toStringCode(left), e.toStringCode(right))
		}
		return "rt.Add(" + e.coerce(left, Dyn, ln) + ", " + e.coerce(right, Dyn, rn) + ")"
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
		if left.t == "float64" && right.t == "float64" {
			return left.c + " " + op + " " + right.c
		}
		if left.t == Dyn || right.t == Dyn || left.t == "*rt.BigInt" || right.t == "*rt.BigInt" {
			var fn string
			switch op {
			case "<":
				fn = "rt.RelLt"
			case "<=":
				fn = "rt.RelLe"
			case ">":
				fn = "rt.RelGt"
			case ">=":
				fn = "rt.RelGe"
			}
			return fn + "(" + e.coerce(left, Dyn, ln) + ", " + e.coerce(right, Dyn, rn) + ")"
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
		if other != nil && (nilable(other.t) || e.plan.unionOf(other.t) != nil) {
			return other.c + " " + eq + " nil"
		}
		if other != nil {
			if _, ok := isOptType(other.t); ok {
				if loose || isUndefinedLiteral(ln) || isUndefinedLiteral(rn) {
					if negate {
						return other.c + ".Ok"
					}
					return "!" + other.c + ".Ok"
				}
				// opt === null is always false; opt !== null is always true
				if negate {
					return "true"
				}
				return "false"
			}
		}
		if inner, ok := isOptType(left.t); ok && right.t == inner {
			if negate {
				return "rt.OptNe(" + left.c + ", " + right.c + ")"
			}
			return "rt.OptEq(" + left.c + ", " + right.c + ")"
		}
		if inner, ok := isOptType(right.t); ok && left.t == inner {
			if negate {
				return "rt.OptNe(" + right.c + ", " + left.c + ")"
			}
			return "rt.OptEq(" + right.c + ", " + left.c + ")"
		}
		bang := ""
		if negate {
			bang = "!"
		}
		if other != nil && loose {
			return bang + "rt.IsNullish(" + other.c + ")"
		}
		if left.t == right.t && left.t != Dyn && left.t != "" && !hasPrefix(left.t, "func(") && !hasPrefix(left.t, "*rt.Record[") {
			// (records compare through rt.StrictEquals: two records made
			// from one object are that object)
			if _, ok := isOptType(left.t); !ok {
				return left.c + " " + eq + " " + right.c
			}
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
	if kind == ast.KindQuestionQuestionToken && t != Dyn && !e.canCoerce(rightExpr.t, t) {
		if isEmptyArrayLiteral(be.Right) && hasPrefix(t, "*rt.Array[") {
			el := t[len("*rt.Array[") : len(t)-1]
			rightExpr = expr{c: "rt.NewArray[" + el + "]()", t: t}
		} else {
			t = Dyn
		}
	}
	v := e.fresh("v")
	bind := v + " := " + left.c + "; "
	if l := ast.SkipParentheses(be.Left); ast.IsIdentifier(l) && isGoIdent(left.c) {
		// A plain variable is tested and used as itself.
		v, bind = left.c, ""
	}
	lv := expr{c: v, t: left.t}
	var test string
	switch kind {
	case ast.KindQuestionQuestionToken:
		switch {
		case nilable(left.t) || e.plan.unionOf(left.t) != nil:
			test = v + " != nil"
		case func() bool { _, ok := isOptType(left.t); return ok }():
			test = v + ".Ok"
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
	if kind == ast.KindAmpersandAmpersandToken && left.t != t && nilable(left.t) && left.t != "*rt.BigInt" && e.plan.unionOf(left.t) == nil {
		// A falsy object is nil (undefined): the result's undefined, not
		// the nil pointer converted to the result's type.
		if nilable(t) || e.plan.unionOf(t) != nil {
			keep = "nil"
		} else if _, ok := isOptType(t); ok {
			keep = t + "{}"
		}
	}
	right := e.coerce(rightExpr, t, be.Right)
	// A statement writing this to a variable or returning it uses the parts
	// as an if statement (assignLowered, emitReturn).
	e.lastLogical = &logicalParts{node: n, heads: []string{bind + test}, keep: keep, right: right, t: t}
	return expr{c: "func() " + t + " { if " + bind + test + " { return " + keep + " }; return " + right + " }()", t: t}
}

// logicalParts are the pieces of a &&, || or ?? expression written as
// if head { keep } else { right }, all values of type t.
type logicalParts struct {
	node *ast.Node
	// heads are the conditions, each an if statement inside the one before
	// (an optional chain a?.b?.c has one per ?.).
	heads       []string
	keep, right string
	t           string
	// zeroRight: right is the type's undefined, a constant (a chain that
	// stops), so it may be written before the conditions.
	zeroRight bool
}

func (e *Emitter) canCoerce(from, want string) bool {
	if want == "" || from == want || want == Dyn || from == "nil" || from == Dyn ||
		(isClassInterface(want) && (isClassPointer(from) || isClassInterface(from))) ||
		e.plan.unionOf(want) != nil || e.plan.unionOf(from) != nil ||
		e.isTypeParamName(from) || e.isTypeParamName(want) ||
		e.plan.isBoundType(want) != nil || e.plan.isBoundType(from) != nil {
		return true
	}
	if inner, ok := isOptType(want); ok && from == inner {
		return true
	}
	if inner, ok := isOptType(from); ok && want == inner {
		return true
	}
	if e.plan.structOf(from) != nil && e.plan.structOf(want) != nil {
		return true
	}
	if hasPrefix(from, "func(") && hasPrefix(want, "func(") {
		return true
	}
	return false
}

func isEmptyArrayLiteral(n *ast.Node) bool {
	for ast.IsParenthesizedExpression(n) {
		n = n.Expression()
	}
	return ast.IsArrayLiteralExpression(n) && len(n.AsArrayLiteralExpression().Elements.Nodes) == 0
}

// functionLiteral translates an arrow function or function expression.
// padTypes, when non-nil, pads missing parameters with the expected Go types
// (e.g. index float64 for array callbacks or reject func(rt.Value) for Promise).
func (e *Emitter) functionLiteral(n *ast.Node, padTypes []string, wantRet ...string) expr {
	if ast.IsFunctionExpression(n) && containsThis(n.Body()) {
		e.fail(n, "function expression using this")
	}
	savedErase := e.m.eraseTypeParams
	if len(n.TypeParameters()) > 0 {
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	isAsync := ast.HasSyntacticModifier(n, ast.ModifierFlagsAsync)
	sig := e.signature(n)
	if len(wantRet) > 0 {
		sig.ret = wantRet[0]
	}
	params, types := sig.params, append([]string(nil), sig.types...)
	if padTypes != nil {
		for i := len(sig.names); i < len(padTypes); i++ {
			if params != "" {
				params += ", "
			}
			params += "_ " + padTypes[i]
			types = append(types, padTypes[i])
		}
	}
	saved, indent := e.lines, e.indent
	e.lines, e.indent = nil, 0
	body := n.Body()
	if ast.IsBlock(body) {
		e.emitFuncBody(n, body, sig)
	} else {
		savedTry, savedIters := e.tryStack, e.openIters
		e.tryStack, e.openIters = nil, nil
		if isAsync {
			inner := Dyn
			if hasPrefix(sig.ret, "*rt.Promise[") && strings.HasSuffix(sig.ret, "]") {
				inner = sig.ret[len("*rt.Promise[") : len(sig.ret)-1]
			}
			e.indent++
			e.paramPrologue(sig)
			ret := "return "
			if sig.ret == "" {
				ret = "_ = "
			}
			if inner == "rt.Void" {
				e.returnType = append(e.returnType, "")
				e.line("%srt.RunAsyncVoid(func() {", ret)
				e.indent++
				e.line("%s", e.asyncVoidResult(body))
				e.indent--
				e.line("})")
			} else {
				e.returnType = append(e.returnType, inner)
				e.line("%srt.RunAsync[%s](func() %s {", ret, inner, inner)
				e.indent++
				e.exprReturn(body, inner)
				e.indent--
				e.line("})")
			}
			e.indent--
			e.returnType = e.returnType[:len(e.returnType)-1]
		} else {
			e.returnType = append(e.returnType, sig.ret)
			e.indent++
			e.paramPrologue(sig)
			if sig.ret == "bool" {
				e.line("return %s", e.condition(body))
			} else if sig.ret != "" {
				e.exprReturn(body, sig.ret)
			} else {
				e.line("%s", e.simpleStatement(body))
			}
			e.indent--
			e.returnType = e.returnType[:len(e.returnType)-1]
		}
		e.tryStack, e.openIters = savedTry, savedIters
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
	var innerParts *logicalParts
	if ast.IsOptionalChain(object) {
		e.lastLogical = nil
		obj = e.optionalChain(object)
		if lp := e.lastLogical; lp != nil && lp.node == object && lp.t == obj.t {
			innerParts = lp
		}
	} else {
		obj = e.maybeMissing(object)
	}
	v := e.fresh("v")
	// A plain variable is tested and read as itself; anything else is
	// evaluated once into v.
	bind := v + " := " + obj.c + "; "
	if o := ast.SkipParentheses(object); (ast.IsIdentifier(o) || o.Kind == ast.KindThisKeyword) && isGoIdent(obj.c) && innerParts == nil {
		v, bind = obj.c, ""
	}
	var test, present string
	presetVal := expr{c: v, t: obj.t}
	switch {
	case nilable(obj.t) || e.plan.unionOf(obj.t) != nil:
		test, present = v+" == nil", v+" != nil"
	case func() bool { _, ok := isOptType(obj.t); return ok }():
		inner, _ := isOptType(obj.t)
		test, present = "!"+v+".Ok", v+".Ok"
		presetVal = expr{c: v + ".V", t: inner}
	case obj.t == Dyn:
		test, present = "rt.IsNullish("+v+")", "!rt.IsNullish("+v+")"
	}
	e.preset[object] = presetVal
	e.plainRoot[root] = true
	e.inChain[n] = true
	inner := e.expr(n)
	if inner.t != "" && (ast.IsPropertyAccessExpression(n) || ast.IsElementAccessExpression(n)) {
		// x?.rec.key on a Record: a missing key is undefined (the chain's
		// ?? falls through), not the value type's zero value.
		if ro := e.expr(n.Expression()); hasPrefix(ro.t, "*rt.Record[") {
			var key string
			if ast.IsPropertyAccessExpression(n) {
				key = strconv.Quote(n.Name().Text())
			} else {
				arg := n.AsElementAccessExpression().ArgumentExpression
				key = e.coerce(e.expr(arg), "string", arg)
			}
			inner = expr{c: ro.c + ".Elem(" + key + ")", t: Dyn}
		}
	}
	delete(e.preset, object)
	delete(e.plainRoot, root)
	delete(e.inChain, n)
	if test == "" {
		// The object cannot be undefined: the chain reads as a plain access.
		if inner.t == "" {
			return expr{c: "func() { " + bind + inner.c + " }()", t: ""}
		}
		return expr{c: "func() " + orDyn(inner.t) + " { " + bind + "return " + inner.c + " }()", t: orDyn(inner.t)}
	}
	var t, body string
	if inner.t == "" {
		t, body = "", inner.c
	} else {
		t = orDyn(e.goTypeOf(n))
		// Even when TS without noUncheckedIndexedAccess narrows out undefined
		// (e.g. arr[0]?.prop), the optional chain can still short-circuit to
		// undefined at runtime, so bare primitives must become rt.Opt[T].
		if t == "string" || t == "float64" || t == "bool" {
			t = "rt.Opt[" + t + "]"
		}
		body = "return " + e.coerce(inner, t, n)
	}
	ret := ""
	if t != "" {
		ret = " " + t
	}
	zero := ""
	if t != "" {
		if e.plan.unionOf(t) != nil {
			zero = " nil"
		} else {
			zero = " " + zeroOf(t)
		}
	}
	// A statement using the chain writes it as if v := obj; present { ... }.
	keep := strings.TrimPrefix(body, "return ")
	heads := []string{bind + present}
	if innerParts != nil {
		// a?.b?.c: the inner chain's conditions, then this one on its value.
		heads = append(append([]string(nil), innerParts.heads...), v+" := "+innerParts.keep+"; "+present)
	}
	e.lastLogical = &logicalParts{node: n, heads: heads, keep: keep, right: strings.TrimSpace(zero), t: t, zeroRight: true}
	return expr{c: "func()" + ret + " { " + bind + "if " + test + " { return" + zero + " }; " + body + " }()", t: t}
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
	if ast.IsIdentifier(x) {
		saved := e.rawMissing
		e.rawMissing = true
		defer func() { e.rawMissing = saved }()
		return e.expr(x)
	}
	if ast.IsElementAccessExpression(x) && !ast.IsOptionalChain(x) {
		obj := e.expr(x.Expression())
		arg := x.AsElementAccessExpression().ArgumentExpression
		if hasPrefix(obj.t, "*rt.Array[") {
			return expr{c: "rt.ArrayElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
		}
		if obj.t == "string" {
			return expr{c: "rt.StrElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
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
	props := n.AsObjectLiteralExpression().Properties.Nodes
	hasSpread := false
	for _, p := range props {
		if ast.IsSpreadAssignment(p) {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		var keys, values []string
		for _, p := range props {
			switch {
			case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
				keys = append(keys, strconv.Quote(p.Name().Text()))
				values = append(values, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
			case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
				keyExpr := p.Name().AsComputedPropertyName().Expression
				keys = append(keys, e.coerce(e.expr(keyExpr), "string", keyExpr))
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
	var parts, curK, curV []string
	flush := func() {
		if len(curK) > 0 {
			parts = append(parts, "rt.NewRecord["+v+"]([]string{"+strings.Join(curK, ", ")+"}, []"+v+"{"+strings.Join(curV, ", ")+"})")
			curK, curV = nil, nil
		}
	}
	for _, p := range props {
		switch {
		case ast.IsSpreadAssignment(p):
			flush()
			parts = append(parts, e.coerce(e.expr(p.Expression()), t, p.Expression()))
		case ast.IsPropertyAssignment(p) && (ast.IsIdentifier(p.Name()) || ast.IsStringLiteral(p.Name()) || p.Name().Kind == ast.KindNumericLiteral):
			curK = append(curK, strconv.Quote(p.Name().Text()))
			curV = append(curV, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
		case ast.IsPropertyAssignment(p) && ast.IsComputedPropertyName(p.Name()):
			keyExpr := p.Name().AsComputedPropertyName().Expression
			curK = append(curK, e.coerce(e.expr(keyExpr), "string", keyExpr))
			curV = append(curV, e.coerce(e.expr(p.Initializer()), v, p.Initializer()))
		case ast.IsShorthandPropertyAssignment(p):
			curK = append(curK, strconv.Quote(p.Name().Text()))
			curV = append(curV, e.coerce(e.identifier(p.Name()), v, p))
		default:
			e.fail(p, "record literal member")
		}
	}
	flush()
	return expr{c: "rt.SpreadRecord[" + v + "](" + strings.Join(parts, ", ") + ")", t: t}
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
		return expr{c: "rt.DeleteProp(" + obj.c + ", " + key + ")", t: "bool"}
	case ast.IsPropertyAccessExpression(target):
		obj := e.expr(target.Expression())
		key := strconv.Quote(target.Name().Text())
		if hasPrefix(obj.t, "*rt.Record[") {
			return expr{c: obj.c + ".Delete(" + key + ")", t: "bool"}
		}
		if st := e.plan.structOf(obj.t); st != nil {
			if f, ok := st.fieldMap[target.Name().Text()]; ok {
				return expr{c: "func() bool { o := " + obj.c + "; o." + f.goName + " = " + zeroOf(f.typ) + "; rt.KeyDelete(o, " + key + "); return true }()", t: "bool"}
			}
		}
		return expr{c: "rt.DeleteProp(" + obj.c + ", " + key + ")", t: "bool"}
	}
	e.fail(n, "delete of this target")
	return expr{}
}

// templateRaw is the raw text of a template part, as the source spells it
// (String.raw and a tag's strings.raw): the text between ` or } and ` or
// ${, with line endings normalized to \n.
func (e *Emitter) templateRaw(n *ast.Node) string {
	src := scanner.GetSourceTextOfNodeFromSourceFile(ast.GetSourceFileOfNode(n), n, false)
	src = strings.TrimPrefix(src, "`")
	src = strings.TrimPrefix(src, "}")
	if strings.HasSuffix(src, "${") {
		src = src[:len(src)-2]
	} else {
		src = strings.TrimSuffix(src, "`")
	}
	return strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
}

func (e *Emitter) taggedTemplate(n *ast.Node) expr {
	tt := n.AsTaggedTemplateExpression()
	var parts, rawParts []string
	var exprArgs []*ast.Node
	if tt.Template.Kind == ast.KindNoSubstitutionTemplateLiteral {
		parts = append(parts, strconv.Quote(tt.Template.Text()))
		rawParts = append(rawParts, strconv.Quote(e.templateRaw(tt.Template)))
	} else if ast.IsTemplateExpression(tt.Template) {
		te := tt.Template.AsTemplateExpression()
		parts = append(parts, strconv.Quote(te.Head.Text()))
		rawParts = append(rawParts, strconv.Quote(e.templateRaw(te.Head)))
		for _, span := range te.TemplateSpans.Nodes {
			sp := span.AsTemplateSpan()
			exprArgs = append(exprArgs, sp.Expression)
			parts = append(parts, strconv.Quote(sp.Literal.Text()))
			rawParts = append(rawParts, strconv.Quote(e.templateRaw(sp.Literal)))
		}
	} else {
		e.fail(n, "tagged template")
	}
	if ast.IsPropertyAccessExpression(tt.Tag) && tt.Tag.Name().Text() == "raw" {
		if id, lib := e.libIdentifier(tt.Tag.Expression()); lib && id == "String" {
			var vals []string
			for _, a := range exprArgs {
				vals = append(vals, e.coerce(e.expr(a), Dyn, a))
			}
			tmpl := "rt.NewArray[string](" + strings.Join(rawParts, ", ") + ")"
			if len(vals) > 0 {
				return expr{c: "rt.StringRaw(" + tmpl + ", " + strings.Join(vals, ", ") + ")", t: "string"}
			}
			return expr{c: "rt.StringRaw(" + tmpl + ")", t: "string"}
		}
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

func parseGoFuncSig(t string) (params []string, ret string, ok bool) {
	if !strings.HasPrefix(t, "func(") {
		return nil, "", false
	}
	depth := 0
	end := -1
	for i := 4; i < len(t); i++ {
		switch t[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
			if depth == 0 && t[i] == ')' {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return nil, "", false
	}
	inner := strings.TrimSpace(t[5:end])
	ret = strings.TrimSpace(t[end+1:])
	if inner == "" {
		return nil, ret, true
	}
	start := 0
	depth = 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				params = append(params, strings.TrimSpace(inner[start:i]))
				start = i + 1
			}
		}
	}
	params = append(params, strings.TrimSpace(inner[start:]))
	return params, ret, true
}

func (e *Emitter) adaptFunc(x expr, want string, n *ast.Node) (string, bool) {
	fromP, fromR, ok1 := parseGoFuncSig(x.t)
	toP, toR, ok2 := parseGoFuncSig(want)
	if !ok1 || !ok2 {
		return "", false
	}
	fromVariadic := len(fromP) > 0 && strings.HasPrefix(fromP[len(fromP)-1], "...")
	fnVar := e.fresh("fn")
	var decls, callArgs []string
	for i, tp := range toP {
		if strings.HasPrefix(tp, "...") {
			return "", false
		}
		pName := "_p" + strconv.Itoa(i)
		decls = append(decls, pName+" "+tp)
		if fromVariadic && i >= len(fromP)-1 {
			el := fromP[len(fromP)-1][3:]
			callArgs = append(callArgs, e.coerce(expr{c: pName, t: tp}, el, n))
		} else if i < len(fromP) {
			callArgs = append(callArgs, e.coerce(expr{c: pName, t: tp}, fromP[i], n))
		}
	}
	if !fromVariadic {
		for i := len(toP); i < len(fromP); i++ {
			callArgs = append(callArgs, zeroOf(fromP[i]))
		}
	}
	call := fnVar + "(" + strings.Join(callArgs, ", ") + ")"
	var body string
	if toR == "" {
		body = call
	} else if fromR == "" {
		body = call + "; return " + zeroOf(toR)
	} else {
		body = "return " + e.coerce(expr{c: call, t: fromR}, toR, n)
	}
	return "func(" + fnVar + " " + x.t + ") " + want + " { if " + fnVar + " == nil { return nil }; return func(" + strings.Join(decls, ", ") + ")" + retSuffix(toR) + " { " + body + " } }(" + x.c + ")", true
}

// objectLiteralThis returns the object literal whose method binds the this
// keyword n, or nil when this belongs to a class or function.
func objectLiteralThis(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		switch {
		case ast.IsArrowFunction(p):
			continue
		case ast.IsMethodDeclaration(p) || ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p):
			if p.Parent != nil && ast.IsObjectLiteralExpression(p.Parent) {
				return p.Parent
			}
			return nil
		case ast.IsFunctionLike(p) || ast.IsClassLike(p):
			return nil
		}
	}
	return nil
}

// usesObjectThis reports whether an object literal member uses this.
func usesObjectThis(member *ast.Node) bool {
	found := false
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if found {
			return true
		}
		if x.Kind == ast.KindThisKeyword && objectLiteralThis(x) == member.Parent {
			found = true
			return true
		}
		x.ForEachChild(visit)
		return found
	}
	member.ForEachChild(visit)
	return found
}

// exprReturn emits `return body` for an expression-bodied arrow; a void call
// (such as process.exit()) runs as a statement and returns undefined.
func (e *Emitter) exprReturn(body *ast.Node, ret string) {
	v := e.expr(body)
	if v.t == "" {
		e.line("%s", v.c)
		e.line("return %s", zeroOf(ret))
		return
	}
	if v.t == Dyn && inAsyncFunction(body) && e.mayBePromise(body) {
		// An async arrow's result adopts a promise it is given.
		v = expr{c: "rt.AdoptValue(" + v.c + ")", t: Dyn}
	}
	e.line("return %s", e.coerce(adoptPromise(v, ret), ret, body))
}

// adoptPromise awaits a promise returned where a plain value is expected:
// an async function that returns a Promise resolves with its settlement.
func adoptPromise(v expr, ret string) expr {
	if hasPrefix(v.t, "*rt.Promise[") && !hasPrefix(ret, "*rt.Promise[") && ret != Dyn && ret != "" {
		return expr{c: "rt.Await(" + v.c + ")", t: v.t[len("*rt.Promise[") : len(v.t)-1]}
	}
	return v
}

// nilBig reports whether a bigint operand is the conversion of undefined or
// null: `x === undefined` on a `bigint | undefined` (a *rt.BigInt) is a nil test.
func nilBig(c string) bool {
	return c == "rt.BigIntFrom(rt.Undefined)" || c == "rt.BigIntFrom(rt.Null)" || c == "rt.BigIntFrom(nil)" || c == "nil"
}

// hasAccessors reports whether an object literal defines get or set accessors.
func hasAccessors(n *ast.Node) bool {
	for _, p := range n.AsObjectLiteralExpression().Properties.Nodes {
		if ast.IsGetAccessorDeclaration(p) || ast.IsSetAccessorDeclaration(p) {
			return true
		}
	}
	return false
}

// accessorDef emits .DefineAccessor(name, get, set) for one accessor of an
// object literal.
func (e *Emitter) accessorDef(p *ast.Node) string {
	name := strconv.Quote(p.Name().Text())
	fn := e.functionLiteral(p, nil)
	if ast.IsGetAccessorDeclaration(p) {
		retT := Dyn
		if r, ok := funcReturnType(fn.t); ok && r != "" {
			retT = r
		}
		get := "func() rt.Value { return " + e.coerce(expr{c: "(" + fn.c + ")()", t: retT}, Dyn, p) + " }"
		return ".DefineAccessor(" + name + ", " + get + ", nil)"
	}
	params, _, _ := parseGoFuncSig(fn.t)
	arg := "_v"
	if len(params) > 0 {
		arg = e.coerce(expr{c: "_v", t: Dyn}, params[0], p)
	}
	set := "func(_v rt.Value) { (" + fn.c + ")(" + arg + ") }"
	return ".DefineAccessor(" + name + ", nil, " + set + ")"
}

// presentCond is the Go condition that optional field f, read as x, holds
// a value, or "" when the field is always present.
func presentCond(x string, f structField) string {
	if !f.optional {
		return ""
	}
	if _, ok := isOptType(f.typ); ok {
		return x + ".Ok"
	}
	if nilable(f.typ) {
		return x + " != nil"
	}
	if f.typ == Dyn {
		return "!rt.IsUndefined(" + x + ")"
	}
	return ""
}

// typeofCastProp handles `typeof (v as T).p` on a dynamic v (a type guard
// over unknown data): the property is read from v itself, since converting v
// to T's struct would give an absent property its field's zero value.
func (e *Emitter) typeofCastProp(n *ast.Node) (string, bool) {
	if n.Kind != ast.KindPropertyAccessExpression {
		return "", false
	}
	pa := n.AsPropertyAccessExpression()
	obj := ast.SkipParentheses(pa.Expression)
	if obj.Kind != ast.KindAsExpression && obj.Kind != ast.KindTypeAssertionExpression {
		return "", false
	}
	inner := ast.SkipParentheses(obj.Expression())
	src := e.expr(inner)
	if src.t != Dyn {
		return "", false
	}
	return "rt.GetProp(" + src.c + ", " + strconv.Quote(pa.Name().Text()) + ")", true
}

// boundBase is the embedded base class of class cls (a Go type name,
// qualified when another workspace package declares it), with the base's
// type as seen from this package.
func (e *Emitter) boundBase(cls string) (boundBaseRef, bool) {
	alias, local, foreign := strings.Cut(cls, ".")
	if !foreign {
		bb, ok := e.plan.boundBases[cls]
		return bb, ok
	}
	if e.plan.ws == nil {
		return boundBaseRef{}, false
	}
	for _, o := range e.plan.ws.plans {
		if o.wsAlias != alias {
			continue
		}
		bb, ok := o.boundBases[local]
		if !ok {
			return boundBaseRef{}, false
		}
		if t := strings.TrimPrefix(bb.goType, "*"); !strings.Contains(t, ".") {
			// A base in the owner's own package.
			bb.goType = "*" + alias + "." + t
		}
		return bb, true
	}
	return boundBaseRef{}, false
}

// rawDynRead reads `obj[key]`, `obj.name` or their optional forms from a
// dynamic object as the value itself (rt.Value), not converted to the type
// TypeScript gives it.
func (e *Emitter) rawDynRead(n *ast.Node) string {
	obj := e.coerce(e.expr(n.Expression()), Dyn, n.Expression())
	o := e.fresh("o")
	var read string
	if ast.IsElementAccessExpression(n) {
		arg := n.AsElementAccessExpression().ArgumentExpression
		read = "rt.GetIndex(" + o + ", " + e.coerce(e.expr(arg), Dyn, arg) + ")"
	} else {
		read = "rt.GetProp(" + o + ", " + strconv.Quote(n.Name().Text()) + ")"
	}
	return "func() rt.Value { " + o + " := " + obj + "; if rt.IsNullish(" + o + ") { return rt.Undefined }; return " + read + " }()"
}

// maybeSymbol reports a property key expression whose value may be a
// symbol.
func (e *Emitter) maybeSymbol(n *ast.Node) bool {
	t := e.c.GetTypeAtLocation(n)
	if t == nil {
		return false
	}
	if t.Flags()&(checker.TypeFlagsESSymbolLike|checker.TypeFlagsAny|checker.TypeFlagsUnknown) != 0 {
		return true
	}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		for _, u := range t.Types() {
			if u.Flags()&checker.TypeFlagsESSymbolLike != 0 {
				return true
			}
		}
	}
	return false
}

// propertyKey is a computed key of an object literal for rt.NewObject: a
// string, or the value itself when it may be a symbol.
func (e *Emitter) propertyKey(n *ast.Node) string {
	if e.maybeSymbol(n) {
		return e.coerce(e.expr(n), Dyn, n)
	}
	return e.coerce(e.expr(n), "string", n)
}

// dynUpdate is ++/-- on a dynamic value: a property or element of a dynamic
// object, or a variable of dynamic type. post selects the old value.
func (e *Emitter) dynUpdate(operand *ast.Node, target expr, op string, post bool) (string, bool) {
	if target.t != Dyn {
		return "", false
	}
	delta := "1"
	if op == "--" {
		delta = "-1"
	}
	operand = ast.SkipParentheses(operand)
	switch {
	case ast.IsPropertyAccessExpression(operand) && !ast.IsPrivateIdentifier(operand.Name()):
		obj := e.coerce(e.expr(operand.Expression()), Dyn, operand.Expression())
		return fmt.Sprintf("rt.IncProp(%s, %q, %s, %v)", obj, operand.Name().Text(), delta, post), true
	case ast.IsElementAccessExpression(operand):
		obj := e.coerce(e.expr(operand.Expression()), Dyn, operand.Expression())
		arg := operand.AsElementAccessExpression().ArgumentExpression
		return fmt.Sprintf("rt.IncIndex(%s, %s, %s, %v)", obj, e.coerce(e.expr(arg), Dyn, arg), delta, post), true
	case ast.IsIdentifier(operand) && isGoIdent(target.c):
		v := e.fresh("v")
		ret := v
		if !post {
			ret = v + " + " + delta
		}
		return "func() float64 { " + v + " := rt.ToNumber(" + target.c + "); " + target.c + " = " + v + " + " + delta + "; return " + ret + " }()", true
	}
	return "", false
}

// namespaceObject is the module namespace object of a namespace import
// (import * as ns) used as a value: each value export of the module as a
// member, a `let` read live through an accessor. An export the converter
// cannot give as a value (a generic function) is left out.
func (e *Emitter) namespaceObject(ns *ast.Node) string {
	mod := e.plan.namespaceModule(ns)
	if mod == nil {
		return "rt.Value(rt.NewObject())"
	}
	if name, ok := e.nsObjs[mod]; ok {
		return name + "()"
	}
	if e.nsObjs == nil {
		e.nsObjs = map[*ast.Symbol]string{}
	}
	name := fmt.Sprintf("ns%d_%s", len(e.nsObjs)+1, e.module.InitFunc)
	e.nsObjs[mod] = name
	e.pkgLines = append(e.pkgLines, "var "+name+"_v rt.Value", "",
		"func "+name+"() rt.Value {", "\tif "+name+"_v == nil {", "\t\t"+name+"_v = "+e.namespaceValue(mod), "\t}", "\treturn "+name+"_v", "}", "")
	return name + "()"
}

func (e *Emitter) namespaceValue(mod *ast.Symbol) string {
	var pairs []string
	var accessors strings.Builder
	h := e.plan.hooks()
	for _, exp := range sortedExports(e.c.GetExportsOfModule(mod)) {
		if code, ok := e.boundReexportValue(exp); ok {
			pairs = append(pairs, strconv.Quote(exp.Name), code)
			continue
		}
		target := exp
		if target.Flags&ast.SymbolFlagsAlias != 0 {
			target = e.c.GetAliasedSymbol(target)
		}
		if target == nil || target.Flags&ast.SymbolFlagsValue == 0 {
			continue
		}
		if acc, ok := e.spiedExportAccessor(exp.Name, target, h); ok {
			accessors.WriteString(acc)
			continue
		}
		decl := e.implOrDecl(target.ValueDeclaration)
		if decl == nil {
			decl = target.ValueDeclaration
		}
		if decl == nil || decl.Name() == nil || !ast.IsIdentifier(decl.Name()) || ast.GetSourceFileOfNode(decl).IsDeclarationFile {
			continue
		}
		if ast.IsFunctionDeclaration(decl) {
			if decl.Body() == nil {
				continue
			}
			owner := e.plan
			if e.plan.ws != nil {
				if o := e.plan.ws.byFile[ast.GetSourceFileOfNode(decl)]; o != nil {
					owner = o
				}
			}
			typeArgs := ""
			if tps := decl.TypeParameters(); len(tps) > 0 {
				keepGeneric := false
				if v, exists := owner.keepGeneric[decl]; exists {
					keepGeneric = v
				} else {
					keepGeneric = e.keepsGoGenerics(decl)
				}
				if keepGeneric {
					args := make([]string, len(tps))
					for i := range args {
						args[i] = "rt.Value"
					}
					typeArgs = "[" + strings.Join(args, ", ") + "]"
				}
			}
			code, ok := e.foreignValueOf(decl, typeArgs)
			if !ok && owner == e.plan {
				if name := e.plan.nameOf(decl); name != "" && isGoIdent(name) {
					code, ok = "rt.Value("+name+typeArgs+")", true
				}
			}
			if !ok {
				continue
			}
			pairs = append(pairs, strconv.Quote(exp.Name), code)
			continue
		}
		code, ok := e.foreignValueOf(decl, "")
		if !ok {
			code, ok = e.tryValueOf(decl.Name())
		}
		if !ok {
			continue
		}
		if ast.IsClassDeclaration(decl) {
			// Code that gets the class from the namespace uses its instances
			// dynamically.
			owner := e.plan
			if e.plan.ws != nil {
				if o := e.plan.ws.byFile[ast.GetSourceFileOfNode(decl)]; o != nil {
					owner = o
				}
			}
			if cls := owner.classes[decl]; cls != "" && !strings.ContainsRune(cls, '[') {
				owner.markDynClass("*" + cls)
			}
		}
		if ast.IsVariableDeclaration(decl) && decl.Parent != nil && decl.Parent.Flags&ast.NodeFlagsConst == 0 {
			fmt.Fprintf(&accessors, ".DefineAccessor(%q, func() rt.Value { return %s }, nil)", exp.Name, code)
			continue
		}
		pairs = append(pairs, strconv.Quote(exp.Name), code)
	}
	return "rt.Value(rt.NewObject(" + strings.Join(pairs, ", ") + ")" + accessors.String() + ")"
}

// tryValueOf is the declaration name n read as a dynamic value, or false
// when the converter cannot give it as one.
func (e *Emitter) tryValueOf(n *ast.Node) (code string, ok bool) {
	saved := len(e.Unsupported)
	defer func() {
		if r := recover(); r != nil {
			e.Unsupported = e.Unsupported[:saved]
			code, ok = "", false
		}
	}()
	v := e.identifier(n)
	return e.coerce(v, Dyn, n), true
}

// foreignValueOf is the value of a declaration of another workspace package
// (a function, a class's constructor, a variable), qualified by its package.
func (e *Emitter) foreignValueOf(decl *ast.Node, typeArgs string) (string, bool) {
	if e.plan.ws == nil {
		return "", false
	}
	owner := e.plan.ws.byFile[ast.GetSourceFileOfNode(decl)]
	if owner == nil || owner == e.plan || !owner.Exported {
		return "", false
	}
	var name string
	switch {
	case ast.IsFunctionDeclaration(decl):
		name = owner.nameOf(decl) + typeArgs
	case ast.IsClassDeclaration(decl):
		cls := owner.classes[decl]
		if cls == "" || strings.ContainsRune(cls, '[') || len(owner.classTypeParams(decl)) > 0 {
			return "", false
		}
		if owner.classHasStaticSpy(decl) {
			name = cls + "_StaticObject()"
		} else {
			name = "New" + cls
		}
	case ast.IsVariableDeclaration(decl):
		name = owner.nameOf(decl)
	}
	baseName := strings.TrimSuffix(name, typeArgs)
	if baseName == "" || !isGoIdent(baseName) || baseName[0] < 'A' || baseName[0] > 'Z' {
		return "", false
	}
	e.useAlias(owner.wsAlias, owner.goPackage)
	return "rt.Value(" + owner.wsAlias + "." + name + ")", true
}
