// Package emit writes one Go file for one TypeScript source file. The output
// keeps the source's shape: a TS function is one Go function, a class is a
// struct with methods, and names stay as written. A construct the emitter does
// not handle is recorded in Unsupported with its position; the emitter never
// falls back silently.
package emit

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/scanner"
)

// Unsupported is a construct the emitter could not translate.
type Unsupported struct {
	Kind string
	File string
	Line int
	Text string
}

// expr is a translated expression.
type expr struct {
	c string // Go source
	t string // Go type; "" for no value
	// k holds the value of a numeric constant. The emitter folds constant
	// arithmetic itself: Go would fold it exactly instead of rounding each
	// step to float64 as JavaScript does.
	k *float64
}

type unhandled struct{}

// tryCtx tracks an enclosing try block whose body, catch or finally exits via
// return, break or continue.
type tryCtx struct {
	jumpVar       string
	retVar        string
	retType       string
	breakDepth    int
	continueDepth int
	inFinally     bool
}

// Emitter translates one source file.
type Emitter struct {
	Unsupported []Unsupported
	TypedExprs  int
	DynExprs    int

	program       *compiler.Program
	plan          *Plan
	module        *Module
	c             *checker.Checker
	sf            *ast.SourceFile
	m             *typeMapper
	lines         []string
	pkgLines      []string
	indent        int
	imports       map[string]bool
	importAliases map[string]string // alias -> goPkgPath
	refs          map[*ast.Symbol]int
	topLevel      map[*ast.Symbol]bool
	returnType    []string
	tryStack      []*tryCtx
	genYieldType  string
	genAsync      bool
	tmp           int
	// preset holds the value an optional chain already evaluated for a node,
	// and plainRoot the `?.` nodes inside the chain being translated.
	preset      map[*ast.Node]expr
	plainRoot   map[*ast.Node]bool
	inChain     map[*ast.Node]bool
	predeclared map[*ast.Node]bool
	hoistedFunc map[*ast.Node]bool
	objSelf     map[*ast.Node]string
}

// New prepares an emitter for one module of the plan.
func New(plan *Plan, m *Module) *Emitter {
	e := &Emitter{
		program:       plan.program,
		plan:          plan,
		module:        m,
		c:             plan.c,
		sf:            m.File,
		imports:       map[string]bool{"scriptgo/rt": true},
		importAliases: map[string]string{},
		refs:          map[*ast.Symbol]int{},
		topLevel:      map[*ast.Symbol]bool{},
		preset:        map[*ast.Node]expr{},
		plainRoot:     map[*ast.Node]bool{},
		inChain:       map[*ast.Node]bool{},
		predeclared:   map[*ast.Node]bool{},
		hoistedFunc:   map[*ast.Node]bool{},
		objSelf:       map[*ast.Node]string{},
	}
	e.m = &typeMapper{
		c:         plan.c,
		plan:      plan,
		classOf:   plan.className,
		classType: plan.classType,
		isLib:     e.isLib,
		onBoundUse: func(spec *BindingSpec) {
			e.useAlias(spec.Alias, spec.Package)
			plan.typesImports[spec.Alias] = spec.Package
		},
		onFetchUse: func() {
			e.useAlias("node_fetch", "scriptgo/rt/node/fetch")
			plan.typesImports["node_fetch"] = "scriptgo/rt/node/fetch"
		},
	}
	e.countReferences(m.File.AsNode())
	return e
}

// isLib reports whether every declaration of s is in a default library or in
// an @types package: the names the runtime implements.
func (e *Emitter) isLib(s *ast.Symbol) bool {
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	for _, d := range s.Declarations {
		f := ast.GetSourceFileOfNode(d)
		if !e.program.IsSourceFileDefaultLibrary(f.Path()) && !strings.Contains(f.FileName(), "/node_modules/@types/") {
			return false
		}
	}
	return true
}

// ---- output helpers ---------------------------------------------------

func (e *Emitter) line(format string, args ...any) {
	s := format
	if len(args) > 0 {
		s = fmt.Sprintf(format, args...)
	}
	e.lines = append(e.lines, strings.Repeat("\t", e.indent)+s)
}

func (e *Emitter) lineNumber(n *ast.Node) int {
	return scanner.GetECMALineOfPosition(e.sf, scanner.GetTokenPosOfNode(n, e.sf, false)) + 1
}

