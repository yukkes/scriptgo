package emit

import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/jsnum"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// namespaceMember resolves ns.name where ns is `import * as ns` or
// `export * as ns` of a program module: the member is that module's top-level
// declaration.
func (e *Emitter) namespaceMember(n *ast.Node) (expr, bool) {
	object := n.Expression()
	var objSym *ast.Symbol
	switch {
	case ast.IsIdentifier(object):
		objSym = e.c.GetSymbolAtLocation(object)
	case ast.IsPropertyAccessExpression(object):
		objSym = e.c.GetSymbolAtLocation(object.Name())
	default:
		return expr{}, false
	}
	d := e.plan.declarationOf(objSym)
	if objSym != nil && objSym.Flags&ast.SymbolFlagsAlias != 0 {
		if t := e.c.GetAliasedSymbol(objSym); t != nil {
			objSym = t
		}
	}
	if ns := flatNamespaceOf(objSym); ns != nil {
		d = ns
	}
	if d == nil || (!ast.IsSourceFile(d) && d.Kind != ast.KindNamespaceExport && !isFlatNamespaceDecl(d)) {
		return expr{}, false
	}
	if ast.IsSourceFile(d) {
		jm := e.plan.byFile[d.AsSourceFile()]
		if jm == nil || jm.IsJSON {
			return expr{}, false
		}
	}
	member := e.plan.declarationOf(e.c.GetSymbolAtLocation(n.Name()))
	name := e.plan.nameOf(member)
	if name == "" {
		e.fail(n, "namespace member that is not a top-level declaration")
	}
	t := e.goTypeOf(n)
	if member != nil && ast.IsVariableDeclaration(member) {
		t = e.declaredType(member)
	} else if member != nil && ast.IsEnumDeclaration(member) {
		t = Dyn
	}
	return expr{c: name, t: t}, true
}

