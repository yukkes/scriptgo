package emit

import (
	"fmt"
	"path/filepath"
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

func (e *Emitter) memberPropGoName(nameNode *ast.Node) string {
	if ast.IsPrivateIdentifier(nameNode) {
		return privateGoName(nameNode.Text())
	}
	// A member of another workspace package's class is named by that package;
	// a member a library or adapter base class declares (Error's name,
	// message, ...) is the Go adapter's exported field.
	if s := e.c.GetSymbolAtLocation(nameNode); s != nil && len(s.Declarations) > 0 {
		f := ast.GetSourceFileOfNode(s.Declarations[0])
		if e.plan.ws != nil {
			if owner := e.plan.ws.byFile[f]; owner != nil && owner != e.plan {
				return owner.memberGoName(nameNode.Text())
			}
		}
		if d := s.Declarations[0]; d.Parent != nil && ast.IsClassDeclaration(d.Parent) && e.plan.overridesExportedBaseMethod(d.Parent, nameNode.Text()) {
			return GoExportName(nameNode.Text())
		}
		if e.plan.byFile[f] == nil && (e.plan.ws == nil || e.plan.ws.byFile[f] == nil) {
			if d := s.Declarations[0]; d.Parent != nil && (ast.IsClassLike(d.Parent) || ast.IsInterfaceDeclaration(d.Parent)) {
				return GoExportName(nameNode.Text())
			}
		}
	}
	return e.plan.memberGoName(nameNode.Text())
}

// dynamicImport emits `import("...")` as a Promise resolving to a module namespace object.
// foreignDynamicImport is import() of a module of an earlier workspace
// package: its namespace object, from that package's exported names.
func (e *Emitter) foreignDynamicImport(sym *ast.Symbol, sf *ast.SourceFile) (expr, bool) {
	if e.plan.ws == nil {
		return expr{}, false
	}
	owner := e.plan.ws.byFile[sf]
	if owner == nil || owner == e.plan || owner.wsIndex > e.plan.wsIndex {
		return expr{}, false
	}
	mod := owner.byFile[sf]
	if mod == nil {
		return expr{}, false
	}
	e.useAlias(owner.wsAlias, owner.goPackage)
	var kv []string
	for _, exp := range sortedExports(e.c.GetExportsOfModule(sym)) {
		if v, ok := e.boundReexportValue(exp); ok {
			kv = append(kv, strconv.Quote(exp.Name), v)
			continue
		}
		ed := owner.declarationOf(exp)
		if ed == nil {
			continue
		}
		if exp.Flags&ast.SymbolFlagsAlias == 0 {
		} else if target := e.c.GetAliasedSymbol(exp); target != nil && target != exp {
			if td := owner.declarationOf(target); td != nil {
				ed = td
			}
		}
		if e.plan.ws.byFile[ast.GetSourceFileOfNode(ed)] != owner {
			continue
		}
		goName := owner.nameOf(ed)
		if goName == "" {
			continue
		}
		goName = owner.wsAlias + "." + goName
		if ast.IsClassDeclaration(ed) {
			if len(owner.classTypeParams(ed)) > 0 || owner.classes[ed] == "" {
				continue
			}
			if owner.classHasStaticSpy(ed) {
				goName = "rt.Value(" + owner.wsAlias + "." + owner.classes[ed] + "_StaticObject())"
			} else {
				goName = "rt.Value(" + owner.wsAlias + ".New" + owner.classes[ed] + ")"
			}
		} else if ast.IsInterfaceDeclaration(ed) || ast.IsTypeAliasDeclaration(ed) {
			continue
		}
		kv = append(kv, strconv.Quote(exp.Name), goName)
	}
	return expr{
		c: "func() *rt.Promise[rt.Value] { " + owner.wsAlias + "." + mod.InitFunc + "(); return rt.PromiseResolve[rt.Value](rt.NewObject(" + strings.Join(kv, ", ") + ")) }()",
		t: "*rt.Promise[rt.Value]",
	}, true
}

func (e *Emitter) dynamicImport(args []*ast.Node, n *ast.Node) expr {
	if len(args) == 0 {
		return expr{c: "rt.PromiseReject[rt.Value](rt.NewError(\"empty dynamic import\"))", t: "*rt.Promise[rt.Value]"}
	}
	if ast.IsStringLiteral(args[0]) {
		specStr := args[0].Text()
		// Resolve local program module via checker's module symbol if present.
		if sym := e.c.GetSymbolAtLocation(args[0]); sym != nil {
			if d := e.plan.declarationOf(sym); d != nil && ast.IsSourceFile(d) {
				if r, ok := e.moduleNamespace(sym, d.AsSourceFile()); ok {
					return r
				}
			}
		}
		if spec := e.plan.lookupBinding(specStr); spec != nil {
			e.link(spec.Package)
			return expr{c: "rt.ImportModule(" + strconv.Quote(specStr) + ")", t: "*rt.Promise[rt.Value]"}
		}
		return expr{c: "rt.ImportModule(" + strconv.Quote(specStr) + ")", t: "*rt.Promise[rt.Value]"}
	}
	pathExpr := e.coerce(e.expr(args[0]), "string", args[0])
	if cands := e.dynamicImportCandidates(n); len(cands) > 0 {
		return expr{c: "rt.ImportModuleAmong(" + pathExpr + ", " + strings.Join(cands, ", ") + ")", t: "*rt.Promise[rt.Value]"}
	}
	return expr{c: "rt.ImportModule(" + pathExpr + ")", t: "*rt.Promise[rt.Value]"}
}

// boundReexportValue resolves `export { x [as y] } from "bound-pkg"` and
// `import { x } from "bound-pkg"; export { x }` to the Go value in the bound
// package, so dynamic import() and namespace objects include bound re-exports.
func (e *Emitter) boundReexportValue(exp *ast.Symbol) (string, bool) {
	target := exp
	if target.Flags&ast.SymbolFlagsAlias != 0 {
		target = e.c.GetAliasedSymbol(target)
	}
	if target == nil || target.Flags&ast.SymbolFlagsValue == 0 {
		return "", false
	}
	isClass := target.Flags&ast.SymbolFlagsClass != 0
	for _, decl := range exp.Declarations {
		if !ast.IsExportSpecifier(decl) {
			continue
		}
		es := decl.AsExportSpecifier()
		if es.IsTypeOnly {
			continue
		}
		if decl.Parent == nil || decl.Parent.Parent == nil || !ast.IsExportDeclaration(decl.Parent.Parent) {
			continue
		}
		ed := decl.Parent.Parent.AsExportDeclaration()
		if ed.IsTypeOnly {
			continue
		}
		owner := e.plan
		if e.plan.ws != nil {
			if o := e.plan.ws.byFile[ast.GetSourceFileOfNode(decl)]; o != nil {
				owner = o
			}
		}
		if ed.ModuleSpecifier != nil && ast.IsStringLiteral(ed.ModuleSpecifier) {
			bspec := owner.lookupBinding(ed.ModuleSpecifier.Text())
			if bspec == nil || strings.HasPrefix(bspec.Alias, "ws_") {
				continue
			}
			origName := es.Name().Text()
			if es.PropertyName != nil {
				origName = es.PropertyName.Text()
			}
			e.useAlias(bspec.Alias, bspec.Package)
			goName := GoExportName(origName)
			if isClass {
				goName = "New" + goName
			}
			return "rt.Value(" + bspec.Alias + "." + goName + ")", true
		}
		if localSym := e.c.GetExportSpecifierLocalTargetSymbol(decl); localSym != nil {
			if ref, ok := owner.boundSyms[localSym]; ok && !strings.HasPrefix(ref.spec.Alias, "ws_") {
				e.useAlias(ref.spec.Alias, ref.spec.Package)
				if ref.spec.ModuleObject && (ref.isNamespace || (ref.isDefault && ref.spec.Default == "")) {
					return ref.spec.Alias + ".Module()", true
				}
				if ref.isDefault && ref.spec.Default != "" {
					return "rt.Value(" + ref.spec.Alias + "." + ref.spec.Default + ")", true
				}
				if !ref.isNamespace {
					goName := GoExportName(ref.exportName)
					if isClass {
						goName = "New" + goName
					}
					return "rt.Value(" + ref.spec.Alias + "." + goName + ")", true
				}
			}
		}
	}
	return "", false
}

// moduleNamespace is import() of a program module: its initialized
// namespace object.
func (e *Emitter) moduleNamespace(sym *ast.Symbol, sf *ast.SourceFile) (expr, bool) {
	if r, ok := e.foreignDynamicImport(sym, sf); ok {
		return r, true
	}
	mod := e.plan.byFile[sf]
	if mod == nil {
		return expr{}, false
	}
	var kv []string
	for _, exp := range sortedExports(e.c.GetExportsOfModule(sym)) {
		if v, ok := e.boundReexportValue(exp); ok {
			kv = append(kv, strconv.Quote(exp.Name), v)
			continue
		}
		ed := e.plan.declarationOf(exp)
		if ed == nil {
			continue
		}
		goName := e.plan.nameOf(ed)
		if goName == "" {
			continue
		}
		if ast.IsClassDeclaration(ed) {
			// A class export is its constructor (or static spy object).
			if len(e.plan.classTypeParams(ed)) > 0 {
				continue
			}
			if e.plan.classHasStaticSpy(ed) {
				goName = "rt.Value(" + e.plan.classes[ed] + "_StaticObject())"
			} else {
				goName = "rt.Value(New" + e.plan.classes[ed] + ")"
			}
		}
		kv = append(kv, strconv.Quote(exp.Name), goName)
	}
	return expr{
		c: "func() *rt.Promise[rt.Value] { " + mod.InitFunc + "(); return rt.PromiseResolve[rt.Value](rt.NewObject(" + strings.Join(kv, ", ") + ")) }()",
		t: "*rt.Promise[rt.Value]",
	}, true
}

// dynamicImportCandidates finds the modules an import() of a computed
// specifier can load when the specifier comes from the enclosing function's
// callers: `const load = (spec) => import(new URL(spec, import.meta.url).href)`
// called as load("./x.ts") in the same file. Each candidate is its file URL
// and a loader; the runtime picks the one the specifier names.
func (e *Emitter) dynamicImportCandidates(n *ast.Node) []string {
	fn := n.Parent
	for fn != nil && !ast.IsFunctionLike(fn) {
		fn = fn.Parent
	}
	if fn == nil {
		return nil
	}
	var name *ast.Node
	switch {
	case fn.Name() != nil:
		name = fn.Name()
	case fn.Parent != nil && ast.IsVariableDeclaration(fn.Parent):
		name = fn.Parent.Name()
	}
	if name == nil || !ast.IsIdentifier(name) {
		return nil
	}
	fnSym := e.c.GetSymbolAtLocation(name)
	if fnSym == nil {
		return nil
	}
	dir := filepath.Dir(e.sf.FileName())
	seen := map[string]bool{}
	var out []string
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if ast.IsCallExpression(x) {
			call := x.AsCallExpression()
			if ast.IsIdentifier(call.Expression) && call.Arguments != nil && len(call.Arguments.Nodes) > 0 &&
				ast.IsStringLiteral(call.Arguments.Nodes[0]) && e.c.GetSymbolAtLocation(call.Expression) == fnSym {
				target := filepath.Join(dir, call.Arguments.Nodes[0].Text())
				if !seen[target] {
					seen[target] = true
					for sf := range e.plan.byFile {
						if sf.FileName() != target {
							continue
						}
						if sym := sf.AsNode().Symbol(); sym != nil {
							if r, ok := e.moduleNamespace(sym, sf); ok {
								out = append(out, strconv.Quote("file://"+target), "func() *rt.Promise[rt.Value] { return "+r.c+" }")
							}
						}
					}
				}
			}
		}
		x.ForEachChild(visit)
		return false
	}
	e.sf.AsNode().ForEachChild(visit)
	return out
}

func splitTopLevelComma(s string) (string, string) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
			}
		}
	}
	return strings.TrimSpace(s), ""
}