func (e *Emitter) fail(n *ast.Node, kind string) {
	text := scanner.GetSourceTextOfNodeFromSourceFile(e.sf, n, false)
	text, _, _ = strings.Cut(text, "\n")
	if len(text) > 100 {
		text = text[:100]
	}
	e.Unsupported = append(e.Unsupported, Unsupported{Kind: kind, File: e.sf.FileName(), Line: e.lineNumber(n), Text: text})
	panic(unhandled{})
}

func (e *Emitter) typeOf(n *ast.Node) *checker.Type { return e.c.GetTypeAtLocation(n) }

func (e *Emitter) goTypeOf(n *ast.Node) string { return e.m.goType(e.typeOf(n)) }

// isProxyVariable reports whether s is a variable initialized with
// `new Proxy(...)`. Its TS type is the proxied interface, but each access
// must go through the proxy's traps, so it is held as a dynamic value.
func (e *Emitter) isProxyVariable(s *ast.Symbol) bool {
	if s == nil {
		return false
	}
	if s.Flags&ast.SymbolFlagsAlias != 0 {
		if t := e.c.GetAliasedSymbol(s); t != nil {
			s = t
		}
	}
	d := s.ValueDeclaration
	if d == nil || !ast.IsVariableDeclaration(d) || d.Initializer() == nil {
		return false
	}
	init := d.Initializer()
	for ast.IsParenthesizedExpression(init) || ast.IsAsExpression(init) {
		init = init.Expression()
	}
	if !ast.IsNewExpression(init) {
		return false
	}
	name, lib := e.libIdentifier(init.AsNewExpression().Expression)
	return lib && name == "Proxy"
}

// objectType is the type of a member access's object without undefined and
// null: inside an optional chain the object is known to be present.
func (e *Emitter) objectType(n *ast.Node) *checker.Type {
	t, _ := e.m.withoutNullish(e.typeOf(n))
	return t
}

func (e *Emitter) fresh(prefix string) string {
	e.tmp++
	return fmt.Sprintf("%s%d", prefix, e.tmp)
}

func (e *Emitter) use(pkg string) { e.imports[pkg] = true }

func (e *Emitter) useAlias(alias, pkg string) {
	e.importAliases[alias] = pkg
}

func (e *Emitter) countReferences(root *ast.Node) {
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if ast.IsIdentifier(n) {
			p := n.Parent
			isDeclName := p != nil && (ast.IsVariableDeclaration(p) || ast.IsParameterDeclaration(p) || ast.IsBindingElement(p)) && p.Name() == n
			if !isDeclName {
				if s := e.c.GetSymbolAtLocation(n); s != nil {
					e.refs[s]++
				}
			}
		}
		n.ForEachChild(visit)
		return false
	}
	visit(root)
}

func (e *Emitter) unused(name *ast.Node) bool {
	s := e.c.GetSymbolAtLocation(name)
	return s != nil && e.refs[s] == 0
}

// ---- file -------------------------------------------------------------

