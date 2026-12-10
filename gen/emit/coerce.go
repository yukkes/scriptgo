package emit

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

func hasPrefix(s, p string) bool { return strings.HasPrefix(s, p) }

const ReadonlyArrayType = "rt.ReadonlyArray"

func nilable(t string) bool {
	return hasPrefix(t, "*") || hasPrefix(t, "func(") || isClassInterface(t) || t == ReadonlyArrayType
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
	if want != x.t && (hasPrefix(want, "func(") || want == Dyn) && hasPrefix(x.t, "func(") && n != nil && e.hoist == nil {
		if ce := ast.SkipParentheses(n); ast.IsConditionalExpression(ce) && (want != Dyn || e.armsDifferInFuncType(ce)) {
			// cond ? f : g where a function type is wanted: each arm becomes
			// that type itself. Through the conditional's own type (one
			// arm's, after TypeScript's subtype reduction) the other arm
			// would lose arguments its parameters accept (a string-only
			// parameter type turning an object into "[object Object]").
			c := ce.AsConditionalExpression()
			return "func() " + want + " { if " + e.condition(c.Condition) + " { return " + e.coerce(e.expr(c.WhenTrue), want, c.WhenTrue) +
				" }; return " + e.coerce(e.expr(c.WhenFalse), want, c.WhenFalse) + " }()"
		}
	}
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
	case x.t == "" && n != nil && e.typeOf(n) != nil && e.typeOf(n).Flags()&checker.TypeFlagsNever != 0:
		// A call that never returns (Debug.fail()) where a value is expected.
		return "func() " + want + " { " + x.c + "; panic(\"unreachable\") }()"
	case want == "rt.Void":
		if x.c == "rt.Undefined" || x.c == "rt.Null" {
			return "rt.Void{}"
		}
		return "func() rt.Void { _ = " + x.c + "; return rt.Void{} }()"
	case hasPrefix(want, "func(") && e.genericFuncRef(x, n) != nil:
		// A Go generic function passed as a function value: instantiate it
		// with what the wanted type binds (rt.Value for the rest), then adapt.
		fn := e.genericFuncRef(x, n)
		tps := map[string]bool{}
		for _, tp := range fn.TypeParameters() {
			tps[GoName(tp.Name().Text())] = true
		}
		savedErase := e.m.eraseTypeParams
		e.m.eraseTypeParams = false
		pop := e.pushTypeParams(fn)
		gsig := e.signature(fn)
		pop()
		e.m.eraseTypeParams = savedErase
		goT := "func(" + strings.Join(gsig.types, ", ") + ")" + retSuffix(gsig.ret)
		bind := map[string]string{}
		if wp, _, ok := parseGoFuncSig(want); ok {
			for i, gp := range gsig.types {
				if i < len(wp) && mentionsAny(gp, tps) {
					trial := map[string]string{}
					for k, v := range bind {
						trial[k] = v
					}
					if unifyGoTypes(gp, wp[i], tps, trial) {
						bind = trial
					}
				}
			}
		}
		var args []string
		for _, tp := range fn.TypeParameters() {
			name := GoName(tp.Name().Text())
			if _, ok := bind[name]; !ok {
				bind[name] = Dyn
			}
			args = append(args, bind[name])
		}
		t, ok := substGoTypeParams(goT, fn, bind)
		if !ok {
			return x.c
		}
		inst := expr{c: x.c + "[" + strings.Join(args, ", ") + "]", t: t}
		if t == want {
			return inst.c
		}
		return e.coerce(inst, want, nil)
	case want == Dyn && e.genericFuncRef(x, n) != nil:
		// A Go generic function held as a value: Go cannot infer its type
		// arguments from an rt.Value slot; instantiate it erased.
		fn := e.genericFuncRef(x, n)
		bind := map[string]string{}
		var args []string
		for _, tp := range fn.TypeParameters() {
			bind[GoName(tp.Name().Text())] = Dyn
			args = append(args, Dyn)
		}
		t, ok := substGoTypeParams(x.t, fn, bind)
		if !ok {
			t = x.t
		}
		return e.coerce(expr{c: x.c + "[" + strings.Join(args, ", ") + "]", t: t}, want, nil)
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
			if x.c == x.t+"{}" {
				return "rt.Undefined"
			}
			if x.t == "rt.Opt[float64]" {
				return "rt.OptNumValue(" + x.c + ")"
			}
			return x.c + ".OptValue()"
		}
		if x.t == "float64" && !isConstNumExpr(x.c) {
			return "rt.BoxNum(" + x.c + ")"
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
			return "rt.RecordFromDyn(" + x.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, valT, n), valT) + ")"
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
		return "rt.NewSet(rt.IterToSlice(" + x.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, toEl, n), toEl) + ")...)"
	}
	if inner, ok := isOptType(want); ok {
		switch {
		case x.t == inner:
			if canInferOptType(x.c, inner) {
				return "rt.Some(" + x.c + ")"
			}
			return "rt.Some[" + inner + "](" + x.c + ")"
		case x.c == "rt.Undefined" || x.c == "nil":
			return want + "{}"
		case x.t == Dyn && e.plan.structOf(inner) == nil && !hasPrefix(inner, "*rt.Array[") && !hasPrefix(inner, "*rt.Record["):
			return "rt.OptFrom[" + inner + "](" + x.c + ")"
		default:
			if _, isOpt := isOptType(x.t); !isOpt && x.t != "" && inner != Dyn && (nilable(inner) || e.plan.structOf(inner) != nil) {
				// A present value converted to the inner type (nil stays absent).
				v := e.fresh("v")
				return "func(" + v + " " + inner + ") " + want + " { if " + v + " == nil { return " + want + "{} }; return rt.Some(" + v + ") }(" + e.coerce(x, inner, n) + ")"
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
	if want == ReadonlyArrayType {
		if x.t == ReadonlyArrayType {
			return x.c
		}
		if x.c == "nil" || isUndefinedLiteral(n) {
			return "nil"
		}
		if hasPrefix(x.t, "*rt.Array[") {
			return "rt.AsReadonlyArray(" + x.c + ")"
		}
		if x.t == Dyn {
			return "rt.ReadonlyArrayFromDyn(" + x.c + ")"
		}
		return "rt.ReadonlyArrayFromDyn(" + e.coerce(x, Dyn, n) + ")"
	}
	if x.t == ReadonlyArrayType {
		if want == "bool" {
			return e.truthy(x, n)
		}
		if want == Dyn {
			return x.c
		}
		return e.coerce(expr{c: "rt.Value(" + x.c + ")", t: Dyn}, want, n)
	}
	if hasPrefix(x.t, "*rt.Array[") && hasPrefix(want, "*rt.Array[") {
		fromEl := x.t[len("*rt.Array[") : len(x.t)-1]
		toEl := want[len("*rt.Array[") : len(want)-1]
		if x.c == "rt.NewArray["+fromEl+"]()" {
			return "rt.NewArray[" + toEl + "]()"
		}
		if fromEl == Dyn {
			if x.c != "nil" {
				return "rt.FromValueArray(" + x.c + ", func(_e rt.Value) " + toEl + " { return " + e.coerce(expr{c: "_e", t: Dyn}, toEl, n) + " })"
			}
			return "rt.Map[rt.Value, " + toEl + "](" + x.c + ", func(_e rt.Value, _ float64) " + toEl + " { return " + e.coerce(expr{c: "_e", t: Dyn}, toEl, n) + " })"
		}
		if toEl == Dyn {
			return "rt.ToValueArray(" + x.c + ")"
		}
		if fromSt, toSt := e.plan.structOf(fromEl), e.plan.structOf(toEl); fromSt != nil && toSt != nil {
			if x.c != "nil" {
				return "rt.Map(" + x.c + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + e.plan.structConv(fromSt, toSt) + "(_e) })"
			}
			return "rt.Map[" + fromEl + ", " + toEl + "](" + x.c + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + e.plan.structConv(fromSt, toSt) + "(_e) })"
		}
		if e.canCoerce(fromEl, toEl) {
			if x.c != "nil" {
				return "rt.Map(" + x.c + ", func(_e " + fromEl + ", _ float64) " + toEl + " { return " + e.coerce(expr{c: "_e", t: fromEl}, toEl, n) + " })"
			}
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
			return "rt.RunAsync(func() " + toEl + " { rt.Await(" + x.c + "); return " + zeroOf(toEl) + " })"
		}
		return "rt.RunAsync(func() " + toEl + " { return " + e.coerce(expr{c: "rt.Await(" + x.c + ")", t: fromEl}, toEl, n) + " })"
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
			return "func(" + v + " *" + fromSt.name + ") " + want + " { if " + v + " == nil { return nil }; _, _ks, _vs := rt.InspectOf(" + v + "); return rt.NewRecord[rt.Value](_ks, _vs) }(" + x.c + ")"
		}
		return "func(" + v + " *" + fromSt.name + ") " + want + " { if " + v + " == nil { return nil }; _, _ks, _dv := rt.InspectOf(" + v + "); _vs := make([]" + valT + ", len(_dv)); for _i, _x := range _dv { _vs[_i] = " +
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
			return "rt.AsArray(" + x.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, n), el) + ")"
		}
		if hasPrefix(want, "*rt.Record[") {
			valT := want[len("*rt.Record[") : len(want)-1]
			return "rt.RecordFromDyn(" + x.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, valT, n), valT) + ")"
		}
		if hasPrefix(want, "*rt.AsyncGenerator[") {
			el := want[len("*rt.AsyncGenerator[") : len(want)-1]
			return "rt.AsAsyncGenerator[" + el + "](" + x.c + ")"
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
	if x, ok := e.chain.preset[n]; ok {
		return e.truthy(x, n)
	}
	switch {
	case ast.IsParenthesizedExpression(n):
		return e.condition(n.Expression())
	case ast.IsPrefixUnaryExpression(n) && n.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
		return negateCond(e.condition(n.AsPrefixUnaryExpression().Operand))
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
	case ast.IsOptionalChain(n):
		if cond, ok := e.optChainCondition(n); ok {
			return cond
		}
	}
	return e.truthy(e.expr(n), n)
}