func (e *Emitter) call(n *ast.Node) expr {
	ce := n.AsCallExpression()
	if ce.QuestionDotToken != nil && !e.chain.plainRoot[n] {
		e.fail(n, "optional call")
	}
	args := ce.Arguments.Nodes
	callee := ce.Expression
	for ast.IsParenthesizedExpression(callee) {
		callee = callee.Expression()
	}
	if callee.Kind == ast.KindImportKeyword {
		return e.dynamicImport(args, n)
	}
	// x[Symbol.iterator]() on a built-in iterable: a generator of its elements.
	if ast.IsElementAccessExpression(callee) && len(args) == 0 && !ast.IsOptionalChain(callee) {
		if key := callee.AsElementAccessExpression().ArgumentExpression; ast.IsPropertyAccessExpression(key) &&
			key.Name().Text() == "iterator" && ast.IsIdentifier(key.Expression()) && key.Expression().Text() == "Symbol" {
			elem := ""
			if ret := e.goTypeOf(n); hasPrefix(ret, "*rt.Generator[") {
				elem = ret[len("*rt.Generator[") : len(ret)-1]
			} else if ta := e.c.GetTypeArguments(e.typeOf(n)); len(ta) > 0 {
				elem = e.m.goType(ta[0])
			}
			if elem == "" {
				elem = Dyn
			}
			if obj := e.expr(callee.Expression()); e.plan.structOf(obj.t) == nil {
				return expr{c: "rt.IterGenerator[" + elem + "](" + e.coerce(obj, Dyn, callee.Expression()) + ")", t: "*rt.Generator[" + elem + "]"}
			}
		}
	}
	// x[Symbol.asyncIterator]() on a class instance: its AsyncIterator method.
	if ast.IsElementAccessExpression(callee) && len(args) == 0 && !ast.IsOptionalChain(callee) {
		if key := callee.AsElementAccessExpression().ArgumentExpression; ast.IsPropertyAccessExpression(key) &&
			key.Name().Text() == "asyncIterator" && ast.IsIdentifier(key.Expression()) && key.Expression().Text() == "Symbol" {
			// (the class pointer, or its EventStreamLike-style interface)
			obj := e.expr(callee.Expression())
			if obj.t != Dyn && !strings.HasPrefix(obj.t, "*rt.") && !strings.HasPrefix(obj.t, "rt.") && e.plan.structOf(obj.t) == nil &&
				e.hasAsyncIterMethod(callee.Expression()) {
				t := e.goTypeOf(n)
				if t == "" {
					t = Dyn
				}
				return expr{c: obj.c + ".AsyncIterator()", t: t}
			}
		}
	}
	// C.prototype.m.call(obj, ...args) / .apply(obj, args): m called on obj.
	if ast.IsPropertyAccessExpression(callee) && len(args) > 0 {
		if how := callee.Name().Text(); how == "call" || how == "apply" {
			m := callee.Expression()
			if d := e.plan.declarationOf(e.c.GetSymbolAtLocation(m)); ast.IsIdentifier(m) && d != nil && d.Parent != nil &&
				d.Parent.Flags&ast.NodeFlagsConst != 0 && e.isLibProtoMethodInit(d) {
				// const has = Object.prototype.hasOwnProperty; has.call(obj, k):
				// the method called on obj, as for the property access itself.
				m = skipCasts(d.Initializer())
				if how == "call" && len(args) == 2 && m.Name().Text() == "hasOwnProperty" && e.libIdentifierIs(m.Expression().Expression(), "Object") {
					return expr{c: "rt.ObjectHasOwn(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: "bool"}
				}
			}
			if ast.IsPropertyAccessExpression(m) && ast.IsPropertyAccessExpression(m.Expression()) && m.Expression().Name().Text() == "prototype" && !e.hasProtoTable(m.Expression().Expression()) {
				recv := e.coerce(e.expr(args[0]), Dyn, args[0])
				rest := commaList(e.variadicArgs(args[1:], Dyn, n))
				if how == "apply" {
					rest = ""
					if len(args) > 1 {
						rest = ", rt.IterValues(" + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")..."
					}
				}
				return expr{c: "rt.CallMethod(" + recv + ", " + strconv.Quote(m.Name().Text()) + rest + ")", t: Dyn}
			}
		}
	}
	retType := func(sig *checker.Signature, fnType string) string {
		if e.chain.inChain[n] || ast.IsOptionalChain(n) {
			if fnType != "" {
				if r, ok := funcReturnType(fnType); ok {
					return r
				}
			}
			if sig != nil && sig.Declaration() != nil {
				if dsig := e.c.GetSignatureFromDeclaration(sig.Declaration()); dsig != nil {
					return e.m.goType(e.c.GetReturnTypeOfSignature(dsig))
				}
			}
		}
		if sig != nil && sig.Declaration() != nil {
			d := sig.Declaration()
			if impl := e.implementationOf(d); impl != nil {
				d = impl
				if len(d.TypeParameters()) == 0 && d.Body() != nil && (ast.IsFunctionDeclaration(d) || ast.IsMethodDeclaration(d)) {
					// An overload's call returns what the implementation's Go
					// function returns (string | undefined, not the overload's
					// string); the caller converts it where used.
					if isig := e.c.GetSignatureFromDeclaration(d); isig != nil {
						if rt := e.m.goType(e.c.GetReturnTypeOfSignature(isig)); rt != "" {
							return rt
						}
					}
				}
			}
			if ast.IsFunctionDeclaration(d) && len(d.TypeParameters()) > 0 && d.Body() != nil {
				if !e.keepsGoGenerics(d) {
					// An erased generic function returns its erased type; the
					// caller converts it to the instantiated type where used.
					return e.erasedSignature(d).ret
				}
				// Even a Go-generic function may return a concrete Go type
				// whose type parameter was erased inside a struct/union (e.g.
				// *rt.Promise[Union1244]): report that exact Go return type.
				pop := e.pushTypeParams(d)
				savedErase := e.m.eraseTypeParams
				e.m.eraseTypeParams = false
				declRet := e.signature(d).ret
				e.m.eraseTypeParams = savedErase
				pop()
				if declRet != "" {
					mentionsTP := false
					for _, tp := range d.TypeParameters() {
						if containsGoIdent(declRet, GoName(tp.Name().Text())) {
							mentionsTP = true
							break
						}
					}
					if !mentionsTP {
						return declRet
					}
					if d != sig.Declaration() {
						// An overload: the implementation's return type with
						// the type arguments the call's overload binds.
						if isig := e.c.GetSignatureFromDeclaration(d); isig != nil {
							if _, bind := e.overloadBinding(sig, isig); bind != nil {
								// (a type parameter the overload does not have
								// is rt.Value, as Go instantiates it)
								for _, tp := range d.TypeParameters() {
									if _, ok := bind[GoName(tp.Name().Text())]; !ok {
										bind[GoName(tp.Name().Text())] = Dyn
									}
								}
								if r, ok := substGoTypeParams(declRet, d, bind); ok {
									return r
								}
							} else {
								// The overload does not instantiate the
								// implementation consistently: the arguments
								// are passed erased, and Go instantiates every
								// type parameter as rt.Value.
								all := map[string]string{}
								for _, tp := range d.TypeParameters() {
									all[GoName(tp.Name().Text())] = Dyn
								}
								if r, ok := substGoTypeParams(declRet, d, all); ok {
									return r
								}
							}
						}
					}
				}
			}
			if dsig := e.c.GetSignatureFromDeclaration(d); dsig != nil {
				if dt := e.m.goType(e.c.GetReturnTypeOfSignature(dsig)); dt == Dyn {
					return Dyn
				}
			}
		}
		return e.goTypeOf(n)
	}
	if _, preset := e.chain.preset[callee]; !preset && ast.IsPropertyAccessExpression(callee) {
		if callee.AsPropertyAccessExpression().QuestionDotToken != nil && !e.chain.plainRoot[callee] {
			e.fail(callee, "optional chaining")
		}
		if fn, ok := e.namespaceMember(callee); ok {
			sig := e.c.GetResolvedSignature(n)
			if d := e.implOrDecl(sig.Declaration()); d != nil && ast.IsFunctionDeclaration(d) && len(d.TypeParameters()) > 0 && d.Body() != nil && !e.keepsGoGenerics(d) {
				// An erased generic function, as when called by its name.
				return expr{c: fn.c + "(" + e.typedArguments(args, e.erasedSignature(d).types, sig, n) + ")", t: retType(sig, fn.t)}
			}
			fc := fn.c
			if isGoIdent(fc) {
				fc += e.explicitTypeArgs(sig, args, n)
			}
			return expr{c: fc + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, fn.t)}
		}
		if x, ok := e.boundCall(callee, args, n, retType); ok {
			return x
		}
		if x, ok := e.builtinCall(callee, args, n); ok {
			return x
		}
		method := callee.Name().Text()
		object := callee.Expression()
		if ast.IsIdentifier(object) {
			if cls := e.classRef(e.c.GetSymbolAtLocation(object)); cls != "" {
				sig := e.c.GetResolvedSignature(n)
				return expr{c: cls + "_" + e.memberPropGoName(callee.Name()) + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, "")}
			}
		}
		if object.Kind == ast.KindSuperKeyword {
			// super.m() runs the base class's implementation.
			cls := enclosingClass(n)
			base := e.plan.base[cls]
			sig := e.c.GetResolvedSignature(n)
			if base == nil {
				if boundBase, boundField := e.boundBaseClass(cls); boundBase != nil {
					if boundBase.spec != nil {
						e.useAlias(boundBase.spec.Alias, boundBase.spec.Package)
					}
					rtT := retType(sig, "")
					if boundBase.spec != nil {
						if rtOverride, ok := boundBase.spec.RetTypes[method]; ok {
							rtT = rtOverride
						} else if boundBase.spec.dynSet[method] {
							rtT = Dyn
						}
					}
					return expr{c: "this." + boundField + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}
				}
				e.fail(n, "super call outside a derived class")
			}
			goMethod := e.memberPropGoName(callee.Name())
			for cur := base; cur != nil; cur = e.plan.base[cur] {
				var found *ast.Node
				for _, mem := range cur.Members() {
					if ast.IsMethodDeclaration(mem) && !ast.HasSyntacticModifier(mem, ast.ModifierFlagsStatic) &&
						mem.Name() != nil && ast.IsIdentifier(mem.Name()) && mem.Name().Text() == method {
						found = mem
						break
					}
				}
				if found != nil {
					if hooked, _ := e.memberHook(cur, found); hooked {
						goMethod += "_impl"
					}
					break
				}
			}
			if baseCount, ok := e.plan.varOverrideArity(base, method); ok {
				return expr{c: "this." + e.plan.nameOf(base) + "." + goMethod + "(" + e.varOverrideArguments(args, sig, baseCount, n) + ")", t: retType(sig, "")}
			}
			return expr{c: "this." + e.plan.nameOf(base) + "." + goMethod + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, "")}
		}
		if e.m.className(e.objectType(object)) != "" {
			obj := e.expr(object)
			if obj.t == Dyn {
				if typed, ok := e.typedDynMethodCall(obj, callee, method, args, n); ok {
					return typed
				}
				return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
			}
			sig := e.c.GetResolvedSignature(n)
			sym := e.c.GetSymbolAtLocation(callee.Name())
			// Function-typed property/field on a class (e.g. this.onDebug(), box.scrollView.scrollbarThumbStyle()).
			if sym != nil && sym.Flags&ast.SymbolFlagsMethod == 0 && sym.Flags&ast.SymbolFlagsProperty != 0 {
				target := obj.c
				if isClassInterface(obj.t) {
					if decl := e.declaringClass(sym); decl != nil {
						target = obj.c + e.asMethod(decl)
					}
				}
				return expr{c: target + "." + e.memberPropGoName(callee.Name()) + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, "")}
			}
			target := obj.c
			if object.Kind == ast.KindThisKeyword {
				target = e.virtualThis(callee.Name())
			}
			// Method inherited from a bound base class (e.g. StdinBuffer extends EventEmitter).
			isBoundMethod := false
			if sig != nil && sig.Declaration() != nil {
				if f := ast.GetSourceFileOfNode(sig.Declaration()); e.plan.byFile[f] == nil {
					isBoundMethod = true
				}
			}
			if !isBoundMethod && sym != nil && len(sym.Declarations) > 0 {
				if f := ast.GetSourceFileOfNode(sym.Declarations[0]); e.plan.byFile[f] == nil {
					isBoundMethod = true
				}
			}
			if !isBoundMethod {
				if clsSym := e.objectType(object).Symbol(); clsSym != nil {
					if clsDecl := e.plan.declarationOf(clsSym); clsDecl != nil && e.plan.extendsExpression(clsDecl) != nil && e.plan.base[clsDecl] == nil {
						isOwn := false
						for _, m := range clsDecl.Members() {
							if m.Name() != nil && (ast.IsIdentifier(m.Name()) || ast.IsPrivateIdentifier(m.Name())) && m.Name().Text() == method {
								isOwn = true
								break
							}
						}
						if !isOwn {
							isBoundMethod = true
						}
					}
				}
			}
			if isBoundMethod {
				// The base's methods are promoted through the class struct, not
				// listed in the class interface.
				if target == obj.c && isClassInterface(obj.t) && !strings.Contains(obj.t, ".") {
					base := obj.t
					if i := strings.IndexByte(base, '['); i > 0 {
						base = base[:i]
					}
					target = obj.c + ".As_" + strings.TrimSuffix(base, "Like") + "()"
				}
				return expr{c: target + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: retType(sig, "")}
			}
			if clsSym := e.objectType(object).Symbol(); clsSym != nil {
				if baseCount, ok := e.plan.varOverrideArity(e.plan.declarationOf(clsSym), method); ok {
					return expr{c: target + "." + e.memberPropGoName(callee.Name()) + "(" + e.varOverrideArguments(args, sig, baseCount, n) + ")", t: retType(sig, "")}
				}
			}
			if sig != nil && sig.Declaration() != nil && len(sig.Declaration().TypeParameters()) > 0 {
				savedErase := e.m.eraseTypeParams
				e.m.eraseTypeParams = true
				declSig := e.signature(sig.Declaration())
				e.m.eraseTypeParams = savedErase
				return expr{c: target + "." + e.memberPropGoName(callee.Name()) + "(" + e.typedArguments(args, declSig.types, sig, n) + ")", t: declSig.ret}
			}
			return expr{c: target + "." + e.memberPropGoName(callee.Name()) + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, "")}
		}
		obj := e.expr(object)
		if st := e.plan.structOf(obj.t); st != nil {
			if f, ok := st.fieldMap[method]; ok {
				if hasPrefix(f.typ, "func(") {
					sig := e.c.GetResolvedSignature(n)
					if fParams, fRet, ok := parseGoFuncSig(f.typ); ok {
						return expr{c: obj.c + "." + f.goName + "(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
					}
					return expr{c: obj.c + "." + f.goName + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, f.typ)}
				}
				if f.typ == Dyn {
					return expr{c: "rt.CallDynamic(" + obj.c + "." + f.goName + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
				}
			}
		}
		if spec := e.plan.isBoundType(obj.t); spec != nil {
			e.useAlias(spec.Alias, spec.Package)
			sig := e.c.GetResolvedSignature(n)
			rtT := retType(sig, "")
			if strings.HasPrefix(spec.Alias, "ws_") && sig != nil && sig.Declaration() != nil && len(sig.Declaration().TypeParameters()) > 0 {
				savedErase := e.m.eraseTypeParams
				e.m.eraseTypeParams = true
				if dsig := e.c.GetSignatureFromDeclaration(sig.Declaration()); dsig != nil {
					if et := e.m.goType(e.c.GetReturnTypeOfSignature(dsig)); et != "" {
						rtT = et
					}
				}
				e.m.eraseTypeParams = savedErase
			}
			if rtOverride, ok := spec.RetTypes[method]; ok {
				rtT = rtOverride
			} else if spec.dynSet[method] {
				rtT = Dyn
			}
			return expr{c: obj.c + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}
		}
		if hasPrefix(obj.t, "*rt.Record[") {
			valT := obj.t[len("*rt.Record[") : len(obj.t)-1]
			if hasPrefix(valT, "func(") {
				sig := e.c.GetResolvedSignature(n)
				if fParams, fRet, ok := parseGoFuncSig(valT); ok {
					return expr{c: obj.c + ".Get(" + strconv.Quote(method) + ")(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
				}
				return expr{c: obj.c + ".Get(" + strconv.Quote(method) + ")(" + e.arguments(args, sig, n) + ")", t: retType(sig, valT)}
			}
			if valT == Dyn {
				return expr{c: "rt.CallDynamic(" + obj.c + ".Get(" + strconv.Quote(method) + ")" + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
			}
		}
		if hasPrefix(obj.t, "*rt.Iter[") && method == "next" {
			el := obj.t[len("*rt.Iter[") : len(obj.t)-1]
			return expr{c: obj.c + ".Next()", t: "*rt.GenResult[" + el + "]"}
		}
		if hasPrefix(obj.t, "*rt.Generator[") {
			el := obj.t[len("*rt.Generator[") : len(obj.t)-1]
			if res, ok := e.generatorMethodCall(obj.c, el, false, method, args, n); ok {
				return res
			}
		}
		if hasPrefix(obj.t, "*rt.AsyncGenerator[") {
			el := obj.t[len("*rt.AsyncGenerator[") : len(obj.t)-1]
			if res, ok := e.generatorMethodCall(obj.c, el, true, method, args, n); ok {
				return res
			}
			switch method {
			case "getReader":
				return expr{c: obj.c + ".GetReader()", t: "*rt.StreamReader[" + el + "]"}
			case "cancel":
				return expr{c: obj.c + ".Cancel(" + e.variadicArgs(args, Dyn, n) + ")", t: "*rt.Promise[rt.Void]"}
			default:
				return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
			}
		}
		if hasPrefix(obj.t, "*rt.WeakSet[") {
			el := obj.t[len("*rt.WeakSet[") : len(obj.t)-1]
			switch method {
			case "add":
				return expr{c: obj.c + ".Add(" + e.coerce(e.expr(args[0]), el, args[0]) + ")", t: obj.t}
			case "has":
				return expr{c: obj.c + ".Has(" + e.coerce(e.expr(args[0]), el, args[0]) + ")", t: "bool"}
			case "delete":
				return expr{c: obj.c + ".Delete(" + e.coerce(e.expr(args[0]), el, args[0]) + ")", t: "bool"}
			}
		}
		if obj.t == "*node_fetch.FormData" {
			switch method {
			case "append", "set":
				return expr{c: obj.c + "." + GoExportName(method) + "(" + e.coerce(e.expr(args[0]), "string", args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")"}
			case "get":
				return expr{c: obj.c + ".Get(" + e.coerce(e.expr(args[0]), "string", args[0]) + ")", t: Dyn}
			case "has":
				return expr{c: obj.c + ".Has(" + e.coerce(e.expr(args[0]), "string", args[0]) + ")", t: "bool"}
			case "delete":
				return expr{c: obj.c + ".Delete(" + e.coerce(e.expr(args[0]), "string", args[0]) + ")"}
			}
		}
		if hasPrefix(obj.t, "func(") {
			switch method {
			case "bind":
				return expr{c: obj.c, t: obj.t}
			case "call":
				var callArgs []*ast.Node
				if len(args) > 1 {
					callArgs = args[1:]
				}
				return expr{c: "rt.CallDynamic(" + obj.c + commaList(e.variadicArgs(callArgs, Dyn, n)) + ")", t: Dyn}
			case "apply":
				if len(args) > 1 {
					return expr{c: "rt.CallDynamic(" + obj.c + ", rt.IterValues(" + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")...)", t: Dyn}
				}
				return expr{c: "rt.CallDynamic(" + obj.c + ")", t: Dyn}
			}
		}
		if hasPrefix(obj.t, "*rt.StreamReader[") {
			el := obj.t[len("*rt.StreamReader[") : len(obj.t)-1]
			switch method {
			case "read":
				return expr{c: obj.c + ".Read()", t: "*rt.Promise[*rt.GenResult[" + el + "]]"}
			case "cancel":
				return expr{c: obj.c + ".Cancel(" + e.variadicArgs(args, Dyn, n) + ")", t: "*rt.Promise[rt.Void]"}
			case "releaseLock":
				return expr{c: obj.c + ".ReleaseLock()"}
			}
		}
		if obj.t == "*rt.BigInt" && method == "toString" {
			return expr{c: obj.c + ".JSString()", t: "string"}
		}
		if hasPrefix(obj.t, "*rt.WeakMap[") {
			inner := obj.t[len("*rt.WeakMap[") : len(obj.t)-1]
			k, v := splitTopLevelComma(inner)
			switch method {
			case "get":
				if nilable(v) || v == Dyn {
					return expr{c: obj.c + ".Get(" + e.coerce(e.expr(args[0]), k, args[0]) + ")", t: v}
				}
				return expr{c: obj.c + ".GetValue(" + e.coerce(e.expr(args[0]), k, args[0]) + ")", t: Dyn}
			case "set":
				return expr{c: obj.c + ".Set(" + e.coerce(e.expr(args[0]), k, args[0]) + ", " + e.coerce(e.expr(args[1]), v, args[1]) + ")", t: obj.t}
			case "has":
				return expr{c: obj.c + ".Has(" + e.coerce(e.expr(args[0]), k, args[0]) + ")", t: "bool"}
			case "delete":
				return expr{c: obj.c + ".Delete(" + e.coerce(e.expr(args[0]), k, args[0]) + ")", t: "bool"}
			}
		}
		if hasPrefix(obj.t, "*rt.FinalizationRegistry[") {
			el := obj.t[len("*rt.FinalizationRegistry[") : len(obj.t)-1]
			switch method {
			case "register":
				extra := ""
				if len(args) > 2 {
					extra = ", " + e.coerce(e.expr(args[2]), Dyn, args[2])
				}
				return expr{c: obj.c + ".Register(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), el, args[1]) + extra + ")"}
			case "unregister":
				return expr{c: obj.c + ".Unregister(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "bool"}
			}
		}
		if obj.t == "*rt.DataView" {
			switch method {
			case "getUint8":
				return expr{c: obj.c + ".GetUint8(" + e.coerce(e.expr(args[0]), "float64", args[0]) + ")", t: "float64"}
			case "getUint16", "getUint32", "getInt32":
				extra := ""
				if len(args) > 1 {
					extra = ", " + e.coerce(e.expr(args[1]), "bool", args[1])
				}
				return expr{c: obj.c + "." + GoExportName(method) + "(" + e.coerce(e.expr(args[0]), "float64", args[0]) + extra + ")", t: "float64"}
			case "setUint32":
				extra := ""
				if len(args) > 2 {
					extra = ", " + e.coerce(e.expr(args[2]), "bool", args[2])
				}
				return expr{c: obj.c + ".SetUint32(" + e.coerce(e.expr(args[0]), "float64", args[0]) + ", " + e.coerce(e.expr(args[1]), "float64", args[1]) + extra + ")"}
			case "setBigUint64":
				extra := ""
				if len(args) > 2 {
					extra = ", " + e.coerce(e.expr(args[2]), "bool", args[2])
				}
				return expr{c: obj.c + ".SetBigUint64(" + e.coerce(e.expr(args[0]), "float64", args[0]) + ", " + e.coerce(e.expr(args[1]), "*rt.BigInt", args[1]) + extra + ")"}
			}
		}
		if obj.t == "*rt.Float32Array" && method == "fill" {
			fillArgs := e.coerce(e.expr(args[0]), "float64", args[0])
			for _, a := range args[1:] {
				fillArgs += ", " + e.coerce(e.expr(a), "float64", a)
			}
			return expr{c: obj.c + ".Fill(" + fillArgs + ")", t: "*rt.Float32Array"}
		}
		if obj.t == "*rt.Error" && method == "toString" {
			return expr{c: obj.c + ".JSString()", t: "string"}
		}
		if obj.t == Dyn || e.plan.structOf(obj.t) != nil || hasPrefix(obj.t, "*rt.Array[") {
			if typed, ok := e.typedDynMethodCall(obj, callee, method, args, n); ok {
				return typed
			}
			// (a struct's undeclared member: one a sub-interface of its
			// family adds, held dynamically)
			return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
		}
		e.fail(n, "method call "+method+" on "+obj.t)
	}
	if ast.IsIdentifier(callee) {
		if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(callee)]; ok && !ref.isNamespace {
			e.useAlias(ref.spec.Alias, ref.spec.Package)
			sig := e.c.GetResolvedSignature(n)
			rtT := retType(sig, "")
			if rtOverride, ok := ref.spec.RetTypes[ref.exportName]; ok {
				rtT = rtOverride
			} else if ref.spec.dynSet[ref.exportName] {
				rtT = Dyn
			}
			return expr{c: ref.spec.Alias + "." + GoExportName(ref.exportName) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}
		}
		if name, lib := e.libIdentifier(callee); lib {
			return e.globalFunction(name, args, n)
		}
		target := e.expr(callee)
		if target.t == Dyn && !e.calleeIsFunctionDecl(callee, target) {
			if call, ok := e.genericValueCall(target, callee, args, n); ok {
				return call
			}
			return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
		}
		if e.isTypeParamName(target.t) {
			// A value of a type parameter constrained to functions.
			return expr{c: "rt.CallDynamic(rt.Value(" + target.c + ")" + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
		}
		if target.t == "func(rt.Value)" && len(args) == 0 {
			return expr{c: target.c + "(rt.Undefined)", t: ""}
		}
		if len(args) == 0 {
			if sym := e.c.GetSymbolAtLocation(callee); sym != nil {
				if d := e.plan.declarationOf(sym); d != nil && ast.IsParameterDeclaration(d) && d.Parent != nil && d.Parent.Parent != nil && ast.IsNewExpression(d.Parent.Parent) {
					if neName, lib := e.libIdentifier(d.Parent.Parent.AsNewExpression().Expression); lib && neName == "Promise" {
						return expr{c: target.c + "(rt.Undefined)", t: ""}
					}
				}
			}
		}
		sig := e.c.GetResolvedSignature(n)
		isFnDecl := false
		symNode := callee
		if ast.IsPropertyAccessExpression(callee) {
			symNode = callee.Name()
		}
		if sym := e.c.GetSymbolAtLocation(symNode); sym != nil {
			if d := e.plan.declarationOf(sym); d != nil && ast.IsFunctionDeclaration(d) {
				isFnDecl = true
			}
		}
		if !isFnDecl && hasPrefix(target.t, "func(") {
			hasSpread := false
			for _, a := range args {
				if ast.IsSpreadElement(a) {
					hasSpread = true
					break
				}
			}
			if hasSpread {
				return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
			}
			if fParams, fRet, ok := parseGoFuncSig(target.t); ok {
				if inner, okAs := unwrapAsFunc(target.c, target.t); okAs {
					if call, okCall := e.typedDynFuncCall(inner, fParams, fRet, args, sig, n, true); okCall {
						return call
					}
				}
				return expr{c: target.c + "(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
			}
		}
		if d := e.implOrDecl(sig.Declaration()); isFnDecl && d != nil && len(d.TypeParameters()) > 0 && !e.keepsGoGenerics(d) {
			return expr{c: target.c + "(" + e.typedArguments(args, e.erasedSignature(d).types, sig, n) + ")", t: retType(sig, target.t)}
		}
		callee := target.c
		if isGoIdent(callee) {
			callee += e.explicitTypeArgs(sig, args, n)
		}
		return expr{c: callee + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, target.t)}
	}
	target := e.expr(callee)
	if hasPrefix(target.t, "func(") {
		if target.t == "func(rt.Value)" && len(args) == 0 {
			return expr{c: target.c + "(rt.Undefined)", t: ""}
		}
		if len(args) == 0 {
			if sym := e.c.GetSymbolAtLocation(callee); sym != nil {
				if d := e.plan.declarationOf(sym); d != nil && ast.IsParameterDeclaration(d) && d.Parent != nil && d.Parent.Parent != nil && ast.IsNewExpression(d.Parent.Parent) {
					if neName, lib := e.libIdentifier(d.Parent.Parent.AsNewExpression().Expression); lib && neName == "Promise" {
						return expr{c: target.c + "(rt.Undefined)", t: ""}
					}
				}
			}
		}
		sig := e.c.GetResolvedSignature(n)
		isFnDecl := false
		symNode := callee
		if ast.IsPropertyAccessExpression(callee) {
			symNode = callee.Name()
		}
		if sym := e.c.GetSymbolAtLocation(symNode); sym != nil {
			if d := e.plan.declarationOf(sym); d != nil && ast.IsFunctionDeclaration(d) {
				isFnDecl = true
			}
		}
		if !isFnDecl && hasPrefix(target.t, "func(") {
			hasSpread := false
			for _, a := range args {
				if ast.IsSpreadElement(a) {
					hasSpread = true
					break
				}
			}
			if hasSpread {
				return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
			}
			if fParams, fRet, ok := parseGoFuncSig(target.t); ok {
				if inner, okAs := unwrapAsFunc(target.c, target.t); okAs {
					if call, okCall := e.typedDynFuncCall(inner, fParams, fRet, args, sig, n, true); okCall {
						return call
					}
				}
				if len(args) == 0 && len(fParams) == 0 && hasPrefix(fRet, "*rt.Promise[") {
					if innerCallee := ast.SkipParentheses(callee); (ast.IsArrowFunction(innerCallee) || ast.IsFunctionExpression(innerCallee)) &&
						ast.HasSyntacticModifier(innerCallee, ast.ModifierFlagsAsync) && !isGeneratorNode(innerCallee) &&
						len(innerCallee.Parameters()) == 0 && !(ast.IsFunctionExpression(innerCallee) && innerCallee.Name() != nil && e.selfReferenced(innerCallee)) {
						if unwrapped, ok := unwrapAsyncIIFE(target.c, fRet); ok {
							return expr{c: unwrapped, t: fRet}
						}
					}
				}
				return expr{c: target.c + "(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
			}
		}
		if d := e.implOrDecl(sig.Declaration()); isFnDecl && d != nil && len(d.TypeParameters()) > 0 && !e.keepsGoGenerics(d) {
			// (ns.f(...): an erased generic function, as when called by name)
			return expr{c: target.c + "(" + e.typedArguments(args, e.erasedSignature(d).types, sig, n) + ")", t: retType(sig, target.t)}
		}
		return expr{c: target.c + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, target.t)}
	}
	if target.t == Dyn {
		if call, ok := e.genericValueCall(target, callee, args, n); ok {
			return call
		}
		return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
	}
	e.fail(n, "call of "+callee.Kind.String())
	return expr{}
}

// unwrapAsyncIIFE unwraps `func() *rt.Promise[T] {\n\treturn rt.RunAsync...(func() ...)\n}`
// for a zero-parameter async IIFE, returning `rt.RunAsync...(func() ...)`.
func unwrapAsyncIIFE(code, retT string) (string, bool) {
	for strings.HasPrefix(code, "(") && strings.HasSuffix(code, ")") {
		code = code[1 : len(code)-1]
	}
	prefix := "func() " + retT + " {\n"
	if !strings.HasPrefix(code, prefix) {
		return "", false
	}
	rest := strings.TrimSpace(code[len(prefix):])
	if !strings.HasSuffix(rest, "}") {
		return "", false
	}
	body := strings.TrimSpace(rest[:len(rest)-1])
	body, ok := strings.CutPrefix(body, "return ")
	if !ok {
		return "", false
	}
	if (!strings.HasPrefix(body, "rt.RunAsync(") && !strings.HasPrefix(body, "rt.RunAsyncVoid(")) || !strings.HasSuffix(body, "})") {
		return "", false
	}
	return body, true
}

// genericValueCall calls a function value held as rt.Value because its type
// has no Go func type: a generic function type, or an overloaded one. The
// function stored in it is most likely a Go function with the type
// parameters erased to rt.Value and, for overloads, the widest signature (an
// overloaded function's implementation takes every overload's parameters).
// The call asserts that signature and calls it directly, falling back to
// rt.CallDynamic for anything else.
func (e *Emitter) genericValueCall(target expr, callee *ast.Node, args []*ast.Node, n *ast.Node) (expr, bool) {
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			return expr{}, false
		}
	}
	sigs := e.c.GetSignaturesOfType(e.c.GetTypeAtLocation(callee), checker.SignatureKindCall)
	if len(sigs) == 0 || len(sigs) == 1 && len(sigs[0].TypeParameters()) == 0 {
		return expr{}, false
	}
	var d *ast.Node
	most, tie := -1, false
	for _, sig := range sigs {
		sd := sig.Declaration()
		if sd == nil || !(ast.IsFunctionTypeNode(sd) || ast.IsMethodSignatureDeclaration(sd) || ast.IsCallSignatureDeclaration(sd)) {
			return expr{}, false
		}
		if k := len(sd.Parameters()); k > most {
			d, most, tie = sd, k, false
		} else if k == most {
			tie = true
		}
	}
	if tie {
		return expr{}, false // no one widest signature
	}
	es := e.erasedSignature(d)
	if len(es.prologue) > 0 || len(es.patterns) > 0 {
		return expr{}, false
	}
	return e.typedDynFuncCall(target.c, es.types, es.ret, args, e.c.GetResolvedSignature(n), n, false)
}

func commaList(s string) string {
	if s == "" {
		return ""
	}
	return ", " + s
}

func funcReturnType(t string) (string, bool) {
	if !strings.HasPrefix(t, "func(") {
		return "", false
	}
	depth := 0
	for i := 4; i < len(t); i++ {
		switch t[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return strings.TrimSpace(t[i+1:]), true
			}
		}
	}
	return "", false
}