// EmitFile returns the Go source for the module. The module's top-level
// code runs in its init function; the entry module also gets func main.
func (e *Emitter) EmitFile(entry bool) string {
	if e.module.IsJSON {
		flag := e.module.InitFunc + "_done"
		var b strings.Builder
		fmt.Fprintf(&b, "package %s\n\nimport \"scriptgo/rt\"\n\n", e.plan.PackageName)
		fmt.Fprintf(&b, "var %s rt.Value\n", e.module.JSONVar)
		fmt.Fprintf(&b, "var %s bool\n\n", flag)
		fmt.Fprintf(&b, "func %s() {\n\tif %s {\n\t\treturn\n\t}\n\t%s = true\n\t%s = rt.JSONParse(%q)\n}\n",
			e.module.InitFunc, flag, flag, e.module.JSONVar, e.sf.Text())
		return b.String()
	}
	var body []*ast.Node
	var inits []string
	for _, s := range e.sf.Statements.Nodes {
		switch {
		case ast.IsFunctionDeclaration(s):
			e.guard(s, func() { e.functionDeclaration(s) })
		case ast.IsClassDeclaration(s):
			e.guard(s, func() { e.classDeclaration(s) })
		case ast.IsInterfaceDeclaration(s) || ast.IsTypeAliasDeclaration(s):
		case ast.IsImportDeclaration(s) || ast.IsExportDeclaration(s):
			// Imports run first, in order, before the module's own code.
			if ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			var specifier *ast.Node
			if ast.IsImportDeclaration(s) {
				specifier = s.AsImportDeclaration().ModuleSpecifier
			} else {
				specifier = s.AsExportDeclaration().ModuleSpecifier
			}
			if specifier == nil {
				continue
			}
			if m := e.plan.moduleOf(specifier); m != nil {
				inits = append(inits, m.InitFunc+"()")
			}
		case ast.IsExportAssignment(s):
			if s.AsExportAssignment().IsExportEquals {
				e.guard(s, func() { e.fail(s, "export =") })
				continue
			}
			e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(s), e.valueType(s.Expression())))
			body = append(body, s)
		case ast.IsVariableStatement(s):
			for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
				if !ast.IsIdentifier(d.Name()) {
					forEachBinding(d.Name(), func(el *ast.Node) {
						e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(el), e.paramType(el)))
					})
					continue
				}
				if sym := e.c.GetSymbolAtLocation(d.Name()); sym != nil {
					e.topLevel[sym] = true
				}
				e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(d), e.declaredType(d)))
			}
			body = append(body, s)
		default:
			body = append(body, s)
		}
	}
	decls := e.lines
	e.lines = nil
	flag := e.module.InitFunc + "_done"
	e.pkgLines = append(e.pkgLines, "var "+flag+" bool")
	e.line("func %s() {", e.module.InitFunc)
	e.indent++
	e.line("if %s {", flag)
	e.line("\treturn")
	e.line("}")
	e.line("%s = true", flag)
	seenWs := map[string]bool{}
	for _, dep := range e.plan.wsDepInits[e.module] {
		fn := dep.fn
		if fn == "" {
			fn = "Init"
		}
		key := dep.spec.Alias + "." + fn
		if seenWs[key] {
			continue
		}
		seenWs[key] = true
		e.useAlias(dep.spec.Alias, dep.spec.Package)
		e.line("%s.%s()", dep.spec.Alias, fn)
	}
	for _, call := range inits {
		e.line("%s", call)
	}
	for _, s := range body {
		e.guard(s, func() {
			if ast.IsExportAssignment(s) {
				x := s.Expression()
				e.line("%s = %s", e.plan.nameOf(s), e.coerce(e.expr(x), e.valueType(x), x))
				return
			}
			e.statement(s)
		})
	}
	e.indent--
	e.line("}")
	if entry {
		e.line("")
		e.line("func main() {")
		e.line("\trt.Run(%s)", e.module.InitFunc)
		e.line("}")
	}
	bodyLines := append(append([]string(nil), e.pkgLines...), "")
	bodyLines = append(bodyLines, decls...)
	bodyLines = append(bodyLines, e.lines...)
	bodyText := strings.Join(bodyLines, "\n")
	var imports []string
	for i := range e.imports {
		imports = append(imports, "\t\""+i+"\"")
	}
	// Types of other workspace packages (e.g. shared object shapes) can be
	// named without an import having been recorded; the body check below keeps
	// only those actually referenced.
	for _, spec := range e.plan.wsDirBindings {
		if _, ok := e.importAliases[spec.Alias]; !ok {
			e.importAliases[spec.Alias] = spec.Package
		}
	}
	for alias, pkg := range e.importAliases {
		if strings.Contains(bodyText, alias+".") {
			imports = append(imports, "\t"+alias+" \""+pkg+"\"")
		}
	}
	sort.Strings(imports)
	pkgName := e.plan.PackageName
	if pkgName == "" {
		pkgName = "main"
	}
	out := []string{"// Code generated by scriptgo from " + filepath.Base(e.sf.FileName()) + ". DO NOT EDIT.", "", "package " + pkgName, "", "import ("}
	out = append(out, imports...)
	out = append(out, ")", "", "var _ rt.Value", "")
	out = append(out, bodyLines...)
	return strings.Join(out, "\n") + "\n"
}

func (e *Emitter) valueType(x *ast.Node) string {
	if t := e.goTypeOf(x); t != "" {
		return t
	}
	return Dyn
}