func (e *Emitter) propertyAccess(n *ast.Node) expr {
	pa := n.AsPropertyAccessExpression()
	if pa.QuestionDotToken != nil && !e.chain.plainRoot[n] {
		e.fail(n, "optional chaining")
	}
	if x, ok := e.namespaceMember(n); ok {
		return x
	}
	if ast.IsIdentifier(pa.Expression) && pa.Expression.Text() == "arguments" && pa.Name().Text() == "length" {
		if x, ok := e.argumentsLength(pa.Expression); ok {
			return x
		}
	}
	// globalThis.crypto / globalThis.performance are the Node globals.
	if ast.IsIdentifier(pa.Expression) && pa.Expression.Text() == "globalThis" {
		switch pa.Name().Text() {
		case "crypto":
			e.useAlias("node_crypto", "scriptgo/rt/node/crypto")
			return expr{c: "node_crypto.WebCrypto()", t: Dyn}
		case "performance":
			e.useAlias("node_perf_hooks", "scriptgo/rt/node/perfhooks")
			return expr{c: "node_perf_hooks.Performance", t: Dyn}
		}
	}
	// E.A of a program enum: the member's constant (or a read of the enum
	// object when the value is computed at run time).
	if s := e.c.GetSymbolAtLocation(n.Name()); s != nil && s.Flags&ast.SymbolFlagsEnumMember != 0 && !e.isLib(s) &&
		s.ValueDeclaration != nil && !ast.GetSourceFileOfNode(s.ValueDeclaration).IsDeclarationFile {
		if x, ok := e.enumMemberValue(s); ok {
			return x
		}
	}
	// A member of an enum declared by a package's .d.ts is its constant
	// value, known at compile time.
	if s := e.c.GetSymbolAtLocation(n.Name()); s != nil && len(s.Declarations) > 0 &&
		(s.Flags&ast.SymbolFlagsEnumMember != 0 || (s.Flags&ast.SymbolFlagsProperty != 0 && ast.HasSyntacticModifier(s.Declarations[0], ast.ModifierFlagsReadonly))) {
		// (or a readonly constant member, like `declare const Role: { readonly USER: "user" }`)
		if f := ast.GetSourceFileOfNode(s.Declarations[0]); f != nil && f.IsDeclarationFile && !e.isLib(s) {
			if lt := e.typeOf(n); lt != nil && lt.Flags()&(checker.TypeFlagsStringLiteral|checker.TypeFlagsNumberLiteral) != 0 {
				switch v := lt.AsLiteralType().Value().(type) {
				case string:
					return expr{c: strconv.Quote(v), t: "string"}
				case jsnum.Number:
					return expr{c: e.numberCode(float64(v)), t: "float64"}
				}
			}
		}
	}
	if ast.IsIdentifier(pa.Expression) {
		// A value of another workspace package is read like any value of
		// its Go type (see identifier), not as a binding member.
		if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(pa.Expression)]; ok && (ref.isNamespace || ref.isDefault || !strings.HasPrefix(ref.spec.Alias, "ws_")) {
			e.useAlias(ref.spec.Alias, ref.spec.Package)
			prop := n.Name().Text()
			t := e.goTypeOf(n)
			if ref.spec.dynSet[prop] || t == "" {
				t = Dyn
			}
			if !ref.isNamespace && !ref.isDefault && ref.spec.dynMember[prop] {
				// A property the binding reads dynamically (expect.not).
				return expr{c: "rt.GetProp(" + ref.spec.Alias + "." + GoExportName(ref.exportName) + ", " + strconv.Quote(prop) + ")", t: Dyn}
			}
			c := ref.spec.Alias + "." + GoExportName(ref.exportName) + "." + GoExportName(prop)
			if ref.isNamespace || ref.isDefault {
				c = ref.spec.Alias + "." + GoExportName(prop)
			}
			if hasPrefix(t, "func(") && !strings.HasPrefix(ref.spec.Alias, "ws_") {
				// An adapter function used as a value (see identifier).
				return expr{c: "rt.Value(" + c + ")", t: Dyn}
			}
			return expr{c: c, t: t}
		}
	}
	name := n.Name().Text()
	object := pa.Expression
	if object.Kind == ast.KindMetaProperty {
		switch name {
		case "url":
			return expr{c: strconv.Quote("file://" + e.sf.FileName()), t: "string"}
		case "filename":
			return expr{c: strconv.Quote(e.sf.FileName()), t: "string"}
		case "dirname":
			return expr{c: strconv.Quote(filepath.Dir(e.sf.FileName())), t: "string"}
		}
	}
	if id, lib := e.libIdentifier(object); lib && id == "Math" {
		if c := map[string]string{"PI": "math.Pi", "E": "math.E", "LN2": "math.Ln2", "LN10": "math.Ln10",
			"LOG2E": "math.Log2E", "LOG10E": "math.Log10E", "SQRT2": "math.Sqrt2", "SQRT1_2": "(1 / math.Sqrt2)"}[name]; c != "" {
			e.use("math")
			return expr{c: c, t: "float64"}
		}
		unary := map[string]string{"floor": "math.Floor", "ceil": "math.Ceil", "abs": "math.Abs", "sqrt": "math.Sqrt",
			"trunc": "math.Trunc", "log": "math.Log", "exp": "math.Exp", "sin": "math.Sin", "cos": "math.Cos",
			"log2": "math.Log2", "log10": "math.Log10", "cbrt": "math.Cbrt"}
		if fn := unary[name]; fn != "" {
			e.use("math")
			return expr{c: fn, t: "func(float64) float64"}
		}
		if name == "round" {
			return expr{c: "rt.MathRound", t: "func(float64) float64"}
		}
		if name == "sign" {
			return expr{c: "rt.MathSign", t: "func(float64) float64"}
		}
		if fn := map[string]string{"max": "rt.MathMax", "min": "rt.MathMin", "hypot": "rt.MathHypot"}[name]; fn != "" {
			return expr{c: fn, t: "func(...float64) float64"}
		}
		e.fail(n, "Math."+name)
	}
	if id, lib := e.libIdentifier(object); lib && id == "process" {
		e.useAlias("node_process", "scriptgo/rt/node/process")
		switch name {
		case "env":
			return expr{c: "node_process.Env", t: "*rt.Record[rt.Opt[string]]"}
		case "argv":
			return expr{c: "node_process.Argv", t: "*rt.Array[string]"}
		case "pid":
			return expr{c: "node_process.Pid", t: "float64"}
		case "platform":
			return expr{c: "node_process.Platform", t: "string"}
		case "arch":
			return expr{c: "node_process.Arch", t: "string"}
		case "version":
			return expr{c: "node_process.Version", t: "string"}
		case "stdin":
			return expr{c: "node_process.Stdin", t: "*node_process.StreamReader"}
		case "stdout":
			return expr{c: "node_process.Stdout", t: "*node_process.StreamWriter"}
		case "stderr":
			return expr{c: "node_process.Stderr", t: "*node_process.StreamWriter"}
		}
		t := e.goTypeOf(n)
		if hasPrefix(t, "func(") {
			return expr{c: "rt.GetProp(node_process.Self(), " + strconv.Quote(name) + ")", t: Dyn}
		}
		return expr{c: "node_process." + GoExportName(name), t: t}
	}
	if x, ok := e.libProtoMethod(n); ok {
		return x
	}
	if id, lib := e.libIdentifier(object); lib && id == "Date" && name == "now" {
		// Date.now as a value (a call is handled by builtinCall).
		return expr{c: "rt.DateNow", t: "func() float64"}
	}
	if id, lib := e.libIdentifier(object); lib {
		if x, ok := e.libStaticValue(id, name); ok {
			return x
		}
	}
	if id, lib := e.libIdentifier(object); lib && id == "Number" {
		switch name {
		case "MAX_SAFE_INTEGER":
			return expr{c: "9007199254740991.0", t: "float64"}
		case "MIN_SAFE_INTEGER":
			return expr{c: "-9007199254740991.0", t: "float64"}
		case "POSITIVE_INFINITY":
			e.use("math")
			return expr{c: "math.Inf(1)", t: "float64"}
		case "NEGATIVE_INFINITY":
			e.use("math")
			return expr{c: "math.Inf(-1)", t: "float64"}
		case "NaN":
			e.use("math")
			return expr{c: "math.NaN()", t: "float64"}
		case "EPSILON":
			return expr{c: "2.220446049250313e-16", t: "float64"}
		case "MAX_VALUE":
			e.use("math")
			return expr{c: "math.MaxFloat64", t: "float64"}
		case "MIN_VALUE":
			e.use("math")
			return expr{c: "math.SmallestNonzeroFloat64", t: "float64"}
		}
	}
	if id, lib := e.libIdentifier(object); lib && id == "Symbol" {
		switch name {
		case "iterator":
			return expr{c: "rt.SymbolIterator", t: Dyn}
		case "dispose":
			return expr{c: "rt.SymbolDispose", t: Dyn}
		case "asyncDispose":
			return expr{c: "rt.SymbolAsyncDispose", t: Dyn}
		case "toStringTag":
			return expr{c: "rt.SymbolToStringTag", t: Dyn}
		}
	}
	// (C as any).prototype: the class's prototype all the same.
	if inner := skipCasts(object); name == "prototype" && inner != object && ast.IsIdentifier(inner) {
		if s := e.c.GetSymbolAtLocation(inner); s != nil && !e.isLib(s) {
			if cls := e.classRef(s); cls != "" {
				if decl := e.plan.declarationOf(s); decl != nil && len(e.plan.protoMethods(decl)) > 0 {
					pkg, local, _ := strings.Cut(cls, ".")
					if local == "" {
						pkg, local = "", cls
					} else {
						pkg += "."
					}
					return expr{c: pkg + "Proto_" + local + "()", t: Dyn}
				}
			}
		}
	}
	if ast.IsIdentifier(object) {
		if s := e.c.GetSymbolAtLocation(object); s != nil && !e.isLib(s) {
			if cls := e.classRef(s); cls != "" {
				if name == "prototype" {
					pkg, local, _ := strings.Cut(cls, ".")
					if local == "" {
						pkg, local = "", cls
					} else {
						pkg += "."
					}
					if decl := e.plan.declarationOf(s); decl != nil && len(e.plan.protoMethods(decl)) > 0 {
						return expr{c: pkg + "Proto_" + local + "()", t: Dyn}
					}
					return expr{c: "rt.SymbolFor(" + strconv.Quote("prototype:"+local) + ")", t: Dyn}
				}
				t := e.goTypeOf(n)
				if t == "" {
					t = Dyn
				}
				memberName := e.plan.memberGoName(name)
				if ast.IsPrivateIdentifier(n.Name()) {
					memberName = privateGoName(name)
				}
				return expr{c: cls + "_" + memberName, t: t}
			}
		}
	}
	objType := e.objectType(object)
	obj := e.expr(object)
	switch {
	case name == "length" && (e.m.isString(objType) || obj.t == "string"):
		return expr{c: "rt.StrLen(" + e.coerce(obj, "string", object) + ")", t: "float64"}
	case (name == "length" || name == "byteLength") && obj.t == "*rt.Bytes":
		return expr{c: obj.c + ".Length()", t: "float64"}
	case name == "length" && (obj.t == "*rt.Uint16Array" || obj.t == "*rt.Int32Array" || obj.t == "*rt.Float32Array"):
		return expr{c: obj.c + ".Length()", t: "float64"}
	case name == "length" && hasPrefix(obj.t, "func("):
		// A function's length: its declared parameter count.
		return expr{c: "rt.FuncLength(" + obj.c + ")", t: "float64"}
	case name == "length" && (hasPrefix(obj.t, "*rt.Array[") || obj.t == ReadonlyArrayType):
		return expr{c: obj.c + ".Length()", t: "float64"}
	case name == "size" && (hasPrefix(obj.t, "*rt.OrderedMap[") || hasPrefix(obj.t, "*rt.OrderedSet[")):
		return expr{c: obj.c + ".Size()", t: "float64"}
	case obj.t == "*rt.RegExp" && (name == "lastIndex" || name == "source" || name == "flags"):
		t := map[string]string{"lastIndex": "float64", "source": "string", "flags": "string"}[name]
		return expr{c: obj.c + "." + map[string]string{"lastIndex": "LastIndex", "source": "Source", "flags": "Flags"}[name], t: t}
	case hasPrefix(obj.t, "*rt.GenResult[") && (name == "value" || name == "done"):
		if name == "done" {
			return expr{c: obj.c + ".Done", t: "bool"}
		}
		inner := obj.t[len("*rt.GenResult[") : len(obj.t)-1]
		if inner != Dyn && e.goTypeOf(n) == inner {
			return expr{c: obj.c + ".Value", t: inner}
		}
		return expr{c: obj.c + ".GetValue()", t: Dyn}
	case obj.t == "*node_fetch.Response":
		switch name {
		case "status":
			return expr{c: obj.c + ".Status", t: "float64"}
		case "statusText":
			return expr{c: obj.c + ".StatusText", t: "string"}
		case "ok":
			return expr{c: obj.c + ".Ok", t: "bool"}
		case "url":
			return expr{c: obj.c + ".Url", t: "string"}
		case "headers":
			return expr{c: obj.c + ".Headers", t: "*node_fetch.Headers"}
		case "body":
			return expr{c: obj.c + ".BodyStream()", t: "*rt.AsyncGenerator[*rt.Bytes]"}
		}
	case obj.t == "*rt.AbortController" && name == "signal":
		return expr{c: obj.c + ".Signal", t: "*rt.AbortSignal"}
	case obj.t == "*rt.AbortSignal" && name == "aborted":
		return expr{c: obj.c + ".Aborted", t: "bool"}
	case obj.t == "*rt.AbortSignal" && name == "reason":
		return expr{c: obj.c + ".Reason", t: Dyn}
	case obj.t == "*rt.Error" && (name == "message" || name == "name" || name == "stack" || name == "cause" || name == "code"):
		f := map[string]string{"message": "Message", "name": "Name", "stack": "Stack", "cause": "Cause", "code": "Code"}[name]
		t := map[string]string{"message": "string", "name": "string", "stack": "string", "cause": Dyn, "code": Dyn}[name]
		return expr{c: obj.c + "." + f, t: t}
	case obj.t == "*rt.Bytes" && name == "buffer":
		return expr{c: obj.c, t: "*rt.Bytes"}
	case obj.t == "*rt.Bytes" && name == "byteOffset":
		return expr{c: "0.0", t: "float64"}
	case obj.t == "*rt.SharedArrayBuffer" && name == "byteLength":
		return expr{c: obj.c + ".ByteLength()", t: "float64"}
	case (obj.t == "*rt.Int32Array" || obj.t == "*rt.Float32Array") && name == "length":
		return expr{c: obj.c + ".Length()", t: "float64"}
	case obj.t == "*rt.DataView" && name == "byteLength":
		return expr{c: "float64(" + obj.c + ".ByteLength)", t: "float64"}
	case obj.t == "*rt.DataView" && name == "byteOffset":
		return expr{c: "float64(" + obj.c + ".ByteOffset)", t: "float64"}
	case obj.t == "*node_url.URLSearchParams" && name == "size":
		return expr{c: obj.c + ".Size()", t: "float64"}
	case obj.t == "*rt.SegmentData" && (name == "segment" || name == "index" || name == "input" || name == "isWordLike"):
		f := map[string]string{"segment": "Segment", "index": "Index", "input": "Input", "isWordLike": "IsWordLike"}[name]
		t := map[string]string{"segment": "string", "index": "float64", "input": "string", "isWordLike": Dyn}[name]
		return expr{c: obj.c + "." + f, t: t}
	case e.plan.unionOf(obj.t) != nil:
		u := e.plan.unionOf(obj.t)
		if name == u.tagProp {
			return expr{c: obj.c + "." + u.tagMethod + "()", t: "string"}
		}
		return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
	case e.plan.structOf(obj.t) != nil:
		st := e.plan.structOf(obj.t)
		if f, ok := st.fieldMap[name]; ok {
			return expr{c: obj.c + "." + f.goName, t: f.typ}
		}
		return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
	case e.plan.isBoundType(obj.t) != nil && !isWorkspaceType(obj.t):
		if e.plan.isBoundType(obj.t).dynMember[name] {
			return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
		}
		t := e.goTypeOf(n)
		if t == "" {
			t = Dyn
		}
		// A getter of another workspace package's class is its Get_ method.
		if s := e.c.GetSymbolAtLocation(n.Name()); s != nil && s.Flags&ast.SymbolFlagsGetAccessor != 0 && e.plan.declaredInWorkspace(e.plan.declarationOf(s)) {
			return expr{c: obj.c + ".Get_" + name + "()", t: t}
		}
		// The adapter's Go field type is not known here: a value the program
		// will convert anyway (primitives, its own structs and collections)
		// is read as rt.Value and converted where it is used.
		if e.plan.isBoundType(t) == nil {
			return expr{c: obj.c + "." + GoExportName(name), t: Dyn}
		}
		return expr{c: obj.c + "." + GoExportName(name), t: t}
	case isClassPointer(obj.t) || isClassInterface(obj.t):
		goProp := e.memberPropGoName(n.Name())
		s := e.c.GetSymbolAtLocation(n.Name())
		if s != nil && s.Flags&ast.SymbolFlagsGetAccessor != 0 {
			target := obj.c
			if object.Kind == ast.KindThisKeyword {
				target = e.virtualThis(n.Name())
			}
			getName := "Get_" + name
			if ast.IsPrivateIdentifier(n.Name()) {
				getName = "Get_" + privateGoName(n.Name().Text())
			}
			t := e.goTypeOf(n)
			for _, d := range s.Declarations {
				if ast.IsGetAccessorDeclaration(d) {
					if gt := e.signature(d).ret; gt != "" && !e.isTypeParamName(gt) {
						t = gt
					}
					break
				}
			}
			return expr{c: target + "." + getName + "()", t: t}
		}
		if s != nil && s.Flags&ast.SymbolFlagsMethod != 0 {
			target := obj.c
			if object.Kind == ast.KindThisKeyword {
				target = e.virtualThis(n.Name())
			}
			t := e.goTypeOf(n)
			if t == "" {
				t = Dyn
			}
			if cls, goCls := e.hookedMethodAt(n); cls != nil && t != Dyn {
				// A replaceable method read as a value: the instance's
				// replacement, else its own body (not the hooked method,
				// which would find a later replacement: the original a
				// replacement calls).
				inst := target
				if isClassInterface(obj.t) {
					inst = target + ".As_" + goCls + "()"
				}
				v := e.fresh("m")
				return expr{c: "func() " + t + " { " + v + " := " + inst + "; if _f, ok := " + v + ".OverrideGet(" + strconv.Quote(n.Name().Text()) + "); ok { return " +
					e.coerce(expr{c: "_f", t: Dyn}, t, nil) + " }; return " + v + "." + goProp + "_impl }()", t: t}
			}
			return expr{c: target + "." + goProp, t: t}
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
			if decl := e.declaringClass(s); decl != nil {
				return expr{c: obj.c + e.asMethod(decl) + "." + goProp, t: t}
			}
			return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
		}
		if s != nil && !e.isLib(s) && len(s.Declarations) > 0 && !e.plan.external(s.Declarations[0]) && !e.isClassMember(s) {
			// Not a member of a class (a property of the type the object is
			// narrowed to, e.g. this after an assertion): dynamic.
			return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
		}
		return expr{c: obj.c + "." + goProp, t: t}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + strconv.Quote(name) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn || e.isTypeParamName(obj.t) || hasPrefix(obj.t, "*rt.Generator[") || hasPrefix(obj.t, "*rt.AsyncGenerator["):
		return expr{c: "rt.GetProp(" + obj.c + ", \"" + name + "\")", t: Dyn}
	}
	if hasPrefix(obj.t, "rt.Opt[") {
		return expr{c: "rt.GetProp(" + e.coerce(obj, Dyn, object) + ", " + strconv.Quote(name) + ")", t: Dyn}
	}
	if hasPrefix(obj.t, "*rt.Array[") || hasPrefix(obj.t, "*rt.OrderedMap[") || hasPrefix(obj.t, "*rt.OrderedSet[") || obj.t == "string" {
		// A member an interface adds to an array (NodeArray.pos), or a
		// built-in method read as a value (array.fill): dynamic.
		return expr{c: "rt.GetProp(" + obj.c + ", " + strconv.Quote(name) + ")", t: Dyn}
	}
	e.fail(n, "property "+name+" of "+obj.t)
	return expr{}
}