// boundCall handles calls on a bound package namespace (`ns.fn(...)`) or
// methods on an instance of a bound package type (`obj.method(...)`).
func (e *Emitter) boundCall(callee *ast.Node, args []*ast.Node, n *ast.Node, retType func(*checker.Signature, string) string) (expr, bool) {
	object := callee.Expression()
	method := callee.Name().Text()
	if ast.IsIdentifier(object) {
		if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(object)]; ok {
			e.useAlias(ref.spec.Alias, ref.spec.Package)
			sig := e.c.GetResolvedSignature(n)
			rtT := retType(sig, "")
			if rtOverride, ok := ref.spec.RetTypes[method]; ok {
				rtT = rtOverride
			} else if ref.spec.dynSet[method] {
				rtT = Dyn
			}
			if ref.isDefault && ref.spec.Default != "" {
				return expr{c: ref.spec.Alias + "." + ref.spec.Default + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
			}
			if ref.isNamespace || ref.isDefault {
				if e.plan.spiedBound(ref.spec.Package, method) {
					// Spied on: the member as the module object has it now.
					mod := e.expr(object)
					call := expr{c: "rt.CallDynamic(rt.GetProp(" + e.coerce(mod, Dyn, object) + ", " + strconv.Quote(method) + ")" + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
					return expr{c: e.coerce(call, rtT, n), t: rtT}, true
				}
				return expr{c: ref.spec.Alias + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
			}
			if strings.HasPrefix(ref.spec.Alias, "ws_") {
				// A value of another workspace package: its method is called
				// like any value of its type (a class method, a string's).
				return expr{}, false
			}
			if target := e.c.GetAliasedSymbol(e.c.GetSymbolAtLocation(object)); target != nil && target.Flags&ast.SymbolFlagsClass != 0 {
				// A static method of an adapter class: Go has no static
				// methods, so it is the package function <Class><Method>.
				return expr{c: ref.spec.Alias + "." + GoExportName(ref.exportName) + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
			}
			return expr{c: ref.spec.Alias + "." + GoExportName(ref.exportName) + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
		}
	}
	if ast.IsPropertyAccessExpression(object) && ast.IsIdentifier(object.Expression()) {
		// ns.promises.f(...): a member that is another module.
		if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(object.Expression())]; ok && (ref.isDefault || ref.isNamespace) {
			if sub, ok := ref.spec.Submodules[object.Name().Text()]; ok {
				if spec := e.plan.lookupBinding(sub); spec != nil {
					e.useAlias(spec.Alias, spec.Package)
					sig := e.c.GetResolvedSignature(n)
					rtT := retType(sig, "")
					if rtOverride, ok := spec.RetTypes[method]; ok {
						rtT = rtOverride
					} else if spec.dynSet[method] {
						rtT = Dyn
					}
					return expr{c: spec.Alias + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
				}
			}
		}
		// Default.Class.method(...): a static method of a class the bound
		// package's default export carries (Anthropic.APIError.generate) is
		// the package function <Class><Method>.
		if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(object.Expression())]; ok && (ref.isDefault || ref.isNamespace) && !strings.HasPrefix(ref.spec.Alias, "ws_") {
			if ps := e.c.GetSymbolAtLocation(object.Name()); ps != nil && (ps.Flags&ast.SymbolFlagsClass != 0 || len(e.c.GetSignaturesOfType(e.c.GetTypeOfSymbol(ps), checker.SignatureKindConstruct)) > 0) {
				e.useAlias(ref.spec.Alias, ref.spec.Package)
				sig := e.c.GetResolvedSignature(n)
				return expr{c: ref.spec.Alias + "." + GoExportName(object.Name().Text()) + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: retType(sig, "")}, true
			}
		}
	}
	if object.Kind == ast.KindSuperKeyword {
		return expr{}, false
	}
	objType := e.objectType(object)
	goObjT := e.m.goType(objType)
	if st := e.plan.structOf(goObjT); st != nil && isWorkspaceType(goObjT) {
		if _, ok := st.fieldMap[method]; ok {
			// A method field of another workspace package's struct (an
			// interface with methods): called through the field like a local
			// struct's, whose Go name and type may differ from the method's.
			return expr{}, false
		}
	}
	if spec := e.plan.isBoundType(goObjT); spec != nil {
		obj := e.expr(object)
		if isWorkspaceType(goObjT) && isClassInterface(obj.t) {
			// A function-valued field of another package's class
			// (validator.check(x)) is read through its struct.
			if sym := e.c.GetSymbolAtLocation(callee.Name()); sym != nil && sym.Flags&ast.SymbolFlagsMethod == 0 && sym.Flags&ast.SymbolFlagsProperty != 0 {
				if decl := e.declaringClass(sym); decl != nil {
					e.useAlias(spec.Alias, spec.Package)
					sig := e.c.GetResolvedSignature(n)
					return expr{c: obj.c + e.asMethod(decl) + "." + e.memberPropGoName(callee.Name()) + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, "")}, true
				}
			}
		}
		if obj.t == Dyn {
			return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}, true
		}
		e.useAlias(spec.Alias, spec.Package)
		if spec.dynMember[method] {
			return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}, true
		}
		sig := e.c.GetResolvedSignature(n)
		rtT := retType(sig, "")
		if strings.HasPrefix(spec.Alias, "ws_") && sig != nil && sig.Declaration() != nil && len(sig.Declaration().TypeParameters()) > 0 {
			savedErase := e.m.eraseTypeParams
			e.m.eraseTypeParams = true
			if dsig := e.c.GetSignatureFromDeclaration(sig.Declaration()); dsig != nil {
				if et := e.m.goType(e.c.GetReturnTypeOfSignature(dsig)); et != "" {
					rtT = et
				}
			}
			e.m.eraseTypeParams = savedErase
		}
		if rtOverride, ok := spec.RetTypes[method]; ok {
			rtT = rtOverride
		} else if spec.dynSet[method] {
			rtT = Dyn
		}
		return expr{c: obj.c + "." + GoExportName(method) + "(" + e.boundArguments(args, sig, n) + ")", t: rtT}, true
	}
	return expr{}, false
}