// guard translates one top-level unit; an unsupported construct replaces the
// unit's output with a panic that names the position.
func (e *Emitter) guard(n *ast.Node, f func()) {
	// A nested function literal swaps the line buffer while it emits; restore
	// the buffer this unit started with, not whichever one is current.
	lines, mark, indent, ret := e.lines, len(e.lines), e.indent, len(e.returnType)
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(unhandled); !ok {
				panic(r)
			}
			e.lines, e.indent, e.returnType = lines[:mark], indent, e.returnType[:ret]
			e.line("panic(\"scriptgo: unsupported at %s:%d\")", filepath.Base(e.sf.FileName()), e.lineNumber(n))
		}
	}()
	f()
}

func (e *Emitter) declaredType(d *ast.Node) string {
	if ast.IsVariableDeclaration(d) && ast.IsIdentifier(d.Name()) && e.isProxyVariable(e.c.GetSymbolAtLocation(d.Name())) {
		return Dyn
	}
	if t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); t != "" {
		return t
	}
	return Dyn
}

// ---- declarations -----------------------------------------------------

type signature struct {
	params string
	ret    string
	names  []string
	types  []string
	// prologue lines start the body: a rest parameter arrives as a Go
	// variadic slice and becomes the array the body uses.
	prologue []string
	// patterns are the destructured parameters, bound first in the body.
	patterns []paramPattern
	// defaults are parameters whose default expression depends on callee scope.
	defaults []paramDefault
}

type paramDefault struct {
	name string
	typ  string
	init *ast.Node
}

type paramPattern struct {
	pattern *ast.Node
	arg     expr
}

func (e *Emitter) signature(n *ast.Node) signature {
	sig := e.c.GetSignatureFromDeclaration(n)
	if sig == nil {
		e.fail(n, "signature")
	}
	var s signature
	var parts []string
	for _, p := range n.Parameters() {
		pd := p.AsParameterDeclaration()
		if ast.IsBindingPattern(p.Name()) {
			// The parameter arrives whole and is destructured first in the body.
			if pd.DotDotDotToken != nil {
				e.fail(p, "destructured parameter with a default or rest")
			}
			name := e.fresh("arg")
			t := e.paramType(p)
			s.names = append(s.names, name)
			s.types = append(s.types, t)
			parts = append(parts, name+" "+t)
			if pd.Initializer != nil {
				initExpr := e.coerce(e.expr(pd.Initializer), t, pd.Initializer)
				if nilable(t) || e.plan.unions[t] != nil {
					s.prologue = append(s.prologue, "if "+name+" == nil { "+name+" = "+initExpr+" }")
				} else if t == Dyn {
					s.prologue = append(s.prologue, "if rt.IsMissingArg("+name+") { "+name+" = "+initExpr+" }")
				}
			}
			s.patterns = append(s.patterns, paramPattern{pattern: p.Name(), arg: expr{c: name, t: t}})
			continue
		}
		name := GoName(p.Name().Text())
		t := e.paramType(p)
		if pd.DotDotDotToken != nil {
			if !hasPrefix(t, "*rt.Array[") {
				e.fail(p, "rest parameter of type "+t)
			}
			el := t[len("*rt.Array[") : len(t)-1]
			s.names = append(s.names, name)
			s.types = append(s.types, "..."+el)
			parts = append(parts, name+"_rest ..."+el)
			s.prologue = append(s.prologue, name+" := rt.NewArray["+el+"]("+name+"_rest...)")
			continue
		}
		// An optional parameter keeps its type with undefined, which is a nil
		// pointer or rt.Value. A parameter with a caller-safe default has the
		// type without undefined; a callee-scoped default arrives as rt.Opt[T].
		if pd.Initializer != nil && !e.callerSafe(pd.Initializer) {
			optT := "rt.Opt[" + t + "]"
			s.names = append(s.names, name+"_opt")
			s.types = append(s.types, optT)
			parts = append(parts, name+"_opt "+optT)
			s.defaults = append(s.defaults, paramDefault{name: name, typ: t, init: pd.Initializer})
			continue
		}
		s.names = append(s.names, name)
		s.types = append(s.types, t)
		parts = append(parts, name+" "+t)
		// A caller-safe default still applies when undefined is passed
		// explicitly or forwarded from the caller's own optional parameter.
		if pd.Initializer != nil {
			if t == Dyn {
				s.prologue = append(s.prologue, "if rt.IsMissingArg("+name+") { "+name+" = "+e.coerce(e.expr(pd.Initializer), t, pd.Initializer)+" }")
			} else if nilable(t) && !strings.HasPrefix(t, "func(") {
				s.prologue = append(s.prologue, "if "+name+" == nil { "+name+" = "+e.coerce(e.expr(pd.Initializer), t, pd.Initializer)+" }")
			}
		}
	}
	s.params = strings.Join(parts, ", ")
	s.ret = e.m.goType(e.c.GetReturnTypeOfSignature(sig))
	return s
}