func (e *Emitter) elementAccess(n *ast.Node) expr {
	ea := n.AsElementAccessExpression()
	if ea.QuestionDotToken != nil && !e.chain.plainRoot[n] {
		e.fail(n, "optional chaining")
	}
	// E["A"] of a program enum, like E.A.
	if lit := ast.SkipParentheses(ea.ArgumentExpression); ast.IsStringLiteralLike(lit) && e.isEnumObject(ea.Expression) {
		if p := e.c.GetPropertyOfType(e.c.GetTypeAtLocation(ea.Expression), lit.Text()); p != nil && p.Flags&ast.SymbolFlagsEnumMember != 0 && !e.isLib(p) {
			if x, ok := e.enumMemberValue(p); ok {
				return x
			}
		}
	}
	obj := e.expr(ea.Expression)
	arg := ea.ArgumentExpression
	switch {
	case obj.t == "*rt.Bytes" || obj.t == "*rt.Float32Array" || obj.t == "*rt.Int32Array" || obj.t == "*rt.Uint16Array":
		return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: "float64"}
	case obj.t == ReadonlyArrayType:
		return expr{c: obj.c + ".AtValue(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Array[") && e.chain.inChain[n]:
		// The end of an optional chain yields undefined past the array's end.
		// Pointer elements read as nil there, which is undefined already:
		// the chain goes on typed.
		if el := obj.t[len("*rt.Array[") : len(obj.t)-1]; hasPrefix(el, "*") {
			return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: el}
		}
		return expr{c: "rt.ArrayElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Array["):
		el := obj.t[len("*rt.Array[") : len(obj.t)-1]
		if want := e.contextualGoType(n); want == "rt.Opt["+el+"]" {
			// Read where T | undefined is wanted: undefined past the end,
			// not T's zero value.
			return expr{c: obj.c + ".AtOpt(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: want}
		}
		return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: el}
	case obj.t == "string" || e.m.isString(e.objectType(ea.Expression)):
		return expr{c: "rt.StrCharAt(" + e.coerce(obj, "string", ea.Expression) + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: "string"}
	case hasPrefix(obj.t, "rt.Opt["):
		argExpr := e.expr(arg)
		if argExpr.t == "string" {
			return expr{c: "rt.GetIndexStr(" + e.coerce(obj, Dyn, ea.Expression) + ", " + argExpr.c + ")", t: Dyn}
		}
		return expr{c: "rt.GetIndex(" + e.coerce(obj, Dyn, ea.Expression) + ", " + e.coerce(argExpr, Dyn, arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Record[") && e.chain.inChain[n]:
		return expr{c: obj.c + ".Elem(" + e.coerce(e.expr(arg), "string", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + e.coerce(e.expr(arg), "string", arg) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn && ast.IsStringLiteral(arg):
		return expr{c: "rt.GetProp(" + obj.c + ", \"" + arg.Text() + "\")", t: Dyn}
	case obj.t == Dyn || e.plan.structOf(obj.t) != nil || isClassPointer(obj.t) || isClassInterface(obj.t) || e.plan.unionOf(obj.t) != nil || e.isTypeParamName(obj.t):
		argExpr := e.expr(arg)
		if argExpr.t == "string" {
			return expr{c: "rt.GetIndexStr(" + obj.c + ", " + argExpr.c + ")", t: Dyn}
		}
		return expr{c: "rt.GetIndex(" + obj.c + ", " + e.coerce(argExpr, Dyn, arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.OrderedMap[") || hasPrefix(obj.t, "*rt.OrderedSet[") || hasPrefix(obj.t, "*rt.Iter["):
		// m[Symbol.toStringTag], m[Symbol.iterator], ...: read dynamically.
		argExpr := e.expr(arg)
		if argExpr.t == "string" {
			return expr{c: "rt.GetIndexStr(" + obj.c + ", " + argExpr.c + ")", t: Dyn}
		}
		return expr{c: "rt.GetIndex(" + obj.c + ", " + e.coerce(argExpr, Dyn, arg) + ")", t: Dyn}
	}
	e.fail(n, "element access on "+obj.t)
	return expr{}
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
	if decl != nil && e.plan.classes[decl] == "" {
		// Declared by a base class outside this package (another workspace
		// package or a bound adapter): reached through the embedded base.
		return "this"
	}
	if decl == nil || e.plan.base[decl] == nil {
		return "this.self"
	}
	var tpUse string
	if e.plan.classKeepsGenerics(decl) {
		_, tpUse = e.typeParams(decl)
	}
	return "this.self.(" + e.plan.nameOf(decl) + "Like" + tpUse + ")"
}

func enclosingClass(n *ast.Node) *ast.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if ast.IsClassLike(p) {
			return p
		}
	}
	return nil
}

// exprAs emits n converted to the Go type t (used where a builtin method is
// chosen from n's checker type but n may be held dynamically).
func (e *Emitter) exprAs(n *ast.Node, t string) string {
	x := e.expr(n)
	if x.t == t || t == "" {
		return x.c
	}
	return e.coerce(x, t, n)
}

// implementationOf returns the implementation of an overloaded function or
// method when decl is one of its body-less overload signatures, else nil.
func (e *Emitter) implementationOf(decl *ast.Node) *ast.Node {
	if decl != nil && decl.Body() == nil && ast.IsConstructorDeclaration(decl) && decl.Parent != nil {
		// A constructor overload: the class's constructor with a body.
		for _, m := range decl.Parent.Members() {
			if ast.IsConstructorDeclaration(m) && m.Body() != nil {
				return m
			}
		}
		return nil
	}
	if decl == nil || decl.Body() != nil || decl.Name() == nil {
		return nil
	}
	if !ast.IsFunctionDeclaration(decl) && !ast.IsMethodDeclaration(decl) {
		return nil
	}
	sym := e.c.GetSymbolAtLocation(decl.Name())
	if sym == nil {
		return nil
	}
	for _, d := range sym.Declarations {
		if d != decl && d.Kind == decl.Kind && d.Body() != nil {
			return d
		}
	}
	return nil
}

// implOrDecl is the implementation of an overloaded declaration, or decl.
func (e *Emitter) implOrDecl(decl *ast.Node) *ast.Node {
	if impl := e.implementationOf(decl); impl != nil {
		return impl
	}
	return decl
}

// mentionsTypeParam reports whether a parameter's declared type names a type
// parameter of its function or of the enclosing class/interface.
func (e *Emitter) mentionsTypeParam(param *ast.Node) bool {
	tn := param.Type()
	if tn == nil {
		return false
	}
	text := scanner.GetSourceTextOfNodeFromSourceFile(ast.GetSourceFileOfNode(tn), tn, false)
	text = strings.ReplaceAll(text, "...", "   ") // [...T] names T
	for p := param.Parent; p != nil; p = p.Parent {
		if !ast.IsFunctionLike(p) && !ast.IsClassLike(p) && !ast.IsInterfaceDeclaration(p) && !ast.IsTypeAliasDeclaration(p) {
			if ast.IsSourceFile(p) {
				break
			}
			continue
		}
		for _, tp := range p.TypeParameters() {
			if containsGoIdent(text, tp.Name().Text()) {
				return true
			}
		}
		if ast.IsSourceFile(p) {
			break
		}
	}
	return false
}

// hasAsyncIterMethod reports a class (or interface) value whose type
// declares [Symbol.asyncIterator] as a method: emitted as AsyncIterator().
func (e *Emitter) hasAsyncIterMethod(x *ast.Node) bool {
	for _, p := range e.c.GetPropertiesOfType(e.typeOf(x)) {
		if strings.Contains(p.Name, "@asyncIterator") {
			for _, d := range p.Declarations {
				if ast.IsMethodDeclaration(d) || ast.IsMethodSignatureDeclaration(d) {
					return true
				}
			}
		}
	}
	return false
}

// sourceOrderExports is exps in declaration order (a namespace object gets
// its members in the order its body assigns them).
func sourceOrderExports(exps []*ast.Symbol) []*ast.Symbol {
	out := append([]*ast.Symbol(nil), exps...)
	pos := func(s *ast.Symbol) (string, int) {
		d := s.ValueDeclaration
		if d == nil && len(s.Declarations) > 0 {
			d = s.Declarations[0]
		}
		if d == nil {
			return "", 0
		}
		return ast.GetSourceFileOfNode(d).FileName(), d.Pos()
	}
	sort.SliceStable(out, func(i, j int) bool {
		fi, pi := pos(out[i])
		fj, pj := pos(out[j])
		if fi != fj {
			return fi < fj
		}
		return pi < pj
	})
	return out
}

// sortedExports orders a module's exports by name, as a module namespace
// object lists its keys (and so the output does not vary between runs).
func sortedExports(exps []*ast.Symbol) []*ast.Symbol {
	out := append([]*ast.Symbol(nil), exps...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// classRef is the Go name of the class s names, qualified by its package
// when another workspace package declares it (static members are its
// functions there: pkg.Class_method), or "".
func (e *Emitter) classRef(s *ast.Symbol) string {
	if cls := e.plan.className(s); cls != "" {
		return cls
	}
	if e.plan.ws == nil {
		return ""
	}
	d := e.plan.declarationOf(s)
	if d == nil {
		return ""
	}
	owner := e.plan.ws.byFile[ast.GetSourceFileOfNode(d)]
	if owner == nil || owner == e.plan {
		return ""
	}
	cls := owner.classes[d]
	if cls == "" || strings.ContainsRune(cls, '[') {
		return ""
	}
	e.useAlias(owner.wsAlias, owner.goPackage)
	return owner.wsAlias + "." + cls
}

// hasProtoTable reports whether cls (an expression naming a class, maybe
// cast) is a class whose prototype is a Proto_ value: C.prototype.m.call(x)
// then runs C's own m on x, not x's m.
func (e *Emitter) hasProtoTable(cls *ast.Node) bool {
	inner := skipCasts(cls)
	if !ast.IsIdentifier(inner) {
		return false
	}
	s := e.c.GetSymbolAtLocation(inner)
	if s == nil || e.isLib(s) {
		return false
	}
	d := e.plan.declarationOf(s)
	return d != nil && len(e.plan.protoMethods(d)) > 0
}

// argumentsLength is arguments.length: the count the function computed on
// entry (argumentsCount), if it could.
func (e *Emitter) argumentsLength(id *ast.Node) (expr, bool) {
	if s := e.c.GetSymbolAtLocation(id); s != nil && !e.isLib(s) && len(s.Declarations) > 0 {
		return expr{}, false
	}
	fn := id.Parent
	for fn != nil && (!ast.IsFunctionLike(fn) || ast.IsArrowFunction(fn)) {
		fn = fn.Parent
	}
	if fn == nil || !e.plan.readsArgc(fn) {
		return expr{}, false
	}
	return expr{c: "arguments_length", t: "float64"}, true
}

// readsArgumentsLength reports whether function fn reads arguments.length
// (not in a nested non-arrow function).
func readsArgumentsLength(fn *ast.Node) bool {
	if fn == nil || fn.Body() == nil || ast.IsArrowFunction(fn) {
		return false
	}
	found := false
	var walk func(n *ast.Node) bool
	walk = func(n *ast.Node) bool {
		if found || (ast.IsFunctionLike(n) && !ast.IsArrowFunction(n)) {
			return found
		}
		if ast.IsPropertyAccessExpression(n) && ast.IsIdentifier(n.Expression()) && n.Expression().Text() == "arguments" && n.Name().Text() == "length" {
			found = true
			return true
		}
		return n.ForEachChild(walk)
	}
	fn.Body().ForEachChild(walk)
	return found
}

// argumentsCount is the code computing arguments.length on entry to fn from
// its trailing optional parameters: each arrives as rt.Opt, a nil pointer,
// or (rt.Value) Go nil when omitted, which the caller passes for a function
// reading arguments.length (zeroOfArg), and is then made undefined. ok is
// false when a parameter's presence cannot be told.
func (e *Emitter) argumentsCount(fn *ast.Node, names, types []string) (lines []string, ok bool) {
	params := fn.Parameters()
	if len(names) != len(params) {
		return nil, false
	}
	required := 0
	var checks, fixes []string
	for i, p := range params {
		pd := p.AsParameterDeclaration()
		if pd.DotDotDotToken != nil || !ast.IsIdentifier(p.Name()) {
			return nil, false
		}
		if pd.QuestionToken == nil && pd.Initializer == nil {
			if len(checks) > 0 {
				return nil, false
			}
			required = i + 1
			continue
		}
		name, t := names[i], types[i]
		switch {
		case hasPrefix(t, "rt.Opt["):
			checks = append(checks, name+".Ok")
		case pd.Initializer != nil:
			// A caller-safe default: the caller passes it itself.
			return nil, false
		case nilable(t):
			checks = append(checks, name+" != nil")
		case t == Dyn:
			checks = append(checks, name+" != nil")
			fixes = append(fixes, "if "+name+" == nil { "+name+" = rt.Undefined }")
		default:
			return nil, false
		}
	}
	code := "arguments_length := func() float64 { "
	for i := len(checks) - 1; i >= 0; i-- {
		code += "if " + checks[i] + " { return " + strconv.Itoa(required+i+1) + " }; "
	}
	code += "return " + strconv.Itoa(required) + " }()"
	return append([]string{code}, fixes...), true
}

// readsArgc reports (and caches) whether fn reads arguments.length.
func (p *Plan) readsArgc(fn *ast.Node) bool {
	if fn == nil {
		return false
	}
	if v, ok := p.argcFns[fn]; ok {
		return v
	}
	if p.argcFns == nil {
		p.argcFns = map[*ast.Node]bool{}
	}
	v := readsArgumentsLength(fn)
	p.argcFns[fn] = v
	return v
}

// isClassMember reports whether s is declared in a class (or class
// expression), or by a constructor parameter property.
func (e *Emitter) isClassMember(s *ast.Symbol) bool {
	d := e.plan.declarationOf(s)
	for d != nil && !ast.IsClassLike(d) {
		if ast.IsSourceFile(d) || ast.IsInterfaceDeclaration(d) || ast.IsTypeLiteralNode(d) {
			return false
		}
		d = d.Parent
	}
	return d != nil
}

// libProtoMethod is a built-in prototype's method read as a value
// (Object.prototype.hasOwnProperty): a function of its this, so that
// m.call(obj, ...) runs it on obj.
func (e *Emitter) libProtoMethod(n *ast.Node) (expr, bool) {
	if !ast.IsPropertyAccessExpression(n) {
		return expr{}, false
	}
	proto := skipCasts(n.Expression())
	if !ast.IsPropertyAccessExpression(proto) || proto.Name().Text() != "prototype" {
		return expr{}, false
	}
	id, lib := e.libIdentifier(proto.Expression())
	if !lib {
		return expr{}, false
	}
	switch id {
	case "Object", "Array", "String", "Number", "Boolean", "Function", "Map", "Set", "RegExp", "Date":
	default:
		return expr{}, false
	}
	body := "rt.CallMethod(this, " + strconv.Quote(n.Name().Text()) + ", args...)"
	if id == "Object" && n.Name().Text() == "hasOwnProperty" {
		body = "rt.ObjectHasOwn(this, rt.ArgAt(args, 0))"
	}
	return expr{c: "rt.Value(rt.ThisFunc(func(this rt.Value, args ...rt.Value) rt.Value { return " + body + " }))", t: Dyn}, true
}

// isLibProtoMethodInit reports a variable initialized with a built-in
// prototype's method (const has = Object.prototype.hasOwnProperty): it holds
// the dynamic function libProtoMethod makes.
func (e *Emitter) isLibProtoMethodInit(d *ast.Node) bool {
	if !ast.IsVariableDeclaration(d) || d.Initializer() == nil {
		return false
	}
	_, ok := e.libProtoMethod(skipCasts(d.Initializer()))
	return ok
}

// libStaticValue is a built-in static method read as a value
// (String.fromCharCode.apply(undefined, codes), xs.map(Math.abs)): the Go
// function builtinCall calls, as a typed func value.
func (e *Emitter) libStaticValue(obj, name string) (expr, bool) {
	switch obj {
	case "String":
		switch name {
		case "fromCharCode":
			return expr{c: "rt.StrFromCharCode", t: "func(...float64) string"}, true
		case "fromCodePoint":
			return expr{c: "rt.StrFromCodePoint", t: "func(...float64) string"}, true
		}
	}
	return expr{}, false
}