// singleOptChainRoot finds the OptionalChainRoot of a single-`?.` optional
// chain (property access, call, or element access), returning nil if there are
// nested `?.` hops.
func singleOptChainRoot(n *ast.Node) *ast.Node {
	cur := n
	for {
		switch {
		case ast.IsPropertyAccessExpression(cur):
			if ast.IsOptionalChainRoot(cur) {
				return cur
			}
			if cur.AsPropertyAccessExpression().QuestionDotToken != nil {
				return nil
			}
			cur = cur.Expression()
		case ast.IsCallExpression(cur):
			if ast.IsOptionalChainRoot(cur) {
				return cur
			}
			if cur.AsCallExpression().QuestionDotToken != nil {
				return nil
			}
			cur = cur.Expression()
		case ast.IsElementAccessExpression(cur):
			if ast.IsOptionalChainRoot(cur) {
				return cur
			}
			if cur.AsElementAccessExpression().QuestionDotToken != nil {
				return nil
			}
			cur = cur.Expression()
		default:
			return nil
		}
	}
}

// optChainCondition simplifies `if (ident?.prop...)` / `if (ident?.method(...))`
// on a nilable, rt.Opt, or dynamic identifier/this into `(present && truthy(...))`,
// avoiding an IIFE and rt.OptTruthyBool wrapper.
func (e *Emitter) optChainCondition(n *ast.Node) (string, bool) {
	root := singleOptChainRoot(n)
	if root == nil {
		return "", false
	}
	object := root.Expression()
	o := ast.SkipParentheses(object)
	if !ast.IsIdentifier(o) && o.Kind != ast.KindThisKeyword {
		return "", false
	}
	obj := e.maybeMissing(object)
	if !isGoIdent(obj.c) || hasPrefix(obj.t, "*rt.Record[") {
		return "", false
	}
	var present string
	presetVal := expr{c: obj.c, t: obj.t}
	switch {
	case nilable(obj.t) || e.plan.unionOf(obj.t) != nil:
		present = obj.c + " != nil"
	case func() bool { _, ok := isOptType(obj.t); return ok }():
		inner, _ := isOptType(obj.t)
		present = obj.c + ".Ok"
		presetVal = expr{c: obj.c + ".V", t: inner}
	case obj.t == Dyn:
		present = "!rt.IsNullish(" + obj.c + ")"
	default:
		return "", false
	}
	leave := e.chain.enter(object, presetVal, root, n)
	inner := e.expr(n)
	leave()
	if inner.t == "" {
		return "", false
	}
	return "(" + present + " && " + e.truthy(inner, n) + ")", true
}

