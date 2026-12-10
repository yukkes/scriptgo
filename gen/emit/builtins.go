package emit

import (
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

func (e *Emitter) globalFunction(name string, args []*ast.Node, n *ast.Node) expr {
	a := func(i int) expr { return e.expr(args[i]) }
	if e.plan.spiedGlobal("globalThis", name) && !e.inGlobalSpy {
		// A global function replaced on globalThis (vi.spyOn(globalThis,
		// "setTimeout")): the replacement when there is one, else the built-in.
		e.inGlobalSpy = true
		impl := e.globalFunction(name, args, n)
		e.inGlobalSpy = false
		t := impl.t
		call := "rt.CallDynamic(_f"
		for _, x := range args {
			call += ", " + e.coerce(e.expr(x), Dyn, x)
		}
		call += ")"
		if t == "" {
			return expr{c: "func() { if _f := rt.GlobalOverride(" + strconv.Quote("globalThis."+name) + "); _f != nil { " + call + "; return }; " + impl.c + " }()"}
		}
		return expr{c: "func() " + t + " { if _f := rt.GlobalOverride(" + strconv.Quote("globalThis."+name) + "); _f != nil { return " +
			e.coerce(expr{c: call, t: Dyn}, t, n) + " }; return " + impl.c + " }()", t: t}
	}
	switch name {
	case "String":
		if len(args) == 0 {
			return expr{c: `""`, t: "string"}
		}
		return expr{c: e.toStringCode(a(0)), t: "string"}
	case "Number":
		if len(args) == 0 {
			return expr{c: "0.0", t: "float64"}
		}
		v := a(0)
		if v.t == "string" {
			return expr{c: "rt.StringToNumber(" + v.c + ")", t: "float64"}
		}
		if inner, ok := isOptType(v.t); ok {
			if inner == "string" {
				return expr{c: "rt.ToNumber(" + v.c + ".ToValue())", t: "float64"}
			}
			if inner == "float64" || inner == "bool" {
				return expr{c: "rt.ToNumber(" + v.c + ".ToValue())", t: "float64"}
			}
		}
		if v.t == "bool" || v.t == Dyn {
			return expr{c: "rt.ToNumber(" + v.c + ")", t: "float64"}
		}
		return expr{c: e.coerce(v, "float64", args[0]), t: "float64"}
	case "Boolean":
		if len(args) == 0 {
			return expr{c: "false", t: "bool"}
		}
		return expr{c: e.condition(args[0]), t: "bool"}
	case "parseInt":
		radix := "0"
		if len(args) > 1 {
			radix = e.coerce(a(1), "float64", args[1])
		}
		return expr{c: "rt.ParseInt(" + e.coerce(a(0), "string", args[0]) + ", " + radix + ")", t: "float64"}
	case "parseFloat":
		return expr{c: "rt.ParseFloat(" + e.coerce(a(0), "string", args[0]) + ")", t: "float64"}
	case "isNaN":
		e.use("math")
		return expr{c: "math.IsNaN(" + e.coerce(a(0), "float64", args[0]) + ")", t: "bool"}
	case "isFinite":
		return expr{c: "rt.IsFinite(" + e.coerce(a(0), "float64", args[0]) + ")", t: "bool"}
	case "Symbol":
		if len(args) == 0 {
			return expr{c: "rt.NewSymbol()", t: Dyn}
		}
		return expr{c: "rt.NewSymbol(" + e.toStringCode(a(0)) + ")", t: Dyn}
	case "structuredClone":
		v := a(0)
		return expr{c: "rt.StructuredClone(" + v.c + ")", t: v.t}
	case "queueMicrotask":
		return expr{c: "rt.QueueMicrotask(" + e.callback(args[0], nil, "") + ")"}
	case "setTimeout":
		fn := e.callback(args[0], nil, "")
		if len(args) > 1 {
			return expr{c: "rt.SetTimeout(" + fn + ", " + e.coerce(a(1), "float64", args[1]) + ")", t: "float64"}
		}
		return expr{c: "rt.SetTimeout(" + fn + ")", t: "float64"}
	case "clearTimeout":
		return expr{c: "rt.ClearTimeout(" + e.coerce(a(0), "float64", args[0]) + ")"}
	case "setInterval":
		fn := e.callback(args[0], nil, "")
		if len(args) > 1 {
			return expr{c: "rt.SetInterval(" + fn + ", " + e.coerce(a(1), "float64", args[1]) + ")", t: "float64"}
		}
		return expr{c: "rt.SetInterval(" + fn + ")", t: "float64"}
	case "clearInterval":
		return expr{c: "rt.ClearInterval(" + e.coerce(a(0), "float64", args[0]) + ")"}
	case "setImmediate":
		return expr{c: "rt.SetImmediate(" + e.callback(args[0], nil, "") + ")", t: "float64"}
	case "clearImmediate":
		return expr{c: "rt.ClearImmediate(" + e.coerce(a(0), "float64", args[0]) + ")"}
	case "fetch":
		e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
		if in := a(0); in.t != "string" {
			init := ""
			if len(args) > 1 {
				init = ", " + e.coerce(a(1), Dyn, args[1])
			}
			return expr{c: "node_fetch.FetchAny(" + e.coerce(in, Dyn, args[0]) + init + ")", t: "*rt.Promise[*node_fetch.Response]"}
		}
		urlStr := e.coerce(a(0), "string", args[0])
		if len(args) > 1 {
			return expr{c: "node_fetch.Fetch(" + urlStr + ", " + e.coerce(a(1), Dyn, args[1]) + ")", t: "*rt.Promise[*node_fetch.Response]"}
		}
		return expr{c: "node_fetch.Fetch(" + urlStr + ")", t: "*rt.Promise[*node_fetch.Response]"}
	case "BigInt":
		return expr{c: "rt.BigIntFrom(" + e.coerce(a(0), Dyn, args[0]) + ")", t: "*rt.BigInt"}
	case "atob":
		return expr{c: "rt.Atob(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "btoa":
		return expr{c: "rt.Btoa(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "decodeURIComponent":
		return expr{c: "rt.DecodeURIComponent(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "encodeURIComponent":
		return expr{c: "rt.EncodeURIComponent(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "decodeURI":
		return expr{c: "rt.DecodeURI(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "encodeURI":
		return expr{c: "rt.EncodeURI(" + e.coerce(a(0), "string", args[0]) + ")", t: "string"}
	case "Array":
		t := e.goTypeOf(n)
		el := Dyn
		if hasPrefix(t, "*rt.Array[") {
			el = t[len("*rt.Array[") : len(t)-1]
		}
		if len(args) == 0 {
			return expr{c: "rt.NewArray[" + el + "]()", t: "*rt.Array[" + el + "]"}
		}
		if len(args) == 1 && e.m.isNumber(e.typeOf(args[0])) {
			return expr{c: "rt.ArrayWithLen[" + el + "](" + e.coerce(a(0), "float64", args[0]) + ")", t: "*rt.Array[" + el + "]"}
		}
		var items []string
		for _, arg := range args {
			items = append(items, e.coerce(e.expr(arg), el, arg))
		}
		return expr{c: e.newArrayCall(el, items), t: "*rt.Array[" + el + "]"}
	case "require":
		e.useAlias("node_module", "scriptgo/rt/node/module")
		if len(args) == 1 && ast.IsStringLiteral(args[0]) {
			// require("fs"): link the built-in's package so require finds it.
			if spec := e.plan.lookupBinding(args[0].Text()); spec != nil {
				e.link(spec.Package)
			}
		}
		return expr{c: "node_module.CreateRequire(\"\").Call(" + e.coerce(a(0), "string", args[0]) + ")", t: Dyn}
	case "Object":
		if len(args) == 0 {
			return expr{c: "rt.Value(rt.NewObject())", t: Dyn}
		}
		return expr{c: "rt.ToObject(" + e.coerce(a(0), Dyn, args[0]) + ")", t: Dyn}
	}
	e.fail(n, "global function "+name)
	return expr{}
}

func (e *Emitter) numArg(n *ast.Node) string { return e.coerce(e.expr(n), "float64", n) }
func (e *Emitter) strArg(n *ast.Node) string { return e.coerce(e.expr(n), "string", n) }

func (e *Emitter) numArgs(args []*ast.Node) []string {
	var out []string
	for _, a := range args {
		out = append(out, e.numArg(a))
	}
	return out
}

func (e *Emitter) generatorMethodCall(recv, elem string, isAsync bool, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	var callExpr string
	switch method {
	case "next":
		callExpr = recv + ".Next()"
	case "return":
		callExpr = recv + ".Return(" + e.variadicArgs(args, Dyn, n) + ")"
	case "throw":
		callExpr = recv + ".Throw(" + e.variadicArgs(args, Dyn, n) + ")"
	default:
		return expr{}, false
	}
	if isAsync {
		return expr{c: callExpr, t: "*rt.Promise[*rt.GenResult[" + elem + "]]"}, true
	}
	return expr{c: callExpr, t: "*rt.GenResult[" + elem + "]"}, true
}

func (e *Emitter) builtinCall(callee *ast.Node, args []*ast.Node, n *ast.Node) (expr, bool) {
	method := callee.Name().Text()
	object := callee.Expression()
	if name, lib := e.libIdentifier(object); lib {
		if res, ok := e.builtinLibCall(name, method, callee, args, n); ok {
			return res, true
		}
	}
	if object.Kind == ast.KindSuperKeyword {
		return expr{}, false
	}
	objType := e.objectType(object)
	objGoT := e.m.goType(objType)
	if e.m.isString(objType) || objGoT == "string" || objGoT == "rt.Opt[string]" {
		return e.builtinStringCall(object, method, args, n)
	}
	if el, isAsync := e.m.generatorElement(objType); el != nil && (method == "next" || method == "return" || method == "throw") {
		inner := e.m.goType(el)
		if inner == "" {
			inner = Dyn
		}
		return e.generatorMethodCall(e.exprAs(object, objGoT), inner, isAsync, method, args, n)
	}
	switch objGoT {
	case "*node_fetch.Response":
		r := e.exprAs(object, objGoT)
		switch method {
		case "text":
			return expr{c: r + ".Text()", t: "*rt.Promise[string]"}, true
		case "json":
			return expr{c: r + ".Json()", t: "*rt.Promise[rt.Value]"}, true
		case "bytes":
			return expr{c: r + ".Bytes()", t: "*rt.Promise[*rt.Bytes]"}, true
		}
	case "*node_fetch.Headers":
		h := e.exprAs(object, objGoT)
		switch method {
		case "get":
			return expr{c: h + ".Get(" + e.strArg(args[0]) + ")", t: Dyn}, true
		case "has":
			return expr{c: h + ".Has(" + e.strArg(args[0]) + ")", t: "bool"}, true
		case "set":
			return expr{c: h + ".Set(" + e.strArg(args[0]) + ", " + e.strArg(args[1]) + ")"}, true
		case "append":
			return expr{c: h + ".Append(" + e.strArg(args[0]) + ", " + e.strArg(args[1]) + ")"}, true
		case "delete":
			return expr{c: h + ".Delete(" + e.strArg(args[0]) + ")"}, true
		case "entries":
			return expr{c: h + ".Entries()", t: "*rt.Iter[*rt.Array[string]]"}, true
		}
	case "*rt.Bytes":
		return e.builtinBytesCall(object, method, args, n)
	case "*rt.TextEncoder":
		if method == "encode" {
			s := `""`
			if len(args) > 0 {
				s = e.strArg(args[0])
			}
			return expr{c: e.exprAs(object, objGoT) + ".Encode(" + s + ")", t: "*rt.Bytes"}, true
		}
	case "*rt.TextDecoder":
		if method == "decode" {
			if len(args) == 0 {
				return expr{c: `""`, t: "string"}, true
			}
			parts := []string{e.coerce(e.expr(args[0]), "*rt.Bytes", args[0])}
			if len(args) > 1 {
				parts = append(parts, e.coerce(e.expr(args[1]), Dyn, args[1]))
			}
			return expr{c: e.exprAs(object, objGoT) + ".Decode(" + strings.Join(parts, ", ") + ")", t: "string"}, true
		}
	case "*rt.AbortController":
		if method == "abort" {
			if len(args) > 0 {
				return expr{c: e.exprAs(object, objGoT) + ".Abort(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")"}, true
			}
			return expr{c: e.exprAs(object, objGoT) + ".Abort()"}, true
		}
	case "*rt.AbortSignal":
		sigObj := e.exprAs(object, objGoT)
		switch method {
		case "throwIfAborted":
			return expr{c: sigObj + ".ThrowIfAborted()"}, true
		case "addEventListener":
			return expr{c: sigObj + ".AddEventListener(" + e.strArg(args[0]) + ", " + e.callback(args[1], nil, "") + ")"}, true
		case "removeEventListener":
			return expr{c: sigObj + ".RemoveEventListener(" + e.strArg(args[0]) + ", " + e.callback(args[1], nil, "") + ")"}, true
		}
	case "*rt.Segmenter":
		if method == "segment" {
			return expr{c: e.exprAs(object, objGoT) + ".Segment(" + e.strArg(args[0]) + ")", t: "*rt.Segments"}, true
		}
	case "*rt.Segments":
		if method == "containing" {
			idx := "0.0"
			if len(args) > 0 {
				idx = e.numArg(args[0])
			}
			return expr{c: e.exprAs(object, objGoT) + ".Containing(" + idx + ")", t: "*rt.SegmentData"}, true
		}
	case "*rt.RegExp":
		re := e.coerce(e.expr(object), "*rt.RegExp", object)
		switch method {
		case "test":
			return expr{c: re + ".Test(" + e.strArg(args[0]) + ")", t: "bool"}, true
		case "exec":
			return expr{c: re + ".Exec(" + e.strArg(args[0]) + ")", t: Dyn}, true
		}
		e.fail(n, "RegExp method "+method)
	case "*rt.Date":
		return e.builtinDateCall(object, objGoT, method, args, n)
	}
	if pe := e.m.promiseElement(objType); pe != nil {
		return e.builtinPromiseCall(object, pe, method, args, n)
	}
	if hasPrefix(objGoT, "*rt.WeakRef[") && method == "deref" {
		el := objGoT[len("*rt.WeakRef[") : len(objGoT)-1]
		return expr{c: e.exprAs(object, objGoT) + ".Deref()", t: el}, true
	}
	if e.m.isNumber(objType) {
		if res, ok := e.builtinNumberCall(object, method, args, n); ok {
			return res, true
		}
	}
	arrGoT := objGoT
	if !hasPrefix(arrGoT, "*rt.Array[") && e.m.arrayLikeMethod(objType, method) {
		// An interface extending Array (NodeArray<T>), or a union of
		// array types, held as an array: its Go type is the variable's.
		if t := e.goTypeOf(object); hasPrefix(t, "*rt.Array[") {
			arrGoT = t
		} else if isPureReference(object) {
			// A narrowed variable (readonly T[] & NodeArray<T>) keeps its
			// declared Go type.
			if t := e.expr(object).t; hasPrefix(t, "*rt.Array[") {
				arrGoT = t
			}
		}
	}
	if hasPrefix(arrGoT, "*rt.Array[") {
		return e.builtinArrayCall(object, arrGoT, method, args, n)
	}
	if et := e.m.setElement(objType); et != nil {
		return e.builtinSetCall(object, objGoT, et, method, args, n)
	}
	if kt, vt := e.m.mapTypes(objType); kt != nil {
		return e.builtinMapCall(object, objGoT, kt, vt, method, args, n)
	}
	return expr{}, false
}

func (e *Emitter) builtinLibCall(name, method string, callee *ast.Node, args []*ast.Node, n *ast.Node) (expr, bool) {
	if name == "process" && e.plan.spiedGlobal(name, method) {
		// A spied process member: called through the process object,
		// whose member a spy replaces.
		e.useAlias("node_process", "scriptgo/rt/node/process")
		t := e.goTypeOf(n)
		if t == "" {
			t = Dyn
		}
		call := "rt.CallMethod(node_process.Self(), " + strconv.Quote(method)
		for _, a := range args {
			call += ", " + e.coerce(e.expr(a), Dyn, a)
		}
		if t == "rt.Void" {
			return expr{c: call + ")", t: t}, true
		}
		return expr{c: e.coerce(expr{c: call + ")", t: Dyn}, t, n), t: t}, true
	}
	if e.plan.spiedGlobal(name, method) && !e.inGlobalSpy {
		// A spied built-in (hooks.go): the replacement when there is
		// one, else the built-in.
		e.inGlobalSpy = true
		impl, ok := e.builtinCall(callee, args, n)
		e.inGlobalSpy = false
		if ok {
			t := impl.t
			if t == "" {
				t = Dyn
			}
			call := "rt.CallDynamic(_f"
			for _, a := range args {
				call += ", " + e.coerce(e.expr(a), Dyn, a)
			}
			return expr{c: "func() " + t + " { if _f := rt.GlobalOverride(" + strconv.Quote(name+"."+method) + "); _f != nil { return " +
				e.coerce(expr{c: call + ")", t: Dyn}, t, n) + " }; return " + impl.c + " }()", t: t}, true
		}
	}
	switch name {
	case "console":
		f := map[string]string{"log": "rt.Log", "info": "rt.InfoLog", "debug": "rt.DebugLog", "error": "rt.ErrorLog", "warn": "rt.WarnLog"}[method]
		if f == "" {
			e.fail(n, "console."+method)
		}
		return expr{c: f + "(" + e.variadicArgs(args, Dyn, n) + ")"}, true
	case "Math":
		return e.mathStaticCall(method, args, n)
	case "process":
		e.useAlias("node_process", "scriptgo/rt/node/process")
		sig := e.c.GetResolvedSignature(n)
		rtT := e.goTypeOf(n)
		return expr{c: "node_process." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
	case "performance":
		if method == "now" {
			e.useAlias("node_perf_hooks", "scriptgo/rt/node/perfhooks")
			return expr{c: "node_perf_hooks.Performance.Now()", t: "float64"}, true
		}
		e.fail(n, "performance."+method)
	case "Uint8Array":
		if method == "of" {
			return expr{c: "rt.NewUint8Array(rt.NewArray[float64](" + e.variadicArgs(args, "float64", n) + "))", t: "*rt.Bytes"}, true
		}
	case "ArrayBuffer":
		if method == "isView" && len(args) == 1 {
			return expr{c: "rt.IsArrayBufferView(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "bool"}, true
		}
	case "Number":
		return e.numberStaticCall(method, args, n)
	case "String":
		switch method {
		case "fromCharCode":
			return expr{c: "rt.StrFromCharCode(" + e.variadicArgs(args, "float64", n) + ")", t: "string"}, true
		case "fromCodePoint":
			return expr{c: "rt.StrFromCodePoint(" + e.variadicArgs(args, "float64", n) + ")", t: "string"}, true
		}
		e.fail(n, "String."+method)
	case "Array":
		return e.arrayStaticCall(method, args, n)
	case "Symbol":
		if method == "for" && len(args) == 1 {
			return expr{c: "rt.SymbolFor(" + e.strArg(args[0]) + ")", t: Dyn}, true
		}
		e.fail(n, "Symbol."+method)
	case "Promise":
		return e.promiseStaticCall(method, args, n)
	case "Date":
		switch method {
		case "now":
			return expr{c: "rt.DateNow()", t: "float64"}, true
		case "parse":
			return expr{c: "rt.DateParse(" + e.strArg(args[0]) + ")", t: "float64"}, true
		case "UTC":
			return expr{c: "rt.DateUTC(" + e.variadicArgs(args, Dyn, n) + ")", t: "float64"}, true
		}
		e.fail(n, "Date."+method)
	case "AbortSignal":
		switch method {
		case "abort":
			if len(args) > 0 {
				return expr{c: "rt.AbortSignalAbort(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.AbortSignal"}, true
			}
			return expr{c: "rt.AbortSignalAbort()", t: "*rt.AbortSignal"}, true
		case "timeout":
			return expr{c: "rt.AbortSignalTimeout(" + e.numArg(args[0]) + ")", t: "*rt.AbortSignal"}, true
		case "any":
			return expr{c: "rt.AbortSignalAny(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.AbortSignal"}, true
		}
		e.fail(n, "AbortSignal."+method)
	case "Response":
		e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
		switch method {
		case "json":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "node_fetch.ResponseJSON(" + strings.Join(parts, ", ") + ")", t: "*node_fetch.Response"}, true
		case "error":
			return expr{c: "node_fetch.ResponseError()", t: "*node_fetch.Response"}, true
		}
		e.fail(n, "Response."+method)
	case "URL":
		if method == "canParse" {
			e.useAlias("node_url", "scriptgo/rt/node/url")
			if len(args) > 1 {
				return expr{c: "node_url.URLCanParse(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: "bool"}, true
			}
			return expr{c: "node_url.URLCanParse(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "bool"}, true
		}
	case "Atomics":
		switch method {
		case "store":
			return expr{c: "rt.AtomicsStore(" + e.coerce(e.expr(args[0]), "*rt.Int32Array", args[0]) + ", " + e.numArg(args[1]) + ", " + e.numArg(args[2]) + ")", t: "float64"}, true
		case "load":
			return expr{c: "rt.AtomicsLoad(" + e.coerce(e.expr(args[0]), "*rt.Int32Array", args[0]) + ", " + e.numArg(args[1]) + ")", t: "float64"}, true
		}
	case "JSON":
		switch method {
		case "parse":
			return expr{c: "rt.JSONParse(" + e.strArg(args[0]) + ")", t: Dyn}, true
		case "stringify":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.ToString(rt.JSONStringify(" + strings.Join(parts, ", ") + "))", t: "string"}, true
		}
		e.fail(n, "JSON."+method)
	case "Buffer":
		return e.bufferStaticCall(method, args, n)
	case "Object":
		return e.objectStaticCall(method, args, n)
	}
	return expr{}, false
}

func (e *Emitter) mathStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	unary := map[string]string{"floor": "math.Floor", "ceil": "math.Ceil", "abs": "math.Abs", "sqrt": "math.Sqrt",
		"trunc": "math.Trunc", "log": "math.Log", "exp": "math.Exp", "sin": "math.Sin", "cos": "math.Cos",
		"log2": "math.Log2", "log10": "math.Log10", "cbrt": "math.Cbrt"}
	switch {
	case unary[method] != "":
		e.use("math")
		return expr{c: unary[method] + "(" + e.numArg(args[0]) + ")", t: "float64"}, true
	case method == "round":
		return expr{c: "rt.MathRound(" + e.numArg(args[0]) + ")", t: "float64"}, true
	case method == "sign":
		return expr{c: "rt.MathSign(" + e.numArg(args[0]) + ")", t: "float64"}, true
	case method == "random":
		return expr{c: "rt.MathRandom()", t: "float64"}, true
	case method == "pow":
		e.use("math")
		return expr{c: "math.Pow(" + e.numArg(args[0]) + ", " + e.numArg(args[1]) + ")", t: "float64"}, true
	case method == "atan2":
		e.use("math")
		return expr{c: "math.Atan2(" + e.numArg(args[0]) + ", " + e.numArg(args[1]) + ")", t: "float64"}, true
	case method == "max" || method == "min":
		f := map[string]string{"max": "rt.MathMax", "min": "rt.MathMin"}[method]
		return expr{c: f + "(" + e.variadicArgs(args, "float64", n) + ")", t: "float64"}, true
	case method == "hypot":
		return expr{c: "rt.MathHypot(" + e.variadicArgs(args, "float64", n) + ")", t: "float64"}, true
	case method == "imul":
		return expr{c: "rt.MathImul(" + e.numArg(args[0]) + ", " + e.numArg(args[1]) + ")", t: "float64"}, true
	}
	e.fail(n, "Math."+method)
	return expr{}, false
}

func (e *Emitter) numberStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	if len(args) == 1 && (method == "isInteger" || method == "isFinite" || method == "isNaN" || method == "isSafeInteger") {
		// Number.isX does not convert: a value that is not a number
		// gives false.
		if a := e.expr(args[0]); a.t != "float64" {
			inner := map[string]string{"isInteger": "rt.IsInteger(_n)", "isFinite": "rt.IsFinite(_n)", "isNaN": "_n != _n", "isSafeInteger": "rt.IsSafeInteger(_n)"}[method]
			return expr{c: "func() bool { _n, _ok := " + e.coerce(a, Dyn, args[0]) + ".(float64); return _ok && " + inner + " }()", t: "bool"}, true
		}
	}
	switch method {
	case "isInteger":
		return expr{c: "rt.IsInteger(" + e.numArg(args[0]) + ")", t: "bool"}, true
	case "isFinite":
		return expr{c: "rt.IsFinite(" + e.numArg(args[0]) + ")", t: "bool"}, true
	case "isNaN":
		e.use("math")
		return expr{c: "math.IsNaN(" + e.numArg(args[0]) + ")", t: "bool"}, true
	case "isSafeInteger":
		return expr{c: "rt.IsSafeInteger(" + e.numArg(args[0]) + ")", t: "bool"}, true
	case "parseInt":
		radix := "0"
		if len(args) > 1 {
			radix = e.numArg(args[1])
		}
		return expr{c: "rt.ParseInt(" + e.strArg(args[0]) + ", " + radix + ")", t: "float64"}, true
	case "parseFloat":
		return expr{c: "rt.ParseFloat(" + e.strArg(args[0]) + ")", t: "float64"}, true
	}
	e.fail(n, "Number."+method)
	return expr{}, false
}

func (e *Emitter) arrayStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	switch method {
	case "isArray":
		return expr{c: "rt.IsArray(" + e.expr(args[0]).c + ")", t: "bool"}, true
	case "from":
		src := e.expr(args[0])
		res := e.goTypeOf(n)
		var base expr
		switch {
		case hasPrefix(src.t, "*rt.Array["):
			base = expr{c: src.c + ".Slice()", t: src.t}
		case hasPrefix(src.t, "*rt.OrderedSet["):
			el := src.t[len("*rt.OrderedSet[") : len(src.t)-1]
			base = expr{c: "rt.NewArray(" + src.c + ".Values()...)", t: "*rt.Array[" + el + "]"}
		case hasPrefix(src.t, "*rt.Generator["):
			el := src.t[len("*rt.Generator[") : len(src.t)-1]
			base = expr{c: src.c + ".ToArray()", t: "*rt.Array[" + el + "]"}
		case hasPrefix(src.t, "*rt.Iter["):
			el := src.t[len("*rt.Iter[") : len(src.t)-1]
			base = expr{c: "rt.NewArray(" + src.c + ".Values()...)", t: "*rt.Array[" + el + "]"}
		case src.t == "*rt.Segments":
			base = expr{c: "rt.NewArray(" + src.c + ".Items...)", t: "*rt.Array[*rt.SegmentData]"}
		case src.t == "*rt.Bytes":
			base = expr{c: "rt.NewArray(rt.IterToSlice(" + src.c + ", rt.ToNumber)...)", t: "*rt.Array[float64]"}
		case hasPrefix(src.t, "*rt.OrderedMap["):
			base = expr{c: "rt.NewArray(" + src.c + ".EntriesIter().Values()...)", t: "*rt.Array[*rt.Array[rt.Value]]"}
		case src.t == "string":
			base = expr{c: "rt.ArrayFromString(" + src.c + ")", t: "*rt.Array[string]"}
		case src.t == "rt.Opt[string]":
			base = expr{c: "rt.ArrayFromString(" + src.c + ".V)", t: "*rt.Array[string]"}
		case src.t == Dyn:
			el := Dyn
			if hasPrefix(res, "*rt.Array[") && len(args) == 1 {
				el = res[len("*rt.Array[") : len(res)-1]
			}
			if el == Dyn {
				base = expr{c: "rt.NewArray(rt.IterValues(" + src.c + ")...)", t: "*rt.Array[rt.Value]"}
			} else {
				base = expr{c: "rt.NewArray(rt.IterToSlice(" + src.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, args[0]), el) + ")...)", t: "*rt.Array[" + el + "]"}
			}
		case e.plan.structOf(src.t) != nil:
			st := e.plan.structOf(src.t)
			if f, ok := st.fieldMap["length"]; ok {
				outEl := Dyn
				if hasPrefix(res, "*rt.Array[") {
					outEl = res[len("*rt.Array[") : len(res)-1]
				}
				lenExpr := e.coerce(expr{c: "(" + src.c + ")." + f.goName, t: f.typ}, "float64", args[0])
				if len(args) > 1 {
					cb := e.callback(args[1], []string{Dyn, "float64"}, outEl)
					if cb != "nil" {
						return expr{c: "rt.ArrayFromLen(" + lenExpr + ", " + cb + ")", t: "*rt.Array[" + outEl + "]"}, true
					}
					return expr{c: "rt.ArrayFromLen[" + outEl + "](" + lenExpr + ", " + cb + ")", t: "*rt.Array[" + outEl + "]"}, true
				}
				return expr{c: "rt.ArrayFromLen[" + outEl + "](" + lenExpr + ", nil)", t: "*rt.Array[" + outEl + "]"}, true
			}
			e.fail(n, "Array.from of "+src.t)
		default:
			e.fail(n, "Array.from of "+src.t)
		}
		if len(args) > 1 {
			inEl := base.t[len("*rt.Array[") : len(base.t)-1]
			outEl := res[len("*rt.Array[") : len(res)-1]
			cb := e.callback(args[1], []string{inEl, "float64"}, outEl)
			if base.c != "nil" && cb != "nil" {
				return expr{c: "rt.Map(" + base.c + ", " + cb + ")", t: res}, true
			}
			return expr{c: "rt.Map[" + inEl + ", " + outEl + "](" + base.c + ", " + cb + ")", t: res}, true
		}
		return base, true
	}
	e.fail(n, "Array."+method)
	return expr{}, false
}

func (e *Emitter) promiseStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	res := e.goTypeOf(n)
	switch method {
	case "resolve":
		if len(args) == 0 {
			return expr{c: "rt.PromiseResolveVoid()", t: "*rt.Promise[rt.Void]"}, true
		}
		v := e.expr(args[0])
		inner := v.t
		if hasPrefix(res, "*rt.Promise[") {
			inner = res[len("*rt.Promise[") : len(res)-1]
		}
		if inner == "rt.Void" {
			// The argument is still evaluated, and a promise is followed.
			if v.t == "" {
				return expr{c: "func() *rt.Promise[rt.Void] { " + v.c + "; return rt.PromiseResolveVoid() }()", t: "*rt.Promise[rt.Void]"}, true
			}
			return expr{c: "rt.PromiseResolveVoidOf(" + v.c + ")", t: "*rt.Promise[rt.Void]"}, true
		}
		val := e.coerce(v, inner, args[0])
		if e.isConcreteInferredType(inner) && val != "nil" && !(inner == "float64" && isBareIntLiteral(val)) {
			return expr{c: "rt.PromiseResolve(" + val + ")", t: "*rt.Promise[" + inner + "]"}, true
		}
		return expr{c: "rt.PromiseResolve[" + inner + "](" + val + ")", t: "*rt.Promise[" + inner + "]"}, true
	case "reject":
		inner := Dyn
		if hasPrefix(res, "*rt.Promise[") {
			inner = res[len("*rt.Promise[") : len(res)-1]
		}
		if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Promise[") {
			inner = ctx[len("*rt.Promise[") : len(ctx)-1]
		}
		reason := "rt.Undefined"
		if len(args) > 0 {
			reason = e.coerce(e.expr(args[0]), Dyn, args[0])
		}
		return expr{c: "rt.PromiseReject[" + inner + "](" + reason + ")", t: "*rt.Promise[" + inner + "]"}, true
	case "all":
		arr := e.expr(args[0])
		if hasPrefix(arr.t, "*rt.Array[*rt.Promise[") {
			el := arr.t[len("*rt.Array[*rt.Promise[") : len(arr.t)-2]
			return expr{c: "rt.PromiseAll[" + el + "](" + arr.c + ")", t: "*rt.Promise[*rt.Array[" + el + "]]"}, true
		}
		return expr{c: "rt.PromiseAllDyn(" + arr.c + ")", t: "*rt.Promise[*rt.Array[rt.Value]]"}, true
	case "race":
		arr := e.expr(args[0])
		if hasPrefix(arr.t, "*rt.Array[*rt.Promise[") {
			el := arr.t[len("*rt.Array[*rt.Promise[") : len(arr.t)-2]
			return expr{c: "rt.PromiseRace[" + el + "](" + arr.c + ")", t: "*rt.Promise[" + el + "]"}, true
		}
		return expr{c: "rt.PromiseRaceDyn(" + arr.c + ")", t: "*rt.Promise[rt.Value]"}, true
	case "withResolvers":
		inner := Dyn
		if ta := n.AsCallExpression().TypeArguments; ta != nil && len(ta.Nodes) == 1 {
			if t := e.m.goType(e.c.GetTypeFromTypeNode(ta.Nodes[0])); t != "" {
				inner = t
			}
		}
		return expr{c: "rt.PromiseWithResolvers[" + inner + "]()", t: Dyn}, true
	case "allSettled":
		arr := e.expr(args[0])
		if hasPrefix(arr.t, "*rt.Array[*rt.Promise[") {
			el := arr.t[len("*rt.Array[*rt.Promise[") : len(arr.t)-2]
			return expr{c: "rt.PromiseAllSettled[" + el + "](" + arr.c + ")", t: "*rt.Promise[*rt.Array[rt.Value]]"}, true
		}
		return expr{c: "rt.PromiseAllSettledDyn(" + arr.c + ")", t: "*rt.Promise[*rt.Array[rt.Value]]"}, true
	}
	e.fail(n, "Promise."+method)
	return expr{}, false
}

func (e *Emitter) objectStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	switch method {
	case "create":
		// Object.create(null) and Object.create(Object.prototype) are
		// plain objects; another prototype throws when it runs.
		if len(args) == 1 {
			if isNullLiteral(args[0]) || isLibMember(e, args[0], "Object", "prototype") {
				return expr{c: "rt.Value(rt.NewObject())", t: Dyn}, true
			}
			return expr{c: "rt.ObjectWithPrototype(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: Dyn}, true
		}
	case "setPrototypeOf":
		if len(args) == 2 {
			if isNullLiteral(args[1]) || isLibMember(e, args[1], "Object", "prototype") {
				return expr{c: e.coerce(e.expr(args[0]), Dyn, args[0]), t: Dyn}, true
			}
			return expr{c: "rt.ObjectWithPrototype(" + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: Dyn}, true
		}
	case "getOwnPropertyNames":
		if len(args) == 1 {
			return expr{c: "rt.ObjectGetOwnPropertyNames(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.Array[string]"}, true
		}
	case "getOwnPropertySymbols":
		if len(args) == 1 {
			return expr{c: "rt.ObjectGetOwnPropertySymbols(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.Array[rt.Value]"}, true
		}
	case "keys":
		if len(args) == 1 {
			r := e.expr(args[0])
			if hasPrefix(r.t, "*rt.Record[") {
				return expr{c: r.c + ".Keys()", t: "*rt.Array[string]"}, true
			}
			return expr{c: "rt.ObjectKeys(" + r.c + ")", t: "*rt.Array[string]"}, true
		}
	case "values":
		if len(args) == 1 {
			r := e.expr(args[0])
			if hasPrefix(r.t, "*rt.Record[") {
				return expr{c: r.c + ".Values()", t: "*rt.Array[" + r.t[len("*rt.Record["):len(r.t)-1] + "]"}, true
			}
			return expr{c: "rt.ObjectValues(" + r.c + ")", t: "*rt.Array[rt.Value]"}, true
		}
	case "entries":
		if len(args) == 1 {
			r := e.expr(args[0])
			if hasPrefix(r.t, "*rt.Record[") {
				return expr{c: r.c + ".Entries()", t: "*rt.Array[*rt.Array[rt.Value]]"}, true
			}
			return expr{c: "rt.ObjectEntries(" + r.c + ")", t: "*rt.Array[*rt.Array[rt.Value]]"}, true
		}
	case "freeze":
		if len(args) == 1 {
			v := e.expr(args[0])
			return v, true
		}
	case "assign":
		if len(args) >= 1 {
			var parts []string
			for i, a := range args {
				if i == 0 && ast.IsObjectLiteralExpression(a) {
					parts = append(parts, e.dynamicObjectLiteral(a).c)
				} else {
					parts = append(parts, e.coerce(e.expr(a), Dyn, a))
				}
			}
			return expr{c: "rt.ObjectAssign(" + strings.Join(parts, ", ") + ")", t: Dyn}, true
		}
	case "fromEntries":
		if len(args) == 1 {
			return expr{c: "rt.ObjectFromEntries(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: Dyn}, true
		}
	case "hasOwn":
		if len(args) == 2 {
			return expr{c: "rt.ObjectHasOwn(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: "bool"}, true
		}
	case "is":
		if len(args) == 2 {
			return expr{c: "rt.ObjectIs(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: "bool"}, true
		}
	case "defineProperty":
		if len(args) == 3 {
			return expr{c: "rt.ObjectDefineProperty(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ", " + e.coerce(e.expr(args[2]), Dyn, args[2]) + ")", t: Dyn}, true
		}
	case "getPrototypeOf":
		if len(args) == 1 {
			return expr{c: "rt.ObjectGetPrototypeOf(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: Dyn}, true
		}
	case "defineProperties":
		if len(args) == 2 {
			return expr{c: "rt.ObjectDefineProperties(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: Dyn}, true
		}
	case "isFrozen":
		if len(args) == 1 {
			return expr{c: "rt.ObjectIsFrozen(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "bool"}, true
		}
	case "getOwnPropertyDescriptor":
		if len(args) == 2 {
			return expr{c: "rt.ObjectGetOwnPropertyDescriptor(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: Dyn}, true
		}
	case "getOwnPropertyDescriptors":
		if len(args) == 1 {
			return expr{c: "rt.ObjectGetOwnPropertyDescriptors(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: Dyn}, true
		}
	}
	e.fail(n, "Object."+method)
	return expr{}, false
}

func (e *Emitter) builtinStringCall(object *ast.Node, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	s := e.coerce(e.expr(object), "string", object)
	call := func(f, t string, extra ...string) (expr, bool) {
		return expr{c: f + "(" + strings.Join(append([]string{s}, extra...), ", ") + ")", t: t}, true
	}
	numArg := func(i int) string { return e.numArg(args[i]) }
	switch method {
	case "toUpperCase":
		e.use("strings")
		return call("strings.ToUpper", "string")
	case "toLowerCase":
		e.use("strings")
		return call("strings.ToLower", "string")
	case "trim":
		return call("rt.StrTrim", "string")
	case "trimStart", "trimLeft":
		return call("rt.StrTrimStart", "string")
	case "trimEnd", "trimRight":
		return call("rt.StrTrimEnd", "string")
	case "includes":
		if len(args) > 1 {
			return expr{c: "rt.StrIndexOf(" + s + ", " + e.strArg(args[0]) + ", " + e.numArg(args[1]) + ") >= 0", t: "bool"}, true
		}
		e.use("strings")
		return call("strings.Contains", "bool", e.strArg(args[0]))
	case "startsWith":
		if len(args) > 1 {
			e.use("strings")
			return expr{c: "strings.HasPrefix(rt.StrSlice(" + s + ", " + e.numArg(args[1]) + "), " + e.strArg(args[0]) + ")", t: "bool"}, true
		}
		e.use("strings")
		return call("strings.HasPrefix", "bool", e.strArg(args[0]))
	case "endsWith":
		if len(args) > 1 {
			e.use("strings")
			return expr{c: "strings.HasSuffix(rt.StrSlice(" + s + ", 0, " + e.numArg(args[1]) + "), " + e.strArg(args[0]) + ")", t: "bool"}, true
		}
		e.use("strings")
		return call("strings.HasSuffix", "bool", e.strArg(args[0]))
	case "indexOf":
		return call("rt.StrIndexOf", "float64", append([]string{e.strArg(args[0])}, e.numArgs(args[1:])...)...)
	case "lastIndexOf":
		s0 := e.strArg(args[0])
		return e.optTailCall(args, 1, numArg, func(c []string) expr {
			r, _ := call("rt.StrLastIndexOf", "float64", append([]string{s0}, c...)...)
			return r
		}), true
	case "slice", "substring", "substr":
		fn := map[string]string{"slice": "rt.StrSlice", "substring": "rt.StrSubstring", "substr": "rt.StrSubstr"}[method]
		return e.optTailCall(args, 0, numArg, func(c []string) expr {
			r, _ := call(fn, "string", c...)
			return r
		}), true
	case "charAt":
		return call("rt.StrCharAt", "string", e.numArg(args[0]))
	case "charCodeAt":
		return call("rt.StrCharCodeAt", "float64", e.numArg(args[0]))
	case "codePointAt":
		return call("rt.StrCodePointAt", Dyn, e.numArg(args[0]))
	case "isWellFormed":
		return call("rt.StrIsWellFormed", "bool")
	case "localeCompare":
		return call("rt.StrLocaleCompare", "float64", e.strArg(args[0]))
	case "repeat":
		return call("rt.StrRepeat", "string", e.numArg(args[0]))
	case "padStart", "padEnd":
		extra := []string{e.numArg(args[0])}
		if len(args) > 1 {
			extra = append(extra, e.strArg(args[1]))
		}
		return call(map[string]string{"padStart": "rt.StrPadStart", "padEnd": "rt.StrPadEnd"}[method], "string", extra...)
	case "normalize":
		if len(args) > 0 {
			return call("rt.StrNormalize", "string", e.strArg(args[0]))
		}
		return call("rt.StrNormalize", "string")
	case "split":
		if len(args) == 0 {
			return expr{c: "rt.NewArray[string](" + s + ")", t: "*rt.Array[string]"}, true
		}
		if e.isRegExp(args[0]) {
			if len(args) > 1 {
				return call("rt.StrSplitReLimit", "*rt.Array[string]", e.expr(args[0]).c, e.numArg(args[1]))
			}
			return call("rt.StrSplitRe", "*rt.Array[string]", e.expr(args[0]).c)
		}
		if e.m.isString(e.typeOf(args[0])) {
			return call("rt.StrSplit", "*rt.Array[string]", append([]string{e.strArg(args[0])}, e.numArgs(args[1:])...)...)
		}
		return call("rt.StrSplitAny", "*rt.Array[string]", append([]string{e.coerce(e.expr(args[0]), Dyn, args[0])}, e.numArgs(args[1:])...)...)
	case "match":
		if len(args) != 1 || !e.isRegExp(args[0]) {
			e.fail(n, "match without a RegExp")
		}
		return call("rt.StrMatch", Dyn, e.expr(args[0]).c)
	case "matchAll":
		if len(args) != 1 || !e.isRegExp(args[0]) {
			e.fail(n, "matchAll without a RegExp")
		}
		return call("rt.StrMatchAll", "*rt.Array[rt.Value]", e.expr(args[0]).c)
	case "search":
		if len(args) != 1 || !e.isRegExp(args[0]) {
			e.fail(n, "search without a RegExp")
		}
		return call("rt.StrSearch", "float64", e.expr(args[0]).c)
	case "replace", "replaceAll":
		if len(args) == 2 && e.isRegExp(args[0]) {
			re := e.expr(args[0]).c
			if e.m.isString(e.typeOf(args[1])) {
				return call("rt.StrReplaceRe", "string", re, e.strArg(args[1]))
			}
			if hasPrefix(e.goTypeOf(args[1]), "func(") || ast.IsArrowFunction(args[1]) || ast.IsFunctionExpression(args[1]) {
				return call("rt.StrReplaceReFunc", "string", re, e.replacer(args[1]))
			}
			return call("rt.StrReplaceReDyn", "string", re, e.coerce(e.expr(args[1]), Dyn, args[1]))
		}
		if len(args) == 2 && (e.m.isString(e.typeOf(args[0])) || e.m.goType(e.typeOf(args[0])) == "string") &&
			!(e.m.isString(e.typeOf(args[1])) || e.m.goType(e.typeOf(args[1])) == "string") {
			all := "false"
			if method == "replaceAll" {
				all = "true"
			}
			return call("rt.StrReplaceFunc", "string", e.strArg(args[0]), e.replacer(args[1]), all)
		}
		if len(args) != 2 || !(e.m.isString(e.typeOf(args[0])) || e.m.goType(e.typeOf(args[0])) == "string") ||
			!(e.m.isString(e.typeOf(args[1])) || e.m.goType(e.typeOf(args[1])) == "string") {
			e.fail(n, "replace with a string pattern and a function")
		}
		e.use("strings")
		if method == "replace" {
			return call("strings.Replace", "string", e.strArg(args[0]), e.strArg(args[1]), "1")
		}
		return call("strings.ReplaceAll", "string", e.strArg(args[0]), e.strArg(args[1]))
	case "toString":
		return expr{c: s, t: "string"}, true
	}
	e.fail(n, "string method "+method)
	return expr{}, false
}

func (e *Emitter) builtinBytesCall(object *ast.Node, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	bObj := e.expr(object)
	if bObj.t == Dyn {
		return expr{c: "rt.CallMethod(" + bObj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}, true
	}
	b := bObj.c
	numArg := func(i int) string { return e.numArg(args[i]) }
	switch method {
	case "toString":
		if len(args) > 0 {
			return expr{c: b + ".ToString(" + e.strArg(args[0]) + ")", t: "string"}, true
		}
		return expr{c: b + ".ToString()", t: "string"}, true
	case "subarray":
		return expr{c: b + ".Subarray(" + strings.Join(e.numArgs(args), ", ") + ")", t: "*rt.Bytes"}, true
	case "slice":
		return e.optTailCall(args, 0, numArg, func(c []string) expr {
			return expr{c: b + ".Slice(" + strings.Join(c, ", ") + ")", t: "*rt.Bytes"}
		}), true
	case "equals":
		return expr{c: b + ".Equals(" + e.coerce(e.expr(args[0]), "*rt.Bytes", args[0]) + ")", t: "bool"}, true
	case "readUInt8", "readUint8":
		return expr{c: b + ".ReadUInt8(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readUInt16BE", "readUint16BE":
		return expr{c: b + ".ReadUInt16BE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readUInt16LE", "readUint16LE":
		return expr{c: b + ".ReadUInt16LE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readUInt32BE", "readUint32BE":
		return expr{c: b + ".ReadUInt32BE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readUInt32LE", "readUint32LE":
		return expr{c: b + ".ReadUInt32LE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readBigUInt64LE", "readBigUint64LE", "readBigUInt64BE", "readBigUint64BE", "readBigInt64LE", "readBigInt64BE":
		goM := "Read" + strings.ReplaceAll(strings.TrimPrefix(method, "read"), "Uint", "UInt")
		return expr{c: b + "." + goM + "(" + strings.Join(e.numArgs(args), ", ") + ")", t: "*rt.BigInt"}, true
	case "writeBigUInt64LE", "writeBigUint64LE", "writeBigUInt64BE", "writeBigUint64BE", "writeBigInt64LE", "writeBigInt64BE":
		goM := "Write" + strings.ReplaceAll(strings.TrimPrefix(method, "write"), "Uint", "UInt")
		rest := e.numArgs(args[1:])
		return expr{c: b + "." + goM + "(" + strings.Join(append([]string{e.coerce(e.expr(args[0]), "*rt.BigInt", args[0])}, rest...), ", ") + ")", t: "float64"}, true
	case "writeUInt8", "writeUint8":
		return expr{c: b + ".WriteUInt8(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "writeUInt16LE", "writeUint16LE":
		return expr{c: b + ".WriteUInt16LE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "writeUInt16BE", "writeUint16BE":
		return expr{c: b + ".WriteUInt16BE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "writeUInt32BE", "writeUint32BE":
		return expr{c: b + ".WriteUInt32BE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "writeUInt32LE", "writeUint32LE":
		return expr{c: b + ".WriteUInt32LE(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "indexOf":
		extra := []string{e.coerce(e.expr(args[0]), Dyn, args[0])}
		extra = append(extra, e.numArgs(args[1:])...)
		return expr{c: b + ".IndexOf(" + strings.Join(extra, ", ") + ")", t: "float64"}, true
	case "fill":
		return expr{c: b + ".Fill(" + strings.Join(e.numArgs(args), ", ") + ")", t: "*rt.Bytes"}, true
	case "writeInt8", "writeInt16LE", "writeInt16BE", "writeInt32LE", "writeInt32BE":
		return expr{c: b + ".W" + method[1:] + "(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "readInt8", "readInt16LE", "readInt16BE", "readInt32LE", "readInt32BE":
		return expr{c: b + ".R" + method[1:] + "(" + strings.Join(e.numArgs(args), ", ") + ")", t: "float64"}, true
	case "write":
		return expr{c: b + ".Write(" + e.strArg(args[0]) + commaList(e.variadicArgs(args[1:], Dyn, n)) + ")", t: "float64"}, true
	case "set":
		extra := []string{e.coerce(e.expr(args[0]), Dyn, args[0])}
		extra = append(extra, e.numArgs(args[1:])...)
		return expr{c: b + ".SetFrom(" + strings.Join(extra, ", ") + ")"}, true
	}
	e.fail(n, "Bytes method "+method)
	return expr{}, false
}

func (e *Emitter) builtinPromiseCall(object *ast.Node, pe *checker.Type, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	pExpr := e.expr(object)
	inT := e.m.goType(pe)
	if inT == "" {
		inT = "rt.Void"
	}
	p := e.coerce(pExpr, "*rt.Promise["+inT+"]", object)
	res := e.goTypeOf(n)
	outT := Dyn
	if hasPrefix(res, "*rt.Promise[") {
		outT = res[len("*rt.Promise[") : len(res)-1]
	}
	switch method {
	case "then":
		if len(args) == 0 {
			return expr{c: p, t: "*rt.Promise[" + inT + "]"}, true
		}
		var cbRet string
		if sigs := e.c.GetSignaturesOfType(e.typeOf(args[0]), checker.SignatureKindCall); len(sigs) > 0 {
			cbRet = e.m.goType(e.c.GetReturnTypeOfSignature(sigs[0]))
		}
		if outT == "rt.Void" && cbRet == "" {
			cb := e.callback(args[0], []string{inT}, "")
			fn := "rt.ThenVoid"
			if p == "nil" {
				fn = "rt.ThenVoid[" + inT + "]"
			}
			if len(args) > 1 {
				return expr{c: fn + "(" + p + ", " + cb + ", " + e.callback(args[1], []string{Dyn}, "") + ")", t: "*rt.Promise[rt.Void]"}, true
			}
			return expr{c: fn + "(" + p + ", " + cb + ")", t: "*rt.Promise[rt.Void]"}, true
		}
		if hasPrefix(cbRet, "*rt.Promise[") {
			cb := e.callback(args[0], []string{inT}, "*rt.Promise["+outT+"]")
			fn := "rt.ThenPromise"
			if p == "nil" || cb == "nil" {
				fn = "rt.ThenPromise[" + inT + ", " + outT + "]"
			}
			return expr{c: fn + "(" + p + ", " + cb + ")", t: "*rt.Promise[" + outT + "]"}, true
		}
		cb := e.callback(args[0], []string{inT}, outT)
		fn := "rt.Then"
		if p == "nil" || cb == "nil" {
			fn = "rt.Then[" + inT + ", " + outT + "]"
		}
		if len(args) > 1 {
			return expr{c: fn + "(" + p + ", " + cb + ", " + e.callback(args[1], []string{Dyn}, outT) + ")", t: "*rt.Promise[" + outT + "]"}, true
		}
		return expr{c: fn + "(" + p + ", " + cb + ")", t: "*rt.Promise[" + outT + "]"}, true
	case "catch":
		if hasPrefix(res, "*rt.Promise[") && outT != inT {
			// The handler's result widens the promise (Promise<void>
			// .catch((e) => e) is Promise<void | Error>): the value
			// passes through converted to the wider type.
			pass := "func(v " + inT + ") " + outT + " { return " + e.coerce(expr{c: "v", t: inT}, outT, object) + " }"
			if inT == "rt.Void" && outT == Dyn {
				pass = "func(rt.Void) rt.Value { return rt.Undefined }"
			}
			cb := e.callback(args[0], []string{Dyn}, outT)
			if p != "nil" {
				return expr{c: "rt.Then(" + p + ", " + pass + ", " + cb + ")", t: res}, true
			}
			return expr{c: "rt.Then[" + inT + ", " + outT + "](" + p + ", " + pass + ", " + cb + ")", t: res}, true
		}
		cb := e.callback(args[0], []string{Dyn}, inT)
		if p != "nil" {
			return expr{c: "rt.Catch(" + p + ", " + cb + ")", t: "*rt.Promise[" + inT + "]"}, true
		}
		return expr{c: "rt.Catch[" + inT + "](" + p + ", " + cb + ")", t: "*rt.Promise[" + inT + "]"}, true
	case "finally":
		cb := e.callback(args[0], nil, "")
		if p != "nil" {
			return expr{c: "rt.Finally(" + p + ", " + cb + ")", t: "*rt.Promise[" + inT + "]"}, true
		}
		return expr{c: "rt.Finally[" + inT + "](" + p + ", " + cb + ")", t: "*rt.Promise[" + inT + "]"}, true
	}
	e.fail(n, "Promise method "+method)
	return expr{}, false
}

func (e *Emitter) builtinDateCall(object *ast.Node, objGoT, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	d := e.exprAs(object, objGoT)
	switch {
	case method == "toString":
		return expr{c: d + ".JSString()", t: "string"}, true
	case method == "toJSON":
		return expr{c: d + ".ToJSON()", t: Dyn}, true
	case method == "setTime":
		return expr{c: d + ".SetTime(" + e.numArg(args[0]) + ")", t: "float64"}, true
	case strings.HasPrefix(method, "set"):
		return expr{c: d + "." + GoExportName(method) + "(" + e.variadicArgs(args, Dyn, n) + ")", t: "float64"}, true
	case strings.HasPrefix(method, "get") || method == "valueOf":
		return expr{c: d + "." + GoExportName(method) + "()", t: "float64"}, true
	case strings.HasPrefix(method, "toLocale"):
		return expr{c: d + "." + GoExportName(method) + "(" + e.variadicArgs(args, Dyn, n) + ")", t: "string"}, true
	case strings.HasPrefix(method, "to"):
		return expr{c: d + "." + GoExportName(method) + "()", t: "string"}, true
	}
	e.fail(n, "Date method "+method)
	return expr{}, false
}

func (e *Emitter) builtinNumberCall(object *ast.Node, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	num := e.coerce(e.expr(object), "float64", object)
	switch method {
	case "toString":
		if len(args) == 0 {
			return expr{c: "rt.NumberToString(" + num + ")", t: "string"}, true
		}
		return expr{c: "rt.NumberToStringRadix(" + num + ", " + e.numArg(args[0]) + ")", t: "string"}, true
	case "toFixed":
		return expr{c: "rt.NumberToFixed(" + strings.Join(append([]string{num}, e.numArgs(args)...), ", ") + ")", t: "string"}, true
	case "toPrecision":
		return expr{c: "rt.NumberToPrecision(" + strings.Join(append([]string{num}, e.numArgs(args)...), ", ") + ")", t: "string"}, true
	case "toLocaleString":
		parts := []string{num}
		for _, a := range args {
			parts = append(parts, e.coerce(e.expr(a), Dyn, a))
		}
		return expr{c: "rt.NumberToLocaleString(" + strings.Join(parts, ", ") + ")", t: "string"}, true
	case "unref", "ref":
		return expr{c: num, t: "float64"}, true
	}
	return expr{}, false
}

func (e *Emitter) builtinArrayCall(object *ast.Node, arrGoT, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	arrObj := e.expr(object)
	if arrObj.t != arrGoT {
		if arrGoT == "*rt.Array[rt.Void]" && hasPrefix(arrObj.t, "*rt.Array[") {
			// An expression narrowed to never[] (e.g. after an empty-array
			// assertion) keeps its real Go array type; converting to rt.Void
			// would discard its elements.
			arrGoT = arrObj.t
		} else {
			switch method {
			case "push", "pop", "shift", "unshift", "splice", "sort", "reverse", "fill", "copyWithin":
				// Mutating methods act on the array itself, in its own Go type.
				if hasPrefix(arrObj.t, "*rt.Array[") {
					arrGoT = arrObj.t
				} else if arrObj.t == Dyn && method != "copyWithin" {
					// A dynamic array (e.g. a prototype method's this.items)
					// must be mutated in place rather than copied by rt.AsArray.
					hasSpread := false
					for _, a := range args {
						if ast.IsSpreadElement(a) {
							hasSpread = true
							break
						}
					}
					var call string
					if hasSpread {
						var parts []string
						for _, a := range args {
							if ast.IsSpreadElement(a) {
								parts = append(parts, "rt.IterValues("+e.coerce(e.expr(a.Expression()), Dyn, a.Expression())+")")
							} else {
								parts = append(parts, "[]rt.Value{"+e.coerce(e.expr(a), Dyn, a)+"}")
							}
						}
						call = "rt.CallMethod(" + arrObj.c + ", " + strconv.Quote(method) + ", rt.Concat(" + strings.Join(parts, ", ") + ").Items...)"
					} else {
						dynArgs := []string{arrObj.c, strconv.Quote(method)}
						for _, a := range args {
							dynArgs = append(dynArgs, e.coerce(e.expr(a), Dyn, a))
						}
						call = "rt.CallMethod(" + strings.Join(dynArgs, ", ") + ")"
					}
					if method == "push" || method == "unshift" {
						return expr{c: "rt.ToNumber(" + call + ")", t: "float64"}, true
					}
					return expr{c: call, t: Dyn}, true
				} else {
					arrObj = expr{c: e.coerce(arrObj, arrGoT, object), t: arrGoT}
				}
			default:
				// A narrowed view (e.g. after a type-guard filter) is converted.
				arrObj = expr{c: e.coerce(arrObj, arrGoT, object), t: arrGoT}
			}
		}
	}
	arr := arrObj.c
	elem := arrGoT[len("*rt.Array[") : len(arrGoT)-1]
	result := e.goTypeOf(n)
	numArg := func(i int) string { return e.numArg(args[i]) }
	arrCb := func(cbArg *ast.Node, retT string) string {
		// Support 3-arg array callbacks (item, index, array) by binding array.
		inner := cbArg
		for ast.IsParenthesizedExpression(inner) {
			inner = inner.Expression()
		}
		if (ast.IsArrowFunction(inner) || ast.IsFunctionExpression(inner)) && len(inner.Parameters()) == 3 {
			fn := e.functionLiteral(inner, []string{elem, "float64", arrGoT}, retT)
			return "func(_el " + elem + ", _idx float64)" + retSuffix(retT) + " { return (" + fn.c + ")(_el, _idx, " + arr + ") }"
		}
		return e.callback(cbArg, []string{elem, "float64"}, retT)
	}
	switch method {
	case "push":
		return expr{c: arr + ".Push(" + e.variadicArgs(args, elem, n) + ")", t: "float64"}, true
	case "pop", "shift":
		goMethod := map[string]string{"pop": "Pop", "shift": "Shift"}[method]
		if elem == "string" || elem == "float64" || elem == "bool" {
			// An empty array yields undefined, which a value type cannot hold.
			return expr{c: arr + "." + goMethod + "Opt()", t: "rt.Opt[" + elem + "]"}, true
		}
		return expr{c: arr + "." + goMethod + "()", t: elem}, true
	case "unshift":
		return expr{c: arr + ".Unshift(" + e.variadicArgs(args, elem, n) + ")", t: "float64"}, true
	case "reverse":
		return expr{c: arr + ".Reverse()", t: arrGoT}, true
	case "sort":
		if len(args) == 0 {
			return expr{c: arr + ".Sort()", t: arrGoT}, true
		}
		return expr{c: arr + ".Sort(" + e.callback(args[0], []string{elem, elem}, "float64") + ")", t: arrGoT}, true
	case "splice":
		voidStmt := n.Parent != nil && ast.IsExpressionStatement(n.Parent)
		if len(args) == 0 {
			if voidStmt {
				return expr{c: "_ = " + arr, t: ""}, true
			}
			return expr{c: "rt.NewArray[" + elem + "]()", t: arrGoT}, true
		}
		goMethod := ".Splice("
		resT := arrGoT
		if voidStmt {
			goMethod = ".SpliceVoid("
			resT = ""
		}
		if len(args) == 1 {
			return expr{c: arr + goMethod + e.numArg(args[0]) + ", false, 0)", t: resT}, true
		}
		rest := ""
		if len(args) > 2 {
			rest = ", " + e.variadicArgs(args[2:], elem, n)
		}
		return expr{c: arr + goMethod + e.numArg(args[0]) + ", true, " + e.numArg(args[1]) + rest + ")", t: resT}, true
	case "concat":
		parts := []string{arr + ".Dense()"}
		for _, a := range args {
			ax := e.expr(a)
			if ax.t == "*rt.Array["+elem+"]" {
				parts = append(parts, ax.c+".Dense()")
			} else {
				parts = append(parts, "[]"+elem+"{"+e.coerce(ax, elem, a)+"}")
			}
		}
		return expr{c: "rt.Concat(" + strings.Join(parts, ", ") + ")", t: arrGoT}, true
	case "copyWithin":
		return expr{c: arr + ".CopyWithin(" + strings.Join(e.numArgs(args), ", ") + ")", t: arrGoT}, true
	case "fill":
		extra := []string{e.coerce(e.expr(args[0]), elem, args[0])}
		extra = append(extra, e.numArgs(args[1:])...)
		return expr{c: arr + ".Fill(" + strings.Join(extra, ", ") + ")", t: arrGoT}, true
	case "join":
		sep := ""
		if len(args) > 0 {
			sep = e.strArg(args[0])
		}
		return expr{c: arr + ".Join(" + sep + ")", t: "string"}, true
	case "indexOf":
		return expr{c: arr + ".IndexOf(" + e.coerce(e.expr(args[0]), elem, args[0]) + ")", t: "float64"}, true
	case "includes":
		return expr{c: arr + ".Includes(" + e.coerce(e.expr(args[0]), elem, args[0]) + ")", t: "bool"}, true
	case "slice":
		return e.optTailCall(args, 0, numArg, func(c []string) expr {
			return expr{c: arr + ".Slice(" + strings.Join(c, ", ") + ")", t: arrGoT}
		}), true
	case "map":
		out := result[len("*rt.Array[") : len(result)-1]
		cb := arrCb(args[0], out)
		if arr != "nil" && cb != "nil" {
			return expr{c: "rt.Map(" + arr + ", " + cb + ")", t: result}, true
		}
		return expr{c: "rt.Map[" + elem + ", " + out + "](" + arr + ", " + cb + ")", t: result}, true
	case "flatMap":
		out := result[len("*rt.Array[") : len(result)-1]
		cb := arrCb(args[0], result)
		if arr != "nil" && cb != "nil" {
			return expr{c: "rt.FlatMap(" + arr + ", " + cb + ")", t: result}, true
		}
		return expr{c: "rt.FlatMap[" + elem + ", " + out + "](" + arr + ", " + cb + ")", t: result}, true
	case "filter":
		// A type-guard filter narrows the element type.
		f := expr{c: arr + ".Filter(" + arrCb(args[0], "bool") + ")", t: "*rt.Array[" + elem + "]"}
		if hasPrefix(result, "*rt.Array[") && result != f.t {
			return expr{c: e.coerce(f, result, n), t: result}, true
		}
		return f, true
	case "forEach":
		return expr{c: arr + ".ForEach(" + arrCb(args[0], "") + ")"}, true
	case "some":
		return expr{c: arr + ".Some(" + arrCb(args[0], "bool") + ")", t: "bool"}, true
	case "every":
		return expr{c: arr + ".Every(" + arrCb(args[0], "bool") + ")", t: "bool"}, true
	case "find":
		return expr{c: e.coerce(expr{c: arr + ".Find(" + arrCb(args[0], "bool") + ")", t: Dyn}, result, n), t: result}, true
	case "findIndex":
		return expr{c: arr + ".FindIndex(" + arrCb(args[0], "bool") + ")", t: "float64"}, true
	case "findLastIndex":
		return expr{c: arr + ".FindLastIndex(" + arrCb(args[0], "bool") + ")", t: "float64"}, true
	case "reduce":
		if len(args) < 2 {
			e.fail(n, "reduce without an initial value")
		}
		acc := e.goTypeOf(n)
		cb := e.callback(args[0], []string{acc, elem, "float64"}, acc)
		initVal := e.coerce(e.expr(args[1]), acc, args[1])
		if arr != "nil" && cb != "nil" {
			return expr{c: "rt.Reduce(" + arr + ", " + cb + ", " + initVal + ")", t: acc}, true
		}
		return expr{c: "rt.Reduce[" + elem + ", " + acc + "](" + arr + ", " + cb + ", " + initVal + ")", t: acc}, true
	case "at":
		return expr{c: e.coerce(expr{c: "rt.ArrayAt(" + arr + ", " + e.numArg(args[0]) + ")", t: Dyn}, result, n), t: result}, true
	case "flat":
		flatCall := "rt.ArrayFlat(" + arr
		if len(args) > 0 {
			flatCall += ", " + e.numArg(args[0])
		}
		flatCall += ")"
		return expr{c: e.coerce(expr{c: flatCall, t: "*rt.Array[rt.Value]"}, result, n), t: result}, true
	case "entries":
		return expr{c: "rt.ArrayEntries(" + arr + ")", t: "*rt.Iter[*rt.Array[rt.Value]]"}, true
	case "findLast":
		return expr{c: e.coerce(expr{c: "rt.ArrayFindLast(" + arr + ", " + arrCb(args[0], "bool") + ")", t: Dyn}, result, n), t: result}, true
	case "lastIndexOf":
		extra := []string{e.coerce(e.expr(args[0]), elem, args[0])}
		extra = append(extra, e.numArgs(args[1:])...)
		return expr{c: "rt.ArrayLastIndexOf(" + arr + ", " + strings.Join(extra, ", ") + ")", t: "float64"}, true
	}
	e.fail(n, "array method "+method)
	return expr{}, false
}

func (e *Emitter) builtinSetCall(object *ast.Node, objGoT string, et *checker.Type, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	set := e.exprAs(object, objGoT)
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
	case "values", "keys":
		return expr{c: set + ".ValuesIter()", t: "*rt.Iter[" + el + "]"}, true
	case "forEach":
		if len(args) == 1 {
			return expr{c: set + ".ForEach(" + e.callback(args[0], []string{el, el, objGoT}, "") + ")"}, true
		}
	}
	e.fail(n, "Set method "+method)
	return expr{}, false
}

func (e *Emitter) builtinMapCall(object *ast.Node, objGoT string, kt, vt *checker.Type, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	m := e.exprAs(object, objGoT)
	k, v := e.m.goType(kt), e.m.goType(vt)
	key := func() string { return e.coerce(e.expr(args[0]), k, args[0]) }
	switch method {
	case "get":
		if nilable(v) || v == Dyn {
			return expr{c: m + ".Get(" + key() + ")", t: v}, true
		}
		return expr{c: m + ".GetValue(" + key() + ")", t: Dyn}, true
	case "set":
		return expr{c: m + ".Set(" + key() + ", " + e.coerce(e.expr(args[1]), v, args[1]) + ")", t: e.goTypeOf(n)}, true
	case "has":
		return expr{c: m + ".Has(" + key() + ")", t: "bool"}, true
	case "delete":
		return expr{c: m + ".Delete(" + key() + ")", t: "bool"}, true
	case "clear":
		return expr{c: m + ".Clear()"}, true
	case "keys":
		return expr{c: m + ".KeysIter()", t: "*rt.Iter[" + k + "]"}, true
	case "values":
		return expr{c: m + ".ValuesIter()", t: "*rt.Iter[" + v + "]"}, true
	case "entries":
		return expr{c: m + ".EntriesIter()", t: "*rt.Iter[*rt.Array[rt.Value]]"}, true
	case "forEach":
		if len(args) == 1 {
			return expr{c: m + ".ForEach(" + e.callback(args[0], []string{v, k, objGoT}, "") + ")"}, true
		}
	}
	e.fail(n, "Map method "+method)
	return expr{}, false
}

func (e *Emitter) bufferStaticCall(method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	strArg := func(i int) string { return e.coerce(e.expr(args[i]), "string", args[i]) }
	numArg := func(i int) string { return e.coerce(e.expr(args[i]), "float64", args[i]) }
	switch method {
	case "from":
		if len(args) > 1 {
			return expr{c: "rt.BufferFrom(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + strArg(1) + ")", t: "*rt.Bytes"}, true
		}
		return expr{c: "rt.BufferFrom(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.Bytes"}, true
	case "alloc", "allocUnsafe":
		if len(args) > 1 {
			return expr{c: "rt.BufferAlloc(" + numArg(0) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: "*rt.Bytes"}, true
		}
		return expr{c: "rt.BufferAlloc(" + numArg(0) + ")", t: "*rt.Bytes"}, true
	case "concat":
		list := e.coerce(e.expr(args[0]), "*rt.Array[*rt.Bytes]", args[0])
		if len(args) > 1 {
			return expr{c: "rt.BufferConcat(" + list + ", " + numArg(1) + ")", t: "*rt.Bytes"}, true
		}
		return expr{c: "rt.BufferConcat(" + list + ")", t: "*rt.Bytes"}, true
	case "byteLength":
		if len(args) > 1 {
			return expr{c: "rt.BufferByteLength(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + strArg(1) + ")", t: "float64"}, true
		}
		return expr{c: "rt.BufferByteLength(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "float64"}, true
	case "isBuffer":
		return expr{c: "rt.BufferIsBuffer(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "bool"}, true
	}
	e.fail(n, "Buffer."+method)
	return expr{}, false
}

func (e *Emitter) isRegExp(n *ast.Node) bool { return e.m.goType(e.typeOf(n)) == "*rt.RegExp" }

// replacer adapts a replace callback to rt.StrReplaceReFunc: JavaScript
// passes the match, each group, the offset and the input positionally, so
// callback parameter i takes rt.ReplaceArg(..., i).
func (e *Emitter) replacer(cb *ast.Node) string {
	for ast.IsParenthesizedExpression(cb) {
		cb = cb.Expression()
	}
	var fnCode, retType string
	var paramTypes []string
	if ast.IsArrowFunction(cb) || ast.IsFunctionExpression(cb) {
		fn := e.functionLiteral(cb, nil)
		sig := e.signature(cb)
		fnCode, paramTypes, retType = "("+fn.c+")", sig.types, sig.ret
	} else {
		fn := e.expr(cb)
		if !hasPrefix(fn.t, "func(") {
			e.fail(cb, "replace callback that is not a function")
		}
		sigs := e.c.GetSignaturesOfType(e.typeOf(cb), checker.SignatureKindCall)
		if len(sigs) == 0 {
			e.fail(cb, "replace callback signature")
		}
		fnCode = fn.c
		for _, p := range sigs[0].Parameters() {
			t := e.m.goType(e.c.GetTypeOfSymbol(p))
			if t == "" {
				t = Dyn
			}
			paramTypes = append(paramTypes, t)
		}
		retType = e.m.goType(e.c.GetReturnTypeOfSignature(sigs[0]))
	}
	var args []string
	for i, t := range paramTypes {
		a := expr{c: "rt.ReplaceArg(groups, offset, input, " + strconv.Itoa(i) + ")", t: Dyn}
		args = append(args, e.coerce(a, t, cb))
	}
	call := fnCode + "(" + strings.Join(args, ", ") + ")"
	if retType != "string" {
		call = "rt.ToString(" + call + ")"
	}
	return "func(groups []rt.Value, offset float64, input string) string { return " + call + " }"
}

func isNullLiteral(n *ast.Node) bool {
	return ast.SkipParentheses(n).Kind == ast.KindNullKeyword
}

// isLibMember reports n as obj.name of the built-in obj (Object.prototype).
func isLibMember(e *Emitter, n *ast.Node, obj, name string) bool {
	n = ast.SkipParentheses(n)
	if !ast.IsPropertyAccessExpression(n) || n.Name().Text() != name {
		return false
	}
	id, lib := e.libIdentifier(n.Expression())
	return lib && id == obj
}

// optTailCall builds a built-in call whose last numeric argument may be
// undefined at run time (an optional value): JavaScript reads an undefined
// trailing argument as absent (s.slice(1, undefined) is s.slice(1)), so
// the call is made without it then. build gets the argument code.
func (e *Emitter) optTailCall(args []*ast.Node, from int, numArg func(int) string, build func([]string) expr) expr {
	codes := func(n int) []string {
		var out []string
		for i := from; i < n; i++ {
			out = append(out, numArg(i))
		}
		return out
	}
	if len(args) <= from {
		return build(nil)
	}
	last := args[len(args)-1]
	x := e.expr(last)
	var cond, val string
	switch {
	case strings.HasPrefix(x.t, "rt.Opt["):
		cond, val = "_t.Ok", e.coerce(expr{c: "_t.V", t: x.t[len("rt.Opt[") : len(x.t)-1]}, "float64", last)
	case x.t == Dyn && !ast.IsNumericLiteral(last):
		cond, val = "!rt.IsUndefined(_t)", "rt.ToNumber(_t)"
	default:
		return build(codes(len(args)))
	}
	head := codes(len(args) - 1)
	with := build(append(append([]string(nil), head...), val))
	without := build(head)
	return expr{c: "func() " + with.t + " { _t := " + x.c + "; if " + cond + " { return " + with.c + " }; return " + without.c + " }()", t: with.t}
}
