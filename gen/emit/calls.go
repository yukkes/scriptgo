package emit

import (
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

func (e *Emitter) libIdentifier(n *ast.Node) (string, bool) {
	if !ast.IsIdentifier(n) {
		return "", false
	}
	s := e.c.GetSymbolAtLocation(n)
	return n.Text(), e.isLib(s)
}

func (e *Emitter) call(n *ast.Node) expr {
	ce := n.AsCallExpression()
	if ce.QuestionDotToken != nil && !e.plainRoot[n] {
		e.fail(n, "optional call")
	}
	args := ce.Arguments.Nodes
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			e.fail(n, "spread argument")
		}
	}
	callee := ce.Expression
	for ast.IsParenthesizedExpression(callee) {
		callee = callee.Expression()
	}
	if ast.IsPropertyAccessExpression(callee) {
		if callee.AsPropertyAccessExpression().QuestionDotToken != nil && !e.plainRoot[callee] {
			e.fail(callee, "optional chaining")
		}
		if fn, ok := e.namespaceMember(callee); ok {
			sig := e.c.GetResolvedSignature(n)
			return expr{c: fn.c + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
		}
		if x, ok := e.builtinCall(callee, args, n); ok {
			return x
		}
		method := callee.Name().Text()
		object := callee.Expression()
		if ast.IsIdentifier(object) {
			if cls := e.plan.className(e.c.GetSymbolAtLocation(object)); cls != "" {
				sig := e.c.GetResolvedSignature(n)
				return expr{c: cls + "_" + GoName(method) + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
			}
		}
		if object.Kind == ast.KindSuperKeyword {
			// super.m() runs the base class's implementation.
			base := e.plan.base[enclosingClass(n)]
			if base == nil {
				e.fail(n, "super call outside a derived class")
			}
			sig := e.c.GetResolvedSignature(n)
			return expr{c: "this." + e.plan.nameOf(base) + "." + GoName(method) + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
		}
		if e.m.className(e.objectType(object)) != "" {
			obj := e.expr(object)
			sig := e.c.GetResolvedSignature(n)
			target := obj.c
			if object.Kind == ast.KindThisKeyword {
				target = e.virtualThis(callee.Name())
			}
			return expr{c: target + "." + GoName(method) + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
		}
		e.fail(n, "method call "+method+" on "+e.goTypeOf(object))
	}
	if ast.IsIdentifier(callee) {
		if name, lib := e.libIdentifier(callee); lib {
			return e.globalFunction(name, args, n)
		}
		target := e.expr(callee)
		if target.t == Dyn {
			e.fail(n, "call of a dynamic value")
		}
		sig := e.c.GetResolvedSignature(n)
		return expr{c: target.c + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
	}
	target := e.expr(callee)
	if hasPrefix(target.t, "func(") {
		sig := e.c.GetResolvedSignature(n)
		return expr{c: target.c + "(" + e.arguments(args, sig, n) + ")", t: e.goTypeOf(n)}
	}
	if target.t == Dyn {
		e.fail(n, "call of a dynamic value")
	}
	e.fail(n, "call of "+callee.Kind.String())
	return expr{}
}

func (e *Emitter) arguments(args []*ast.Node, sig *checker.Signature, n *ast.Node) string {
	if sig == nil {
		e.fail(n, "unresolved call")
	}
	var out []string
	params := sig.Parameters()
	for i, param := range params {
		decl := param.ValueDeclaration
		if decl == nil || !ast.IsParameterDeclaration(decl) {
			// A function value's type has no declarations to read defaults from.
			if len(args) != len(params) {
				e.fail(n, "call of a function value with omitted or extra arguments")
			}
			t := e.m.goType(e.c.GetTypeOfSymbol(param))
			if t == "" {
				t = Dyn
			}
			out = append(out, e.coerce(e.expr(args[i]), t, args[i]))
			continue
		}
		pd := decl.AsParameterDeclaration()
		t := e.paramType(decl)
		if pd.DotDotDotToken != nil {
			el := t[len("*rt.Array[") : len(t)-1]
			for _, a := range args[min(i, len(args)):] {
				out = append(out, e.coerce(e.expr(a), el, a))
			}
			return strings.Join(out, ", ")
		}
		if i < len(args) && !(pd.Initializer != nil && isUndefinedLiteral(args[i])) {
			out = append(out, e.coerce(e.expr(args[i]), t, args[i]))
			continue
		}
		switch {
		case pd.Initializer != nil:
			if !e.callerSafe(pd.Initializer) {
				e.fail(n, "omitted argument whose default reads the callee's scope")
			}
			out = append(out, e.coerce(e.expr(pd.Initializer), t, pd.Initializer))
		case pd.QuestionToken != nil:
			out = append(out, zeroOf(t))
		default:
			e.fail(n, "call with omitted arguments")
		}
	}
	if len(args) > len(params) {
		e.fail(n, "call with extra arguments")
	}
	return strings.Join(out, ", ")
}

func isUndefinedLiteral(n *ast.Node) bool {
	return ast.IsIdentifier(n) && n.Text() == "undefined"
}

// zeroOf is the Go value of undefined in a slot of type t.
func zeroOf(t string) string {
	if nilable(t) {
		return "nil"
	}
	return "rt.Undefined"
}

// callerSafe reports whether a parameter default can be evaluated at the call
// site with the same result as in the callee: it reads only literals, the
// program's top-level declarations and library values, never the callee's
// parameters, locals or this.
func (e *Emitter) callerSafe(n *ast.Node) bool {
	safe := true
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if !safe {
			return true
		}
		switch {
		case x.Kind == ast.KindThisKeyword || x.Kind == ast.KindSuperKeyword || ast.IsFunctionLike(x):
			safe = false
			return true
		case ast.IsIdentifier(x):
			if p := x.Parent; p != nil && ast.IsPropertyAccessExpression(p) && p.Name() == x {
				return false
			}
			if x.Text() == "undefined" || x.Text() == "NaN" || x.Text() == "Infinity" {
				return false
			}
			s := e.c.GetSymbolAtLocation(x)
			d := e.plan.declarationOf(s)
			if d == nil || (e.plan.nameOf(d) == "" && !e.isLib(s)) {
				safe = false
			}
			return false
		}
		x.ForEachChild(visit)
		return false
	}
	visit(n)
	return safe
}

func (e *Emitter) callback(arg *ast.Node, arity int) string {
	if ast.IsArrowFunction(arg) || ast.IsFunctionExpression(arg) {
		return e.functionLiteral(arg, arity).c
	}
	e.fail(arg, "callback that is not a function literal")
	return ""
}

func (e *Emitter) globalFunction(name string, args []*ast.Node, n *ast.Node) expr {
	a := func(i int) expr { return e.expr(args[i]) }
	switch name {
	case "String":
		return expr{c: e.toStringCode(a(0)), t: "string"}
	case "Number":
		return expr{c: e.coerce(a(0), "float64", args[0]), t: "float64"}
	case "Boolean":
		return expr{c: e.truthy(a(0), args[0]), t: "bool"}
	case "parseInt":
		radix := "10"
		if len(args) > 1 {
			radix = e.coerce(a(1), "float64", args[1])
		}
		return expr{c: "rt.ParseInt(" + e.coerce(a(0), "string", args[0]) + ", " + radix + ")", t: "float64"}
	case "parseFloat":
		return expr{c: "rt.StringToNumber(" + e.coerce(a(0), "string", args[0]) + ")", t: "float64"}
	case "isNaN":
		e.use("math")
		return expr{c: "math.IsNaN(" + e.coerce(a(0), "float64", args[0]) + ")", t: "bool"}
	}
	e.fail(n, "global function "+name)
	return expr{}
}

func (e *Emitter) builtinCall(callee *ast.Node, args []*ast.Node, n *ast.Node) (expr, bool) {
	method := callee.Name().Text()
	object := callee.Expression()
	numArg := func(i int) string { return e.coerce(e.expr(args[i]), "float64", args[i]) }
	strArg := func(i int) string { return e.coerce(e.expr(args[i]), "string", args[i]) }
	numArgs := func(from int) []string {
		var out []string
		for i := from; i < len(args); i++ {
			out = append(out, numArg(i))
		}
		return out
	}
	if name, lib := e.libIdentifier(object); lib {
		switch name {
		case "console":
			f := map[string]string{"log": "rt.Log", "info": "rt.Log", "error": "rt.ErrorLog", "warn": "rt.ErrorLog"}[method]
			if f == "" {
				e.fail(n, "console."+method)
			}
			var parts []string
			for _, a := range args {
				parts = append(parts, e.expr(a).c)
			}
			return expr{c: f + "(" + strings.Join(parts, ", ") + ")"}, true
		case "Math":
			unary := map[string]string{"floor": "math.Floor", "ceil": "math.Ceil", "abs": "math.Abs", "sqrt": "math.Sqrt",
				"trunc": "math.Trunc", "log": "math.Log", "exp": "math.Exp", "sin": "math.Sin", "cos": "math.Cos",
				"log2": "math.Log2", "log10": "math.Log10", "cbrt": "math.Cbrt"}
			switch {
			case unary[method] != "":
				e.use("math")
				return expr{c: unary[method] + "(" + numArg(0) + ")", t: "float64"}, true
			case method == "round":
				return expr{c: "rt.MathRound(" + numArg(0) + ")", t: "float64"}, true
			case method == "pow":
				e.use("math")
				return expr{c: "math.Pow(" + numArg(0) + ", " + numArg(1) + ")", t: "float64"}, true
			case method == "max" || method == "min":
				f := map[string]string{"max": "rt.MathMax", "min": "rt.MathMin"}[method]
				return expr{c: f + "(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
			}
			e.fail(n, "Math."+method)
		case "Number":
			if method == "isInteger" {
				return expr{c: "rt.IsInteger(" + numArg(0) + ")", t: "bool"}, true
			}
		case "Object":
			if (method == "keys" || method == "values") && len(args) == 1 {
				if r := e.expr(args[0]); hasPrefix(r.t, "*rt.Record[") {
					if method == "keys" {
						return expr{c: r.c + ".Keys()", t: "*rt.Array[string]"}, true
					}
					return expr{c: r.c + ".Values()", t: "*rt.Array[" + r.t[len("*rt.Record["):len(r.t)-1] + "]"}, true
				}
			}
			e.fail(n, "Object."+method)
		}
	}
	objType := e.objectType(object)
	if e.m.isString(objType) {
		s := e.coerce(e.expr(object), "string", object)
		call := func(f, t string, extra ...string) (expr, bool) {
			return expr{c: f + "(" + strings.Join(append([]string{s}, extra...), ", ") + ")", t: t}, true
		}
		switch method {
		case "toUpperCase":
			e.use("strings")
			return call("strings.ToUpper", "string")
		case "toLowerCase":
			e.use("strings")
			return call("strings.ToLower", "string")
		case "trim":
			return call("rt.StrTrim", "string")
		case "includes":
			e.use("strings")
			return call("strings.Contains", "bool", strArg(0))
		case "startsWith":
			e.use("strings")
			return call("strings.HasPrefix", "bool", strArg(0))
		case "endsWith":
			e.use("strings")
			return call("strings.HasSuffix", "bool", strArg(0))
		case "indexOf":
			return call("rt.StrIndexOf", "float64", strArg(0))
		case "slice":
			return call("rt.StrSlice", "string", numArgs(0)...)
		case "substring":
			return call("rt.StrSubstring", "string", numArgs(0)...)
		case "charAt":
			return call("rt.StrCharAt", "string", numArg(0))
		case "charCodeAt":
			return call("rt.StrCharCodeAt", "float64", numArg(0))
		case "repeat":
			return call("rt.StrRepeat", "string", numArg(0))
		case "padStart", "padEnd":
			extra := []string{numArg(0)}
			if len(args) > 1 {
				extra = append(extra, strArg(1))
			}
			return call(map[string]string{"padStart": "rt.StrPadStart", "padEnd": "rt.StrPadEnd"}[method], "string", extra...)
		case "split":
			if len(args) > 0 && e.isRegExp(args[0]) && len(args) == 1 {
				return call("rt.StrSplitRe", "*rt.Array[string]", e.expr(args[0]).c)
			}
			if len(args) == 0 || !e.m.isString(e.typeOf(args[0])) {
				e.fail(n, "split without a string separator")
			}
			return call("rt.StrSplit", "*rt.Array[string]", strArg(0))
		case "match":
			if len(args) != 1 || !e.isRegExp(args[0]) {
				e.fail(n, "match without a RegExp")
			}
			return call("rt.StrMatch", Dyn, e.expr(args[0]).c)
		case "search":
			if len(args) != 1 || !e.isRegExp(args[0]) {
				e.fail(n, "search without a RegExp")
			}
			return call("rt.StrSearch", "float64", e.expr(args[0]).c)
		case "replace", "replaceAll":
			if len(args) == 2 && e.isRegExp(args[0]) {
				re := e.expr(args[0]).c
				if e.m.isString(e.typeOf(args[1])) {
					return call("rt.StrReplaceRe", "string", re, strArg(1))
				}
				return call("rt.StrReplaceReFunc", "string", re, e.replacer(args[1]))
			}
			if len(args) != 2 || !e.m.isString(e.typeOf(args[0])) || !e.m.isString(e.typeOf(args[1])) {
				e.fail(n, "replace with a string pattern and a function")
			}
			e.use("strings")
			if method == "replace" {
				return call("strings.Replace", "string", strArg(0), strArg(1), "1")
			}
			return call("strings.ReplaceAll", "string", strArg(0), strArg(1))
		case "toString":
			return expr{c: s, t: "string"}, true
		}
		e.fail(n, "string method "+method)
	}
	if e.m.goType(objType) == "*rt.RegExp" {
		re := e.expr(object).c
		switch method {
		case "test":
			return expr{c: re + ".Test(" + strArg(0) + ")", t: "bool"}, true
		case "exec":
			return expr{c: re + ".Exec(" + strArg(0) + ")", t: Dyn}, true
		}
		e.fail(n, "RegExp method "+method)
	}
	if e.m.isNumber(objType) && method == "toString" && len(args) == 0 {
		return expr{c: "rt.NumberToString(" + e.coerce(e.expr(object), "float64", object) + ")", t: "string"}, true
	}
	if el := e.m.arrayElement(objType); el != nil {
		arr := e.expr(object).c
		elem := e.m.goType(el)
		result := e.goTypeOf(n)
		switch method {
		case "push":
			var vs []string
			for _, a := range args {
				vs = append(vs, e.coerce(e.expr(a), elem, a))
			}
			return expr{c: arr + ".Push(" + strings.Join(vs, ", ") + ")", t: "float64"}, true
		case "pop":
			return expr{c: arr + ".Pop()", t: elem}, true
		case "join":
			sep := ""
			if len(args) > 0 {
				sep = strArg(0)
			}
			return expr{c: arr + ".Join(" + sep + ")", t: "string"}, true
		case "indexOf":
			return expr{c: arr + ".IndexOf(" + e.coerce(e.expr(args[0]), elem, args[0]) + ")", t: "float64"}, true
		case "includes":
			return expr{c: arr + ".Includes(" + e.coerce(e.expr(args[0]), elem, args[0]) + ")", t: "bool"}, true
		case "slice":
			return expr{c: arr + ".Slice(" + strings.Join(numArgs(0), ", ") + ")", t: result}, true
		case "map":
			out := result[len("*rt.Array[") : len(result)-1]
			return expr{c: "rt.Map[" + elem + ", " + out + "](" + arr + ", " + e.callback(args[0], 2) + ")", t: result}, true
		case "filter":
			return expr{c: arr + ".Filter(" + e.callback(args[0], 2) + ")", t: result}, true
		case "forEach":
			return expr{c: arr + ".ForEach(" + e.callback(args[0], 2) + ")"}, true
		case "some":
			return expr{c: arr + ".Some(" + e.callback(args[0], 2) + ")", t: "bool"}, true
		case "every":
			return expr{c: arr + ".Every(" + e.callback(args[0], 2) + ")", t: "bool"}, true
		case "reduce":
			if len(args) < 2 {
				e.fail(n, "reduce without an initial value")
			}
			acc := e.goTypeOf(n)
			return expr{c: "rt.Reduce[" + elem + ", " + acc + "](" + arr + ", " + e.callback(args[0], 3) + ", " + e.coerce(e.expr(args[1]), acc, args[1]) + ")", t: acc}, true
		}
		e.fail(n, "array method "+method)
	}
	if et := e.m.setElement(objType); et != nil {
		set := e.expr(object).c
		el := e.m.goType(et)
		value := func() string { return e.coerce(e.expr(args[0]), el, args[0]) }
		switch method {
		case "add":
			return expr{c: set + ".Add(" + value() + ")", t: e.goTypeOf(n)}, true
		case "has":
			return expr{c: set + ".Has(" + value() + ")", t: "bool"}, true
		case "delete":
			return expr{c: set + ".Delete(" + value() + ")", t: "bool"}, true
		case "clear":
			return expr{c: set + ".Clear()"}, true
		}
		e.fail(n, "Set method "+method)
	}
	if kt, vt := e.m.mapTypes(objType); kt != nil {
		m := e.expr(object).c
		k, v := e.m.goType(kt), e.m.goType(vt)
		key := func() string { return e.coerce(e.expr(args[0]), k, args[0]) }
		switch method {
		case "get":
			if !nilable(v) && v != Dyn {
				e.fail(n, "Map.get of a primitive value")
			}
			return expr{c: m + ".Get(" + key() + ")", t: v}, true
		case "set":
			return expr{c: m + ".Set(" + key() + ", " + e.coerce(e.expr(args[1]), v, args[1]) + ")", t: e.goTypeOf(n)}, true
		case "has":
			return expr{c: m + ".Has(" + key() + ")", t: "bool"}, true
		case "delete":
			return expr{c: m + ".Delete(" + key() + ")", t: "bool"}, true
		case "clear":
			return expr{c: m + ".Clear()"}, true
		}
		e.fail(n, "Map method "+method)
	}
	return expr{}, false
}

func (e *Emitter) newExpression(n *ast.Node) expr {
	ne := n.AsNewExpression()
	var args []*ast.Node
	if ne.Arguments != nil {
		args = ne.Arguments.Nodes
	}
	if !ast.IsIdentifier(ne.Expression) {
		e.fail(n, "new of an expression")
	}
	name, lib := e.libIdentifier(ne.Expression)
	if lib {
		switch name {
		case "Error", "TypeError":
			msg := `""`
			if len(args) > 0 {
				msg = e.coerce(e.expr(args[0]), "string", args[0])
			}
			return expr{c: map[string]string{"Error": "rt.NewError", "TypeError": "rt.NewTypeError"}[name] + "(" + msg + ")", t: "*rt.Error"}
		case "RegExp":
			if len(args) == 0 || len(args) > 2 || e.isRegExp(args[0]) {
				e.fail(n, "new RegExp of this form")
			}
			parts := []string{e.coerce(e.expr(args[0]), "string", args[0])}
			if len(args) == 2 {
				parts = append(parts, e.coerce(e.expr(args[1]), "string", args[1]))
			}
			return expr{c: "rt.NewRegExp(" + strings.Join(parts, ", ") + ")", t: "*rt.RegExp"}
		case "Set":
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.OrderedSet[") {
					t = ctx
				}
			}
			if !hasPrefix(t, "*rt.OrderedSet[") {
				e.fail(n, "new Set of type "+t)
			}
			el := t[len("*rt.OrderedSet[") : len(t)-1]
			if len(args) == 0 {
				return expr{c: "rt.NewSet[" + el + "]()", t: t}
			}
			src := e.expr(args[0])
			if !hasPrefix(src.t, "*rt.Array[") {
				e.fail(n, "new Set from "+src.t)
			}
			return expr{c: "rt.NewSet[" + el + "](" + src.c + ".Items...)", t: t}
		case "Map":
			if len(args) > 0 {
				e.fail(n, "new Map with entries")
			}
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				t = e.contextualGoType(n)
			}
			if !hasPrefix(t, "*rt.OrderedMap[") {
				e.fail(n, "new Map of type "+t)
			}
			return expr{c: "rt.NewMap[" + t[len("*rt.OrderedMap["):len(t)-1] + "]()", t: t}
		}
		e.fail(n, "new "+name)
	}
	cls := e.plan.className(e.c.GetSymbolAtLocation(ne.Expression))
	if cls == "" {
		e.fail(n, "new of "+name)
	}
	sig := e.c.GetResolvedSignature(n)
	t := e.goTypeOf(n)
	typeArgs := ""
	if i := strings.Index(t, "["); i >= 0 {
		typeArgs = t[i:]
	}
	return expr{c: "New" + cls + typeArgs + "(" + e.arguments(args, sig, n) + ")", t: t}
}

// namespaceMember resolves ns.name where ns is `import * as ns` of a program
// module: the member is that module's top-level declaration.
func (e *Emitter) namespaceMember(n *ast.Node) (expr, bool) {
	object := n.Expression()
	if !ast.IsIdentifier(object) {
		return expr{}, false
	}
	d := e.plan.declarationOf(e.c.GetSymbolAtLocation(object))
	if d == nil || !ast.IsSourceFile(d) {
		return expr{}, false
	}
	member := e.plan.declarationOf(e.c.GetSymbolAtLocation(n.Name()))
	name := e.plan.nameOf(member)
	if name == "" {
		e.fail(n, "namespace member that is not a top-level declaration")
	}
	t := e.goTypeOf(n)
	if member != nil && ast.IsVariableDeclaration(member) {
		t = e.declaredType(member)
	}
	return expr{c: name, t: t}, true
}

func (e *Emitter) propertyAccess(n *ast.Node) expr {
	pa := n.AsPropertyAccessExpression()
	if pa.QuestionDotToken != nil && !e.plainRoot[n] {
		e.fail(n, "optional chaining")
	}
	if x, ok := e.namespaceMember(n); ok {
		return x
	}
	name := n.Name().Text()
	object := pa.Expression
	if id, lib := e.libIdentifier(object); lib && id == "Math" {
		c := map[string]string{"PI": "math.Pi", "E": "math.E"}[name]
		if c == "" {
			e.fail(n, "Math."+name)
		}
		e.use("math")
		return expr{c: c, t: "float64"}
	}
	if ast.IsIdentifier(object) {
		if s := e.c.GetSymbolAtLocation(object); s != nil && s.Flags&ast.SymbolFlagsClass != 0 && !e.isLib(s) {
			e.fail(n, "static property")
		}
	}
	objType := e.objectType(object)
	obj := e.expr(object)
	switch {
	case name == "length" && (e.m.isString(objType) || obj.t == "string"):
		return expr{c: "rt.StrLen(" + e.coerce(obj, "string", object) + ")", t: "float64"}
	case name == "length" && hasPrefix(obj.t, "*rt.Array["):
		return expr{c: obj.c + ".Length()", t: "float64"}
	case name == "size" && (hasPrefix(obj.t, "*rt.OrderedMap[") || hasPrefix(obj.t, "*rt.OrderedSet[")):
		return expr{c: obj.c + ".Size()", t: "float64"}
	case obj.t == "*rt.RegExp" && (name == "lastIndex" || name == "source" || name == "flags"):
		t := map[string]string{"lastIndex": "float64", "source": "string", "flags": "string"}[name]
		return expr{c: obj.c + "." + map[string]string{"lastIndex": "LastIndex", "source": "Source", "flags": "Flags"}[name], t: t}
	case obj.t == "*rt.Error" && (name == "message" || name == "name"):
		return expr{c: obj.c + "." + map[string]string{"message": "Message", "name": "Name"}[name], t: "string"}
	case isClassPointer(obj.t) || isClassInterface(obj.t):
		s := e.c.GetSymbolAtLocation(n.Name())
		if s != nil && s.Flags&ast.SymbolFlagsGetAccessor != 0 {
			target := obj.c
			if object.Kind == ast.KindThisKeyword {
				target = e.virtualThis(n.Name())
			}
			return expr{c: target + ".get_" + name + "()", t: e.goTypeOf(n)}
		}
		if s != nil && s.Flags&ast.SymbolFlagsMethod != 0 {
			e.fail(n, "method used as a value")
		}
		t := e.goTypeOf(n)
		if s != nil && s.ValueDeclaration != nil && (ast.IsPropertyDeclaration(s.ValueDeclaration) || ast.IsParameterDeclaration(s.ValueDeclaration)) {
			t = e.m.goType(e.c.GetTypeAtLocation(s.ValueDeclaration.Name()))
		}
		if t == "" {
			t = Dyn
		}
		if isClassInterface(obj.t) {
			// A field is read through the declaring class's struct.
			return expr{c: obj.c + ".as" + e.plan.nameOf(e.declaringClass(s)) + "()." + GoName(name), t: t}
		}
		return expr{c: obj.c + "." + GoName(name), t: t}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + strconv.Quote(name) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn:
		return expr{c: "rt.GetProp(" + obj.c + ", \"" + name + "\")", t: Dyn}
	}
	e.fail(n, "property "+name+" of "+obj.t)
	return expr{}
}

func (e *Emitter) elementAccess(n *ast.Node) expr {
	ea := n.AsElementAccessExpression()
	if ea.QuestionDotToken != nil && !e.plainRoot[n] {
		e.fail(n, "optional chaining")
	}
	obj := e.expr(ea.Expression)
	arg := ea.ArgumentExpression
	switch {
	case hasPrefix(obj.t, "*rt.Array[") && e.inChain[n]:
		// The end of an optional chain yields undefined past the array's end.
		return expr{c: "rt.ArrayElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Array["):
		return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: obj.t[len("*rt.Array[") : len(obj.t)-1]}
	case e.m.isString(e.objectType(ea.Expression)):
		return expr{c: "rt.StrCharAt(" + e.coerce(obj, "string", ea.Expression) + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: "string"}
	case hasPrefix(obj.t, "*rt.Record[") && e.inChain[n]:
		return expr{c: obj.c + ".Elem(" + e.coerce(e.expr(arg), "string", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + e.coerce(e.expr(arg), "string", arg) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn && ast.IsStringLiteral(arg):
		return expr{c: "rt.GetProp(" + obj.c + ", \"" + arg.Text() + "\")", t: Dyn}
	case obj.t == Dyn && e.m.isNumber(e.typeOf(arg)):
		return expr{c: "rt.GetIndex(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
	}
	e.fail(n, "element access on "+obj.t)
	return expr{}
}

func (e *Emitter) isRegExp(n *ast.Node) bool { return e.m.goType(e.typeOf(n)) == "*rt.RegExp" }

// replacer adapts a replace callback to rt.StrReplaceReFunc: JavaScript
// passes the match, each group, the offset and the input positionally, so
// callback parameter i takes rt.ReplaceArg(..., i).
func (e *Emitter) replacer(cb *ast.Node) string {
	if !ast.IsArrowFunction(cb) && !ast.IsFunctionExpression(cb) {
		e.fail(cb, "replace callback that is not a function literal")
	}
	fn := e.functionLiteral(cb, -1)
	sig := e.signature(cb)
	var args []string
	for i, t := range sig.types {
		a := expr{c: "rt.ReplaceArg(groups, offset, input, " + strconv.Itoa(i) + ")", t: Dyn}
		args = append(args, e.coerce(a, t, cb))
	}
	call := "(" + fn.c + ")(" + strings.Join(args, ", ") + ")"
	if sig.ret != "string" {
		call = "rt.ToString(" + call + ")"
	}
	return "func(groups []rt.Value, offset float64, input string) string { return " + call + " }"
}

// virtualThis is the receiver for a method or accessor called on this: in a
// class hierarchy the call goes through self, the most derived object, so an
// override in a subclass runs.
func (e *Emitter) virtualThis(member *ast.Node) string {
	cls := enclosingClass(member)
	if cls == nil || !e.plan.inHierarchy(cls) {
		return "this"
	}
	decl := e.declaringClass(e.c.GetSymbolAtLocation(member))
	if decl == nil || e.plan.base[decl] == nil {
		return "this.self"
	}
	return "this.self.(" + e.plan.nameOf(decl) + "Like)"
}

func enclosingClass(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if ast.IsClassDeclaration(p) {
			return p
		}
	}
	return nil
}