func (e *Emitter) truthy(v expr, n *ast.Node) string {
	switch {
	case v.t == "bool":
		return v.c
	case v.t == "float64":
		// A string's length is 0 exactly when it has no bytes: no unit count.
		if strings.HasPrefix(v.c, "rt.StrLen(") && matchingClose(v.c, len("rt.StrLen(")-1) == len(v.c)-1 {
			return "(len(" + v.c[len("rt.StrLen("):len(v.c)-1] + ") != 0)"
		}
		// Bitwise results are int32/uint32 (never NaN): test != 0 directly.
		if inner, _, ok := unwrapBitwiseFloat64(v.c, n); ok {
			return "(" + inner + " != 0)"
		}
		return "rt.NumberTruthy(" + v.c + ")"
	case v.t == "string":
		return "(" + v.c + ` != "")`
	case hasPrefix(v.t, "func(") && strings.Contains(v.c, "."):
		if e.isDirectFuncField(n) {
			return "(" + v.c + " != nil)"
		}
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
	// Parameters the target type does not pass get their undefined value
	// (a rest parameter none).
	nFixed := len(fromP)
	if fromVariadic {
		nFixed--
	}
	for i := len(toP); i < nFixed; i++ {
		callArgs = append(callArgs, zeroOf(fromP[i]))
	}
	// Narrowing drops parameters the function declares; widening adds ones
	// it does not. JS still passes a caller's extra arguments on, so a
	// narrowed adapter remembers the function, and a widened one calls that
	// function with every argument when there is one (TS lets a callback
	// typed with fewer parameters be called with more, as reduce-style
	// helpers do).
	narrows := !fromVariadic && len(fromP) > len(toP)
	widens := !fromVariadic && len(toP) > len(fromP)
	isLiteral := strings.HasPrefix(x.c, "func(") && strings.HasSuffix(x.c, "}") && !narrows
	if isLiteral {
		widens = false // a func literal was not narrowed from anything
	}
	callee := fnVar
	if isLiteral {
		callee = x.c
	}
	call := callee + "(" + strings.Join(callArgs, ", ") + ")"
	var body string
	if toR == "" {
		body = call
	} else if fromR == "" {
		body = call + "; return " + zeroOf(toR)
	} else {
		body = "return " + e.coerce(expr{c: call, t: fromR}, toR, n)
	}
	if widens {
		var all []string
		for i := range toP {
			all = append(all, "_p"+strconv.Itoa(i))
		}
		dyn := "rt.CallDynamic(_o" + commaList(strings.Join(all, ", ")) + ")"
		var viaOrigin string
		if toR == "" {
			viaOrigin = dyn + "; return"
		} else {
			viaOrigin = "return " + e.coerce(expr{c: dyn, t: Dyn}, toR, n)
		}
		body = "if _o, ok := rt.NarrowedOrigin(" + callee + "); ok { " + viaOrigin + " }; " + body
	}
	if isLiteral {
		return "func(" + strings.Join(decls, ", ") + ")" + retSuffix(toR) + " { " + body + " }", true
	}
	adapter := "func(" + strings.Join(decls, ", ") + ")" + retSuffix(toR) + " { " + body + " }"
	if narrows {
		adapter = "rt.NoteNarrowed(" + adapter + ", rt.Value(" + fnVar + "))"
	}
	mk := "func(" + fnVar + " " + x.t + ") " + want + " { if " + fnVar + " == nil { return nil }; return " + adapter + " }"
	if adaptCachable.MatchString(x.c) && !e.isSingleUseLocalClosure(n) {
		// A function named by a variable is adapted the same way each time:
		// the site reuses its last adapter for the same function, so the
		// adapted value stays one function value (=== holds across calls,
		// as for keys compared by identity) and is not reallocated.
		return "rt.Adapt(" + e.plan.adaptCacheVar() + ", " + x.c + ", " + mk + ")", true
	}
	return mk + "(" + x.c + ")", true
}

// isSingleUseLocalClosure reports whether n is an identifier referencing a
// local function declaration or local closure variable in the same enclosing
// block with no loop or nested function between the declaration and n. Such a
// site executes at most once per closure creation, so rt.Adapt can never hit.
func (e *Emitter) isSingleUseLocalClosure(n *ast.Node) bool {
	if n == nil {
		return false
	}
	id := ast.SkipParentheses(n)
	if !ast.IsIdentifier(id) {
		return false
	}
	s := e.c.GetSymbolAtLocation(id)
	d := e.plan.declarationOf(s)
	if d == nil {
		return false
	}
	var declBlock *ast.Node
	switch {
	case ast.IsFunctionDeclaration(d):
		if e.plan.nameOf(d) != "" {
			return false
		}
		declBlock = d.Parent
	case ast.IsVariableDeclaration(d):
		if e.plan.nameOf(d) != "" {
			return false
		}
		init := d.Initializer()
		if init == nil {
			return false
		}
		init = ast.SkipParentheses(init)
		if !ast.IsFunctionExpression(init) && !ast.IsArrowFunction(init) {
			return false
		}
		p := d.Parent
		if p != nil {
			p = p.Parent
		}
		if p != nil {
			declBlock = p.Parent
		}
	default:
		return false
	}
	if declBlock == nil || ast.IsSourceFile(declBlock) {
		return false
	}
	cur := id.Parent
	for cur != nil && cur != declBlock {
		if ast.IsFunctionLike(cur) || ast.IsIterationStatement(cur, false) {
			return false
		}
		cur = cur.Parent
	}
	return cur == declBlock
}

// (or a block's local function, made once: rt.Lazy)
var adaptCachable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$|^[A-Za-z_][A-Za-z0-9_]*\._fv_[A-Za-z0-9_]+\(\)$|^rt\.Lazy\(&[A-Za-z_][A-Za-z0-9_.]*, [A-Za-z_][A-Za-z0-9_.]*, [0-9]+\)$`)

// canInferOptType reports whether Go infers type want from rt.Some(code) without
// needing an explicit type argument.
func canInferOptType(code, want string) bool {
	if code == "" || code == "nil" {
		return false
	}
	switch want {
	case "string", "bool":
		return true
	case "float64":
		return !isBareIntLiteral(code)
	}
	return false
}

func isBareIntLiteral(code string) bool {
	s := strings.TrimSpace(code)
	if s == "" {
		return false
	}
	if s[0] == '-' || s[0] == '+' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isDirectFuncField reports whether n is a property access on a struct/class
// field (not a Go method value or package function declaration), so `x.F != nil`
// is valid Go and does not trigger go vet's nilfunc check.
func (e *Emitter) isDirectFuncField(n *ast.Node) bool {
	if n == nil {
		return false
	}
	for ast.IsParenthesizedExpression(n) {
		n = n.Expression()
	}
	if !ast.IsPropertyAccessExpression(n) {
		return false
	}
	if recvT := e.m.goType(e.typeOf(n.Expression())); e.plan.structOf(recvT) != nil {
		return true
	}
	sym := e.c.GetSymbolAtLocation(n)
	if sym == nil || sym.ValueDeclaration == nil {
		return false
	}
	switch sym.ValueDeclaration.Kind {
	case ast.KindPropertyDeclaration, ast.KindPropertySignature, ast.KindParameter, ast.KindPropertyAssignment:
		return true
	}
	return false
}

// negateCond negates a Go boolean expression produced by condition().
// Simple comparisons against nil, "", true, or false flip their operator
// directly (so `!(x != nil)` becomes `(x == nil)`), and double negations
// simplify when the operand is a single atomic expression.
func negateCond(c string) string {
	inner := stripOuterParens(c)
	if lhs, op, rhs, ok := splitSimpleCmp(inner); ok {
		switch rhs {
		case "nil", `""`, "true", "false":
			if op == "!=" {
				return "(" + lhs + " == " + rhs + ")"
			}
			if op == "==" {
				return "(" + lhs + " != " + rhs + ")"
			}
		}
	}
	if strings.HasPrefix(inner, "!") && isTightAtom(inner[1:]) {
		return inner[1:]
	}
	return "!(" + c + ")"
}

func stripOuterParens(s string) string {
	s = strings.TrimSpace(s)
	for len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
		if matchingClose(s, 0) != len(s)-1 {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func matchingClose(s string, open int) int {
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if quote != '`' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitSimpleCmp splits s on a single top-level `==` or `!=` when there are
// no top-level `&&` or `||` operators.
func splitSimpleCmp(s string) (lhs, op, rhs string, ok bool) {
	depth := 0
	var quote byte
	pos := -1
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if quote != '`' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		default:
			if depth == 0 && i+1 < len(s) {
				two := s[i : i+2]
				if two == "&&" || two == "||" {
					return "", "", "", false
				}
				if two == "==" || two == "!=" {
					if pos >= 0 {
						return "", "", "", false
					}
					pos = i
					op = two
					i++
				}
			}
		}
	}
	if pos < 0 {
		return "", "", "", false
	}
	lhs = strings.TrimSpace(s[:pos])
	rhs = strings.TrimSpace(s[pos+2:])
	if lhs == "" || rhs == "" {
		return "", "", "", false
	}
	return lhs, op, rhs, true
}