// boundArguments emits call arguments for bound Go adapter functions/methods.
// Unlike scriptgo-compiled TS functions, Go adapters represent optional
// trailing parameters as Go variadics (e.g. opts ...rt.Value) and polymorphic
// callbacks (like EventEmitter.On) as rt.Value.
func (e *Emitter) boundArguments(args []*ast.Node, sig *checker.Signature, n *ast.Node) string {
	if sig == nil {
		e.fail(n, "unresolved call")
	}
	// A function of another workspace package was compiled by scriptgo
	// itself, so it takes arguments the way local functions do.
	if d := e.implOrDecl(sig.Declaration()); e.plan.declaredInWorkspace(d) {
		if (ast.IsFunctionDeclaration(d) || ast.IsMethodDeclaration(d)) && len(d.TypeParameters()) > 0 && d.Body() != nil && !e.keepsGoGenerics(d) {
			return e.typedArguments(args, e.erasedSignature(d).types, sig, n)
		}
		return e.arguments(args, sig, n)
	}
	var out []string
	params := sig.Parameters()
	for i, param := range params {
		decl := param.ValueDeclaration
		if decl == nil || !ast.IsParameterDeclaration(decl) {
			if i >= len(args) {
				break
			}
			t := e.m.goType(e.c.GetTypeOfSymbol(param))
			if t == "" {
				t = Dyn
			}
			arg := e.expr(args[i])
			if strings.HasPrefix(t, "func(") && strings.HasPrefix(arg.t, "func(") && arg.t != t {
				out = append(out, arg.c)
			} else {
				out = append(out, e.coerce(arg, t, args[i]))
			}
			continue
		}
		pd := decl.AsParameterDeclaration()
		t := e.paramType(decl)
		if e.mentionsTypeParam(decl) {
			// A generic adapter parameter (TypeBox's `types: [...T]`): its
			// mapped Go type is a guess; the adapter takes the value as is.
			t = Dyn
		}
		if pd.QuestionToken != nil {
			if inner, ok := isOptType(t); ok {
				t = inner
			}
		}
		if pd.DotDotDotToken != nil {
			el := Dyn
			if hasPrefix(t, "*rt.Array[") {
				el = t[len("*rt.Array[") : len(t)-1]
			}
			rest := e.variadicArgs(args[min(i, len(args)):], el, n)
			if rest != "" {
				out = append(out, rest)
			}
			return strings.Join(out, ", ")
		}
		if i < len(args) {
			if ast.IsSpreadElement(args[i]) {
				e.fail(args[i], "spread argument")
			}
			argNode := args[i]
			// Passing `x as unknown as { ... }` to a dynamic parameter (e.g. vi.spyOn(obj as unknown as Private, "m"))
			// must keep the original value identity instead of copying into a fresh anonymous struct.
			if t == Dyn && isLooseCast(argNode) && e.plan.structOf(e.goTypeOf(argNode)) != nil {
				argNode = skipCasts(argNode)
			}
			arg := e.expr(argNode)
			if strings.HasPrefix(t, "func(") && strings.HasPrefix(arg.t, "func(") && arg.t != t {
				out = append(out, arg.c)
			} else {
				out = append(out, e.coerce(arg, t, argNode))
			}
			continue
		}
		// Omitted trailing optional parameter: omit so Go variadic receives len==0.
		if pd.QuestionToken != nil || pd.Initializer != nil {
			break
		}
		e.fail(n, "call with omitted arguments")
	}
	return strings.Join(out, ", ")
}

// typedDynMethodCall emits rt.CallMethod0..7 / CallMethodVoid0..7 when a method
// on a dynamic receiver has a single unambiguous Go function signature in TS,
// allowing direct typed calls on *rt.Object without boxing or reflect.
func (e *Emitter) typedDynMethodCall(obj expr, callee *ast.Node, method string, args []*ast.Node, n *ast.Node) (expr, bool) {
	if obj.t != Dyn {
		return expr{}, false
	}
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			return expr{}, false
		}
	}
	if sym := e.c.GetSymbolAtLocation(callee.Name()); e.isLib(sym) {
		// Built-in library methods (Array/Map/Set/String/etc.) dispatch via
		// rt.callDynMethod/strMethod rather than *rt.Object closures, and their
		// lib.d.ts callback signatures carry extra parameters (index, array).
		return expr{}, false
	}
	calleeT := e.typeOf(callee)
	if calleeT == nil {
		return expr{}, false
	}
	fnGoT := e.m.goType(calleeT)
	if !strings.HasPrefix(fnGoT, "func(") {
		return expr{}, false
	}
	paramTypes, retT, ok := parseGoFuncSig(fnGoT)
	if !ok || len(paramTypes) > 7 || len(args) > len(paramTypes) {
		return expr{}, false
	}
	for i, pt := range paramTypes {
		if strings.HasPrefix(pt, "...") || pt == "" || pt == "rt.Void" {
			return expr{}, false
		}
		if i >= len(args) {
			if _, isOpt := isOptType(pt); !isOpt && pt != Dyn && !nilable(pt) && e.plan.unionOf(pt) == nil {
				return expr{}, false
			}
		}
	}
	if retT == "rt.Void" || isClassInterface(retT) || e.isTypeParamName(retT) ||
		hasPrefix(retT, "*rt.Generator[") || hasPrefix(retT, "*rt.AsyncGenerator[") ||
		hasPrefix(retT, "*rt.Iter[") || hasPrefix(retT, "*rt.StreamReader[") {
		return expr{}, false
	}
	for _, pt := range paramTypes {
		if isClassPointer(pt) || isClassInterface(pt) {
			e.plan.markDynClass(pt)
		}
	}
	sig := e.c.GetResolvedSignature(n)
	argStr := e.typedArguments(args, paramTypes, sig, n)
	k := len(paramTypes)
	if retT == "" {
		if k == 0 {
			return expr{c: "rt.CallMethodVoid0(" + obj.c + ", " + strconv.Quote(method) + ")", t: ""}, true
		}
		return expr{
			c: "rt.CallMethodVoid" + strconv.Itoa(k) + "[" + strings.Join(paramTypes, ", ") + "](" +
				obj.c + ", " + strconv.Quote(method) + ", " + strconv.Itoa(len(args)) + ", " + argStr + ")",
			t: "",
		}, true
	}
	if k == 0 {
		return expr{c: "rt.CallMethod0[" + retT + "](" + obj.c + ", " + strconv.Quote(method) + ")", t: retT}, true
	}
	typeArgs := strings.Join(append(append([]string(nil), paramTypes...), retT), ", ")
	return expr{
		c: "rt.CallMethod" + strconv.Itoa(k) + "[" + typeArgs + "](" +
			obj.c + ", " + strconv.Quote(method) + ", " + strconv.Itoa(len(args)) + ", " + argStr + ")",
		t: retT,
	}, true
}

// unwrapAsFunc extracts inner from "rt.As[<fnT>](<inner>)" when the outer
// call wraps the entire expression.
func unwrapAsFunc(c, fnT string) (string, bool) {
	prefix := "rt.As[" + fnT + "]("
	if !strings.HasPrefix(c, prefix) || !strings.HasSuffix(c, ")") {
		return "", false
	}
	open := len(prefix) - 1
	if matchingClose(c, open) != len(c)-1 {
		return "", false
	}
	return c[len(prefix) : len(c)-1], true
}

// libIdentifierIs reports n naming the built-in global name.
func (e *Emitter) libIdentifierIs(n *ast.Node, name string) bool {
	id, lib := e.libIdentifier(n)
	return lib && id == name
}