// paramType is the Go type of a parameter declaration.
func (e *Emitter) paramType(p *ast.Node) string {
	if t := e.goTypeOf(p.Name()); t != "" {
		return t
	}
	return Dyn
}

func retSuffix(ret string) string {
	if ret == "" {
		return ""
	}
	return " " + ret
}

func (e *Emitter) typeParams(n *ast.Node) (decl, use string) {
	tps := n.TypeParameters()
	if len(tps) == 0 {
		return "", ""
	}
	var d, u []string
	for _, tp := range tps {
		name := GoName(tp.Name().Text())
		d = append(d, name+" any")
		u = append(u, name)
	}
	return "[" + strings.Join(d, ", ") + "]", "[" + strings.Join(u, ", ") + "]"
}

func (e *Emitter) pushTypeParams(n *ast.Node) func() {
	tps := n.TypeParameters()
	if len(tps) == 0 {
		return func() {}
	}
	prev := e.m.inScopeTP
	next := map[string]bool{}
	for k, v := range prev {
		next[k] = v
	}
	for _, tp := range tps {
		next[GoName(tp.Name().Text())] = true
	}
	e.m.inScopeTP = next
	return func() { e.m.inScopeTP = prev }
}

func (e *Emitter) functionDeclaration(n *ast.Node) {
	if n.Body() == nil {
		// Overload signature or ambient declaration; skip.
		return
	}
	if e.plan.nameOf(n) == "" {
		e.fail(n, "function without name")
	}
	tps := n.TypeParameters()
	keepGeneric := e.funcKeepsGenerics(n)
	var tp string
	if keepGeneric {
		defer e.pushTypeParams(n)()
		tp, _ = e.typeParams(n)
	} else if len(tps) > 0 {
		savedErase := e.m.eraseTypeParams
		e.m.eraseTypeParams = true
		defer func() { e.m.eraseTypeParams = savedErase }()
	}
	sig := e.signature(n)
	goFnName := e.plan.nameOf(n)
	if e.plan.Exported && isExportedGoIdent(goFnName) && n.Name() != nil {
		if sym := e.c.GetSymbolAtLocation(n.Name()); sym != nil {
			var tpNames []string
			if keepGeneric {
				for _, tparam := range tps {
					tpNames = append(tpNames, GoName(tparam.Name().Text()))
				}
			}
			e.plan.exportedFuncs[sym] = emittedFuncSig{
				paramTypes: append([]string(nil), sig.types...),
				retType:    sig.ret,
				typeParams: tpNames,
			}
		}
	}
	e.line("func %s%s(%s)%s {", goFnName, tp, sig.params, retSuffix(sig.ret))
	e.emitFuncBody(n, n.Body(), sig)
	e.line("}")
	e.line("")
}

func (e *Emitter) funcKeepsGenerics(n *ast.Node) bool {
	tps := n.TypeParameters()
	if len(tps) == 0 {
		return false
	}
	pop := e.pushTypeParams(n)
	probe := e.signature(n)
	pop()
	paramStr := strings.Join(probe.types, " ")
	for _, tp := range tps {
		name := GoName(tp.Name().Text())
		if !containsGoIdent(paramStr, name) {
			return false
		}
	}
	return true
}

func containsGoIdent(s, ident string) bool {
	if ident == "" {
		return false
	}
	isId := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
	}
	for i := 0; i+len(ident) <= len(s); i++ {
		if s[i:i+len(ident)] == ident {
			// A qualified name (rt.Value) is not the bare identifier.
			leftOk := i == 0 || (!isId(s[i-1]) && s[i-1] != '.')
			rightOk := i+len(ident) == len(s) || !isId(s[i+len(ident)])
			if leftOk && rightOk {
				return true
			}
		}
	}
	return false
}

func isGeneratorNode(n *ast.Node) bool {
	switch {
	case ast.IsFunctionDeclaration(n):
		return n.AsFunctionDeclaration().AsteriskToken != nil
	case ast.IsMethodDeclaration(n):
		return n.AsMethodDeclaration().AsteriskToken != nil
	case ast.IsFunctionExpression(n):
		return n.AsFunctionExpression().AsteriskToken != nil
	}
	return false
}