func isTightAtom(s string) bool {
	if s == "" || s[0] == '!' {
		return false
	}
	if s[0] == '(' && matchingClose(s, 0) == len(s)-1 {
		return true
	}
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if quote != '`' && ch == '\\' {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ' ', '\t', '\n', '&', '|', '=', '!', '<', '>', '+', '-', '*', '/', '%':
			if depth == 0 {
				return false
			}
		}
	}
	return depth == 0
}

// dynConvFunc formats a func(rt.Value) toT converter for rt.AsArray,
// rt.RecordFromDyn, and rt.IterToSlice. When body is a direct call fn(_v) to a
// known conversion function (or _v itself for rt.Value), it passes the function
// value directly instead of wrapping it in a closure.
func dynConvFunc(body, toT string) string {
	if toT == Dyn && body == "_v" {
		return "rt.Identity"
	}
	if strings.HasSuffix(body, "(_v)") {
		fn := body[:len(body)-len("(_v)")]
		if isDirectConvFunc(fn) {
			return fn
		}
	}
	return "func(_v rt.Value) " + toT + " { return " + body + " }"
}

func isDirectConvFunc(fn string) bool {
	switch fn {
	case "rt.ToNumber", "rt.ToString", "rt.Truthy":
		return true
	}
	if (strings.HasPrefix(fn, "rt.AsStruct[") || strings.HasPrefix(fn, "rt.As[")) && strings.HasSuffix(fn, "]") {
		open := strings.IndexByte(fn, '[')
		return matchingClose(fn, open) == len(fn)-1
	}
	ident := fn
	if dot := strings.IndexByte(fn, '.'); dot >= 0 {
		pkg := fn[:dot]
		ident = fn[dot+1:]
		if !isSimpleGoIdent(pkg) || !strings.HasPrefix(ident, "As_") {
			return false
		}
		return isSimpleGoIdent(ident)
	}
	return strings.HasPrefix(ident, "as_") && isSimpleGoIdent(ident)
}

func isSimpleGoIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// isConcreteInferredType reports whether Go can unambiguously infer type
// parameter T = el from non-nil, non-untyped-int values coerced to el.
func (e *Emitter) isConcreteInferredType(el string) bool {
	if el == "" || el == Dyn || el == "rt.Void" || el == "any" || el == "error" {
		return false
	}
	if e.plan.unionOf(el) != nil || isClassInterface(el) || e.isTypeParamName(el) || e.plan.isBoundType(el) != nil {
		return false
	}
	return true
}

// newArrayCall emits rt.NewArray(items...) omitting [el] when Go can infer el.
func (e *Emitter) newArrayCall(el string, items []string) string {
	args := strings.Join(items, ", ")
	if len(items) > 0 && e.isConcreteInferredType(el) {
		hasTyped := false
		allSafe := true
		for _, it := range items {
			if el == "float64" && isBareIntLiteral(it) {
				allSafe = false
				break
			}
			if it != "nil" {
				hasTyped = true
			}
		}
		if hasTyped && allSafe {
			return "rt.NewArray(" + args + ")"
		}
	}
	return "rt.NewArray[" + el + "](" + args + ")"
}

// adoptPromise awaits a promise returned where a plain value is expected:
// an async function that returns a Promise resolves with its settlement.
func adoptPromise(v expr, ret string) expr {
	if hasPrefix(v.t, "*rt.Promise[") && !hasPrefix(ret, "*rt.Promise[") && ret != Dyn && ret != "" {
		if v.c == "nil" {
			return expr{c: "nil", t: "nil"}
		}
		return expr{c: "rt.Await(" + v.c + ")", t: v.t[len("*rt.Promise[") : len(v.t)-1]}
	}
	return v
}