// typedDynFuncCall emits rt.CallFunc0..4 / CallFuncVoid0..4 when a dynamic
// function value is cast with rt.As[func(...)](inner) and immediately invoked,
// avoiding reflect.MakeFunc wrapper allocation. When a parameter in the cast
// is rt.Value (any) and the actual argument is already a concrete struct
// pointer (e.g. forEachChildTable dispatch), we narrow the type argument to
// match the stored Go function directly.
//
// narrow is false where the stored function's own parameter types are the
// ones given (a generic function type's erased signature).
func (e *Emitter) typedDynFuncCall(inner string, fParams []string, fRet string, args []*ast.Node, sig *checker.Signature, n *ast.Node, narrow bool) (expr, bool) {
	if len(fParams) > 7 || len(args) > len(fParams) {
		return expr{}, false
	}
	for i, pt := range fParams {
		if strings.HasPrefix(pt, "...") || pt == "" || pt == "rt.Void" {
			return expr{}, false
		}
		if i >= len(args) {
			if _, isOpt := isOptType(pt); !isOpt && pt != Dyn && !nilable(pt) && e.plan.unionOf(pt) == nil {
				return expr{}, false
			}
		}
	}
	if fRet == "rt.Void" || isClassInterface(fRet) || e.isTypeParamName(fRet) ||
		hasPrefix(fRet, "*rt.Generator[") || hasPrefix(fRet, "*rt.AsyncGenerator[") ||
		hasPrefix(fRet, "*rt.Iter[") || hasPrefix(fRet, "*rt.StreamReader[") {
		return expr{}, false
	}
	paramTypes := append([]string(nil), fParams...)
	var outArgs []string
	var sigParams []*ast.Symbol
	if sig != nil {
		sigParams = sig.Parameters()
	}
	for i, pt := range paramTypes {
		if isClassPointer(pt) || isClassInterface(pt) {
			e.plan.markDynClass(pt)
		}
		if i < len(args) {
			if pt == Dyn {
				ax := e.expr(args[i])
				if narrow && e.plan.structOf(ax.t) != nil {
					paramTypes[i] = ax.t
					outArgs = append(outArgs, ax.c)
				} else {
					outArgs = append(outArgs, e.coerce(ax, Dyn, args[i]))
				}
				continue
			}
			if isUndefinedLiteral(args[i]) {
				if el, ok := isOptType(pt); ok {
					outArgs = append(outArgs, "rt.None["+el+"]()")
					continue
				}
			}
			outArgs = append(outArgs, e.argExpr(args[i], pt))
			continue
		}
		if el, ok := isOptType(pt); ok {
			outArgs = append(outArgs, "rt.None["+el+"]()")
			continue
		}
		if i < len(sigParams) && sigParams[i].ValueDeclaration != nil && ast.IsParameterDeclaration(sigParams[i].ValueDeclaration) {
			pd := sigParams[i].ValueDeclaration.AsParameterDeclaration()
			if pd.Initializer != nil && e.callerSafe(pd.Initializer) {
				outArgs = append(outArgs, e.coerce(e.expr(pd.Initializer), pt, pd.Initializer))
				continue
			}
		}
		outArgs = append(outArgs, zeroOf(pt))
	}
	k := len(paramTypes)
	argStr := strings.Join(outArgs, ", ")
	if fRet == "" {
		if k == 0 {
			return expr{c: "rt.CallFuncVoid0(" + inner + ")", t: ""}, true
		}
		return expr{
			c: "rt.CallFuncVoid" + strconv.Itoa(k) + "[" + strings.Join(paramTypes, ", ") + "](" +
				inner + ", " + strconv.Itoa(len(args)) + ", " + argStr + ")",
			t: "",
		}, true
	}
	if k == 0 {
		return expr{c: "rt.CallFunc0[" + fRet + "](" + inner + ")", t: fRet}, true
	}
	typeArgs := strings.Join(append(append([]string(nil), paramTypes...), fRet), ", ")
	return expr{
		c: "rt.CallFunc" + strconv.Itoa(k) + "[" + typeArgs + "](" +
			inner + ", " + strconv.Itoa(len(args)) + ", " + argStr + ")",
		t: fRet,
	}, true
}

// typedArguments emits call arguments coerced to explicit Go parameter types
// (used for function values and type-erased generic methods so the argument
// types match the Go declaration verbatim).
func (e *Emitter) typedArguments(args []*ast.Node, paramTypes []string, sig *checker.Signature, n *ast.Node) string {
	var out []string
	var sigParams []*ast.Symbol
	if sig != nil {
		sigParams = sig.Parameters()
	}
	for i, pt := range paramTypes {
		if strings.HasPrefix(pt, "...") {
			el := pt[3:]
			rest := e.variadicArgs(args[min(i, len(args)):], el, n)
			if rest != "" {
				out = append(out, rest)
			}
			return strings.Join(out, ", ")
		}
		if i < len(args) {
			if isUndefinedLiteral(args[i]) {
				if inner, ok := isOptType(pt); ok {
					out = append(out, "rt.None["+inner+"]()")
					continue
				}
			}
			var pDecl *ast.Node
			if i < len(sigParams) {
				pDecl = sigParams[i].ValueDeclaration
			}
			out = append(out, e.argExprForParam(args[i], pt, pDecl))
			continue
		}
		if inner, ok := isOptType(pt); ok {
			out = append(out, "rt.None["+inner+"]()")
			continue
		}
		if i < len(sigParams) && sigParams[i].ValueDeclaration != nil && ast.IsParameterDeclaration(sigParams[i].ValueDeclaration) {
			pd := sigParams[i].ValueDeclaration.AsParameterDeclaration()
			if pd.Initializer != nil && e.callerSafe(pd.Initializer) {
				out = append(out, e.coerce(e.expr(pd.Initializer), pt, pd.Initializer))
				continue
			}
		}
		out = append(out, zeroOf(pt))
	}
	return strings.Join(out, ", ")
}

func (e *Emitter) arguments(args []*ast.Node, sig *checker.Signature, n *ast.Node) string {
	if sig == nil {
		e.fail(n, "unresolved call")
	}
	// An overload signature: the Go function is the implementation's.
	resolved := sig
	if impl := e.implementationOf(sig.Declaration()); impl != nil {
		if isig := e.c.GetSignatureFromDeclaration(impl); isig != nil {
			sig = isig
		}
	}
	var out []string
	params := sig.Parameters()
	inst := e.overloadInstantiation(resolved, sig)
	if ab := e.arrayArgBinding(sig, args, n); ab != nil {
		// The array arguments' binding wins (see arrayArgBinding).
		if inst == nil {
			inst = map[int]string{}
		}
		for i, t := range ab {
			inst[i] = t
		}
	}
	// f(a, ...xs) where xs covers fixed parameters: each takes its element
	// of xs (undefined past the end), a rest parameter the elements left.
	spreadAt := -1
	var spreadSrc string
	if len(args) == 1 && ast.IsSpreadElement(args[0]) && !isPureReference(args[0].Expression()) && len(params) >= 1 && len(params) <= 4 {
		// f(...g()) onto fixed parameters: g() once, its elements as the
		// multiple results of rt.SpreadN, which Go passes as the arguments.
		var convs []string
		ok := true
		for _, p := range params {
			d := p.ValueDeclaration
			if d == nil || !ast.IsParameterDeclaration(d) || d.AsParameterDeclaration().DotDotDotToken != nil {
				ok = false
				break
			}
			t := e.paramType(d)
			convs = append(convs, dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, t, args[0]), t))
		}
		if ok {
			src := e.coerce(e.expr(args[0].Expression()), Dyn, args[0].Expression())
			return "rt.Spread" + strconv.Itoa(len(params)) + "(" + src + ", " + strings.Join(convs, ", ") + ")"
		}
	}
	if k := len(args) - 1; k >= 0 && k < len(params) && ast.IsSpreadElement(args[k]) && isPureReference(args[k].Expression()) {
		if d := params[k].ValueDeclaration; d != nil && ast.IsParameterDeclaration(d) && d.AsParameterDeclaration().DotDotDotToken == nil {
			spreadAt = k
			spreadSrc = e.coerce(e.expr(args[k].Expression()), Dyn, args[k].Expression())
		}
	}
	for i, param := range params {
		decl := param.ValueDeclaration
		if spreadAt >= 0 && i >= spreadAt && decl != nil && ast.IsParameterDeclaration(decl) {
			at := strconv.Itoa(i - spreadAt)
			t := e.paramType(decl)
			if decl.AsParameterDeclaration().DotDotDotToken != nil {
				el := Dyn
				if hasPrefix(t, "*rt.Array[") {
					el = t[len("*rt.Array[") : len(t)-1]
				}
				conv := dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, args[spreadAt]), el)
				out = append(out, "rt.SpreadRest("+spreadSrc+", "+at+", "+conv+")...")
				break
			}
			out = append(out, e.coerce(expr{c: "rt.SpreadArg(" + spreadSrc + ", " + at + ")", t: Dyn}, t, args[spreadAt]))
			continue
		}
		if decl == nil || !ast.IsParameterDeclaration(decl) {
			// A function value's type has no declarations to read defaults from.
			for _, a := range args {
				if ast.IsSpreadElement(a) {
					e.fail(a, "spread argument")
				}
			}
			if len(args) != len(params) {
				e.fail(n, "call of a function value with omitted or extra arguments")
			}
			t := e.m.goType(e.c.GetTypeOfSymbol(param))
			if t == "" {
				t = Dyn
			}
			out = append(out, e.argExpr(args[i], t))
			continue
		}
		pd := decl.AsParameterDeclaration()
		t := e.m.goType(e.c.GetTypeOfSymbol(param))
		if e.isReadonlyArrayParam(decl) {
			t = ReadonlyArrayType
		} else if e.isDynRecordParam(decl) {
			t = Dyn
		} else if it, ok := inst[i]; ok {
			t = it
		} else if gt, ok := e.goGenericParamFixed(decl); ok && pd.DotDotDotToken == nil {
			// A Go generic callee's parameter whose Go type does not use its
			// type parameters (erased: conditional types of them): that type.
			t = gt
		}
		if t != "" && e.plan.structOf(t) != nil && decl.Parent != nil && len(decl.Parent.TypeParameters()) > 0 {
			// A generic function's object parameter mentioning a type
			// parameter is one Go struct, of its declared (erased) type, not
			// one per instantiation.
			if pt := e.paramType(decl); pt != t && e.plan.structOf(pt) != nil {
				t = pt
			}
		}
		if t == "" {
			t = e.paramType(decl)
		} else if pd.QuestionToken != nil && pd.Initializer == nil && pd.DotDotDotToken == nil {
			// Preserve rt.Opt[T] for optional primitive params.
			if pt := e.paramType(decl); strings.HasPrefix(pt, "rt.Opt[") && !strings.HasPrefix(t, "rt.Opt[") {
				t = pt
			}
		}
		if pd.DotDotDotToken != nil {
			el := Dyn
			if hasPrefix(t, "*rt.Array[") {
				el = t[len("*rt.Array[") : len(t)-1]
			}
			rest := e.variadicArgs(args[min(i, len(args)):], el, n)
			if rest != "" {
				out = append(out, rest)
			}
			return strings.Join(out, ", ")
		}
		if i < len(args) && ast.IsSpreadElement(args[i]) {
			e.fail(args[i], "spread argument")
		}
		// A destructured parameter with a default arrives whole (its default
		// applied by the callee when it is undefined), not as rt.Opt.
		calleeOpt := pd.Initializer != nil && !e.callerSafe(pd.Initializer) && !ast.IsBindingPattern(decl.Name())
		if calleeOpt {
			// The callee takes rt.Opt of its declared parameter type (unless
			// already rt.Opt); a Go generic callee's, as the call instantiates it.
			var rp *ast.Symbol
			if i < len(resolved.Parameters()) {
				rp = resolved.Parameters()[i]
			}
			if it, ok := e.genericParamInst(decl, rp); ok {
				t = it
			} else {
				t = e.paramType(decl)
			}
		}
		if i < len(args) && !(pd.Initializer != nil && isUndefinedLiteral(args[i])) {
			if calleeOpt {
				optT := "rt.Opt[" + t + "]"
				if _, alreadyOpt := isOptType(t); alreadyOpt {
					optT = t
				}
				out = append(out, e.coerce(e.expr(args[i]), optT, args[i]))
			} else if t == Dyn && isUndefinedLiteral(args[i]) && e.plan.readsArgc(decl.Parent) {
				// Given as undefined, which the callee's arguments.length
				// tells from omitted (nil).
				out = append(out, "rt.Undefined")
			} else {
				out = append(out, e.argExprForParam(args[i], t, decl))
			}
			continue
		}
		switch {
		case pd.Initializer != nil && ast.IsBindingPattern(decl.Name()) && !e.callerSafe(pd.Initializer):
			out = append(out, zeroOf(t))
		case pd.Initializer != nil:
			if !e.callerSafe(pd.Initializer) {
				if fn := decl.Parent; fn != nil && len(fn.TypeParameters()) > 0 && e.keepsGoGenerics(fn) {
					// A Go generic callee infers T from every argument: the
					// omitted one is typed with the call's instantiation.
					if it := e.m.goType(e.c.GetTypeOfSymbol(param)); it != "" {
						if _, alreadyOpt := isOptType(it); !alreadyOpt {
							t = it
						}
					}
				}
				if _, alreadyOpt := isOptType(t); alreadyOpt {
					out = append(out, t+"{}")
				} else {
					out = append(out, "rt.None["+t+"]()")
				}
			} else {
				out = append(out, e.coerce(e.expr(pd.Initializer), t, pd.Initializer))
			}
		case pd.QuestionToken != nil:
			if t == Dyn && e.plan.readsArgc(decl.Parent) {
				// Omitted, as the callee's arguments.length tells.
				out = append(out, "nil")
				continue
			}
			out = append(out, zeroOf(t))
		default:
			e.fail(n, "call with omitted arguments")
		}
	}
	return strings.Join(out, ", ")
}

// variadicArgs formats a slice of arguments (possibly containing spread
// elements) for a Go variadic parameter of element type el.
func (e *Emitter) variadicArgs(args []*ast.Node, el string, n *ast.Node) string {
	hasSpread := false
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		var out []string
		for _, a := range args {
			out = append(out, e.coerce(e.expr(a), el, a))
		}
		return strings.Join(out, ", ")
	}
	spreadSlice := func(a *ast.Node) string {
		src := e.expr(a.Expression())
		switch {
		case src.t == "*rt.Array["+el+"]":
			return src.c + ".Dense()"
		case el == Dyn && hasPrefix(src.t, "*rt.Array["):
			return "rt.ToValues(" + src.c + ".Dense())"
		case src.t == "*rt.OrderedSet["+el+"]":
			return src.c + ".Values()"
		case el == Dyn && hasPrefix(src.t, "*rt.OrderedSet["):
			return "rt.ToValues(" + src.c + ".Values())"
		case src.t == Dyn || hasPrefix(src.t, "*rt.Array[") || hasPrefix(src.t, "*rt.Iter[") || hasPrefix(src.t, "*rt.OrderedMap[") || src.t == "*rt.Bytes":
			if el == Dyn {
				return "rt.IterValues(" + src.c + ")"
			}
			return "rt.IterToSlice(" + src.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, a), el) + ")"
		}
		e.fail(a, "spread of "+src.t+" into ..."+el)
		return ""
	}
	if len(args) == 1 && ast.IsSpreadElement(args[0]) {
		return spreadSlice(args[0]) + "..."
	}
	var items, parts []string
	flush := func() {
		if len(items) > 0 {
			parts = append(parts, "[]"+el+"{"+strings.Join(items, ", ")+"}")
			items = nil
		}
	}
	for _, a := range args {
		if !ast.IsSpreadElement(a) {
			items = append(items, e.coerce(e.expr(a), el, a))
			continue
		}
		flush()
		parts = append(parts, spreadSlice(a))
	}
	flush()
	if len(parts) > 0 {
		return "rt.Concat(" + strings.Join(parts, ", ") + ").Items..."
	}
	return "rt.Concat[" + el + "](" + strings.Join(parts, ", ") + ").Items..."
}

// isPureReference reports an expression that reads a variable or a chain of
// properties, so evaluating it more than once is harmless.
func isPureReference(n *ast.Node) bool {
	for ast.IsParenthesizedExpression(n) || ast.IsAsExpression(n) || ast.IsNonNullExpression(n) || ast.IsSatisfiesExpression(n) {
		n = n.Expression()
	}
	switch {
	case ast.IsIdentifier(n), n.Kind == ast.KindThisKeyword, ast.IsStringLiteralLike(n), ast.IsNumericLiteral(n):
		return true
	case ast.IsPropertyAccessExpression(n):
		return isPureReference(n.Expression())
	case ast.IsElementAccessExpression(n):
		return isPureReference(n.Expression()) && isPureReference(n.AsElementAccessExpression().ArgumentExpression)
	case ast.IsArrayLiteralExpression(n):
		for _, el := range n.Elements() {
			if !isPureReference(el) {
				return false
			}
		}
		return true
	}
	return false
}

