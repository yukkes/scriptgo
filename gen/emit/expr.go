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
)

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
	if x, ok := e.chain.preset[n]; ok {
		return x
	}
	if ast.IsOptionalChain(n) && ast.IsOutermostOptionalChain(n) && !e.chain.inChain[n] {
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
		if inner.t == Dyn && want == "string" && (ast.IsNonNullExpression(n) || ast.IsAsExpression(n) || ast.IsTypeAssertion(n)) {
			// A value asserted to be a string that is missing stays falsy
			// ("" where ToString would make it "undefined").
			return expr{c: "rt.AsString(" + inner.c + ")", t: want}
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
		pat := text[1:end]
		patLit := strconv.Quote(pat)
		if strings.ContainsRune(pat, '\\') && strconv.CanBackquote(pat) {
			patLit = "`" + pat + "`"
		}
		return expr{c: "rt.NewRegExp(" + patLit + ", " + strconv.Quote(text[end+1:]) + ")", t: "*rt.RegExp"}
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
			stmt := ""
			if _, _, s, ok := e.logicalAssignIf(n); ok {
				stmt = s
			} else {
				stmt = e.assignment(n)
			}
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
		ae := e.expr(ce.WhenTrue)
		be := e.expr(ce.WhenFalse)
		a := e.coerce(ae, t, ce.WhenTrue)
		b := e.coerce(be, t, ce.WhenFalse)
		if isPureSimpleGo(a) && isPureSimpleGo(b) {
			if canInferIfType(a, b, ae.t, be.t, t) {
				return expr{c: "rt.If(" + cond + ", " + a + ", " + b + ")", t: t}
			}
			return expr{c: "rt.If[" + t + "](" + cond + ", " + a + ", " + b + ")", t: t}
		}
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
		el := e.gen.yieldType
		if el == "" {
			el = Dyn
		}
		if ye.AsteriskToken != nil {
			src := e.expr(ye.Expression)
			if e.gen.async {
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
	if s != nil && s.Flags&ast.SymbolFlagsEnumMember != 0 {
		// A member named inside its enum's initializers (B = A << 1).
		if x, ok := e.enumMemberValue(s); ok {
			return x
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
	if n.Text() == "require" && e.providedGlobal(s) {
		// Node's require used as a value (typeof require): a function.
		e.useAlias("node_module", "scriptgo/rt/node/module")
		return expr{c: "rt.Value(func(id rt.Value) rt.Value { return node_module.CreateRequire(\"\").Call(id) })", t: Dyn}
	}
	if e.providedGlobal(s) {
		switch n.Text() {
		case "setTimeout", "setInterval":
			// A timer global used as a value: fn and an optional delay.
			fn := map[string]string{"setTimeout": "rt.SetTimeout", "setInterval": "rt.SetInterval"}[n.Text()]
			return expr{c: "rt.Value(func(args ...rt.Value) rt.Value { f := rt.ArgAt(args, 0); var d []float64; if len(args) > 1 { d = append(d, rt.ToNumber(args[1])) }; extra := append([]rt.Value(nil), args[min(2, len(args)):]...); return " + fn + "(func() { rt.CallDynamic(f, extra...) }, d...) })", t: Dyn}
		case "clearTimeout", "clearInterval":
			return expr{c: "rt.Value(func(args ...rt.Value) rt.Value { if id, ok := rt.ArgAt(args, 0).(float64); ok { rt.ClearTimeout(id) }; return rt.Undefined })", t: Dyn}
		}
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
		} else if ast.IsFunctionDeclaration(d) {
			name = e.localFuncName(d)
			if valGetter, ok := e.liftedValGetter[d]; ok && !isDirectCallCallee(n) {
				name = valGetter
			}
		} else if r := e.plan.localRenames[d]; r != "" {
			name = r
		} else if e.plan.external(d) {
			e.fail(n, "value from a package or Node module")
		}
		if x, ok := e.thisFuncValue(n, d, name); ok {
			return x
		}
		if d.Kind == ast.KindModuleDeclaration && s.Flags&ast.SymbolFlagsFunction == 0 && flatNamespaceOf(s) != nil {
			// A flattened namespace used as a value: an object of its exports.
			return expr{c: e.namespaceValue(s), t: Dyn}
		}
	}
	if d := e.plan.declarationOf(s); d != nil {
		if ft, ok := e.optParamFuncType(d); ok && ft != t && !(n.Parent != nil && ast.IsCallExpression(n.Parent) && ast.SkipParentheses(n.Parent.Expression()) == n) {
			// A function whose defaulted parameters arrive as rt.Opt: its Go
			// type, which the use converts.
			return expr{c: name, t: ft}
		}
		if (ast.IsVariableDeclaration(d) || ast.IsParameterDeclaration(d) || ast.IsBindingElement(d)) && ast.IsIdentifier(d.Name()) {
			// The Go variable keeps its declared type; narrowing does not change it.
			declT := e.m.goType(e.c.GetTypeAtLocation(d.Name()))
			if ast.IsParameterDeclaration(d) && e.isReadonlyArrayParam(d) {
				declT = ReadonlyArrayType
			} else if ast.IsParameterDeclaration(d) && e.isDynRecordParam(d) {
				declT = Dyn
			}
			if ov, ok := e.paramTypeOverride[d]; ok {
				declT = ov
			}
			if isProxyVariable(d) || e.castWriteLocal(d) || e.isLibProtoMethodInit(d) {
				declT = Dyn
			} else if vt := e.initStructView(d); vt != "" {
				declT = vt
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
			isCallTarget := n.Parent != nil && ast.IsCallExpression(n.Parent) && ast.SkipParentheses(n.Parent.Expression()) == n
			if impl := overloadImpl(s); impl != nil && !e.topLevel[s] && !isCallTarget {
				// An overloaded local function is a Go variable of its
				// implementation's signature, not of its first overload's.
				savedErase := e.m.eraseTypeParams
				if len(impl.TypeParameters()) > 0 {
					e.m.eraseTypeParams = true
				}
				sig := e.signature(impl)
				e.m.eraseTypeParams = savedErase
				if strings.HasPrefix(t, "func(") {
					t = "func(" + strings.Join(sig.types, ", ") + ")" + retSuffix(sig.ret)
				}
			} else if impl := e.implOrDecl(d); impl != nil && !isCallTarget && (e.hasReadonlyArrayParam(impl) || e.hasDynRecordParam(impl)) {
				savedErase := e.m.eraseTypeParams
				if len(impl.TypeParameters()) > 0 {
					e.m.eraseTypeParams = true
				}
				sig := e.signature(impl)
				e.m.eraseTypeParams = savedErase
				if strings.HasPrefix(t, "func(") {
					t = "func(" + strings.Join(sig.types, ", ") + ")" + retSuffix(sig.ret)
				}
			}
		}
		if ast.IsEnumDeclaration(d) {
			t = Dyn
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

func (e *Emitter) prefixUnary(n *ast.Node) expr {
	pu := n.AsPrefixUnaryExpression()
	if pu.Operator == ast.KindExclamationToken {
		return expr{c: negateCond(e.condition(pu.Operand)), t: "bool"}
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
		return expr{c: "float64(^" + toInt32Expr(v, e.coerce(v, "float64", pu.Operand), pu.Operand) + ")", t: "float64"}
	}
	e.fail(n, "prefix "+pu.Operator.String())
	return expr{}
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
	if root == n && ast.IsCallExpression(n) && e.builtinMethodExists(object) {
		// m.get?.(k) on a Map (or another built-in whose method is always
		// there): a plain call.
		defer e.chain.enterPlain(n)()
		return e.expr(n)
	}
	var obj expr
	var innerParts *logicalParts
	if ast.IsOptionalChain(object) {
		e.lastLogical = nil
		obj = e.optionalChain(object)
		if lp := e.lastLogical; lp != nil && lp.node == object && lp.t == obj.t && len(lp.arms) == 1 {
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
	leave := e.chain.enter(object, presetVal, root, n)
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
	leave()
	if test == "" {
		// The object cannot be undefined: the chain reads as a plain access.
		if bind == "" {
			if inner.t == "" {
				return inner
			}
			return expr{c: inner.c, t: orDyn(inner.t)}
		}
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
		heads = append(append([]string(nil), innerParts.arms[0].heads...), v+" := "+innerParts.arms[0].keep+"; "+present)
	}
	if innerParts == nil && obj.t == Dyn && ast.IsPropertyAccessExpression(n) && n.Expression() == object {
		propRead := "rt.GetProp(" + v + ", "
		if strings.HasPrefix(inner.c, propRead) && strings.HasSuffix(inner.c, ")") {
			key := inner.c[len(propRead) : len(inner.c)-1]
			optProp := "rt.OptGetProp(" + obj.c + ", " + key + ")"
			if t == Dyn && body == "return "+inner.c {
				return expr{c: optProp, t: Dyn}
			}
			if strings.HasPrefix(keep, "rt.AsStruct[") ||
				strings.HasPrefix(keep, "rt.As[") ||
				strings.HasPrefix(keep, "rt.OptFrom[") ||
				strings.HasPrefix(keep, "rt.AsArray(") ||
				strings.HasPrefix(keep, "rt.RecordFromDyn(") {
				if replaced := strings.Replace(keep, inner.c, optProp, 1); replaced != keep && (bind == "" || !containsIdent(replaced, v)) {
					return expr{c: replaced, t: t}
				}
			}
		}
	}
	e.lastLogical = &logicalParts{
		node:      n,
		arms:      []logicalArm{{heads: heads, keep: keep}},
		right:     strings.TrimSpace(zero),
		t:         t,
		zeroRight: true,
		rawKeep:   inner.c,
		rawKeepT:  inner.t,
	}
	return expr{c: "func()" + ret + " { " + bind + "if " + test + " { return" + zero + " }; " + body + " }()", t: t}
}

func orDyn(t string) string {
	if t == "" {
		return Dyn
	}
	return t
}

// containsIdent reports whether ident appears as a standalone Go identifier
// token in code (outside quoted string literals).
func containsIdent(code, ident string) bool {
	if ident == "" || len(code) < len(ident) {
		return false
	}
	isID := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
	}
	var quote byte
	for i := 0; i < len(code); i++ {
		ch := code[i]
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
		if ch == '"' || ch == '\'' || ch == '`' {
			quote = ch
			continue
		}
		if i+len(ident) <= len(code) && code[i:i+len(ident)] == ident {
			beforeOK := i == 0 || !isID(code[i-1])
			afterOK := i+len(ident) == len(code) || !isID(code[i+len(ident)])
			if beforeOK && afterOK {
				return true
			}
		}
	}
	return false
}

// isPureSimpleGo reports whether a generated Go expression is guaranteed pure,
// non-panicking, and O(1) to evaluate eagerly (literals, plain identifiers,
// nil/rt.Undefined/rt.Null, zero rt.Opt[T]{}, and rt.Some of a pure value).
func isPureSimpleGo(s string) bool {
	if s == "" {
		return false
	}
	switch s {
	case "nil", "true", "false", "rt.Undefined", "rt.Null", "rt.Void{}":
		return true
	}
	if isGoIdent(s) {
		return true
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if _, err := strconv.Unquote(s); err == nil {
			return true
		}
	}
	if (s[0] >= '0' && s[0] <= '9') || ((s[0] == '-' || s[0] == '+') && len(s) > 1 && s[1] >= '0' && s[1] <= '9') {
		if _, err := strconv.ParseFloat(s, 64); err == nil {
			return true
		}
	}
	if strings.HasPrefix(s, "rt.Opt[") && strings.HasSuffix(s, "]{}") {
		return true
	}
	if strings.HasPrefix(s, "rt.Some(") && strings.HasSuffix(s, ")") {
		return isPureSimpleGo(s[len("rt.Some(") : len(s)-1])
	}
	if strings.HasPrefix(s, "rt.Some[") && strings.HasSuffix(s, ")") {
		if idx := strings.Index(s, "]("); idx > 0 {
			return isPureSimpleGo(s[idx+2 : len(s)-1])
		}
	}
	return false
}

// canInferIfType reports whether Go can infer T in rt.If(cond, a, b) without
// an explicit type argument [t].
func canInferIfType(a, b, at, bt, t string) bool {
	if t == Dyn || a == "nil" || b == "nil" || isBareIntLiteral(a) || isBareIntLiteral(b) {
		return false
	}
	if t == "string" || t == "bool" || t == "float64" {
		return true
	}
	if _, ok := isOptType(t); ok {
		optExpr := func(code, exprT string) bool {
			return exprT == t || strings.HasPrefix(code, "rt.Some(") || strings.HasPrefix(code, "rt.Some[") || code == t+"{}"
		}
		return optExpr(a, at) && optExpr(b, bt)
	}
	return at == t && bt == t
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
			if el := obj.t[len("*rt.Array[") : len(obj.t)-1]; hasPrefix(el, "*") {
				// Pointer elements read as nil past the end: undefined
				// already, and the value keeps its type.
				return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: el}
			}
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
				zero := zeroOf(f.typ)
				if f.keepsUndefined {
					zero = "nil"
				}
				return expr{c: "func() bool { o := " + obj.c + "; o." + f.goName + " = " + zero + "; rt.KeyDelete(o, " + key + "); return true }()", t: "bool"}
			}
		}
		return expr{c: "rt.DeleteProp(" + obj.c + ", " + key + ")", t: "bool"}
	}
	e.fail(n, "delete of this target")
	return expr{}
}

// exprReturn emits `return body` for an expression-bodied arrow; a void call
// (such as process.exit()) runs as a statement and returns undefined.
// isSimpleBranchAST reports whether n is a pure literal or identifier node
// (so a non-nested conditional with two simple branches can stay a 1-line rt.If).
func isSimpleBranchAST(n *ast.Node) bool {
	n = ast.SkipParentheses(n)
	if n == nil {
		return false
	}
	switch n.Kind {
	case ast.KindStringLiteral, ast.KindNoSubstitutionTemplateLiteral,
		ast.KindNumericLiteral, ast.KindTrueKeyword, ast.KindFalseKeyword,
		ast.KindNullKeyword, ast.KindIdentifier:
		return true
	case ast.KindPrefixUnaryExpression:
		pu := n.AsPrefixUnaryExpression()
		return (pu.Operator == ast.KindPlusToken || pu.Operator == ast.KindMinusToken) &&
			pu.Operand.Kind == ast.KindNumericLiteral
	}
	return false
}

func (e *Emitter) exprReturn(body *ast.Node, ret string) {
	x := ast.SkipParentheses(body)
	if ast.IsConditionalExpression(x) {
		ce := x.AsConditionalExpression()
		if isSimpleBranchAST(ce.WhenTrue) && isSimpleBranchAST(ce.WhenFalse) {
			e.emitExprReturnVal(e.expr(x), x, ret)
			return
		}
		for ast.IsConditionalExpression(x) {
			ce := x.AsConditionalExpression()
			e.line("if %s {", e.condition(ce.Condition))
			e.indent++
			e.exprReturn(ce.WhenTrue, ret)
			e.indent--
			e.line("}")
			x = ast.SkipParentheses(ce.WhenFalse)
		}
		e.exprReturn(x, ret)
		return
	}
	if isLogicalExpr(x) {
		v, lp := e.lowered(x)
		if lp != nil {
			for _, arm := range lp.arms {
				e.ifHeads(arm.heads, func() { e.emitExprReturnVal(expr{c: arm.keep, t: lp.t}, x, ret) })
			}
			e.emitExprReturnVal(expr{c: lp.right, t: lp.t}, x, ret)
			return
		}
		e.emitExprReturnVal(v, x, ret)
		return
	}
	if ast.IsBinaryExpression(x) && ast.IsAssignmentOperator(x.AsBinaryExpression().OperatorToken.Kind) {
		be := x.AsBinaryExpression()
		if !ast.IsArrayLiteralExpression(be.Left) && !ast.IsObjectLiteralExpression(be.Left) {
			if !e.lowerAssignment(x) {
				e.line("%s", e.assignment(x))
			}
			e.emitExprReturnVal(e.expr(be.Left), x, ret)
			return
		}
	}
	e.emitExprReturnVal(e.expr(body), body, ret)
}

func (e *Emitter) emitExprReturnVal(v expr, body *ast.Node, ret string) {
	if v.t == "" {
		e.line("%s", v.c)
		e.line("return %s", zeroOf(ret))
		return
	}
	if v.t == Dyn && inAsyncFunction(body) && e.mayBePromise(body) {
		// An async arrow's result adopts a promise it is given.
		v = expr{c: "rt.AdoptValue(" + v.c + ")", t: Dyn}
	}
	val := e.coerce(adoptPromise(v, ret), ret, body)
	if ret != "" && canUnwrapReturnIIFE(body) {
		if unwrapped, ok := unwrapZeroParamIIFE(val, ret); ok {
			e.line("%s", unwrapped)
			return
		}
	}
	e.line("return %s", val)
}

// nilBig reports whether a bigint operand is the conversion of undefined or
// null: `x === undefined` on a `bigint | undefined` (a *rt.BigInt) is a nil test.
func nilBig(c string) bool {
	return c == "rt.BigIntFrom(rt.Undefined)" || c == "rt.BigIntFrom(rt.Null)" || c == "rt.BigIntFrom(nil)" || c == "nil"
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
		argExpr := e.expr(arg)
		if argExpr.t == "string" {
			read = "rt.GetIndexStr(" + o + ", " + argExpr.c + ")"
		} else {
			read = "rt.GetIndex(" + o + ", " + e.coerce(argExpr, Dyn, arg) + ")"
		}
	} else {
		return "rt.OptGetProp(" + obj + ", " + strconv.Quote(n.Name().Text()) + ")"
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

// namespaceObject is the module namespace object of a namespace import
// (import * as ns) used as a value: each value export of the module as a
// member, a `let` read live through an accessor. An export the converter
// cannot give as a value (a generic function) is left out.
func (e *Emitter) namespaceObject(ns *ast.Node) string {
	mod := e.plan.namespaceModule(ns)
	if mod == nil {
		return "rt.Value(rt.NewObject())"
	}
	return e.namespaceValue(mod)
}

func (e *Emitter) namespaceValue(mod *ast.Symbol) string {
	// A namespace is one object: built once per package on first use, with a
	// per-file helper so repeated references do not duplicate the initializer.
	if name, ok := e.nsObjs[mod]; ok {
		return name + "()"
	}
	if e.nsObjs == nil {
		e.nsObjs = map[*ast.Symbol]string{}
	}
	name := fmt.Sprintf("ns%d_%s", len(e.nsObjs)+1, e.module.InitFunc)
	e.nsObjs[mod] = name
	v := e.plan.namespaceVar(mod)
	e.pkgLines = append(e.pkgLines,
		"func "+name+"() rt.Value {",
		"\treturn rt.OnceValue(&"+v+", func() rt.Value { return "+e.namespaceObjectValue(mod)+" })",
		"}", "")
	return name + "()"
}

func (e *Emitter) namespaceObjectValue(mod *ast.Symbol) string {
	var accessors strings.Builder // the members, in order
	h := e.plan.hooks()
	isFlat := flatNamespaceOf(mod) != nil
	exports := sortedExports(e.c.GetExportsOfModule(mod))
	if isFlat {
		exports = sourceOrderExports(e.c.GetExportsOfModule(mod))
	}
	for _, exp := range exports {
		if code, ok := e.boundReexportValue(exp); ok {
			fmt.Fprintf(&accessors, ".With(%q, %s)", exp.Name, code)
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
			fmt.Fprintf(&accessors, ".With(%q, %s)", exp.Name, code)
			continue
		}
		if decl.Kind == ast.KindModuleDeclaration && flatNamespaceOf(target) != nil {
			// A flattened namespace: an object of its exports.
			fmt.Fprintf(&accessors, ".With(%q, %s)", exp.Name, e.namespaceValue(target))
			continue
		}
		code, ok := e.foreignValueOf(decl, "")
		var localExpr expr
		isLocal := false
		if !ok {
			localExpr, ok = e.tryIdentExpr(decl.Name())
			if ok {
				code = e.coerce(localExpr, Dyn, decl.Name())
				isLocal = true
			}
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
		if ast.IsVariableDeclaration(decl) {
			if isFlat && isLocal && isGoIdent(localExpr.c) && localExpr.t != "" {
				// A TS namespace object has plain writable data properties backed
				// by the flattened Go variables.
				set := "func(_v rt.Value) { " + localExpr.c + " = " + e.coerce(expr{c: "_v", t: Dyn}, localExpr.t, decl) + " }"
				fmt.Fprintf(&accessors, ".DefineVar(%q, func() rt.Value { return %s }, %s)", exp.Name, code, set)
				continue
			}
			fmt.Fprintf(&accessors, ".DefineAccessor(%q, func() rt.Value { return %s }, nil)", exp.Name, code)
			continue
		}
		fmt.Fprintf(&accessors, ".With(%q, %s)", exp.Name, code)
	}
	return "rt.Value(rt.NewObject()" + accessors.String() + ")"
}

// tryIdentExpr is the declaration name n as a typed Go expression, or false
// when the converter cannot give it as one.
func (e *Emitter) tryIdentExpr(n *ast.Node) (v expr, ok bool) {
	saved := len(e.Unsupported)
	defer func() {
		if r := recover(); r != nil {
			e.Unsupported = e.Unsupported[:saved]
			v, ok = expr{}, false
		}
	}()
	return e.identifier(n), true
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

// builtinMethodExists reports x.m naming a method of a built-in Map, Set,
// array or string, which is never undefined.
func (e *Emitter) builtinMethodExists(callee *ast.Node) bool {
	callee = ast.SkipParentheses(callee)
	if !ast.IsPropertyAccessExpression(callee) || ast.IsOptionalChain(callee.Expression()) {
		return false
	}
	s := e.c.GetSymbolAtLocation(callee.Name())
	if s == nil || s.Flags&ast.SymbolFlagsMethod == 0 || !e.isLib(s) {
		return false
	}
	t := e.objectType(callee.Expression())
	if t == nil {
		return false
	}
	g := e.m.goType(t)
	return e.m.isString(t) || hasPrefix(g, "*rt.Array[") || hasPrefix(g, "*rt.OrderedMap[") || hasPrefix(g, "*rt.OrderedSet[")
}

// thisFuncValue is a function declaration that reads `this` (function
// Node(this: Node, kind) { this.kind = kind }) used as a value rather than
// called: an rt.ThisFunc, so new f(...) gives it a fresh object as this
// (rt.Construct) and f.call(obj, ...) passes obj.
func (e *Emitter) thisFuncValue(n, d *ast.Node, name string) (expr, bool) {
	if !ast.IsFunctionDeclaration(d) || d.Body() == nil {
		return expr{}, false
	}
	if p := n.Parent; p != nil && ast.IsCallExpression(p) && ast.SkipParentheses(p.Expression()) == n {
		return expr{}, false
	}
	params := d.Parameters()
	if len(params) == 0 || !ast.IsIdentifier(params[0].Name()) || params[0].Name().Text() != "this" {
		return expr{}, false
	}
	var callArgs []string
	thisT := e.paramType(params[0])
	self := "this"
	if thisT != Dyn && thisT != "" {
		self = "self"
	}
	callArgs = append(callArgs, self)
	for i, p := range params[1:] {
		pd := p.AsParameterDeclaration()
		t := e.paramType(p)
		if pd.DotDotDotToken != nil {
			el := Dyn
			if hasPrefix(t, "*rt.Array[") {
				el = t[len("*rt.Array[") : len(t)-1]
			}
			callArgs = append(callArgs, "rt.RestOf(args, "+strconv.Itoa(i)+", "+dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, p), el)+")...")
			break
		}
		callArgs = append(callArgs, e.coerce(expr{c: "rt.ArgAt(args, " + strconv.Itoa(i) + ")", t: Dyn}, t, p))
	}
	retT := ""
	if sig := e.c.GetSignatureFromDeclaration(d); sig != nil {
		retT = e.m.goType(e.c.GetReturnTypeOfSignature(sig))
	}
	call := name + "(" + strings.Join(callArgs, ", ") + ")"
	body := call + "; return rt.Undefined"
	if retT != "" {
		body = "return " + e.coerce(expr{c: call, t: retT}, Dyn, n)
	}
	isPure := false
	if self == "self" {
		conv := e.coerce(expr{c: "this", t: Dyn}, thisT, params[0])
		if _, _, ok := e.pureThisCtor(d); ok {
			isPure = true
			body = "if rt.IsNewTarget(this) { return xnew_" + name + "(" + strings.Join(callArgs[1:], ", ") + ") }; self := " + conv + "; " + body
		} else {
			// this has a Go type: new allocates it; a call converts this to it.
			alloc := "rt.NewObject()"
			allocT := "*rt.Object"
			construct := call
			if strings.HasPrefix(thisT, "*") && e.plan.structOf(thisT) != nil {
				alloc = "&" + thisT[1:] + "{}"
				allocT = thisT
				// An empty constructor body assigns no properties; otherwise track
				// insertion order during construction without defer overhead.
				if b := d.Body(); b != nil && ast.IsBlock(b) && len(b.AsBlock().Statements.Nodes) == 0 {
					construct = call
				} else {
					construct = "rt.KeyFresh(self); " + call + "; rt.KeyDone(self)"
				}
			}
			body = "var self " + thisT + "; if rt.IsNewTarget(this) { self = " + e.coerce(expr{c: alloc, t: allocT}, thisT, params[0]) + "; " + construct + "; return self }; self = " + conv + "; " + body
		}
	}
	// Cache top-level struct constructors as *rt.CtorFunc so Construct0..4 can
	// dispatch directly to the typed allocator without boxing or []Value slices.
	if self == "self" && retT == "" && strings.HasPrefix(thisT, "*") && e.plan.structOf(thisT) != nil &&
		e.plan.nameOf(d) == name && !strings.Contains(name, ".") && len(d.TypeParameters()) == 0 &&
		!ast.HasSyntacticModifier(d, ast.ModifierFlagsAsync) && !isGeneratorNode(d) {
		_, isOpt := e.optParamFuncType(d)
		canTypedNew := !isOpt
		var newParamDecls, newArgNames []string
		for i, p := range params[1:] {
			pd := p.AsParameterDeclaration()
			if pd.DotDotDotToken != nil || !ast.IsIdentifier(p.Name()) {
				canTypedNew = false
				break
			}
			pt := e.paramType(p)
			an := "_a" + strconv.Itoa(i)
			newParamDecls = append(newParamDecls, an+" "+pt)
			newArgNames = append(newArgNames, an)
		}
		if canTypedNew {
			callFn := "func(this rt.Value, args ...rt.Value) rt.Value { " + body + " }"
			var newFn string
			if isPure {
				newFn = "xnew_" + name
			} else {
				newCall := name + "(" + strings.Join(append([]string{"self"}, newArgNames...), ", ") + ")"
				newConstruct := "rt.KeyFresh(self); " + newCall + "; rt.KeyDone(self)"
				if b := d.Body(); b != nil && ast.IsBlock(b) && len(b.AsBlock().Statements.Nodes) == 0 {
					newConstruct = newCall
				}
				newFn = "func(" + strings.Join(newParamDecls, ", ") + ") " + thisT + " { self := &" + thisT[1:] + "{}; " + newConstruct + "; return self }"
			}
			for alias, pkg := range e.importAliases {
				if usesQualifier(callFn, alias) || usesQualifier(newFn, alias) {
					e.plan.typesImports[alias] = pkg
				}
			}
			vName := e.plan.ctorFuncVar(name, callFn, newFn)
			return expr{c: "rt.Value(" + vName + ")", t: Dyn}, true
		}
	}
	return expr{c: "rt.Value(rt.ThisFunc(func(this rt.Value, args ...rt.Value) rt.Value { " + body + " }))", t: Dyn}, true
}

// providedGlobal reports whether s is a global the environment provides: one
// declared in the default library, in a declaration package (@types/node), or
// only by ambient declarations in the program (declare function setTimeout),
// which are not emitted, so the name means the global at run time.
func (e *Emitter) providedGlobal(s *ast.Symbol) bool {
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	if e.isLib(s) || e.plan.external(s.Declarations[0]) {
		return true
	}
	for _, d := range s.Declarations {
		if d.Flags&ast.NodeFlagsAmbient == 0 {
			return false
		}
	}
	return true
}

// optParamFuncType is the Go type of non-generic function declaration d
// (its implementation) when a defaulted parameter makes it differ from its
// TypeScript type's mapping (the parameter arrives as rt.Opt).
func (e *Emitter) optParamFuncType(d *ast.Node) (string, bool) {
	if !ast.IsFunctionDeclaration(d) {
		return "", false
	}
	d = e.implOrDecl(d)
	if d.Body() == nil || len(d.TypeParameters()) > 0 {
		return "", false
	}
	has := false
	for _, p := range d.Parameters() {
		pd := p.AsParameterDeclaration()
		if pd.Initializer != nil && !e.callerSafe(pd.Initializer) && ast.IsIdentifier(p.Name()) {
			has = true
		} else if !ast.IsIdentifier(p.Name()) || pd.DotDotDotToken != nil || p.Name().Text() == "this" {
			return "", false
		}
	}
	if !has {
		return "", false
	}
	sig := e.signature(d)
	return "func(" + strings.Join(sig.types, ", ") + ")" + retSuffix(sig.ret), true
}

// overloadImpl is the implementation (the declaration with a body) of an
// overloaded function, or nil when s is not overloaded.
func overloadImpl(s *ast.Symbol) *ast.Node {
	if s == nil || len(s.Declarations) < 2 {
		return nil
	}
	for _, d := range s.Declarations {
		if ast.IsFunctionDeclaration(d) && d.Body() != nil {
			return d
		}
	}
	return nil
}