// genericFuncRef is the declaration of the Go generic function that x, the
// value of identifier n, names uninstantiated, or nil.
func (e *Emitter) genericFuncRef(x expr, n *ast.Node) *ast.Node {
	if n == nil || !isGoIdent(x.c) {
		return nil
	}
	n = ast.SkipParentheses(n)
	if !ast.IsIdentifier(n) {
		return nil
	}
	s := e.c.GetSymbolAtLocation(n)
	if n.Parent != nil && ast.IsShorthandPropertyAssignment(n.Parent) {
		if vs := e.c.GetShorthandAssignmentValueSymbol(n.Parent); vs != nil {
			s = vs
		}
	}
	d := e.plan.declarationOf(s)
	if d == nil || !ast.IsFunctionDeclaration(d) {
		return nil
	}
	d = e.implOrDecl(d)
	if d.Body() == nil || !e.keepsGoGenerics(d) || e.plan.nameOf(d) != x.c {
		return nil
	}
	return d
}

// isConstNumExpr reports whether c is a Go numeric constant expression (such as
// "0", "42", "float64(1)"), which Go boxes statically without heap allocation.
func isConstNumExpr(c string) bool {
	if strings.HasPrefix(c, "float64(") && strings.HasSuffix(c, ")") {
		c = c[len("float64(") : len(c)-1]
	}
	if strings.HasPrefix(c, "-") {
		c = c[1:]
	}
	if len(c) == 0 || c[0] < '0' || c[0] > '9' {
		return false
	}
	for i := 1; i < len(c); i++ {
		ch := c[i]
		if (ch >= '0' && ch <= '9') || ch == '.' || ch == 'e' || ch == 'E' || ch == '+' || ch == '-' || ch == 'x' || ch == 'X' || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
			continue
		}
		return false
	}
	return true
}