func isUndefinedLiteral(n *ast.Node) bool {
	return ast.IsIdentifier(n) && n.Text() == "undefined"
}

// zeroOf is the Go value of undefined in a slot of type t.
func zeroOf(t string) string {
	switch t {
	case "string":
		return `""`
	case "float64":
		return "0.0"
	case "bool":
		return "false"
	case "rt.Void":
		return "rt.Void{}"
	}
	if nilable(t) {
		return "nil"
	}
	if _, ok := isOptType(t); ok {
		return t + "{}"
	}
	if t != Dyn && t != "" {
		// A union interface, class interface or type parameter.
		return "*new(" + t + ")"
	}
	return "rt.Undefined"
}

// callerSafe reports whether a parameter default can be evaluated at the call
// site with the same result as in the callee: it reads only literals and
// library values, never program declarations, the callee's parameters,
// locals or this.
func (e *Emitter) callerSafe(n *ast.Node) bool { return e.plan.callerSafeDefault(n) }

// callerSafeDefault reports a parameter default the caller can evaluate in
// its place (literals and library values): such a parameter is a plain Go
// parameter, filled in at each call.
func (p *Plan) callerSafeDefault(n *ast.Node) bool {
	// Primitive defaults (bool, number, string) must arrive via rt.Opt[T]
	// whenever their value differs from Go's zero value (or for consistency across
	// overrides / dynamic calls / function-type conversions like IsTime(s, strict = true)).
	if t := p.c.GetTypeAtLocation(n); t != nil {
		if t.Flags()&(checker.TypeFlagsBooleanLike|checker.TypeFlagsNumberLike|checker.TypeFlagsStringLike) != 0 {
			return false
		}
	}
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
			// Only library values: a program declaration may live in another
			// Go package than the caller's, or be unexported there, and the
			// callee's Go signature must not depend on who calls it.
			if !p.isLibSymbol(p.c.GetSymbolAtLocation(x)) {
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

// argExpr emits call argument arg coerced to want. When arg is a function
// literal targeting a non-variadic Go function type, it emits the literal
// directly with the target signature instead of wrapping it in adaptFunc.
func (e *Emitter) argExpr(arg *ast.Node, want string) string {
	return e.argExprForParam(arg, want, nil)
}

func (e *Emitter) argExprForParam(arg *ast.Node, want string, paramDecl *ast.Node) string {
	inner := arg
	for ast.IsParenthesizedExpression(inner) {
		inner = inner.Expression()
	}
	if ast.IsArrowFunction(inner) || ast.IsFunctionExpression(inner) {
		if toP, toR, ok := parseGoFuncSig(want); ok {
			variadic := len(toP) > 0 && strings.HasPrefix(toP[len(toP)-1], "...")
			isAsync := ast.HasSyntacticModifier(inner, ast.ModifierFlagsAsync)
			retCompatible := !isGeneratorNode(inner) && (!isAsync || toR == "" || toR == Dyn || strings.HasPrefix(toR, "*rt.Promise["))
			if !variadic && retCompatible {
				return e.callback(inner, toP, toR)
			}
		}
	}
	x := e.expr(arg)
	if paramDecl != nil && e.isDeclaredFieldsOnlyParam(paramDecl) {
		if fromSt, toSt := e.plan.structOf(x.t), e.plan.structOf(want); fromSt != nil && toSt != nil && fromSt != toSt {
			if fn, ok := e.plan.structConvShallow(fromSt, toSt); ok {
				return fn + "(" + x.c + ")"
			}
		}
	}
	return e.coerce(x, want, arg)
}

func (e *Emitter) callback(arg *ast.Node, paramTypes []string, retType string) string {
	for ast.IsParenthesizedExpression(arg) {
		arg = arg.Expression()
	}
	if ast.IsArrowFunction(arg) || ast.IsFunctionExpression(arg) {
		fn := e.functionLiteral(arg, paramTypes, retType)
		if paramTypes != nil {
			want := "func(" + strings.Join(paramTypes, ", ") + ")" + retSuffix(retType)
			if fn.t != want {
				if adapted, ok := e.adaptFunc(fn, want, arg); ok {
					return adapted
				}
			}
		}
		return fn.c
	}
	if name, lib := e.libIdentifier(arg); lib {
		v := e.fresh("v")
		var params []string
		for i, pt := range paramTypes {
			if i == 0 {
				params = append(params, v+" "+pt)
			} else {
				params = append(params, "_ "+pt)
			}
		}
		vx := expr{c: v, t: paramTypes[0]}
		switch name {
		case "Boolean":
			return "func(" + strings.Join(params, ", ") + ")" + retSuffix(retType) + " { return " + e.coerce(expr{c: e.truthy(vx, arg), t: "bool"}, retType, arg) + " }"
		case "String":
			return "func(" + strings.Join(params, ", ") + ")" + retSuffix(retType) + " { return " + e.coerce(expr{c: e.toStringCode(vx), t: "string"}, retType, arg) + " }"
		case "Number":
			return "func(" + strings.Join(params, ", ") + ")" + retSuffix(retType) + " { return " + e.coerce(expr{c: e.coerce(vx, "float64", arg), t: "float64"}, retType, arg) + " }"
		}
	}
	fn := e.expr(arg)
	if fn.t == Dyn && paramTypes != nil {
		// A dynamic function value: called through rt.CallDynamic.
		f := e.fresh("f")
		var decls, vals []string
		for i, pt := range paramTypes {
			pn := fmt.Sprintf("_p%d", i)
			decls = append(decls, pn+" "+pt)
			vals = append(vals, e.coerce(expr{c: pn, t: pt}, Dyn, arg))
		}
		call := "rt.CallDynamic(" + f + commaList(strings.Join(vals, ", ")) + ")"
		body := call
		if retType != "" {
			body = "return " + e.coerce(expr{c: call, t: Dyn}, retType, arg)
		}
		return "func(" + f + " rt.Value) func(" + strings.Join(paramTypes, ", ") + ")" + retSuffix(retType) + " { return func(" + strings.Join(decls, ", ") + ")" + retSuffix(retType) + " { " + body + " } }(" + fn.c + ")"
	}
	if !hasPrefix(fn.t, "func(") {
		e.fail(arg, "callback that is not a function")
	}
	want := "func(" + strings.Join(paramTypes, ", ") + ")" + retSuffix(retType)
	if fn.t == want {
		return fn.c
	}
	sigs := e.c.GetSignaturesOfType(e.typeOf(arg), checker.SignatureKindCall)
	if len(sigs) == 0 {
		e.fail(arg, "callback signature")
	}
	sig := sigs[0]
	fnParams := sig.Parameters()
	var decls, callArgs []string
	for i, pt := range paramTypes {
		if i < len(fnParams) {
			p := e.fresh("p")
			decls = append(decls, p+" "+pt)
			ft := e.m.goType(e.c.GetTypeOfSymbol(fnParams[i]))
			if gps, _, ok := parseGoFuncSig(fn.t); ok {
				// The Go function's own parameter types, when known.
				if i < len(gps) && !strings.HasPrefix(gps[i], "...") {
					ft = gps[i]
				} else if len(gps) > 0 && strings.HasPrefix(gps[len(gps)-1], "...") && i >= len(gps)-1 {
					ft = strings.TrimPrefix(gps[len(gps)-1], "...")
				}
			}
			if ft == "" {
				ft = Dyn
			}
			callArgs = append(callArgs, e.coerce(expr{c: p, t: pt}, ft, arg))
		} else {
			decls = append(decls, "_ "+pt)
		}
	}
	if fnGoParams, _, ok := parseGoFuncSig(fn.t); ok {
		for i := len(callArgs); i < len(fnGoParams); i++ {
			if strings.HasPrefix(fnGoParams[i], "...") {
				break
			}
			callArgs = append(callArgs, zeroOf(fnGoParams[i]))
		}
	}
	fnRet := e.m.goType(e.c.GetReturnTypeOfSignature(sig))
	if _, gr, ok := parseGoFuncSig(fn.t); ok {
		fnRet = gr
	}
	call := fn.c + "(" + strings.Join(callArgs, ", ") + ")"
	if retType == "" {
		return "func(" + strings.Join(decls, ", ") + ") { " + call + " }"
	}
	res := e.coerce(expr{c: call, t: fnRet}, retType, arg)
	if retType == "bool" && fnRet != "bool" {
		res = e.truthy(expr{c: call, t: fnRet}, arg)
	}
	return "func(" + strings.Join(decls, ", ") + ") " + retType + " { return " + res + " }"
}

func (e *Emitter) newExpression(n *ast.Node) expr {
	ne := n.AsNewExpression()
	var args []*ast.Node
	if ne.Arguments != nil {
		args = ne.Arguments.Nodes
	}
	if ast.IsPropertyAccessExpression(ne.Expression) {
		if ast.IsIdentifier(ne.Expression.Expression()) {
			if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(ne.Expression.Expression())]; ok && (ref.isNamespace || ref.isDefault) {
				e.useAlias(ref.spec.Alias, ref.spec.Package)
				clsName := ne.Expression.Name().Text()
				goName := GoExportName(clsName)
				sig := e.c.GetResolvedSignature(n)
				goType := "*" + ref.spec.Alias + "." + goName
				if custom, ok := ref.spec.Types[clsName]; ok {
					if strings.HasPrefix(custom, "*") {
						goType = "*" + ref.spec.Alias + "." + custom[1:]
					} else {
						goType = ref.spec.Alias + "." + custom
					}
				}
				return expr{c: ref.spec.Alias + ".New" + goName + "(" + e.boundArguments(args, sig, n) + ")", t: goType}
			}
		}
		if id, lib := e.libIdentifier(ne.Expression.Expression()); lib && id == "Intl" && ne.Expression.Name().Text() == "Collator" {
			e.useAlias("rt_intl", "scriptgo/rt/intl")
			locale, options := "rt.Undefined", "rt.Undefined"
			if len(args) > 0 {
				locale = e.coerce(e.expr(args[0]), Dyn, args[0])
			}
			if len(args) > 1 {
				options = e.coerce(e.expr(args[1]), Dyn, args[1])
			}
			return expr{c: "rt_intl.NewCollator(" + locale + ", " + options + ")", t: Dyn}
		}
		if id, lib := e.libIdentifier(ne.Expression.Expression()); lib && id == "Intl" && ne.Expression.Name().Text() == "Segmenter" {
			locale := `""`
			if len(args) > 0 && !isUndefinedLiteral(args[0]) {
				locale = e.coerce(e.expr(args[0]), "string", args[0])
			}
			if len(args) > 1 {
				return expr{c: "rt.NewSegmenter(" + locale + ", " + e.expr(args[1]).c + ")", t: "*rt.Segmenter"}
			}
			return expr{c: "rt.NewSegmenter(" + locale + ")", t: "*rt.Segmenter"}
		}
		if cls := e.plan.className(e.c.GetSymbolAtLocation(ne.Expression.Name())); cls != "" {
			sig := e.c.GetResolvedSignature(n)
			t := e.goTypeOf(n)
			typeArgs := ""
			if i := strings.Index(t, "["); i >= 0 {
				typeArgs = t[i:]
			}
			return expr{c: "New" + cls + typeArgs + "(" + e.arguments(args, sig, n) + ")", t: t}
		}
	}
	if !ast.IsIdentifier(ne.Expression) {
		if x, ok := e.directThisCtor(ne.Expression, args); ok {
			return x
		}
		ctor := e.expr(ne.Expression)
		if ctor.t == Dyn {
			return e.emitDynConstruct(ctor.c, args, n)
		}
		if ast.IsPropertyAccessExpression(ne.Expression) {
			obj := e.expr(ne.Expression.Expression())
			return expr{c: "rt.CallMethod(" + obj.c + ", " + strconv.Quote(ne.Expression.Name().Text()) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
		}
		e.fail(n, "new of an expression")
	}
	if ref, ok := e.plan.boundSyms[e.c.GetSymbolAtLocation(ne.Expression)]; ok && !ref.isNamespace {
		e.useAlias(ref.spec.Alias, ref.spec.Package)
		goName := GoExportName(ref.exportName)
		sig := e.c.GetResolvedSignature(n)
		goType := "*" + ref.spec.Alias + "." + goName
		if custom, ok := ref.spec.Types[ref.exportName]; ok {
			if strings.HasPrefix(custom, "*") {
				goType = "*" + ref.spec.Alias + "." + custom[1:]
			} else {
				goType = ref.spec.Alias + "." + custom
			}
		}
		return expr{c: ref.spec.Alias + ".New" + goName + "(" + e.boundArguments(args, sig, n) + ")", t: goType}
	}
	name, lib := e.libIdentifier(ne.Expression)
	if lib {
		switch name {
		case "URL":
			e.useAlias("node_url", "scriptgo/rt/node/url")
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "node_url.NewURL(" + strings.Join(parts, ", ") + ")", t: "*node_url.URL"}
		case "URLSearchParams":
			e.useAlias("node_url", "scriptgo/rt/node/url")
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "node_url.NewURLSearchParams(" + strings.Join(parts, ", ") + ")", t: "*node_url.URLSearchParams"}
		case "Headers":
			e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
			if len(args) > 0 {
				return expr{c: "node_fetch.NewHeaders(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*node_fetch.Headers"}
			}
			return expr{c: "node_fetch.NewHeaders()", t: "*node_fetch.Headers"}
		case "Response":
			e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "node_fetch.NewResponse(" + strings.Join(parts, ", ") + ")", t: "*node_fetch.Response"}
		case "DOMException":
			msg, nm := "\"\"", ""
			if len(args) > 0 {
				msg = e.coerce(e.expr(args[0]), "string", args[0])
			}
			if len(args) > 1 {
				nm = ", " + e.coerce(e.expr(args[1]), "string", args[1])
			}
			return expr{c: "rt.NewDOMException(" + msg + nm + ")", t: "*rt.Error"}
		case "Request", "ReadableStream":
			e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "node_fetch.New" + name + "(" + strings.Join(parts, ", ") + ")", t: "*node_fetch." + name}
		case "FormData":
			e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
			return expr{c: "node_fetch.NewFormData()", t: "*node_fetch.FormData"}
		case "AggregateError":
			msg := ""
			if len(args) > 1 {
				msg = ", " + e.coerce(e.expr(args[1]), "string", args[1])
			}
			return expr{c: "rt.NewAggregateError(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + msg + ")", t: "*rt.Error"}
		case "Float32Array":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewFloat32Array(" + strings.Join(parts, ", ") + ")", t: "*rt.Float32Array"}
		case "Uint16Array":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewUint16Array(" + strings.Join(parts, ", ") + ")", t: "*rt.Uint16Array"}
		case "Blob":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewBlob(" + strings.Join(parts, ", ") + ")", t: "*rt.Blob"}
		case "WeakSet":
			t := e.goTypeOf(n)
			el := Dyn
			if hasPrefix(t, "*rt.WeakSet[") {
				el = t[len("*rt.WeakSet[") : len(t)-1]
			}
			return expr{c: "rt.NewWeakSet[" + el + "]()", t: "*rt.WeakSet[" + el + "]"}
		case "AbortController":
			return expr{c: "rt.NewAbortController()", t: "*rt.AbortController"}
		case "EventTarget":
			return expr{c: "rt.NewEventTargetObject()", t: Dyn}
		case "Event", "CustomEvent", "MessageEvent", "CloseEvent", "ErrorEvent":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewEvent(" + strings.Join(parts, ", ") + ")", t: Dyn}
		case "Uint8Array", "ArrayBuffer":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewUint8Array(" + strings.Join(parts, ", ") + ")", t: "*rt.Bytes"}
		case "SharedArrayBuffer":
			return expr{c: "rt.NewSharedArrayBuffer(" + e.coerce(e.expr(args[0]), "float64", args[0]) + ")", t: "*rt.SharedArrayBuffer"}
		case "Int32Array":
			return expr{c: "rt.NewInt32Array(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")", t: "*rt.Int32Array"}
		case "DataView":
			parts := []string{e.coerce(e.expr(args[0]), Dyn, args[0])}
			for _, a := range args[1:] {
				parts = append(parts, e.coerce(e.expr(a), "float64", a))
			}
			return expr{c: "rt.NewDataView(" + strings.Join(parts, ", ") + ")", t: "*rt.DataView"}
		case "Proxy":
			return expr{c: "rt.NewProxy(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ", " + e.coerce(e.expr(args[1]), Dyn, args[1]) + ")", t: Dyn}
		case "TextEncoder":
			return expr{c: "rt.NewTextEncoder()", t: "*rt.TextEncoder"}
		case "TextDecoder":
			if len(args) > 0 {
				return expr{c: "rt.NewTextDecoder(" + e.coerce(e.expr(args[0]), "string", args[0]) + ")", t: "*rt.TextDecoder"}
			}
			return expr{c: "rt.NewTextDecoder()", t: "*rt.TextDecoder"}
		case "Promise":
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Promise[") {
					t = ctx
				}
			}
			inner := Dyn
			if hasPrefix(t, "*rt.Promise[") {
				inner = t[len("*rt.Promise[") : len(t)-1]
			}
			exec := e.callback(args[0], []string{"func(...rt.Value)", "func(...rt.Value)"}, "")
			return expr{c: "rt.NewPromiseExecutor[" + inner + "](" + exec + ")", t: "*rt.Promise[" + inner + "]"}
		case "Error", "TypeError", "RangeError", "SyntaxError", "EvalError", "ReferenceError", "URIError":
			msg := `""`
			if len(args) > 0 {
				msg = e.coerce(e.expr(args[0]), "string", args[0])
			}
			extra := ""
			if len(args) > 1 {
				extra = ", " + e.coerce(e.expr(args[1]), Dyn, args[1])
			}
			fn := map[string]string{
				"Error": "rt.NewError", "TypeError": "rt.NewTypeError",
				"RangeError": "rt.NewRangeError", "SyntaxError": "rt.NewSyntaxError",
				"EvalError": "rt.NewEvalError", "ReferenceError": "rt.NewReferenceError",
				"URIError": "rt.NewURIError",
			}[name]
			return expr{c: fn + "(" + msg + extra + ")", t: "*rt.Error"}
		case "WeakMap":
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.WeakMap[") {
					t = ctx
				}
			}
			typeArgs := "rt.Value, rt.Value"
			if hasPrefix(t, "*rt.WeakMap[") {
				typeArgs = t[len("*rt.WeakMap[") : len(t)-1]
			}
			return expr{c: "rt.NewWeakMap[" + typeArgs + "]()", t: "*rt.WeakMap[" + typeArgs + "]"}
		case "FinalizationRegistry":
			t := e.goTypeOf(n)
			el := Dyn
			if hasPrefix(t, "*rt.FinalizationRegistry[") {
				el = t[len("*rt.FinalizationRegistry[") : len(t)-1]
			}
			return expr{c: "rt.NewFinalizationRegistry[" + el + "](" + e.callback(args[0], []string{el}, "") + ")", t: "*rt.FinalizationRegistry[" + el + "]"}
		case "Array":
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.Array[") {
					t = ctx
				}
			}
			el := Dyn
			if hasPrefix(t, "*rt.Array[") {
				el = t[len("*rt.Array[") : len(t)-1]
			}
			if len(args) == 0 {
				return expr{c: "rt.NewArray[" + el + "]()", t: "*rt.Array[" + el + "]"}
			}
			if len(args) == 1 && e.m.isNumber(e.typeOf(args[0])) {
				return expr{c: "rt.ArrayWithLen[" + el + "](" + e.coerce(e.expr(args[0]), "float64", args[0]) + ")", t: "*rt.Array[" + el + "]"}
			}
			var items []string
			for _, a := range args {
				items = append(items, e.coerce(e.expr(a), el, a))
			}
			return expr{c: e.newArrayCall(el, items), t: "*rt.Array[" + el + "]"}
		case "Date":
			var parts []string
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NewDate(" + strings.Join(parts, ", ") + ")", t: "*rt.Date"}
		case "WeakRef":
			t := e.goTypeOf(n)
			el := Dyn
			if hasPrefix(t, "*rt.WeakRef[") {
				el = t[len("*rt.WeakRef[") : len(t)-1]
			}
			return expr{c: "rt.NewWeakRef[" + el + "](" + e.coerce(e.expr(args[0]), el, args[0]) + ")", t: "*rt.WeakRef[" + el + "]"}
		case "RegExp":
			if len(args) == 0 || len(args) > 2 {
				e.fail(n, "new RegExp of this form")
			}
			var pat string
			if e.isRegExp(args[0]) {
				pat = e.expr(args[0]).c + ".Source"
			} else {
				pat = e.coerce(e.expr(args[0]), "string", args[0])
			}
			parts := []string{pat}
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
			if src.t == "string" && el == "string" {
				return expr{c: "rt.NewSetFromString(" + src.c + ")", t: t}
			}
			// (the fast paths when the source's elements are the set's: a
			// string array for a set of a string union widened to rt.Value
			// converts element by element)
			if src.t == "*rt.Iter["+el+"]" || src.t == "*rt.OrderedSet["+el+"]" {
				return expr{c: "rt.NewSet(" + src.c + ".Values()...)", t: t}
			}
			if hasPrefix(src.t, "*rt.Array[") {
				return expr{c: "rt.NewSet(" + e.coerce(src, "*rt.Array["+el+"]", args[0]) + ".ItemsOrNil()...)", t: t}
			}
			return expr{c: "rt.NewSet(rt.IterToSlice(" + src.c + ", " + dynConvFunc(e.coerce(expr{c: "_v", t: Dyn}, el, args[0]), el) + ")...)", t: t}
		case "Map":
			t := e.goTypeOf(n)
			if strings.Contains(t, Dyn) {
				if ctx := e.contextualGoType(n); hasPrefix(ctx, "*rt.OrderedMap[") {
					t = ctx
				}
			}
			if !hasPrefix(t, "*rt.OrderedMap[") {
				e.fail(n, "new Map of type "+t)
			}
			typeArgs := t[len("*rt.OrderedMap[") : len(t)-1]
			if len(args) == 0 {
				return expr{c: "rt.NewMap[" + typeArgs + "]()", t: t}
			}
			kType, vType, _ := strings.Cut(typeArgs, ", ")
			literalPairs := ast.IsArrayLiteralExpression(args[0])
			if literalPairs {
				for _, entry := range args[0].AsArrayLiteralExpression().Elements.Nodes {
					if !ast.IsArrayLiteralExpression(entry) || len(entry.AsArrayLiteralExpression().Elements.Nodes) != 2 {
						// (a spread of entries, an entry from a variable: the
						// general path below)
						literalPairs = false
					}
				}
			}
			if literalPairs {
				var b strings.Builder
				b.WriteString("rt.NewMap[" + typeArgs + "]()")
				for _, entry := range args[0].AsArrayLiteralExpression().Elements.Nodes {
					pair := entry.AsArrayLiteralExpression().Elements.Nodes
					b.WriteString(".Set(" + e.coerce(e.expr(pair[0]), kType, pair[0]) + ", " + e.coerce(e.expr(pair[1]), vType, pair[1]) + ")")
				}
				return expr{c: b.String(), t: t}
			}
			src := e.expr(args[0])
			if src.t == t {
				return expr{c: src.c + ".Clone()", t: t}
			}
			if hasPrefix(src.t, "*rt.Array[*rt.Array[") {
				el := src.t[len("*rt.Array[*rt.Array[") : len(src.t)-2]
				mVar, it := e.fresh("m"), e.fresh("e")
				return expr{c: "func() " + t + " { " + mVar + " := rt.NewMap[" + typeArgs + "](); for _, " + it + " := range " + src.c + ".ItemsOrNil() { " + mVar + ".Set(" + e.coerce(expr{c: it + ".At(0)", t: el}, kType, args[0]) + ", " + e.coerce(expr{c: it + ".At(1)", t: el}, vType, args[0]) + ") }; return " + mVar + " }()", t: t}
			}
			mVar, it := e.fresh("m"), e.fresh("e")
			return expr{c: "func() " + t + " { " + mVar + " := rt.NewMap[" + typeArgs + "](); for _, " + it + " := range rt.IterValues(" + src.c + ") { _p := rt.IterValues(" + it + "); if len(_p) >= 2 { " + mVar + ".Set(" + e.coerce(expr{c: "_p[0]", t: Dyn}, kType, args[0]) + ", " + e.coerce(expr{c: "_p[1]", t: Dyn}, vType, args[0]) + ") } }; return " + mVar + " }()", t: t}
		}
		e.fail(n, "new "+name)
	}
	clsSym := e.c.GetSymbolAtLocation(ne.Expression)
	cls := e.plan.className(clsSym)
	if cls == "" {
		if x, ok := e.directThisCtor(ne.Expression, args); ok {
			return x
		}
		ctor := e.expr(ne.Expression)
		if ctor.t == Dyn {
			return e.emitDynConstruct(ctor.c, args, n)
		}
		e.fail(n, "new of "+name)
	}
	sig := e.c.GetResolvedSignature(n)
	t := e.goTypeOf(n)
	typeArgs := ""
	if i := strings.Index(t, "["); i >= 0 {
		typeArgs = t[i:]
	}
	if clsDecl := e.plan.declarationOf(clsSym); clsDecl != nil && e.constructorOf(clsDecl) == nil && len(args) == 0 {
		return expr{c: "New" + cls + typeArgs + "()", t: t}
	}
	return expr{c: "New" + cls + typeArgs + "(" + e.arguments(args, sig, n) + ")", t: t}
}