func (e *Emitter) emitFuncBody(n, body *ast.Node, sig signature) {
	isAsync := ast.HasSyntacticModifier(n, ast.ModifierFlagsAsync)
	isGen := isGeneratorNode(n)
	if isGen {
		el := Dyn
		ctor := "rt.NewGenerator"
		if isAsync {
			ctor = "rt.NewAsyncGenerator"
			if strings.HasPrefix(sig.ret, "*rt.AsyncGenerator[") && strings.HasSuffix(sig.ret, "]") {
				el = sig.ret[len("*rt.AsyncGenerator[") : len(sig.ret)-1]
			}
		} else {
			if strings.HasPrefix(sig.ret, "*rt.Generator[") && strings.HasSuffix(sig.ret, "]") {
				el = sig.ret[len("*rt.Generator[") : len(sig.ret)-1]
			}
		}
		innerSig := sig
		innerSig.ret = ""
		savedYield, savedAsync := e.genYieldType, e.genAsync
		e.genYieldType, e.genAsync = el, isAsync
		e.indent++
		e.line("return %s[%s](func(_yield func(%s)) {", ctor, el, el)
		e.functionBody(body, innerSig)
		e.line("})")
		e.indent--
		e.genYieldType, e.genAsync = savedYield, savedAsync
		return
	}
	if !isAsync {
		e.functionBody(body, sig)
		return
	}
	innerSig := sig
	inner := Dyn
	if strings.HasPrefix(sig.ret, "*rt.Promise[") && strings.HasSuffix(sig.ret, "]") {
		inner = sig.ret[len("*rt.Promise[") : len(sig.ret)-1]
	}
	e.indent++
	if sig.ret == "" {
		innerSig.ret = ""
		e.line("_ = rt.RunAsyncVoid(func() {")
	} else if inner == "rt.Void" {
		innerSig.ret = ""
		e.line("return rt.RunAsyncVoid(func() {")
	} else {
		innerSig.ret = inner
		e.line("return rt.RunAsync[%s](func() %s {", inner, inner)
	}
	e.functionBody(body, innerSig)
	e.line("})")
	e.indent--
}

func (e *Emitter) functionBody(body *ast.Node, sig signature) {
	ret := sig.ret
	e.returnType = append(e.returnType, ret)
	savedTry := e.tryStack
	e.tryStack = nil
	e.indent++
	for _, l := range sig.prologue {
		e.line("%s", l)
	}
	for _, p := range sig.patterns {
		e.destructure(p.pattern, p.arg, true)
	}
	for _, d := range sig.defaults {
		e.line("var %s %s", d.name, d.typ)
		e.line("if %s_opt.Ok {", d.name)
		e.indent++
		e.line("%s = %s_opt.V", d.name, d.name)
		e.indent--
		e.line("} else {")
		e.indent++
		e.line("%s = %s", d.name, e.coerce(e.expr(d.init), d.typ, d.init))
		e.indent--
		e.line("}")
	}
	e.predeclareClosures(body.Statements())
	for _, s := range body.Statements() {
		e.statement(s)
	}
	if ret != "" && !endsWithReturn(body) {
		// Falling off the end returns undefined.
		switch {
		case e.plan.unions[ret] != nil || isClassInterface(ret):
			e.line("return nil")
		case e.isTypeParamName(ret):
			e.line("return *new(%s)", ret)
		default:
			e.line("return %s", zeroOf(ret))
		}
	}
	e.indent--
	e.tryStack = savedTry
	e.returnType = e.returnType[:len(e.returnType)-1]
}

func endsWithReturn(body *ast.Node) bool {
	stmts := body.Statements()
	if len(stmts) == 0 {
		return false
	}
	last := stmts[len(stmts)-1]
	if ast.IsReturnStatement(last) {
		return true
	}
	if ast.IsIfStatement(last) && last.AsIfStatement().ElseStatement != nil {
		branch := func(s *ast.Node) bool {
			if ast.IsBlock(s) {
				return endsWithReturn(s)
			}
			return ast.IsReturnStatement(s)
		}
		is := last.AsIfStatement()
		return branch(is.ThenStatement) && branch(is.ElseStatement)
	}
	return false
}
