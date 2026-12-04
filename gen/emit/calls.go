package emit

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/jsnum"
	"github.com/microsoft/typescript-go/internal/scanner"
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
			e.useAlias(spec.Alias, spec.Package)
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
	if ce.QuestionDotToken != nil && !e.plainRoot[n] {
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
			if m := callee.Expression(); ast.IsPropertyAccessExpression(m) && ast.IsPropertyAccessExpression(m.Expression()) && m.Expression().Name().Text() == "prototype" && !e.hasProtoTable(m.Expression().Expression()) {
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
		if e.inChain[n] || ast.IsOptionalChain(n) {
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
	if _, preset := e.preset[callee]; !preset && ast.IsPropertyAccessExpression(callee) {
		if callee.AsPropertyAccessExpression().QuestionDotToken != nil && !e.plainRoot[callee] {
			e.fail(callee, "optional chaining")
		}
		if fn, ok := e.namespaceMember(callee); ok {
			sig := e.c.GetResolvedSignature(n)
			return expr{c: fn.c + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, fn.t)}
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
		if hasPrefix(obj.t, "*rt.AsyncGenerator[") {
			el := obj.t[len("*rt.AsyncGenerator[") : len(obj.t)-1]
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
		if obj.t == Dyn {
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
		if target.t == Dyn {
			return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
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
		if sym := e.c.GetSymbolAtLocation(callee); sym != nil {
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
				return expr{c: target.c + "(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
			}
		}
		if d := e.implOrDecl(sig.Declaration()); isFnDecl && d != nil && len(d.TypeParameters()) > 0 && !e.keepsGoGenerics(d) {
			return expr{c: target.c + "(" + e.typedArguments(args, e.erasedSignature(d).types, sig, n) + ")", t: retType(sig, target.t)}
		}
		return expr{c: target.c + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, target.t)}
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
		if sym := e.c.GetSymbolAtLocation(callee); sym != nil {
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
				return expr{c: target.c + "(" + e.typedArguments(args, fParams, sig, n) + ")", t: fRet}
			}
		}
		return expr{c: target.c + "(" + e.arguments(args, sig, n) + ")", t: retType(sig, target.t)}
	}
	if target.t == Dyn {
		return expr{c: "rt.CallDynamic(" + target.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
	}
	e.fail(n, "call of "+callee.Kind.String())
	return expr{}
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
			out = append(out, e.coerce(e.expr(args[i]), pt, args[i]))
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
	if impl := e.implementationOf(sig.Declaration()); impl != nil {
		if isig := e.c.GetSignatureFromDeclaration(impl); isig != nil {
			sig = isig
		}
	}
	var out []string
	params := sig.Parameters()
	for i, param := range params {
		decl := param.ValueDeclaration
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
			out = append(out, e.coerce(e.expr(args[i]), t, args[i]))
			continue
		}
		pd := decl.AsParameterDeclaration()
		t := e.m.goType(e.c.GetTypeOfSymbol(param))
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
		if pd.Initializer != nil && !e.callerSafe(pd.Initializer) {
			// The callee takes rt.Opt of its declared parameter type (unless already rt.Opt).
			t = e.paramType(decl)
		}
		if i < len(args) && !(pd.Initializer != nil && isUndefinedLiteral(args[i])) {
			if pd.Initializer != nil && !e.callerSafe(pd.Initializer) {
				optT := "rt.Opt[" + t + "]"
				if _, alreadyOpt := isOptType(t); alreadyOpt {
					optT = t
				}
				out = append(out, e.coerce(e.expr(args[i]), optT, args[i]))
			} else {
				out = append(out, e.coerce(e.expr(args[i]), t, args[i]))
			}
			continue
		}
		switch {
		case pd.Initializer != nil:
			if !e.callerSafe(pd.Initializer) {
				if _, alreadyOpt := isOptType(t); alreadyOpt {
					out = append(out, t+"{}")
				} else {
					out = append(out, "rt.None["+t+"]()")
				}
			} else {
				out = append(out, e.coerce(e.expr(pd.Initializer), t, pd.Initializer))
			}
		case pd.QuestionToken != nil:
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
			return src.c + ".Items"
		case el == Dyn && hasPrefix(src.t, "*rt.Array["):
			return "rt.ToValues(" + src.c + ".Items)"
		case src.t == "*rt.OrderedSet["+el+"]":
			return src.c + ".Values()"
		case el == Dyn && hasPrefix(src.t, "*rt.OrderedSet["):
			return "rt.ToValues(" + src.c + ".Values())"
		case src.t == Dyn || hasPrefix(src.t, "*rt.Array[") || hasPrefix(src.t, "*rt.Iter[") || hasPrefix(src.t, "*rt.OrderedMap[") || src.t == "*rt.Bytes":
			if el == Dyn {
				return "rt.IterValues(" + src.c + ")"
			}
			return "rt.IterToSlice[" + el + "](" + src.c + ", func(_v rt.Value) " + el + " { return " + e.coerce(expr{c: "_v", t: Dyn}, el, a) + " })"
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
	return "rt.Concat[" + el + "](" + strings.Join(parts, ", ") + ").Items..."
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
		return expr{c: e.truthy(a(0), args[0]), t: "bool"}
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
			return expr{c: "rt.ArrayFromLen[" + el + "](" + e.coerce(a(0), "float64", args[0]) + ", nil)", t: "*rt.Array[" + el + "]"}
		}
		var items []string
		for _, arg := range args {
			items = append(items, e.coerce(e.expr(arg), el, arg))
		}
		return expr{c: "rt.NewArray[" + el + "](" + strings.Join(items, ", ") + ")", t: "*rt.Array[" + el + "]"}
	case "require":
		e.useAlias("node_module", "scriptgo/rt/node/module")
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
			unary := map[string]string{"floor": "math.Floor", "ceil": "math.Ceil", "abs": "math.Abs", "sqrt": "math.Sqrt",
				"trunc": "math.Trunc", "log": "math.Log", "exp": "math.Exp", "sin": "math.Sin", "cos": "math.Cos",
				"log2": "math.Log2", "log10": "math.Log10", "cbrt": "math.Cbrt"}
			switch {
			case unary[method] != "":
				e.use("math")
				return expr{c: unary[method] + "(" + numArg(0) + ")", t: "float64"}, true
			case method == "round":
				return expr{c: "rt.MathRound(" + numArg(0) + ")", t: "float64"}, true
			case method == "sign":
				return expr{c: "rt.MathSign(" + numArg(0) + ")", t: "float64"}, true
			case method == "random":
				return expr{c: "rt.MathRandom()", t: "float64"}, true
			case method == "pow":
				e.use("math")
				return expr{c: "math.Pow(" + numArg(0) + ", " + numArg(1) + ")", t: "float64"}, true
			case method == "atan2":
				e.use("math")
				return expr{c: "math.Atan2(" + numArg(0) + ", " + numArg(1) + ")", t: "float64"}, true
			case method == "max" || method == "min":
				f := map[string]string{"max": "rt.MathMax", "min": "rt.MathMin"}[method]
				return expr{c: f + "(" + e.variadicArgs(args, "float64", n) + ")", t: "float64"}, true
			case method == "hypot":
				return expr{c: "rt.MathHypot(" + e.variadicArgs(args, "float64", n) + ")", t: "float64"}, true
			case method == "imul":
				return expr{c: "rt.MathImul(" + numArg(0) + ", " + numArg(1) + ")", t: "float64"}, true
			}
			e.fail(n, "Math."+method)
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
				return expr{c: "rt.IsInteger(" + numArg(0) + ")", t: "bool"}, true
			case "isFinite":
				return expr{c: "rt.IsFinite(" + numArg(0) + ")", t: "bool"}, true
			case "isNaN":
				e.use("math")
				return expr{c: "math.IsNaN(" + numArg(0) + ")", t: "bool"}, true
			case "isSafeInteger":
				return expr{c: "rt.IsSafeInteger(" + numArg(0) + ")", t: "bool"}, true
			case "parseInt":
				radix := "0"
				if len(args) > 1 {
					radix = numArg(1)
				}
				return expr{c: "rt.ParseInt(" + strArg(0) + ", " + radix + ")", t: "float64"}, true
			case "parseFloat":
				return expr{c: "rt.ParseFloat(" + strArg(0) + ")", t: "float64"}, true
			}
			e.fail(n, "Number."+method)
		case "String":
			switch method {
			case "fromCharCode":
				return expr{c: "rt.StrFromCharCode(" + e.variadicArgs(args, "float64", n) + ")", t: "string"}, true
			case "fromCodePoint":
				return expr{c: "rt.StrFromCodePoint(" + e.variadicArgs(args, "float64", n) + ")", t: "string"}, true
			}
			e.fail(n, "String."+method)
		case "Array":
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
					base = expr{c: "rt.NewArray[" + el + "](" + src.c + ".Values()...)", t: "*rt.Array[" + el + "]"}
				case hasPrefix(src.t, "*rt.Generator["):
					el := src.t[len("*rt.Generator[") : len(src.t)-1]
					base = expr{c: src.c + ".ToArray()", t: "*rt.Array[" + el + "]"}
				case hasPrefix(src.t, "*rt.Iter["):
					el := src.t[len("*rt.Iter[") : len(src.t)-1]
					base = expr{c: "rt.NewArray[" + el + "](" + src.c + ".Values()...)", t: "*rt.Array[" + el + "]"}
				case src.t == "*rt.Segments":
					base = expr{c: "rt.NewArray[*rt.SegmentData](" + src.c + ".Items...)", t: "*rt.Array[*rt.SegmentData]"}
				case src.t == "*rt.Bytes":
					base = expr{c: "rt.NewArray[float64](rt.IterToSlice[float64](" + src.c + ", rt.ToNumber)...)", t: "*rt.Array[float64]"}
				case hasPrefix(src.t, "*rt.OrderedMap["):
					base = expr{c: "rt.NewArray[*rt.Array[rt.Value]](" + src.c + ".EntriesIter().Values()...)", t: "*rt.Array[*rt.Array[rt.Value]]"}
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
						base = expr{c: "rt.NewArray[rt.Value](rt.IterValues(" + src.c + ")...)", t: "*rt.Array[rt.Value]"}
					} else {
						base = expr{c: "rt.NewArray[" + el + "](rt.IterToSlice[" + el + "](" + src.c + ", func(_v rt.Value) " + el + " { return " + e.coerce(expr{c: "_v", t: Dyn}, el, args[0]) + " })...)", t: "*rt.Array[" + el + "]"}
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
							return expr{c: "rt.ArrayFromLen[" + outEl + "](" + lenExpr + ", " + e.callback(args[1], []string{Dyn, "float64"}, outEl) + ")", t: "*rt.Array[" + outEl + "]"}, true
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
					return expr{c: "rt.Map[" + inEl + ", " + outEl + "](" + base.c + ", " + e.callback(args[1], []string{inEl, "float64"}, outEl) + ")", t: res}, true
				}
				return base, true
			}
			e.fail(n, "Array."+method)
		case "Symbol":
			if method == "for" && len(args) == 1 {
				return expr{c: "rt.SymbolFor(" + strArg(0) + ")", t: Dyn}, true
			}
			e.fail(n, "Symbol."+method)
		case "Promise":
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
				return expr{c: "rt.PromiseResolve[" + inner + "](" + e.coerce(v, inner, args[0]) + ")", t: "*rt.Promise[" + inner + "]"}, true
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
		case "Date":
			switch method {
			case "now":
				return expr{c: "rt.DateNow()", t: "float64"}, true
			case "parse":
				return expr{c: "rt.DateParse(" + strArg(0) + ")", t: "float64"}, true
			}
			if method == "UTC" {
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
				return expr{c: "rt.AbortSignalTimeout(" + numArg(0) + ")", t: "*rt.AbortSignal"}, true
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
				return expr{c: "rt.AtomicsStore(" + e.coerce(e.expr(args[0]), "*rt.Int32Array", args[0]) + ", " + numArg(1) + ", " + numArg(2) + ")", t: "float64"}, true
			case "load":
				return expr{c: "rt.AtomicsLoad(" + e.coerce(e.expr(args[0]), "*rt.Int32Array", args[0]) + ", " + numArg(1) + ")", t: "float64"}, true
			}
		case "JSON":
			switch method {
			case "parse":
				return expr{c: "rt.JSONParse(" + strArg(0) + ")", t: Dyn}, true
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
			switch method {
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
		}
	}
	if object.Kind == ast.KindSuperKeyword {
		return expr{}, false
	}
	objType := e.objectType(object)
	if e.m.isString(objType) || e.m.goType(objType) == "string" || e.m.goType(objType) == "rt.Opt[string]" {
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
		case "trimStart", "trimLeft":
			return call("rt.StrTrimStart", "string")
		case "trimEnd", "trimRight":
			return call("rt.StrTrimEnd", "string")
		case "includes":
			if len(args) > 1 {
				return expr{c: "rt.StrIndexOf(" + s + ", " + strArg(0) + ", " + numArg(1) + ") >= 0", t: "bool"}, true
			}
			e.use("strings")
			return call("strings.Contains", "bool", strArg(0))
		case "startsWith":
			if len(args) > 1 {
				e.use("strings")
				return expr{c: "strings.HasPrefix(rt.StrSlice(" + s + ", " + numArg(1) + "), " + strArg(0) + ")", t: "bool"}, true
			}
			e.use("strings")
			return call("strings.HasPrefix", "bool", strArg(0))
		case "endsWith":
			if len(args) > 1 {
				e.use("strings")
				return expr{c: "strings.HasSuffix(rt.StrSlice(" + s + ", 0, " + numArg(1) + "), " + strArg(0) + ")", t: "bool"}, true
			}
			e.use("strings")
			return call("strings.HasSuffix", "bool", strArg(0))
		case "indexOf":
			return call("rt.StrIndexOf", "float64", append([]string{strArg(0)}, numArgs(1)...)...)
		case "lastIndexOf":
			return call("rt.StrLastIndexOf", "float64", append([]string{strArg(0)}, numArgs(1)...)...)
		case "slice":
			return call("rt.StrSlice", "string", numArgs(0)...)
		case "substring":
			return call("rt.StrSubstring", "string", numArgs(0)...)
		case "charAt":
			return call("rt.StrCharAt", "string", numArg(0))
		case "charCodeAt":
			return call("rt.StrCharCodeAt", "float64", numArg(0))
		case "codePointAt":
			return call("rt.StrCodePointAt", Dyn, numArg(0))
		case "isWellFormed":
			return call("rt.StrIsWellFormed", "bool")
		case "localeCompare":
			return call("rt.StrLocaleCompare", "float64", strArg(0))
		case "repeat":
			return call("rt.StrRepeat", "string", numArg(0))
		case "padStart", "padEnd":
			extra := []string{numArg(0)}
			if len(args) > 1 {
				extra = append(extra, strArg(1))
			}
			return call(map[string]string{"padStart": "rt.StrPadStart", "padEnd": "rt.StrPadEnd"}[method], "string", extra...)
		case "normalize":
			if len(args) > 0 {
				return call("rt.StrNormalize", "string", strArg(0))
			}
			return call("rt.StrNormalize", "string")
		case "split":
			if len(args) == 0 {
				return expr{c: "rt.NewArray[string](" + s + ")", t: "*rt.Array[string]"}, true
			}
			if e.isRegExp(args[0]) {
				if len(args) > 1 {
					return call("rt.StrSplitReLimit", "*rt.Array[string]", e.expr(args[0]).c, numArg(1))
				}
				return call("rt.StrSplitRe", "*rt.Array[string]", e.expr(args[0]).c)
			}
			if e.m.isString(e.typeOf(args[0])) {
				return call("rt.StrSplit", "*rt.Array[string]", append([]string{strArg(0)}, numArgs(1)...)...)
			}
			return call("rt.StrSplitAny", "*rt.Array[string]", append([]string{e.coerce(e.expr(args[0]), Dyn, args[0])}, numArgs(1)...)...)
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
					return call("rt.StrReplaceRe", "string", re, strArg(1))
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
				return call("rt.StrReplaceFunc", "string", strArg(0), e.replacer(args[1]), all)
			}
			if len(args) != 2 || !(e.m.isString(e.typeOf(args[0])) || e.m.goType(e.typeOf(args[0])) == "string") ||
				!(e.m.isString(e.typeOf(args[1])) || e.m.goType(e.typeOf(args[1])) == "string") {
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
	if el, isAsync := e.m.generatorElement(objType); el != nil && method == "next" {
		inner := e.m.goType(el)
		if inner == "" {
			inner = Dyn
		}
		if isAsync {
			return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Next()", t: "*rt.Promise[*rt.GenResult[" + inner + "]]"}, true
		}
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Next()", t: "*rt.GenResult[" + inner + "]"}, true
	}
	if e.m.goType(objType) == "*node_fetch.Response" {
		r := e.exprAs(object, e.m.goType(objType))
		switch method {
		case "text":
			return expr{c: r + ".Text()", t: "*rt.Promise[string]"}, true
		case "json":
			return expr{c: r + ".Json()", t: "*rt.Promise[rt.Value]"}, true
		case "bytes":
			return expr{c: r + ".Bytes()", t: "*rt.Promise[*rt.Bytes]"}, true
		}
	}
	if e.m.goType(objType) == "*node_fetch.Headers" {
		h := e.exprAs(object, e.m.goType(objType))
		switch method {
		case "get":
			return expr{c: h + ".Get(" + strArg(0) + ")", t: Dyn}, true
		case "has":
			return expr{c: h + ".Has(" + strArg(0) + ")", t: "bool"}, true
		case "set":
			return expr{c: h + ".Set(" + strArg(0) + ", " + strArg(1) + ")"}, true
		case "append":
			return expr{c: h + ".Append(" + strArg(0) + ", " + strArg(1) + ")"}, true
		case "delete":
			return expr{c: h + ".Delete(" + strArg(0) + ")"}, true
		case "entries":
			return expr{c: h + ".Entries()", t: "*rt.Iter[*rt.Array[string]]"}, true
		}
	}
	if e.m.goType(objType) == "*rt.Bytes" {
		bObj := e.expr(object)
		if bObj.t == Dyn {
			return expr{c: "rt.CallMethod(" + bObj.c + ", " + strconv.Quote(method) + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}, true
		}
		b := bObj.c
		switch method {
		case "toString":
			if len(args) > 0 {
				return expr{c: b + ".ToString(" + strArg(0) + ")", t: "string"}, true
			}
			return expr{c: b + ".ToString()", t: "string"}, true
		case "subarray":
			return expr{c: b + ".Subarray(" + strings.Join(numArgs(0), ", ") + ")", t: "*rt.Bytes"}, true
		case "slice":
			return expr{c: b + ".Slice(" + strings.Join(numArgs(0), ", ") + ")", t: "*rt.Bytes"}, true
		case "equals":
			return expr{c: b + ".Equals(" + e.coerce(e.expr(args[0]), "*rt.Bytes", args[0]) + ")", t: "bool"}, true
		case "readUInt8", "readUint8":
			return expr{c: b + ".ReadUInt8(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readUInt16BE", "readUint16BE":
			return expr{c: b + ".ReadUInt16BE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readUInt16LE", "readUint16LE":
			return expr{c: b + ".ReadUInt16LE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readUInt32BE", "readUint32BE":
			return expr{c: b + ".ReadUInt32BE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readUInt32LE", "readUint32LE":
			return expr{c: b + ".ReadUInt32LE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readBigUInt64LE", "readBigUint64LE", "readBigUInt64BE", "readBigUint64BE", "readBigInt64LE", "readBigInt64BE":
			goM := "Read" + strings.ReplaceAll(strings.TrimPrefix(method, "read"), "Uint", "UInt")
			return expr{c: b + "." + goM + "(" + strings.Join(numArgs(0), ", ") + ")", t: "*rt.BigInt"}, true
		case "writeBigUInt64LE", "writeBigUint64LE", "writeBigUInt64BE", "writeBigUint64BE", "writeBigInt64LE", "writeBigInt64BE":
			goM := "Write" + strings.ReplaceAll(strings.TrimPrefix(method, "write"), "Uint", "UInt")
			rest := numArgs(1)
			return expr{c: b + "." + goM + "(" + strings.Join(append([]string{e.coerce(e.expr(args[0]), "*rt.BigInt", args[0])}, rest...), ", ") + ")", t: "float64"}, true
		case "writeUInt8", "writeUint8":
			return expr{c: b + ".WriteUInt8(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "writeUInt16LE", "writeUint16LE":
			return expr{c: b + ".WriteUInt16LE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "writeUInt16BE", "writeUint16BE":
			return expr{c: b + ".WriteUInt16BE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "writeUInt32BE", "writeUint32BE":
			return expr{c: b + ".WriteUInt32BE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "writeUInt32LE", "writeUint32LE":
			return expr{c: b + ".WriteUInt32LE(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "indexOf":
			extra := []string{e.coerce(e.expr(args[0]), Dyn, args[0])}
			extra = append(extra, numArgs(1)...)
			return expr{c: b + ".IndexOf(" + strings.Join(extra, ", ") + ")", t: "float64"}, true
		case "fill":
			return expr{c: b + ".Fill(" + strings.Join(numArgs(0), ", ") + ")", t: "*rt.Bytes"}, true
		case "writeInt8", "writeInt16LE", "writeInt16BE", "writeInt32LE", "writeInt32BE":
			return expr{c: b + ".W" + method[1:] + "(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "readInt8", "readInt16LE", "readInt16BE", "readInt32LE", "readInt32BE":
			return expr{c: b + ".R" + method[1:] + "(" + strings.Join(numArgs(0), ", ") + ")", t: "float64"}, true
		case "write":
			return expr{c: b + ".Write(" + strArg(0) + commaList(e.variadicArgs(args[1:], Dyn, n)) + ")", t: "float64"}, true
		case "set":
			extra := []string{e.coerce(e.expr(args[0]), Dyn, args[0])}
			extra = append(extra, numArgs(1)...)
			return expr{c: b + ".SetFrom(" + strings.Join(extra, ", ") + ")"}, true
		}
		e.fail(n, "Bytes method "+method)
	}
	if e.m.goType(objType) == "*rt.TextEncoder" && method == "encode" {
		s := `""`
		if len(args) > 0 {
			s = strArg(0)
		}
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Encode(" + s + ")", t: "*rt.Bytes"}, true
	}
	if e.m.goType(objType) == "*rt.TextDecoder" && method == "decode" {
		if len(args) == 0 {
			return expr{c: `""`, t: "string"}, true
		}
		parts := []string{e.coerce(e.expr(args[0]), "*rt.Bytes", args[0])}
		if len(args) > 1 {
			parts = append(parts, e.coerce(e.expr(args[1]), Dyn, args[1]))
		}
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Decode(" + strings.Join(parts, ", ") + ")", t: "string"}, true
	}
	if e.m.goType(objType) == "*rt.AbortController" && method == "abort" {
		if len(args) > 0 {
			return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Abort(" + e.coerce(e.expr(args[0]), Dyn, args[0]) + ")"}, true
		}
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Abort()"}, true
	}
	if e.m.goType(objType) == "*rt.AbortSignal" {
		sigObj := e.exprAs(object, e.m.goType(objType))
		switch method {
		case "throwIfAborted":
			return expr{c: sigObj + ".ThrowIfAborted()"}, true
		case "addEventListener":
			return expr{c: sigObj + ".AddEventListener(" + strArg(0) + ", " + e.callback(args[1], nil, "") + ")"}, true
		case "removeEventListener":
			return expr{c: sigObj + ".RemoveEventListener(" + strArg(0) + ", " + e.callback(args[1], nil, "") + ")"}, true
		}
	}
	if pe := e.m.promiseElement(objType); pe != nil {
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
				if len(args) > 1 {
					return expr{c: "rt.ThenVoid[" + inT + "](" + p + ", " + cb + ", " + e.callback(args[1], []string{Dyn}, "") + ")", t: "*rt.Promise[rt.Void]"}, true
				}
				return expr{c: "rt.ThenVoid[" + inT + "](" + p + ", " + cb + ")", t: "*rt.Promise[rt.Void]"}, true
			}
			if hasPrefix(cbRet, "*rt.Promise[") {
				cb := e.callback(args[0], []string{inT}, "*rt.Promise["+outT+"]")
				return expr{c: "rt.ThenPromise[" + inT + ", " + outT + "](" + p + ", " + cb + ")", t: "*rt.Promise[" + outT + "]"}, true
			}
			cb := e.callback(args[0], []string{inT}, outT)
			if len(args) > 1 {
				return expr{c: "rt.Then[" + inT + ", " + outT + "](" + p + ", " + cb + ", " + e.callback(args[1], []string{Dyn}, outT) + ")", t: "*rt.Promise[" + outT + "]"}, true
			}
			return expr{c: "rt.Then[" + inT + ", " + outT + "](" + p + ", " + cb + ")", t: "*rt.Promise[" + outT + "]"}, true
		case "catch":
			if hasPrefix(res, "*rt.Promise[") && outT != inT {
				// The handler's result widens the promise (Promise<void>
				// .catch((e) => e) is Promise<void | Error>): the value
				// passes through converted to the wider type.
				pass := "func(v " + inT + ") " + outT + " { return " + e.coerce(expr{c: "v", t: inT}, outT, object) + " }"
				if inT == "rt.Void" && outT == Dyn {
					pass = "func(rt.Void) rt.Value { return rt.Undefined }"
				}
				return expr{c: "rt.Then[" + inT + ", " + outT + "](" + p + ", " + pass + ", " + e.callback(args[0], []string{Dyn}, outT) + ")", t: res}, true
			}
			return expr{c: "rt.Catch[" + inT + "](" + p + ", " + e.callback(args[0], []string{Dyn}, inT) + ")", t: "*rt.Promise[" + inT + "]"}, true
		case "finally":
			return expr{c: "rt.Finally[" + inT + "](" + p + ", " + e.callback(args[0], nil, "") + ")", t: "*rt.Promise[" + inT + "]"}, true
		}
		e.fail(n, "Promise method "+method)
	}
	if e.m.goType(objType) == "*rt.Segmenter" && method == "segment" {
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Segment(" + strArg(0) + ")", t: "*rt.Segments"}, true
	}
	if e.m.goType(objType) == "*rt.Segments" && method == "containing" {
		idx := "0.0"
		if len(args) > 0 {
			idx = numArg(0)
		}
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Containing(" + idx + ")", t: "*rt.SegmentData"}, true
	}
	if e.m.goType(objType) == "*rt.RegExp" {
		re := e.coerce(e.expr(object), "*rt.RegExp", object)
		switch method {
		case "test":
			return expr{c: re + ".Test(" + strArg(0) + ")", t: "bool"}, true
		case "exec":
			return expr{c: re + ".Exec(" + strArg(0) + ")", t: Dyn}, true
		}
		e.fail(n, "RegExp method "+method)
	}
	if e.m.goType(objType) == "*rt.Date" {
		d := e.exprAs(object, e.m.goType(objType))
		switch {
		case method == "toString":
			return expr{c: d + ".JSString()", t: "string"}, true
		case method == "toJSON":
			return expr{c: d + ".ToJSON()", t: Dyn}, true
		case method == "setTime":
			return expr{c: d + ".SetTime(" + numArg(0) + ")", t: "float64"}, true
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
	}
	if wrT := e.m.goType(objType); hasPrefix(wrT, "*rt.WeakRef[") && method == "deref" {
		el := wrT[len("*rt.WeakRef[") : len(wrT)-1]
		return expr{c: e.exprAs(object, e.m.goType(objType)) + ".Deref()", t: el}, true
	}
	if e.m.isNumber(objType) {
		num := e.coerce(e.expr(object), "float64", object)
		switch method {
		case "toString":
			if len(args) == 0 {
				return expr{c: "rt.NumberToString(" + num + ")", t: "string"}, true
			}
			return expr{c: "rt.NumberToStringRadix(" + num + ", " + numArg(0) + ")", t: "string"}, true
		case "toFixed":
			return expr{c: "rt.NumberToFixed(" + strings.Join(append([]string{num}, numArgs(0)...), ", ") + ")", t: "string"}, true
		case "toPrecision":
			return expr{c: "rt.NumberToPrecision(" + strings.Join(append([]string{num}, numArgs(0)...), ", ") + ")", t: "string"}, true
		case "toLocaleString":
			parts := []string{num}
			for _, a := range args {
				parts = append(parts, e.coerce(e.expr(a), Dyn, a))
			}
			return expr{c: "rt.NumberToLocaleString(" + strings.Join(parts, ", ") + ")", t: "string"}, true
		case "unref", "ref":
			return expr{c: num, t: "float64"}, true
		}
	}
	if arrGoT := e.m.goType(objType); hasPrefix(arrGoT, "*rt.Array[") {
		arrObj := e.expr(object)
		if arrObj.t != arrGoT {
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
		arr := arrObj.c
		elem := arrGoT[len("*rt.Array[") : len(arrGoT)-1]
		result := e.goTypeOf(n)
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
		_ = arrCb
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
			return expr{c: arr + ".Reverse()", t: result}, true
		case "sort":
			if len(args) == 0 {
				return expr{c: arr + ".Sort()", t: result}, true
			}
			return expr{c: arr + ".Sort(" + e.callback(args[0], []string{elem, elem}, "float64") + ")", t: result}, true
		case "splice":
			if len(args) == 0 {
				return expr{c: "rt.NewArray[" + elem + "]()", t: result}, true
			}
			if len(args) == 1 {
				return expr{c: arr + ".Splice(" + numArg(0) + ", false, 0)", t: result}, true
			}
			rest := ""
			if len(args) > 2 {
				rest = ", " + e.variadicArgs(args[2:], elem, n)
			}
			return expr{c: arr + ".Splice(" + numArg(0) + ", true, " + numArg(1) + rest + ")", t: result}, true
		case "concat":
			parts := []string{arr + ".Items"}
			for _, a := range args {
				ax := e.expr(a)
				if ax.t == "*rt.Array["+elem+"]" {
					parts = append(parts, ax.c+".Items")
				} else {
					parts = append(parts, "[]"+elem+"{"+e.coerce(ax, elem, a)+"}")
				}
			}
			return expr{c: "rt.Concat[" + elem + "](" + strings.Join(parts, ", ") + ")", t: result}, true
		case "fill":
			extra := []string{e.coerce(e.expr(args[0]), elem, args[0])}
			extra = append(extra, numArgs(1)...)
			return expr{c: arr + ".Fill(" + strings.Join(extra, ", ") + ")", t: result}, true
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
			return expr{c: "rt.Map[" + elem + ", " + out + "](" + arr + ", " + arrCb(args[0], out) + ")", t: result}, true
		case "flatMap":
			out := result[len("*rt.Array[") : len(result)-1]
			return expr{c: "rt.FlatMap[" + elem + ", " + out + "](" + arr + ", " + arrCb(args[0], result) + ")", t: result}, true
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
			return expr{c: "rt.Reduce[" + elem + ", " + acc + "](" + arr + ", " + e.callback(args[0], []string{acc, elem, "float64"}, acc) + ", " + e.coerce(e.expr(args[1]), acc, args[1]) + ")", t: acc}, true
		case "at":
			return expr{c: e.coerce(expr{c: "rt.ArrayAt(" + arr + ", " + numArg(0) + ")", t: Dyn}, result, n), t: result}, true
		case "flat":
			flatCall := "rt.ArrayFlat(" + arr
			if len(args) > 0 {
				flatCall += ", " + numArg(0)
			}
			flatCall += ")"
			return expr{c: e.coerce(expr{c: flatCall, t: "*rt.Array[rt.Value]"}, result, n), t: result}, true
		case "entries":
			return expr{c: "rt.ArrayEntries(" + arr + ")", t: "*rt.Iter[*rt.Array[rt.Value]]"}, true
		case "findLast":
			return expr{c: e.coerce(expr{c: "rt.ArrayFindLast(" + arr + ", " + arrCb(args[0], "bool") + ")", t: Dyn}, result, n), t: result}, true
		case "lastIndexOf":
			extra := []string{e.coerce(e.expr(args[0]), elem, args[0])}
			extra = append(extra, numArgs(1)...)
			return expr{c: "rt.ArrayLastIndexOf(" + arr + ", " + strings.Join(extra, ", ") + ")", t: "float64"}, true
		}
		e.fail(n, "array method "+method)
	}
	if et := e.m.setElement(objType); et != nil {
		set := e.exprAs(object, e.m.goType(objType))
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
		}
		e.fail(n, "Set method "+method)
	}
	if kt, vt := e.m.mapTypes(objType); kt != nil {
		m := e.exprAs(object, e.m.goType(objType))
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
		}
		e.fail(n, "Map method "+method)
	}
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
		ctor := e.expr(ne.Expression)
		if ctor.t == Dyn {
			return expr{c: "rt.CallDynamic(" + ctor.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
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
				return expr{c: "rt.ArrayFromLen[" + el + "](" + e.coerce(e.expr(args[0]), "float64", args[0]) + ", nil)", t: "*rt.Array[" + el + "]"}
			}
			var items []string
			for _, a := range args {
				items = append(items, e.coerce(e.expr(a), el, a))
			}
			return expr{c: "rt.NewArray[" + el + "](" + strings.Join(items, ", ") + ")", t: "*rt.Array[" + el + "]"}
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
				return expr{c: "rt.NewSet[" + el + "](" + src.c + ".Values()...)", t: t}
			}
			if hasPrefix(src.t, "*rt.Array[") {
				return expr{c: "rt.NewSet[" + el + "](" + e.coerce(src, "*rt.Array["+el+"]", args[0]) + ".ItemsOrNil()...)", t: t}
			}
			return expr{c: "rt.NewSet[" + el + "](rt.IterToSlice[" + el + "](" + src.c + ", func(_v rt.Value) " + el + " { return " + e.coerce(expr{c: "_v", t: Dyn}, el, args[0]) + " })...)", t: t}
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
		ctor := e.expr(ne.Expression)
		if ctor.t == Dyn {
			return expr{c: "rt.CallDynamic(" + ctor.c + commaList(e.variadicArgs(args, Dyn, n)) + ")", t: Dyn}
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
	if d == nil || (!ast.IsSourceFile(d) && d.Kind != ast.KindNamespaceExport) {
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
		if c := map[string]string{"PI": "math.Pi", "E": "math.E"}[name]; c != "" {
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
	if id, lib := e.libIdentifier(object); lib && id == "Symbol" && name == "iterator" {
		return expr{c: "rt.SymbolIterator", t: Dyn}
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
				return expr{c: cls + "_" + e.plan.memberGoName(name), t: t}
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
	case name == "length" && hasPrefix(obj.t, "*rt.Array["):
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
		return expr{c: obj.c + ".Value", t: obj.t[len("*rt.GenResult[") : len(obj.t)-1]}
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
		return expr{c: obj.c + "." + goProp, t: t}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + strconv.Quote(name) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn || e.isTypeParamName(obj.t) || hasPrefix(obj.t, "*rt.AsyncGenerator["):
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
	case obj.t == "*rt.Bytes" || obj.t == "*rt.Float32Array" || obj.t == "*rt.Int32Array" || obj.t == "*rt.Uint16Array":
		return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: "float64"}
	case hasPrefix(obj.t, "*rt.Array[") && e.inChain[n]:
		// The end of an optional chain yields undefined past the array's end.
		return expr{c: "rt.ArrayElem(" + obj.c + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Array["):
		el := obj.t[len("*rt.Array[") : len(obj.t)-1]
		if want := e.contextualGoType(n); want == "rt.Opt["+el+"]" {
			// Read where T | undefined is wanted: undefined past the end,
			// not T's zero value.
			return expr{c: obj.c + ".AtOpt(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: want}
		}
		return expr{c: obj.c + ".At(" + e.coerce(e.expr(arg), "float64", arg) + ")", t: el}
	case e.m.isString(e.objectType(ea.Expression)):
		return expr{c: "rt.StrCharAt(" + e.coerce(obj, "string", ea.Expression) + ", " + e.coerce(e.expr(arg), "float64", arg) + ")", t: "string"}
	case hasPrefix(obj.t, "*rt.Record[") && e.inChain[n]:
		return expr{c: obj.c + ".Elem(" + e.coerce(e.expr(arg), "string", arg) + ")", t: Dyn}
	case hasPrefix(obj.t, "*rt.Record["):
		return expr{c: obj.c + ".Get(" + e.coerce(e.expr(arg), "string", arg) + ")", t: obj.t[len("*rt.Record[") : len(obj.t)-1]}
	case obj.t == Dyn && ast.IsStringLiteral(arg):
		return expr{c: "rt.GetProp(" + obj.c + ", \"" + arg.Text() + "\")", t: Dyn}
	case obj.t == Dyn || e.plan.structOf(obj.t) != nil || isClassPointer(obj.t) || isClassInterface(obj.t) || e.plan.unionOf(obj.t) != nil || e.isTypeParamName(obj.t):
		return expr{c: "rt.GetIndex(" + obj.c + ", " + e.coerce(e.expr(arg), Dyn, arg) + ")", t: Dyn}
	}
	e.fail(n, "element access on "+obj.t)
	return expr{}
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