// directThisCtor compiles `new Foo(args...)` directly when Foo is a top-level
// void `function Foo(this: Struct, ...)` constructor, avoiding an rt.ThisFunc
// closure allocation and rt.Construct/rt.AsStruct round-trip on every call.
func (e *Emitter) directThisCtor(callee *ast.Node, args []*ast.Node) (expr, bool) {
	for ast.IsParenthesizedExpression(callee) || ast.IsAsExpression(callee) || ast.IsTypeAssertion(callee) || ast.IsNonNullExpression(callee) || ast.IsSatisfiesExpression(callee) {
		callee = callee.Expression()
	}
	if !ast.IsIdentifier(callee) {
		return expr{}, false
	}
	s := e.c.GetSymbolAtLocation(callee)
	d := e.plan.declarationOf(s)
	if d == nil || !ast.IsFunctionDeclaration(d) {
		return expr{}, false
	}
	d = e.implOrDecl(d)
	if d.Body() == nil || len(d.TypeParameters()) > 0 {
		return expr{}, false
	}
	if _, isOpt := e.optParamFuncType(d); isOpt {
		return expr{}, false
	}
	name := e.plan.nameOf(d)
	if name == "" {
		return expr{}, false
	}
	params := d.Parameters()
	if len(params) == 0 || !ast.IsIdentifier(params[0].Name()) || params[0].Name().Text() != "this" {
		return expr{}, false
	}
	thisT := e.paramType(params[0])
	if !strings.HasPrefix(thisT, "*") || e.plan.structOf(thisT) == nil {
		return expr{}, false
	}
	if sig := e.c.GetSignatureFromDeclaration(d); sig != nil {
		if e.m.goType(e.c.GetReturnTypeOfSignature(sig)) != "" {
			return expr{}, false
		}
	}
	if len(args) > len(params)-1 {
		return expr{}, false
	}
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			return expr{}, false
		}
	}
	for i, p := range params[1:] {
		pd := p.AsParameterDeclaration()
		if pd.DotDotDotToken != nil || (i >= len(args) && pd.Initializer != nil) {
			return expr{}, false
		}
	}
	selfVar := e.fresh("self")
	callArgs := make([]string, 0, len(params))
	callArgs = append(callArgs, selfVar)
	for i, p := range params[1:] {
		t := e.paramType(p)
		if i < len(args) {
			callArgs = append(callArgs, e.coerce(e.expr(args[i]), t, args[i]))
		} else {
			callArgs = append(callArgs, zeroOf(t))
		}
	}
	if _, _, ok := e.pureThisCtor(d); ok {
		return expr{
			c: "xnew_" + name + "(" + strings.Join(callArgs[1:], ", ") + ")",
			t: thisT,
		}, true
	}
	call := name + "(" + strings.Join(callArgs, ", ") + ")"
	construct := call
	if b := d.Body(); b == nil || !ast.IsBlock(b) || len(b.AsBlock().Statements.Nodes) > 0 {
		construct = "rt.KeyFresh(" + selfVar + "); " + call + "; rt.KeyDone(" + selfVar + ")"
	}
	return expr{
		c: "func() " + thisT + " { " + selfVar + " := &" + thisT[1:] + "{}; " + construct + "; return " + selfVar + " }()",
		t: thisT,
	}, true
}

// emitDynConstruct emits rt.Construct0..4 with concrete argument and result
// types when constructing a dynamic value with <= 4 non-spread arguments,
// avoiding []rt.Value variadic slice allocations and argument boxing on *rt.CtorFunc
// and Go class constructor hits.
func (e *Emitter) emitDynConstruct(ctorCode string, args []*ast.Node, n *ast.Node) expr {
	if len(args) > 4 {
		return expr{c: "rt.Construct(" + ctorCode + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
	}
	for _, a := range args {
		if ast.IsSpreadElement(a) {
			return expr{c: "rt.Construct(" + ctorCode + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
		}
	}
	retT := Dyn
	if gt := e.goTypeOf(n); gt != "" && (e.plan.structOf(gt) != nil || isClassPointer(gt)) {
		retT = gt
	}
	typeArgs := make([]string, 0, len(args)+1)
	argCodes := make([]string, 0, len(args)+1)
	argCodes = append(argCodes, ctorCode)
	for _, a := range args {
		ax := e.expr(a)
		at := ax.t
		ac := ax.c
		if at == "" || at == "void" {
			at = Dyn
			ac = e.coerce(ax, Dyn, a)
		}
		typeArgs = append(typeArgs, at)
		argCodes = append(argCodes, ac)
	}
	typeArgs = append(typeArgs, retT)
	return expr{
		c: "rt.Construct" + strconv.Itoa(len(args)) + "[" + strings.Join(typeArgs, ", ") + "](" + strings.Join(argCodes, ", ") + ")",
		t: retT,
	}
}

func (e *Emitter) varOverrideArguments(args []*ast.Node, sig *checker.Signature, baseCount int, n *ast.Node) string {
	if sig == nil {
		e.fail(n, "unresolved call")
	}
	var out []string
	params := sig.Parameters()
	for i := 0; i < baseCount && i < len(params); i++ {
		param := params[i]
		decl := param.ValueDeclaration
		t := e.m.goType(e.c.GetTypeOfSymbol(param))
		if t == "" && decl != nil && ast.IsParameterDeclaration(decl) {
			t = e.paramType(decl)
		}
		if t == "" {
			t = Dyn
		}
		if i < len(args) {
			out = append(out, e.coerce(e.expr(args[i]), t, args[i]))
		} else {
			out = append(out, zeroOf(t))
		}
	}
	for i := baseCount; i < len(args); i++ {
		out = append(out, e.coerce(e.expr(args[i]), Dyn, args[i]))
	}
	return strings.Join(out, ", ")
}

// calleeIsFunctionDecl reports a call of a program function declaration
// (an overloaded one's type is not one Go func type, so the identifier reads
// as dynamic): it is called directly, through its implementation.
func (e *Emitter) calleeIsFunctionDecl(callee *ast.Node, target expr) bool {
	sym := e.c.GetSymbolAtLocation(callee)
	if sym == nil {
		return false
	}
	d := e.plan.declarationOf(sym)
	if d == nil || !ast.IsFunctionDeclaration(d) || d.Body() == nil {
		return false
	}
	if e.plan.nameOf(d) == target.c {
		return true
	}
	// A local overloaded function is called directly as its Go variable.
	return !e.topLevel[sym] && overloadImpl(sym) == d && target.c == e.localFuncName(d)
}

// overloadInstantiation: for a call of an overloaded Go generic function,
// the Go types of the implementation's parameters (by index) instantiated as
// the overload the call resolved to has them, so Go infers the call's type
// arguments; nil if the overload's parameter types do not instantiate the
// implementation's consistently (then the erased types are used).
func (e *Emitter) overloadInstantiation(resolved, impl *checker.Signature) map[int]string {
	out, _ := e.overloadBinding(resolved, impl)
	return out
}

// overloadBinding is overloadInstantiation with the type parameters' Go
// types it unified (bind), nil if inconsistent.
func (e *Emitter) overloadBinding(resolved, impl *checker.Signature) (map[int]string, map[string]string) {
	if impl.Declaration() == nil || !e.keepsGoGenerics(impl.Declaration()) {
		return nil, nil
	}
	tps := map[string]bool{}
	for _, tp := range impl.Declaration().TypeParameters() {
		tps[GoName(tp.Name().Text())] = true
	}
	bind := map[string]string{}
	generics := map[int]string{}
	insts := map[int]string{}
	rps := resolved.Parameters()
	// The call's parameter types, as the caller sees them.
	callTypes := map[int]string{}
	for i, rp := range rps {
		callTypes[i] = e.m.goType(e.c.GetTypeOfSymbol(rp))
	}
	// The implementation's parameter types as its Go function declares them.
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(impl.Declaration())
	defer func() { pop(); e.m.eraseTypeParams = savedErase }()
	for i, param := range impl.Parameters() {
		decl := param.ValueDeclaration
		if i >= len(rps) || decl == nil || !ast.IsParameterDeclaration(decl) {
			break
		}
		pd := decl.AsParameterDeclaration()
		rd := rps[i].ValueDeclaration
		if pd.DotDotDotToken != nil || pd.Initializer != nil || rd == nil || !ast.IsParameterDeclaration(rd) || rd.AsParameterDeclaration().DotDotDotToken != nil {
			break
		}
		generic := e.paramType(decl)
		if !mentionsAny(generic, tps) {
			continue
		}
		it := callTypes[i]
		if it == "" || !unifyGoTypes(generic, it, tps, bind) {
			// Not consistently instantiable: the caller's types as before.
			return nil, nil
		}
		generics[i], insts[i] = generic, it
	}
	// Each parameter as Go instantiates it: the generic type with the
	// bindings (rt.Value where the Go type erases what the call's type has).
	out := map[int]string{}
	for i, g := range generics {
		if st, ok := substGoTypeParams(g, impl.Declaration(), bind); ok {
			out[i] = st
		} else {
			out[i] = insts[i]
		}
	}
	return out, bind
}

// mentionsAny reports whether Go type t names one of the type parameters.
func mentionsAny(t string, tps map[string]bool) bool {
	for _, tok := range goTypeTokens(t) {
		if tps[tok] {
			return true
		}
	}
	return false
}

// substGoTypeParams replaces fn's type parameters in Go type t by their
// bindings; ok is false if one it mentions is unbound.
func substGoTypeParams(t string, fn *ast.Node, bind map[string]string) (string, bool) {
	tps := map[string]bool{}
	for _, tp := range fn.TypeParameters() {
		tps[GoName(tp.Name().Text())] = true
	}
	var b strings.Builder
	for _, tok := range goTypeTokens(t) {
		if tps[tok] {
			v, ok := bind[tok]
			if !ok {
				return "", false
			}
			tok = v
		}
		b.WriteString(tok)
	}
	return b.String(), true
}

// genericParamInst is the Go type of parameter decl of a Go generic function
// as the call's signature parameter rp instantiates it, if that unifies with
// the parameter's generic Go type.
func (e *Emitter) genericParamInst(decl *ast.Node, rp *ast.Symbol) (string, bool) {
	fn := decl.Parent
	if rp == nil || fn == nil || !e.keepsGoGenerics(fn) {
		return "", false
	}
	tps := map[string]bool{}
	for _, tp := range fn.TypeParameters() {
		tps[GoName(tp.Name().Text())] = true
	}
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(fn)
	generic := e.paramType(decl)
	pop()
	e.m.eraseTypeParams = savedErase
	if !mentionsAny(generic, tps) {
		return "", false
	}
	it := e.m.goType(e.c.RemoveMissingOrUndefinedType(e.c.GetTypeOfSymbol(rp)))
	if it == "" || !unifyGoTypes(generic, it, tps, map[string]string{}) {
		return "", false
	}
	return it, true
}

// goGenericParamFixed is the Go type of parameter decl of a Go generic
// function when it names none of the function's type parameters.
func (e *Emitter) goGenericParamFixed(decl *ast.Node) (string, bool) {
	fn := decl.Parent
	if fn == nil || !ast.IsFunctionDeclaration(fn) || len(fn.TypeParameters()) == 0 || !e.keepsGoGenerics(fn) {
		return "", false
	}
	tps := map[string]bool{}
	for _, tp := range fn.TypeParameters() {
		tps[GoName(tp.Name().Text())] = true
	}
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(fn)
	generic := e.paramType(decl)
	pop()
	e.m.eraseTypeParams = savedErase
	if generic == "" || mentionsAny(generic, tps) {
		return "", false
	}
	return generic, true
}

// explicitTypeArgs is "[A, B]" for a call of a Go generic function when Go
// could not infer every type parameter from the arguments given (one is only
// in an omitted or undefined argument, or there are none): those the given
// arguments bind, the call's explicit type arguments, else rt.Value. "" when
// Go infers them.
func (e *Emitter) explicitTypeArgs(resolved *checker.Signature, args []*ast.Node, n *ast.Node) string {
	if resolved == nil || resolved.Declaration() == nil {
		return ""
	}
	fn := e.implOrDecl(resolved.Declaration())
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil || !e.keepsGoGenerics(fn) {
		return ""
	}
	impl := e.c.GetSignatureFromDeclaration(fn)
	if impl == nil {
		return ""
	}
	tpNodes := fn.TypeParameters()
	if _, ab := e.arrayArgBind(impl, args, n); ab != nil {
		// The array arguments bind the type parameters (arrayArgBinding):
		// the other arguments are converted to that instantiation, which
		// Go does not infer from them.
		var out []string
		for _, tp := range tpNodes {
			v := ab[GoName(tp.Name().Text())]
			if v == "" {
				v = Dyn
			}
			out = append(out, v)
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	tps := map[string]bool{}
	for _, tp := range tpNodes {
		tps[GoName(tp.Name().Text())] = true
	}
	rps := resolved.Parameters()
	callTypes := map[int]string{}
	for i, rp := range rps {
		callTypes[i] = e.m.goType(e.c.GetTypeOfSymbol(rp))
	}
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(fn)
	bind := map[string]string{}
	inferFails := false
	// (an overload's instantiation is not the implementation's: the call
	// converts to the implementation's own, see overloadInstantiation)
	noOverload := resolved.Declaration() == fn
	for i, param := range impl.Parameters() {
		decl := param.ValueDeclaration
		if i >= len(args) || i >= len(rps) || decl == nil || !ast.IsParameterDeclaration(decl) {
			break
		}
		if ast.IsSpreadElement(args[i]) || decl.AsParameterDeclaration().DotDotDotToken != nil {
			// (a rest parameter's arguments bind what they bind)
			pop()
			e.m.eraseTypeParams = savedErase
			return ""
		}
		if isUndefinedLiteral(args[i]) || args[i].Kind == ast.KindNullKeyword {
			continue
		}
		generic := e.paramType(decl)
		if !mentionsAny(generic, tps) {
			continue
		}
		trial := map[string]string{}
		for k, v := range bind {
			trial[k] = v
		}
		if it := callTypes[i]; it != "" && unifyGoTypes(generic, it, tps, trial) {
			bind = trial
			if at := e.m.goType(e.typeOf(args[i])); noOverload && at != it && at != "" && isTypeParamName(generic, tps) {
				// The argument converts to the instantiation's type
				// (*Cell to rt.Value), which Go does not infer from it.
				inferFails = true
			}
		} else {
			// Go infers from this argument as it can.
			for tp := range tps {
				if containsGoIdent(generic, tp) {
					if _, ok := bind[tp]; !ok {
						bind[tp] = ""
					}
				}
			}
		}
	}
	pop()
	e.m.eraseTypeParams = savedErase
	missing := false
	for tp := range tps {
		if _, ok := bind[tp]; !ok {
			missing = true
		}
	}
	if !missing && !inferFails {
		return ""
	}
	var explicit []*ast.Node
	if n != nil && ast.IsCallExpression(n) && n.AsCallExpression().TypeArguments != nil {
		explicit = n.AsCallExpression().TypeArguments.Nodes
	}
	var out []string
	for i, tp := range tpNodes {
		name := GoName(tp.Name().Text())
		v := bind[name]
		if v == "" && i < len(explicit) {
			v = e.m.goType(e.c.GetTypeFromTypeNode(explicit[i]))
		}
		if v == "" {
			v = Dyn
		}
		out = append(out, v)
	}
	return "[" + strings.Join(out, ", ") + "]"
}

// isTypeParamName reports a Go parameter type that is one of the type
// parameters tps itself (T, not *rt.Array[T]).
func isTypeParamName(t string, tps map[string]bool) bool {
	return tps[t]
}

// arrayArgBinding instantiates a Go generic callee from its array arguments
// first: f<V>(map: V[][], value: V) called with an Identifier[][] and a
// wider value has V = ModuleExportName in TypeScript, but passing the array
// as [][]Value would copy it, losing f's writes. So V follows the array's
// element type, and the other arguments are converted to it. Nil when no
// array argument binds a type parameter.
//
// Only where the call's other Go types do not depend on the instantiation:
// every parameter given (an omitted one is typed with TypeScript's), and a
// result that names no type parameter or is unused.
func (e *Emitter) arrayArgBinding(sig *checker.Signature, args []*ast.Node, call *ast.Node) map[int]string {
	out, _ := e.arrayArgBind(sig, args, call)
	return out
}

// arrayArgBind is arrayArgBinding with the type parameter binding it uses.
func (e *Emitter) arrayArgBind(sig *checker.Signature, args []*ast.Node, call *ast.Node) (map[int]string, map[string]string) {
	fn := sig.Declaration()
	if fn == nil || !ast.IsFunctionDeclaration(fn) || len(fn.TypeParameters()) == 0 || !e.keepsGoGenerics(fn) {
		return nil, nil
	}
	if sym := fn.Symbol(); sym != nil && len(sym.Declarations) > 1 {
		// An overloaded function: the call's overload types its arguments,
		// not the implementation's parameters (overloadInstantiation).
		return nil, nil
	}
	for _, p := range sig.Parameters()[min(len(args), len(sig.Parameters())):] {
		// An omitted argument is fine only for an optional parameter.
		d := p.ValueDeclaration
		if d == nil || !ast.IsParameterDeclaration(d) {
			return nil, nil
		}
		pd := d.AsParameterDeclaration()
		if pd.QuestionToken == nil && pd.Initializer == nil && pd.DotDotDotToken == nil {
			return nil, nil
		}
	}
	tps := map[string]bool{}
	for _, tp := range fn.TypeParameters() {
		tps[GoName(tp.Name().Text())] = true
	}
	params := sig.Parameters()
	generic := make([]string, len(params))
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(fn)
	ret := e.m.goType(e.c.GetReturnTypeOfSignature(e.c.GetSignatureFromDeclaration(fn)))
	resultUsed := call == nil || call.Parent == nil || !ast.IsExpressionStatement(call.Parent)
	if resultUsed && mentionsAny(ret, tps) {
		pop()
		e.m.eraseTypeParams = savedErase
		return nil, nil
	}
	for i, p := range params {
		if d := p.ValueDeclaration; d != nil && ast.IsParameterDeclaration(d) && d.AsParameterDeclaration().DotDotDotToken == nil {
			generic[i] = e.paramType(d)
		}
	}
	pop()
	e.m.eraseTypeParams = savedErase
	for i := len(args); i < len(params); i++ {
		hasDefault := false
		if d := params[i].ValueDeclaration; d != nil && ast.IsParameterDeclaration(d) {
			hasDefault = d.AsParameterDeclaration().Initializer != nil
		}
		if mentionsAny(generic[i], tps) && (hasDefault || generic[i] == "" || hasPrefix(generic[i], "rt.Opt[") || tps[generic[i]]) {
			// An omitted argument's zero (rt.None[...]) is written for the
			// resolved instantiation, not this one; nil fits any.
			return nil, nil
		}
	}
	bind := map[string]string{}
	for i := range params {
		if i >= len(args) || ast.IsSpreadElement(args[i]) || !hasPrefix(generic[i], "*rt.Array[") || !mentionsAny(generic[i], tps) {
			continue
		}
		if a := ast.SkipParentheses(args[i]); !ast.IsIdentifier(a) && !ast.IsPropertyAccessExpression(a) && !ast.IsElementAccessExpression(a) {
			continue // a new array (a literal, a call's result): nothing shares it
		}
		at := e.m.goType(e.typeOf(args[i]))
		if !hasPrefix(at, "*rt.Array[") {
			continue
		}
		b := map[string]string{}
		for k, v := range bind {
			b[k] = v
		}
		if unifyGoTypes(generic[i], at, tps, b) {
			bind = b
		}
	}
	if len(bind) == 0 {
		return nil, nil
	}
	out := map[int]string{}
	for i, g := range generic {
		if g == "" || !mentionsAny(g, tps) {
			continue
		}
		t, ok := substGoTypeParams(g, fn, bind)
		if !ok {
			return nil, nil // a type parameter the arrays do not bind
		}
		out[i] = t
	}
	return out, bind
}
