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

// genScope tracks the enclosing generator function currently being emitted.
type genScope struct {
	yieldType string
	async     bool
}

// chainState holds per-node state for optional chains and hoisted presets.
type chainState struct {
	preset    map[*ast.Node]expr
	plainRoot map[*ast.Node]bool
	inChain   map[*ast.Node]bool
}

func newChainState() chainState {
	return chainState{
		preset:    map[*ast.Node]expr{},
		plainRoot: map[*ast.Node]bool{},
		inChain:   map[*ast.Node]bool{},
	}
}

func (c *chainState) enterPlain(chain *ast.Node) func() {
	c.plainRoot[chain] = true
	c.inChain[chain] = true
	return func() {
		delete(c.plainRoot, chain)
		delete(c.inChain, chain)
	}
}

func (c *chainState) enter(object *ast.Node, val expr, root, chain *ast.Node) func() {
	c.preset[object] = val
	c.plainRoot[root] = true
	c.inChain[chain] = true
	return func() {
		delete(c.preset, object)
		delete(c.plainRoot, root)
		delete(c.inChain, chain)
	}
}

func (e *Emitter) pushGenScope(yieldType string, async bool) func() {
	saved := e.gen
	e.gen = genScope{yieldType: yieldType, async: async}
	return func() { e.gen = saved }
}

// Emitter translates one source file.
type Emitter struct {
	// labels are the enclosing labeled statements, innermost last (labels.go).
	labels []*labelCtx
	// pendingLabel is put before the next `for` line (labels.go).
	pendingLabel string
	// commented are the source comments already written (comments.go).
	commented map[int]bool
	// lastLogical are the parts of the last &&, || or ?? translated (expr.go).
	lastLogical *logicalParts
	// hoist is set while a statement with hoisted arguments is emitted.
	hoist *hoistState
	// inGlobalSpy: emitting the built-in body of a spied global member.
	inGlobalSpy bool
	// castLocals caches castWriteLocal per declaration.
	castLocals map[*ast.Node]bool
	// missingLocals caches missingElementLocal per declaration.
	missingLocals map[*ast.Node]bool
	typeofLocals  map[*ast.Node]bool
	// rawMissing: an identifier is read as the raw value (undefined test).
	rawMissing bool
	// skipKeyTouch suppresses rt.KeyTouchAt while emitting a pure in-order
	// constructor's xnew_<name> companion body.
	skipKeyTouch bool
	// touchedAssignment is true when the current store() call is already
	// covered by assignmentTouch (or skipKeyTouch), so store() does not need
	// to bump X_hi defensively.
	touchedAssignment bool
	Unsupported  []Unsupported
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
	links         map[string]bool   // packages linked for their init (blank import) unless aliased
	// storeT is the Go type of the current value store passes to its
	// callback when it is not the target's own type.
	storeT string
	// objThis names the variable holding an object literal whose methods use this.
	objThis           map[*ast.Node]string
	paramTypeOverride map[*ast.Node]string
	refs              map[*ast.Symbol]int
	topLevel          map[*ast.Symbol]bool
	returnType        []string
	tryStack          []*tryCtx
	// openIters are the iterators of the enclosing for-of loops of the
	// function being emitted, innermost last: a return closes them.
	openIters []openIter
	gen       genScope
	tmp       int
	// chain holds optional-chain evaluation state and hoisted expression presets.
	chain       chainState
	predeclared map[*ast.Node]bool
	// hoistedFuncs are local function declarations already written at the
	// top of their block (they are used before where they are written).
	hoistedFuncs map[*ast.Node]bool
	// lazyField is the struct field a local function made by rt.Lazy is
	// stored in.
	lazyField map[*ast.Node]string
	// liftedEnvs is the active stack of lifted nested-function env scopes.
	liftedEnvs []*liftedEnvScope
	// liftedValGetter maps a lifted local FunctionDeclaration used as a value
	// to its lazy method-value getter expression (e.g. "fns37._fv_foo()").
	liftedValGetter map[*ast.Node]string
	// liftedBlocks prevents lifting the same AST block twice.
	liftedBlocks map[*ast.Node]bool
	// nsObjs names the cached namespace object of each module used as a
	// value in this file (one object per module, as in JS).
	nsObjs map[*ast.Symbol]string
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
		links:         map[string]bool{},
		objThis:       map[*ast.Node]string{},
		refs:          map[*ast.Symbol]int{},
		topLevel:      map[*ast.Symbol]bool{},
		chain:         newChainState(),
		predeclared:   map[*ast.Node]bool{},
		hoistedFuncs:  map[*ast.Node]bool{},
		lazyField:       map[*ast.Node]string{},
		liftedValGetter: map[*ast.Node]string{},
		liftedBlocks:    map[*ast.Node]bool{},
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
func (e *Emitter) isLib(s *ast.Symbol) bool { return e.plan.isLibSymbol(s) }

// ---- output helpers ---------------------------------------------------

func (e *Emitter) line(format string, args ...any) {
	s := format
	if len(args) > 0 {
		s = fmt.Sprintf(format, args...)
	}
	if e.pendingLabel != "" && strings.HasPrefix(s, "for ") {
		e.lines = append(e.lines, strings.Repeat("\t", e.indent)+e.pendingLabel+":")
		e.pendingLabel = ""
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

func (e *Emitter) typeOf(n *ast.Node) *checker.Type {
	t := e.c.GetTypeAtLocation(n)
	if t != nil && (ast.IsPropertyAccessExpression(n) || ast.IsIdentifier(n)) && t.Flags()&checker.TypeFlagsNever == 0 && e.m.goType(t) == "*rt.Array[rt.Void]" {
		// Narrowed to never[] by an assertion against an empty array
		// (assert.deepStrictEqual(list, [])): the array still holds its
		// declared elements.
		if sym := e.c.GetSymbolAtLocation(n); sym != nil && sym.Flags&(ast.SymbolFlagsProperty|ast.SymbolFlagsVariable|ast.SymbolFlagsAccessor) != 0 {
			if dt := e.c.GetTypeOfSymbol(sym); dt != nil && e.m.goType(dt) != "*rt.Array[rt.Void]" {
				return dt
			}
		}
	}
	if t != nil && t.Flags()&checker.TypeFlagsNever != 0 && (ast.IsPropertyAccessExpression(n) || ast.IsIdentifier(n)) {
		// Narrowed to never by contradicting assertions (assert.strictEqual
		// narrows `x.p` to each expected value in turn, and a method call
		// between them does not reset it): the declared type still holds.
		if sym := e.c.GetSymbolAtLocation(n); sym != nil && sym.Flags&(ast.SymbolFlagsProperty|ast.SymbolFlagsVariable|ast.SymbolFlagsAccessor) != 0 {
			if dt := e.c.GetTypeOfSymbol(sym); dt != nil && dt.Flags()&checker.TypeFlagsNever == 0 {
				return dt
			}
		}
	}
	return t
}

func (e *Emitter) goTypeOf(n *ast.Node) string { return e.m.goType(e.typeOf(n)) }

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

// link links pkg into the program for its init side effects (a Node
// built-in registering itself for require/import of a specifier).
func (e *Emitter) link(pkg string) { e.links[pkg] = true }

func (e *Emitter) countReferences(root *ast.Node) {
	var visit func(n *ast.Node) bool
	visit = func(n *ast.Node) bool {
		if ast.IsTypeNode(n) && !ast.IsExpressionWithTypeArguments(n) {
			// A use in a type (typeof x) does not use the Go variable.
			return false
		}
		if ast.IsIdentifier(n) {
			p := n.Parent
			isDeclName := p != nil && (ast.IsVariableDeclaration(p) || ast.IsParameterDeclaration(p) || ast.IsBindingElement(p)) && p.Name() == n
			if !isDeclName {
				if p != nil && ast.IsShorthandPropertyAssignment(p) && p.Name() == n {
					// { name }: a read of the variable name, not the property.
					if s := e.c.GetShorthandAssignmentValueSymbol(p); s != nil {
						e.refs[s]++
					}
				} else if p != nil && ast.IsPropertyAccessExpression(p) && p.Expression() == n && e.isEnumObject(n) {
					// Enum.Member is emitted as the member's constant.
				} else if s := e.c.GetSymbolAtLocation(n); s != nil {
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

// isTypeOnlyImportOrExport reports whether an ImportDeclaration or
// ExportDeclaration is erased at runtime (`import type`, `export type`, or a
// named import/export whose specifiers are all `type`-only).
func isTypeOnlyImportOrExport(s *ast.Node) bool {
	if ast.IsExclusivelyTypeOnlyImportOrExport(s) {
		return true
	}
	switch s.Kind {
	case ast.KindImportDeclaration:
		ic := s.AsImportDeclaration().ImportClause
		if ic == nil {
			return false
		}
		cn := ic.AsImportClause()
		if cn.Name() != nil || cn.NamedBindings == nil || !ast.IsNamedImports(cn.NamedBindings) {
			return false
		}
		elems := cn.NamedBindings.AsNamedImports().Elements.Nodes
		if len(elems) == 0 {
			return false
		}
		for _, el := range elems {
			if !el.AsImportSpecifier().IsTypeOnly {
				return false
			}
		}
		return true
	case ast.KindExportDeclaration:
		ed := s.AsExportDeclaration()
		if ed.ExportClause == nil || !ast.IsNamedExports(ed.ExportClause) {
			return false
		}
		elems := ed.ExportClause.AsNamedExports().Elements.Nodes
		if len(elems) == 0 {
			return false
		}
		for _, el := range elems {
			if !el.AsExportSpecifier().IsTypeOnly {
				return false
			}
		}
		return true
	}
	return false
}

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
	var topStmts func(stmts []*ast.Node)
	topStmts = func(stmts []*ast.Node) {
		for _, s := range stmts {
			switch {
			case flatNamespace(s) && !namespaceMerged(s):
				inner, _ := namespaceBody(s, "")
				topStmts(inner)
			case ast.IsFunctionDeclaration(s):
				e.guard(s, func() { e.functionDeclaration(s) })
			case ast.IsClassDeclaration(s):
				e.guard(s, func() { e.classDeclaration(s) })
				if e.hasLateStatics(s) {
					body = append(body, s)
				}
			case ast.IsInterfaceDeclaration(s) || ast.IsTypeAliasDeclaration(s):
			case ast.IsEnumDeclaration(s):
				if name := e.plan.nameOf(s); name != "" {
					e.pkgLines = append(e.pkgLines, "var "+name+" rt.Value")
				}
				body = append(body, s)
			case ast.IsImportDeclaration(s) || ast.IsExportDeclaration(s):
				// Imports run first, in order, before the module's own code.
				// Type-only imports and exports are erased at runtime and must not
				// create runtime initialization edges (which can introduce false cycles).
				if isTypeOnlyImportOrExport(s) {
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
							t := e.paramType(el)
							if e.missingElementLocal(el) {
								t = Dyn
							}
							e.pkgLines = append(e.pkgLines, fmt.Sprintf("var %s %s", e.plan.nameOf(el), t))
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
	}
	topStmts(e.sf.Statements.Nodes)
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
		ws := dep.spec
		call := ws.Alias + ".Init()"
		if e.plan.ws != nil && dep.file != nil {
			if owner := e.plan.ws.byFile[dep.file]; owner != nil && owner.byFile[dep.file] != nil {
				call = ws.Alias + "." + owner.byFile[dep.file].InitFunc + "()"
			}
		}
		if seenWs[call] {
			continue
		}
		seenWs[call] = true
		e.useAlias(ws.Alias, ws.Package)
		e.line("%s", call)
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
			if ast.IsClassDeclaration(s) {
				e.staticInits(s)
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
	usesRT := usesQualifier(bodyText, "rt")
	for i := range e.imports {
		if i == "scriptgo/rt" && !usesRT {
			continue
		}
		imports = append(imports, "\t\""+i+"\"")
	}
	haveAlias := map[string]bool{"rt": true}
	for alias, pkg := range e.importAliases {
		if usesQualifier(bodyText, alias) {
			imports = append(imports, "\t"+alias+" \""+pkg+"\"")
			haveAlias[alias] = true
		}
	}
	for pkg := range e.links {
		linked := false
		for alias, p := range e.importAliases {
			linked = linked || (p == pkg && haveAlias[alias])
		}
		if !linked {
			imports = append(imports, "\t_ \""+pkg+"\"")
		}
	}
	// Types taken from another package's plan can name packages this file
	// never imported itself.
	imports = append(imports, e.plan.usedAliasImports(bodyText, haveAlias)...)
	sort.Strings(imports)
	pkgName := e.plan.PackageName
	if pkgName == "" {
		pkgName = "main"
	}
	out := []string{"// Code generated by scriptgo from " + filepath.Base(e.sf.FileName()) + ". DO NOT EDIT.", "", "package " + pkgName}
	if len(imports) > 0 {
		out = append(out, "", "import (")
		out = append(out, imports...)
		out = append(out, ")")
	}
	out = append(out, "")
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
			if e.indent == 0 {
				// A declaration at file scope: Go has no statement here.
				e.line("// scriptgo: unsupported at %s:%d", filepath.Base(e.sf.FileName()), e.lineNumber(n))
			} else {
				e.line("panic(\"scriptgo: unsupported at %s:%d\")", filepath.Base(e.sf.FileName()), e.lineNumber(n))
			}
		}
	}()
	f()
}

func (e *Emitter) declaredType(d *ast.Node) string {
	if isProxyVariable(d) || e.castWriteLocal(d) || e.isLibProtoMethodInit(d) {
		return Dyn
	}
	if e.missingElementLocal(d) || e.typeofTestedDynRead(d) {
		return Dyn
	}
	if t := e.initStructView(d); t != "" {
		return t
	}
	if t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); t != "" {
		return t
	}
	return Dyn
}

// initStructView is the Go type of a variable annotated with an object type
// literal (`const out: { errors?: E[] } = container || {}`) whose
// initializer is a named struct having every annotated property: that
// struct's type, so the variable is the initializer's object, not a copy of
// it with fewer fields (writes through it reach the original).
func (e *Emitter) initStructView(d *ast.Node) string {
	if !ast.IsVariableDeclaration(d) || d.Type() == nil || !ast.IsTypeLiteralNode(d.Type()) || d.Initializer() == nil {
		return ""
	}
	declT := e.m.goType(e.c.GetTypeAtLocation(d.Name()))
	ds := e.plan.structOf(declT)
	if ds == nil {
		return ""
	}
	src := ast.SkipParentheses(d.Initializer())
	if ast.IsBinaryExpression(src) {
		switch src.AsBinaryExpression().OperatorToken.Kind {
		case ast.KindBarBarToken, ast.KindQuestionQuestionToken:
			src = ast.SkipParentheses(src.AsBinaryExpression().Left)
		}
	}
	srcT := e.m.goType(e.c.GetNonNullableType(e.typeOf(src)))
	ss := e.plan.structOf(srcT)
	if ss == nil || ss == ds {
		return ""
	}
	for name, f := range ds.fieldMap {
		sf, ok := ss.fieldMap[name]
		if !ok || sf.typ != f.typ {
			return ""
		}
	}
	return srcT
}

// missingElementLocal reports an unannotated variable initialized with an
// element of a record or array (`const v = map[key]`) that the program then
// tests for undefined or null: TypeScript types it as the element type, but
// it holds undefined when the key is absent, so it is a dynamic value
// initialized through maybeMissing.
func (e *Emitter) missingElementLocal(d *ast.Node) bool {
	if ast.IsBindingElement(d) {
		be := d.AsBindingElement()
		if be.DotDotDotToken != nil || be.Initializer != nil || d.Name() == nil || !ast.IsIdentifier(d.Name()) {
			return false
		}
		pat := d.Parent
		if pat == nil || !ast.IsArrayBindingPattern(pat) || pat.Parent == nil || !ast.IsVariableDeclaration(pat.Parent) {
			return false
		}
		vd := pat.Parent
		if vd.Initializer() == nil || vd.Parent == nil || vd.Parent.Flags&ast.NodeFlagsConst == 0 {
			return false
		}
		if vs := vd.Parent.Parent; vs != nil && ast.IsVariableStatement(vs) && ast.HasSyntacticModifier(vs, ast.ModifierFlagsExport) {
			return false
		}
		if t := e.m.goType(e.typeOf(vd.Initializer())); !hasPrefix(t, "*rt.Array[") && t != Dyn {
			return false
		}
	} else {
		if !ast.IsVariableDeclaration(d) || d.Type() != nil || !ast.IsIdentifier(d.Name()) ||
			d.Parent == nil || d.Parent.Flags&ast.NodeFlagsConst == 0 {
			return false
		}
		init := d.Initializer()
		for init != nil && ast.IsParenthesizedExpression(init) {
			init = init.Expression()
		}
		if init == nil || ast.IsOptionalChain(init) {
			return false
		}
		var obj *ast.Node
		switch {
		case ast.IsElementAccessExpression(init):
			obj = init.Expression()
			if t := e.m.goType(e.typeOf(obj)); !hasPrefix(t, "*rt.Record[") && !hasPrefix(t, "*rt.Array[") && t != Dyn && t != "string" {
				// (a dynamic object too: a regular expression's match, whose
				// groups TypeScript types as string, may hold undefined)
				return false
			}
		case ast.IsPropertyAccessExpression(init):
			obj = init.Expression()
			if t := e.m.goType(e.typeOf(obj)); !hasPrefix(t, "*rt.Record[") {
				return false
			}
		default:
			return false
		}
	}
	if t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); t == Dyn || t == "" || hasPrefix(t, "rt.Opt[") || strings.HasPrefix(t, "*") && !strings.HasPrefix(t, "*rt.") {
		// Dynamic already, Opt[T], or a pointer whose nil is undefined.
		return false
	}
	sym := e.c.GetSymbolAtLocation(d.Name())
	scope := d.Parent
	for scope != nil && !ast.IsBlock(scope) && !ast.IsSourceFile(scope) {
		scope = scope.Parent
	}
	if sym == nil || scope == nil {
		return false
	}
	if v, ok := e.missingLocals[d]; ok {
		return v
	}
	isSym := func(x *ast.Node) bool {
		for x != nil && ast.IsParenthesizedExpression(x) {
			x = x.Expression()
		}
		if x == nil || !ast.IsIdentifier(x) {
			return false
		}
		if x.Parent != nil && ast.IsShorthandPropertyAssignment(x.Parent) && x.Parent.Name() == x {
			return e.c.GetShorthandAssignmentValueSymbol(x.Parent) == sym
		}
		return e.c.GetSymbolAtLocation(x) == sym
	}
	isNullish := func(x *ast.Node) bool {
		return x.Kind == ast.KindNullKeyword || ast.IsIdentifier(x) && x.Text() == "undefined" ||
			ast.IsVoidExpression(x)
	}
	found := false
	var visit func(x *ast.Node) bool
	visit = func(x *ast.Node) bool {
		if found {
			return true
		}
		if ast.IsBinaryExpression(x) {
			be := x.AsBinaryExpression()
			switch be.OperatorToken.Kind {
			case ast.KindEqualsEqualsEqualsToken, ast.KindExclamationEqualsEqualsToken, ast.KindEqualsEqualsToken, ast.KindExclamationEqualsToken:
				if isSym(be.Left) && isNullish(be.Right) || isSym(be.Right) && isNullish(be.Left) {
					found = true
				}
			case ast.KindQuestionQuestionToken:
				if isSym(be.Left) {
					found = true
				}
			}
		}
		if ast.IsTypeOfExpression(x) && isSym(x.Expression()) {
			found = true
		}
		if isSym(x) && x != d.Name() && e.optionalSlot(x) {
			// Passed on where undefined is a value of its own (an optional
			// property): an absent element stays absent.
			found = true
		}
		x.ForEachChild(visit)
		return found
	}
	visit(scope)
	if e.missingLocals == nil {
		e.missingLocals = map[*ast.Node]bool{}
	}
	e.missingLocals[d] = found
	return found
}

// typeofTestedDynRead reports an unannotated const read from a dynamic
// value (`const v = settings?.[field]`, settings parsed JSON) that the code
// then checks with typeof: TypeScript types it as declared, but it holds
// whatever the data has, and the check must see that, so it stays dynamic.
func (e *Emitter) typeofTestedDynRead(d *ast.Node) bool {
	if !ast.IsVariableDeclaration(d) || d.Type() != nil || !ast.IsIdentifier(d.Name()) ||
		d.Parent == nil || d.Parent.Flags&ast.NodeFlagsConst == 0 {
		return false
	}
	init := d.Initializer()
	for init != nil && ast.IsParenthesizedExpression(init) {
		init = init.Expression()
	}
	if init == nil || !ast.IsElementAccessExpression(init) && !ast.IsPropertyAccessExpression(init) {
		return false
	}
	if e.m.goType(e.typeOf(init.Expression())) != Dyn {
		return false
	}
	switch t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); {
	case t == Dyn || t == "":
		return false
	case t == "float64" || t == "string" || t == "bool" || strings.HasPrefix(t, "rt.Opt["):
	default:
		return false
	}
	if v, ok := e.typeofLocals[d]; ok {
		return v
	}
	sym := e.c.GetSymbolAtLocation(d.Name())
	scope := d.Parent
	for scope != nil && !ast.IsBlock(scope) && !ast.IsSourceFile(scope) {
		scope = scope.Parent
	}
	found := false
	if sym != nil && scope != nil {
		var visit func(x *ast.Node) bool
		visit = func(x *ast.Node) bool {
			if found {
				return true
			}
			if ast.IsTypeOfExpression(x) {
				ex := x.Expression()
				for ast.IsParenthesizedExpression(ex) {
					ex = ex.Expression()
				}
				if ast.IsIdentifier(ex) && e.c.GetSymbolAtLocation(ex) == sym {
					found = true
				}
			}
			x.ForEachChild(visit)
			return found
		}
		visit(scope)
	}
	if e.typeofLocals == nil {
		e.typeofLocals = map[*ast.Node]bool{}
	}
	e.typeofLocals[d] = found
	return found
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
	name  string
	typ   string
	init  *ast.Node
	param *ast.Node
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
				if nilable(t) || e.plan.unionOf(t) != nil {
					s.prologue = append(s.prologue, "if "+name+" == nil { "+name+" = "+initExpr+" }")
				} else if t == Dyn {
					s.prologue = append(s.prologue, "if rt.IsUndefined("+name+") { "+name+" = "+initExpr+" }")
				}
			}
			s.patterns = append(s.patterns, paramPattern{pattern: p.Name(), arg: expr{c: name, t: t}})
			continue
		}
		name := GoName(p.Name().Text())
		t := e.paramType(p)
		if pd.DotDotDotToken != nil {
			if t == Dyn {
				// ...args: a union of tuples (Parameters<A | B>): the
				// arguments as a dynamic array.
				s.names = append(s.names, name)
				s.types = append(s.types, "..."+Dyn)
				parts = append(parts, name+"_rest ..."+Dyn)
				s.prologue = append(s.prologue, "var "+name+" rt.Value = rt.NewArray("+name+"_rest...)")
				continue
			}
			if !hasPrefix(t, "*rt.Array[") {
				e.fail(p, "rest parameter of type "+t)
			}
			el := t[len("*rt.Array[") : len(t)-1]
			s.names = append(s.names, name)
			s.types = append(s.types, "..."+el)
			parts = append(parts, name+"_rest ..."+el)
			s.prologue = append(s.prologue, name+" := rt.NewArray("+name+"_rest...)")
			continue
		}
		// An optional parameter keeps its type with undefined, which is a nil
		// pointer or rt.Value. A parameter with a caller-safe default has the
		// type without undefined; a callee-scoped default arrives as rt.Opt[T].
		if pd.Initializer != nil && !e.callerSafe(pd.Initializer) {
			optT := "rt.Opt[" + t + "]"
			if _, alreadyOpt := isOptType(t); alreadyOpt {
				optT = t
			}
			s.names = append(s.names, name+"_opt")
			s.types = append(s.types, optT)
			parts = append(parts, name+"_opt "+optT)
			s.defaults = append(s.defaults, paramDefault{name: name, typ: t, init: pd.Initializer, param: p})
			continue
		}
		s.names = append(s.names, name)
		s.types = append(s.types, t)
		parts = append(parts, name+" "+t)
		// An explicit undefined argument also takes the default.
		if pd.Initializer != nil {
			initExpr := e.coerce(e.expr(pd.Initializer), t, pd.Initializer)
			if nilable(t) || e.plan.unionOf(t) != nil {
				s.prologue = append(s.prologue, "if "+name+" == nil { "+name+" = "+initExpr+" }")
			} else if t == Dyn {
				s.prologue = append(s.prologue, "if rt.IsUndefined("+name+") { "+name+" = "+initExpr+" }")
			}
		}
	}
	s.params = strings.Join(parts, ", ")
	s.ret = e.m.goType(e.c.GetReturnTypeOfSignature(sig))
	if e.plan.readsArgc(n) {
		if lines, ok := e.argumentsCount(n, s.names, s.types); ok {
			s.prologue = append(append(lines, "_ = arguments_length"), s.prologue...)
		}
	}
	return s
}

// paramType is the Go type of a parameter declaration.
func (e *Emitter) paramType(p *ast.Node) string {
	if e.isReadonlyArrayParam(p) {
		return ReadonlyArrayType
	}
	if e.isDynRecordParam(p) {
		return Dyn
	}
	if t := e.goTypeOf(p.Name()); t != "" {
		return t
	}
	return Dyn
}

// isReadonlyArrayParam reports whether parameter p of a function declaration
// can take rt.ReadonlyArray instead of *rt.Array[rt.Value], avoiding
// rt.ToValueArray copies at call sites while preserving exact semantics.
func (e *Emitter) isReadonlyArrayParam(p *ast.Node) bool {
	if p == nil || !ast.IsParameterDeclaration(p) || !ast.IsIdentifier(p.Name()) {
		return false
	}
	if v, ok := e.plan.roArrayParam[p]; ok {
		return v
	}
	// Mark false before computing to break any re-entrancy via keepsGoGenerics.
	e.plan.roArrayParam[p] = false
	res := e.computeReadonlyArrayParam(p)
	e.plan.roArrayParam[p] = res
	return res
}

func (e *Emitter) hasReadonlyArrayParam(fn *ast.Node) bool {
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil {
		return false
	}
	for _, p := range fn.Parameters() {
		if e.isReadonlyArrayParam(p) {
			return true
		}
	}
	return false
}

func (p *Plan) isFnUsedAsValue(sym *ast.Symbol) bool {
	if sym == nil {
		return true
	}
	if p.fnUsedAsVal == nil {
		p.fnUsedAsVal = map[*ast.Symbol]bool{}
		var walk func(x *ast.Node) bool
		walk = func(x *ast.Node) bool {
			if ast.IsIdentifier(x) {
				par := x.Parent
				if par == nil {
					return false
				}
				switch {
				case ast.IsFunctionDeclaration(par) && par.Name() == x:
					return false
				case ast.IsParameterDeclaration(par) && par.Name() == x:
					return false
				case ast.IsVariableDeclaration(par) && par.Name() == x:
					return false
				case ast.IsPropertyAssignment(par) && par.Name() == x:
					return false
				case ast.IsBindingElement(par) && par.PropertyName() == x:
					return false
				case ast.IsTypeNode(par) || ast.IsTypeReferenceNode(par) || ast.IsImportSpecifier(par) || ast.IsImportClause(par) || ast.IsNamespaceImport(par):
					return false
				}
				// Direct call target: foo(...) or ns.foo(...)
				cur := x
				pnode := par
				for pnode != nil && ast.IsParenthesizedExpression(pnode) {
					cur = pnode
					pnode = pnode.Parent
				}
				if pnode != nil && ast.IsCallExpression(pnode) && pnode.Expression() == cur {
					return false
				}
				if ast.IsPropertyAccessExpression(par) && par.Name() == x {
					pa := par
					p2 := pa.Parent
					for p2 != nil && ast.IsParenthesizedExpression(p2) {
						pa = p2
						p2 = p2.Parent
					}
					if p2 != nil && ast.IsCallExpression(p2) && p2.Expression() == pa {
						return false
					}
				}
				s := p.c.GetSymbolAtLocation(x)
				if s == nil {
					return false
				}
				if s.Flags&ast.SymbolFlagsAlias != 0 {
					if a := p.c.GetAliasedSymbol(s); a != nil {
						s = a
					}
				}
				if s.Flags&ast.SymbolFlagsFunction != 0 {
					p.fnUsedAsVal[s] = true
				}
				return false
			}
			return x.ForEachChild(walk)
		}
		for _, sf := range p.program.GetSourceFiles() {
			if sf.IsDeclarationFile {
				continue
			}
			walk(sf.AsNode())
		}
	}
	return p.fnUsedAsVal[sym]
}

func (e *Emitter) computeReadonlyArrayParam(p *ast.Node) bool {
	pd := p.AsParameterDeclaration()
	if pd.DotDotDotToken != nil || pd.Initializer != nil {
		return false
	}
	if _, ov := e.paramTypeOverride[p]; ov {
		return false
	}
	fn := p.Parent
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil || fn.Name() == nil {
		return false
	}
	sf := ast.GetSourceFileOfNode(fn)
	if sf == nil || sf.IsDeclarationFile {
		return false
	}
	if fnSym := e.c.GetSymbolAtLocation(fn.Name()); fnSym == nil || e.plan.isFnUsedAsValue(fnSym) {
		return false
	}
	if len(fn.TypeParameters()) > 0 && e.keepsGoGenerics(fn) {
		return false
	}
	savedErase := e.m.eraseTypeParams
	if len(fn.TypeParameters()) > 0 {
		e.m.eraseTypeParams = true
	}
	baseT := e.goTypeOf(p.Name())
	e.m.eraseTypeParams = savedErase
	if baseT != "*rt.Array[rt.Value]" {
		return false
	}
	pSym := e.c.GetSymbolAtLocation(p.Name())
	if pSym == nil {
		return false
	}

	isWrittenTarget := func(node *ast.Node) bool {
		par := node.Parent
		for par != nil && (ast.IsParenthesizedExpression(par) || par.Kind == ast.KindNonNullExpression) {
			node = par
			par = par.Parent
		}
		if par == nil {
			return false
		}
		if ast.IsBinaryExpression(par) && ast.IsAssignmentOperator(par.AsBinaryExpression().OperatorToken.Kind) && par.AsBinaryExpression().Left == node {
			return true
		}
		if ast.IsPrefixUnaryExpression(par) {
			op := par.AsPrefixUnaryExpression().Operator
			if op == ast.KindPlusPlusToken || op == ast.KindMinusMinusToken {
				return true
			}
		}
		if ast.IsPostfixUnaryExpression(par) {
			return true
		}
		if par.Kind == ast.KindDeleteExpression {
			return true
		}
		if ast.IsForInOrOfStatement(par) && par.AsForInOrOfStatement().Initializer == node {
			return true
		}
		return false
	}

	inBoolContext := func(node *ast.Node) bool {
		for node != nil && node.Parent != nil {
			par := node.Parent
			switch {
			case ast.IsParenthesizedExpression(par) || par.Kind == ast.KindNonNullExpression:
				node = par
				continue
			case ast.IsPrefixUnaryExpression(par) && par.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
				return true
			case ast.IsIfStatement(par) && par.AsIfStatement().Expression == node:
				return true
			case ast.IsConditionalExpression(par) && par.AsConditionalExpression().Condition == node:
				return true
			case (par.Kind == ast.KindWhileStatement || par.Kind == ast.KindDoStatement) && par.Expression() == node:
				return true
			case ast.IsForStatement(par) && par.AsForStatement().Condition == node:
				return true
			case ast.IsBinaryExpression(par):
				op := par.AsBinaryExpression().OperatorToken.Kind
				if op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken {
					node = par
					continue
				}
				return false
			default:
				return false
			}
		}
		return false
	}

	isNullishLit := func(x *ast.Node) bool {
		x = ast.SkipParentheses(x)
		return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
	}

	ok := true
	used := false
	var walk func(x *ast.Node) bool
	walk = func(x *ast.Node) bool {
		if !ok {
			return true
		}
		if ast.IsIdentifier(x) {
			par := x.Parent
			if par != nil {
				if ast.IsPropertyAccessExpression(par) && par.Name() == x {
					return false
				}
				if ast.IsPropertyAssignment(par) && par.Name() == x {
					return false
				}
				if ast.IsBindingElement(par) && par.PropertyName() == x {
					return false
				}
				if ast.IsTypeNode(par) || ast.IsTypeReferenceNode(par) {
					return false
				}
			}
			if e.c.GetSymbolAtLocation(x) == pSym {
				used = true
				cur := x
				pnode := cur.Parent
				for pnode != nil && (ast.IsParenthesizedExpression(pnode) || pnode.Kind == ast.KindNonNullExpression) {
					cur = pnode
					pnode = pnode.Parent
				}
				if pnode == nil {
					ok = false
					return true
				}
				switch {
				case ast.IsPropertyAccessExpression(pnode) && pnode.Expression() == cur && pnode.Name().Text() == "length" && !isWrittenTarget(pnode):
					return false
				case ast.IsElementAccessExpression(pnode) && pnode.Expression() == cur && !isWrittenTarget(pnode):
					return false
				case ast.IsIfStatement(pnode) && pnode.AsIfStatement().Expression == cur:
					return false
				case ast.IsConditionalExpression(pnode) && pnode.AsConditionalExpression().Condition == cur:
					return false
				case (pnode.Kind == ast.KindWhileStatement || pnode.Kind == ast.KindDoStatement) && pnode.Expression() == cur:
					return false
				case ast.IsForStatement(pnode) && pnode.AsForStatement().Condition == cur:
					return false
				case ast.IsPrefixUnaryExpression(pnode) && pnode.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
					return false
				case ast.IsBinaryExpression(pnode):
					be := pnode.AsBinaryExpression()
					op := be.OperatorToken.Kind
					if (op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken) && be.Left == cur && inBoolContext(pnode) {
						return false
					}
					if op == ast.KindEqualsEqualsEqualsToken || op == ast.KindExclamationEqualsEqualsToken ||
						op == ast.KindEqualsEqualsToken || op == ast.KindExclamationEqualsToken {
						other := be.Right
						if be.Right == cur {
							other = be.Left
						}
						if isNullishLit(other) {
							return false
						}
					}
					ok = false
					return true
				default:
					ok = false
					return true
				}
			}
			return false
		}
		return x.ForEachChild(walk)
	}
	walk(fn.Body())
	return ok && used
}

// isDynRecordParam reports whether parameter p of a function declaration
// (typed as *rt.Record[rt.Value]) is only used with dynamic object operations
// (Object.hasOwn, *.prototype.*.call(p, ...), Object.keys/values/entries, `in`,
// `for..in`, nullish/truthiness checks). Taking rt.Value avoids RecordFromDyn
// and struct/record conversions at call sites while preserving exact semantics.
func (e *Emitter) isDynRecordParam(p *ast.Node) bool {
	if p == nil || !ast.IsParameterDeclaration(p) || !ast.IsIdentifier(p.Name()) {
		return false
	}
	if v, ok := e.plan.dynRecordParam[p]; ok {
		return v
	}
	e.plan.dynRecordParam[p] = false
	res := e.computeDynRecordParam(p)
	e.plan.dynRecordParam[p] = res
	return res
}

func (e *Emitter) hasDynRecordParam(fn *ast.Node) bool {
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil {
		return false
	}
	for _, p := range fn.Parameters() {
		if e.isDynRecordParam(p) {
			return true
		}
	}
	return false
}

func (e *Emitter) computeDynRecordParam(p *ast.Node) bool {
	if e.plan.Exported {
		return false
	}
	pd := p.AsParameterDeclaration()
	if pd.DotDotDotToken != nil || pd.Initializer != nil {
		return false
	}
	if _, ov := e.paramTypeOverride[p]; ov {
		return false
	}
	fn := p.Parent
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil || fn.Name() == nil {
		return false
	}
	sf := ast.GetSourceFileOfNode(fn)
	if sf == nil || sf.IsDeclarationFile {
		return false
	}
	if fnSym := e.c.GetSymbolAtLocation(fn.Name()); fnSym == nil || len(fnSym.Declarations) > 1 || e.plan.isFnUsedAsValue(fnSym) {
		return false
	}
	if len(fn.TypeParameters()) > 0 && e.keepsGoGenerics(fn) {
		return false
	}
	savedErase := e.m.eraseTypeParams
	if len(fn.TypeParameters()) > 0 {
		e.m.eraseTypeParams = true
	}
	baseT := e.goTypeOf(p.Name())
	e.m.eraseTypeParams = savedErase
	if baseT != "*rt.Record[rt.Value]" {
		return false
	}
	pSym := e.c.GetSymbolAtLocation(p.Name())
	if pSym == nil {
		return false
	}

	inBoolContext := func(node *ast.Node) bool {
		for node != nil && node.Parent != nil {
			par := node.Parent
			switch {
			case ast.IsParenthesizedExpression(par) || par.Kind == ast.KindNonNullExpression:
				node = par
				continue
			case ast.IsPrefixUnaryExpression(par) && par.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
				return true
			case ast.IsIfStatement(par) && par.AsIfStatement().Expression == node:
				return true
			case ast.IsConditionalExpression(par) && par.AsConditionalExpression().Condition == node:
				return true
			case (par.Kind == ast.KindWhileStatement || par.Kind == ast.KindDoStatement) && par.Expression() == node:
				return true
			case ast.IsForStatement(par) && par.AsForStatement().Condition == node:
				return true
			case ast.IsBinaryExpression(par):
				op := par.AsBinaryExpression().OperatorToken.Kind
				if op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken {
					node = par
					continue
				}
				return false
			default:
				return false
			}
		}
		return false
	}

	isNullishLit := func(x *ast.Node) bool {
		x = ast.SkipParentheses(x)
		return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
	}

	ok := true
	used := false
	var walk func(x *ast.Node) bool
	walk = func(x *ast.Node) bool {
		if !ok {
			return true
		}
		if ast.IsIdentifier(x) {
			par := x.Parent
			if par != nil {
				if ast.IsPropertyAccessExpression(par) && par.Name() == x {
					return false
				}
				if ast.IsPropertyAssignment(par) && par.Name() == x {
					return false
				}
				if ast.IsBindingElement(par) && par.PropertyName() == x {
					return false
				}
				if ast.IsTypeNode(par) || ast.IsTypeReferenceNode(par) {
					return false
				}
			}
			if e.c.GetSymbolAtLocation(x) == pSym {
				used = true
				cur := x
				pnode := cur.Parent
				for pnode != nil && (ast.IsParenthesizedExpression(pnode) || pnode.Kind == ast.KindNonNullExpression) {
					cur = pnode
					pnode = pnode.Parent
				}
				if pnode == nil {
					ok = false
					return true
				}
				switch {
				case ast.IsCallExpression(pnode):
					args := pnode.Arguments()
					if len(args) > 0 && args[0] == cur {
						callee := ast.SkipParentheses(pnode.Expression())
						if ast.IsPropertyAccessExpression(callee) {
							mName := callee.Name().Text()
							if mName == "call" {
								m := callee.Expression()
								if d := e.plan.declarationOf(e.c.GetSymbolAtLocation(m)); ast.IsIdentifier(m) && d != nil && d.Parent != nil &&
									d.Parent.Flags&ast.NodeFlagsConst != 0 && e.isLibProtoMethodInit(d) {
									return false
								}
								if ast.IsPropertyAccessExpression(m) && ast.IsPropertyAccessExpression(m.Expression()) && m.Expression().Name().Text() == "prototype" {
									return false
								}
							}
							if e.libIdentifierIs(callee.Expression(), "Object") {
								switch mName {
								case "hasOwn", "keys", "values", "entries", "getOwnPropertyNames", "getPrototypeOf", "isFrozen", "getOwnPropertyDescriptor", "getOwnPropertyDescriptors":
									return false
								}
							}
						}
					}
					ok = false
					return true
				case pnode.Kind == ast.KindForInStatement && pnode.Expression() == cur:
					return false
				case ast.IsIfStatement(pnode) && pnode.AsIfStatement().Expression == cur:
					return false
				case ast.IsConditionalExpression(pnode) && pnode.AsConditionalExpression().Condition == cur:
					return false
				case (pnode.Kind == ast.KindWhileStatement || pnode.Kind == ast.KindDoStatement) && pnode.Expression() == cur:
					return false
				case ast.IsForStatement(pnode) && pnode.AsForStatement().Condition == cur:
					return false
				case ast.IsPrefixUnaryExpression(pnode) && pnode.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
					return false
				case ast.IsBinaryExpression(pnode):
					be := pnode.AsBinaryExpression()
					op := be.OperatorToken.Kind
					if op == ast.KindInKeyword && be.Right == cur {
						return false
					}
					if (op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken) && be.Left == cur && inBoolContext(pnode) {
						return false
					}
					if op == ast.KindEqualsEqualsEqualsToken || op == ast.KindExclamationEqualsEqualsToken ||
						op == ast.KindEqualsEqualsToken || op == ast.KindExclamationEqualsToken {
						other := be.Right
						if be.Right == cur {
							other = be.Left
						}
						if isNullishLit(other) {
							return false
						}
					}
					ok = false
					return true
				default:
					ok = false
					return true
				}
			}
			return false
		}
		return x.ForEachChild(walk)
	}
	walk(fn.Body())
	return ok && used
}

// isDeclaredFieldsOnlyParam reports whether parameter p of a function
// declaration is a generated struct pointer whose body only reads its declared
// fields (and nullish/truthiness checks), never observing X_rest, X_keys,
// mutation, or object identity. Callers passing a larger struct can then use a
// shallow field-only projection (structConvShallow) instead of copying all
// extra fields into X_rest.
func (e *Emitter) isDeclaredFieldsOnlyParam(p *ast.Node) bool {
	if p == nil || !ast.IsParameterDeclaration(p) || !ast.IsIdentifier(p.Name()) {
		return false
	}
	if v, ok := e.plan.fieldsOnlyParam[p]; ok {
		return v
	}
	e.plan.fieldsOnlyParam[p] = false
	res := e.computeDeclaredFieldsOnlyParam(p)
	e.plan.fieldsOnlyParam[p] = res
	return res
}

func (e *Emitter) computeDeclaredFieldsOnlyParam(p *ast.Node) bool {
	pd := p.AsParameterDeclaration()
	if pd.DotDotDotToken != nil || pd.Initializer != nil {
		return false
	}
	fn := p.Parent
	if fn == nil || !ast.IsFunctionDeclaration(fn) || fn.Body() == nil {
		return false
	}
	sf := ast.GetSourceFileOfNode(fn)
	if sf == nil || sf.IsDeclarationFile {
		return false
	}
	st := e.plan.structOf(e.goTypeOf(p.Name()))
	if st == nil {
		return false
	}
	pSym := e.c.GetSymbolAtLocation(p.Name())
	if pSym == nil {
		return false
	}

	isWrittenTarget := func(node *ast.Node) bool {
		par := node.Parent
		for par != nil && (ast.IsParenthesizedExpression(par) || par.Kind == ast.KindNonNullExpression) {
			node = par
			par = par.Parent
		}
		if par == nil {
			return false
		}
		if ast.IsBinaryExpression(par) && ast.IsAssignmentOperator(par.AsBinaryExpression().OperatorToken.Kind) && par.AsBinaryExpression().Left == node {
			return true
		}
		if ast.IsPrefixUnaryExpression(par) {
			op := par.AsPrefixUnaryExpression().Operator
			if op == ast.KindPlusPlusToken || op == ast.KindMinusMinusToken {
				return true
			}
		}
		if ast.IsPostfixUnaryExpression(par) {
			return true
		}
		if par.Kind == ast.KindDeleteExpression {
			return true
		}
		if ast.IsForInOrOfStatement(par) && par.AsForInOrOfStatement().Initializer == node {
			return true
		}
		return false
	}

	inBoolContext := func(node *ast.Node) bool {
		for node != nil && node.Parent != nil {
			par := node.Parent
			switch {
			case ast.IsParenthesizedExpression(par) || par.Kind == ast.KindNonNullExpression:
				node = par
				continue
			case ast.IsPrefixUnaryExpression(par) && par.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
				return true
			case ast.IsIfStatement(par) && par.AsIfStatement().Expression == node:
				return true
			case ast.IsConditionalExpression(par) && par.AsConditionalExpression().Condition == node:
				return true
			case (par.Kind == ast.KindWhileStatement || par.Kind == ast.KindDoStatement) && par.Expression() == node:
				return true
			case ast.IsForStatement(par) && par.AsForStatement().Condition == node:
				return true
			case ast.IsBinaryExpression(par):
				op := par.AsBinaryExpression().OperatorToken.Kind
				if op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken {
					node = par
					continue
				}
				return false
			default:
				return false
			}
		}
		return false
	}

	isNullishLit := func(x *ast.Node) bool {
		x = ast.SkipParentheses(x)
		return x.Kind == ast.KindNullKeyword || (ast.IsIdentifier(x) && x.Text() == "undefined")
	}

	ok := true
	used := false
	var walk func(x *ast.Node) bool
	walk = func(x *ast.Node) bool {
		if !ok {
			return true
		}
		if ast.IsIdentifier(x) {
			par := x.Parent
			if par != nil {
				if ast.IsPropertyAccessExpression(par) && par.Name() == x {
					return false
				}
				if ast.IsPropertyAssignment(par) && par.Name() == x {
					return false
				}
				if ast.IsBindingElement(par) && par.PropertyName() == x {
					return false
				}
				if ast.IsTypeNode(par) || ast.IsTypeReferenceNode(par) {
					return false
				}
			}
			if e.c.GetSymbolAtLocation(x) == pSym {
				used = true
				cur := x
				pnode := cur.Parent
				for pnode != nil && (ast.IsParenthesizedExpression(pnode) || pnode.Kind == ast.KindNonNullExpression) {
					cur = pnode
					pnode = pnode.Parent
				}
				if pnode == nil {
					ok = false
					return true
				}
				switch {
				case ast.IsPropertyAccessExpression(pnode) && pnode.Expression() == cur:
					if _, declared := st.fieldMap[pnode.Name().Text()]; !declared || isWrittenTarget(pnode) {
						ok = false
						return true
					}
					return false
				case ast.IsIfStatement(pnode) && pnode.AsIfStatement().Expression == cur:
					return false
				case ast.IsConditionalExpression(pnode) && pnode.AsConditionalExpression().Condition == cur:
					return false
				case (pnode.Kind == ast.KindWhileStatement || pnode.Kind == ast.KindDoStatement) && pnode.Expression() == cur:
					return false
				case ast.IsForStatement(pnode) && pnode.AsForStatement().Condition == cur:
					return false
				case ast.IsPrefixUnaryExpression(pnode) && pnode.AsPrefixUnaryExpression().Operator == ast.KindExclamationToken:
					return false
				case ast.IsBinaryExpression(pnode):
					be := pnode.AsBinaryExpression()
					op := be.OperatorToken.Kind
					if (op == ast.KindAmpersandAmpersandToken || op == ast.KindBarBarToken) && be.Left == cur && inBoolContext(pnode) {
						return false
					}
					if op == ast.KindEqualsEqualsEqualsToken || op == ast.KindExclamationEqualsEqualsToken ||
						op == ast.KindEqualsEqualsToken || op == ast.KindExclamationEqualsToken {
						other := be.Right
						if be.Right == cur {
							other = be.Left
						}
						if isNullishLit(other) {
							return false
						}
					}
					ok = false
					return true
				default:
					ok = false
					return true
				}
			}
			return false
		}
		return x.ForEachChild(walk)
	}
	walk(fn.Body())
	return ok && used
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
	e.leadingComments(n)
	if e.plan.nameOf(n) == "" {
		e.fail(n, "function without name")
	}
	tps := n.TypeParameters()
	keepGeneric := e.keepsGoGenerics(n)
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
	name := e.plan.nameOf(n)
	if tp == "" && e.plan.hooks().funcs[n] {
		// Spied on through a namespace (hooks.go): name checks name_spy.
		e.line("var %s_spy rt.Value", name)
		e.line("")
		e.line("func %s(%s)%s {", name, sig.params, retSuffix(sig.ret))
		e.emitHookBody(name+"_spy, "+name+"_spy != nil", name+"_impl", n.Name().Text(), sig, false, false)
		name += "_impl"
	}
	e.line("func %s%s(%s)%s {", name, tp, sig.params, retSuffix(sig.ret))
	e.emitFuncBody(n, n.Body(), sig)
	e.line("}")
	e.line("")
	if tp == "" {
		if st, fields, ok := e.pureThisCtor(n); ok {
			e.emitPureThisCtor(n, name, st, sig, fields)
		}
	}
}

// pureThisCtor reports whether d is a top-level void constructor function
// `function Foo(this: *Struct, ...)` whose body consists only of assignments
// `this.<declaredField> = <no-this-expr>` and `if (<no-this-cond>)` over
// declared fields of a local struct. When the assigned field sequence is in
// non-decreasing FieldOrder order (checked at types-file emit time via
// `const xctor_<name>_inOrder`), the companion `xnew_<name>` allocates and
// initializes the struct with zero KeyFresh/KeyTouchAt/KeyDone overhead.
func (e *Emitter) pureThisCtor(d *ast.Node) (*structInfo, []string, bool) {
	if d == nil || !ast.IsFunctionDeclaration(d) {
		return nil, nil, false
	}
	d = e.implOrDecl(d)
	if d.Body() == nil || !ast.IsBlock(d.Body()) || len(d.TypeParameters()) > 0 {
		return nil, nil, false
	}
	if ast.HasSyntacticModifier(d, ast.ModifierFlagsAsync) || isGeneratorNode(d) {
		return nil, nil, false
	}
	if e.plan.hooks().funcs[d] || e.plan.readsArgc(d) {
		return nil, nil, false
	}
	name := e.plan.nameOf(d)
	if name == "" || strings.Contains(name, ".") {
		return nil, nil, false
	}
	// Ensure d is emitted by functionDeclaration (top-level or non-merged flat namespace).
	par := d.Parent
	if par == nil || (!ast.IsSourceFile(par) && !(ast.IsModuleBlock(par) && flatNamespace(par.Parent) && !namespaceMerged(par.Parent))) {
		return nil, nil, false
	}
	params := d.Parameters()
	if len(params) == 0 || !ast.IsIdentifier(params[0].Name()) || params[0].Name().Text() != "this" {
		return nil, nil, false
	}
	for _, p := range params[1:] {
		pd := p.AsParameterDeclaration()
		if !ast.IsIdentifier(p.Name()) || pd.DotDotDotToken != nil || pd.Initializer != nil {
			return nil, nil, false
		}
	}
	thisT := e.paramType(params[0])
	if !strings.HasPrefix(thisT, "*") {
		return nil, nil, false
	}
	st := e.plan.structOf(thisT)
	if st == nil || st.src != nil || strings.Contains(st.name, ".") {
		return nil, nil, false
	}
	if sig := e.c.GetSignatureFromDeclaration(d); sig == nil || e.m.goType(e.c.GetReturnTypeOfSignature(sig)) != "" {
		return nil, nil, false
	}

	containsThis := func(root *ast.Node) bool {
		found := false
		var walk func(x *ast.Node) bool
		walk = func(x *ast.Node) bool {
			if found {
				return true
			}
			if x.Kind == ast.KindThisKeyword {
				found = true
				return true
			}
			return x.ForEachChild(walk)
		}
		walk(root)
		return found
	}

	var fields []string
	var checkStmt func(s *ast.Node) bool
	checkStmt = func(s *ast.Node) bool {
		switch {
		case s.Kind == ast.KindEmptyStatement:
			return true
		case ast.IsBlock(s):
			for _, sub := range s.Statements() {
				if !checkStmt(sub) {
					return false
				}
			}
			return true
		case ast.IsIfStatement(s):
			ifs := s.AsIfStatement()
			if containsThis(ifs.Expression) || !checkStmt(ifs.ThenStatement) {
				return false
			}
			if ifs.ElseStatement != nil && !checkStmt(ifs.ElseStatement) {
				return false
			}
			return true
		case ast.IsExpressionStatement(s):
			ex := ast.SkipParentheses(s.Expression())
			if !ast.IsBinaryExpression(ex) {
				return false
			}
			be := ex.AsBinaryExpression()
			if be.OperatorToken.Kind != ast.KindEqualsToken {
				return false
			}
			if !ast.IsPropertyAccessExpression(be.Left) || be.Left.Expression().Kind != ast.KindThisKeyword {
				return false
			}
			if cls, _ := e.hookedMethodAt(be.Left); cls != nil {
				return false
			}
			prop := be.Left.Name().Text()
			if _, ok := st.fieldMap[prop]; !ok {
				return false
			}
			if containsThis(be.Right) {
				return false
			}
			fields = append(fields, prop)
			return true
		default:
			return false
		}
	}
	if !checkStmt(d.Body()) || len(fields) == 0 {
		return nil, nil, false
	}
	return st, fields, true
}

func (e *Emitter) emitPureThisCtor(n *ast.Node, name string, st *structInfo, sig signature, fields []string) {
	constName := "xctor_" + localIdent(name) + "_inOrder"
	if st.ctorOrderChecks == nil {
		st.ctorOrderChecks = map[string][]string{}
	}
	st.ctorOrderChecks[constName] = fields

	var paramDecls []string
	for i := 1; i < len(sig.names); i++ {
		paramDecls = append(paramDecls, sig.names[i]+" "+sig.types[i])
	}
	selfName := sig.names[0]
	callArgs := append([]string{selfName}, sig.names[1:]...)

	e.line("func xnew_%s(%s) *%s {", name, strings.Join(paramDecls, ", "), st.name)
	e.indent++
	e.line("%s := &%s{}", selfName, st.name)
	e.line("if !%s {", constName)
	e.indent++
	e.line("rt.KeyFresh(%s)", selfName)
	e.line("%s(%s)", name, strings.Join(callArgs, ", "))
	e.line("rt.KeyDone(%s)", selfName)
	e.line("return %s", selfName)
	e.indent--
	e.line("}")
	savedSkip := e.skipKeyTouch
	e.skipKeyTouch = true
	e.returnType = append(e.returnType, "")
	for _, s := range n.Body().Statements() {
		e.statement(s)
	}
	e.returnType = e.returnType[:len(e.returnType)-1]
	e.skipKeyTouch = savedSkip
	e.line("%s.X_hi = xctor_%s_maxIdx", selfName, localIdent(name))
	e.line("return %s", selfName)
	e.indent--
	e.line("}")
	e.line("")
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
		defer e.pushGenScope(el, isAsync)()
		e.indent++
		e.line("return %s[%s](func(_yield func(%s)) {", ctor, el, el)
		e.functionBody(body, innerSig)
		e.line("})")
		e.indent--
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
	} else if sig.ret == Dyn {
		if tsSig := e.c.GetSignatureFromDeclaration(n); tsSig != nil {
			if origRet := e.m.goType(e.c.GetReturnTypeOfSignature(tsSig)); origRet == "*rt.Promise[rt.Void]" {
				inner = "rt.Void"
			}
		}
	}
	e.indent++
	// Called where a void callback is expected, the promise is dropped.
	ret := "return "
	if sig.ret == "" {
		ret = "_ = "
	}
	if inner == "rt.Void" {
		innerSig.ret = ""
		e.line("%srt.RunAsyncVoid(func() {", ret)
	} else {
		innerSig.ret = inner
		e.line("%srt.RunAsync(func() %s {", ret, inner)
	}
	e.functionBody(body, innerSig)
	e.line("})")
	e.indent--
}

// paramPrologue emits what a function does with its parameters before its
// body: conversions, destructuring patterns and callee-scoped defaults.
func (e *Emitter) paramPrologue(sig signature) {
	for _, l := range sig.prologue {
		e.line("%s", l)
	}
	for _, p := range sig.patterns {
		e.destructure(p.pattern, p.arg, true)
	}
	for _, d := range sig.defaults {
		e.line("var %s %s", d.name, d.typ)
		if nilable(d.typ) || e.plan.unionOf(d.typ) != nil {
			// A nil object (array, record, function) is undefined
			// (`split?.content`, an omitted argument passed on), which takes
			// the default as an omitted argument does.
			e.line("if %s_opt.Ok && %s_opt.V != nil {", d.name, d.name)
		} else if d.typ == Dyn {
			e.line("if %s_opt.Ok && !rt.IsUndefined(%s_opt.V) {", d.name, d.name)
		} else {
			e.line("if %s_opt.Ok {", d.name)
		}
		e.indent++
		if _, alreadyOpt := isOptType(d.typ); alreadyOpt {
			e.line("%s = %s_opt", d.name, d.name)
		} else {
			e.line("%s = %s_opt.V", d.name, d.name)
		}
		e.indent--
		e.line("} else {")
		e.indent++
		e.line("%s = %s", d.name, e.coerce(e.expr(d.init), d.typ, d.init))
		e.indent--
		e.line("}")
		if d.param != nil && ast.IsIdentifier(d.param.Name()) && e.unused(d.param.Name()) {
			e.line("_ = %s", d.name)
		}
	}
}

func (e *Emitter) functionBody(body *ast.Node, sig signature) {
	ret := sig.ret
	e.returnType = append(e.returnType, ret)
	savedTry, savedIters := e.tryStack, e.openIters
	e.tryStack, e.openIters = nil, nil
	e.indent++
	e.paramPrologue(sig)
	if pop := e.predeclareClosures(body.Statements()); pop != nil {
		defer pop()
	}
	for _, s := range body.Statements() {
		e.statement(s)
	}
	if ret != "" && !endsWithReturn(body) {
		// Falling off the end returns undefined.
		e.line("return %s", zeroOf(ret))
	}
	e.indent--
	e.tryStack, e.openIters = savedTry, savedIters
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

// keepsGoGenerics reports whether a generic function declaration is emitted
// as a Go generic function: only when every type parameter appears in the Go
// parameter types, so Go infers them at call sites. Otherwise its type
// parameters are erased and callers convert to and from the erased types.
func (e *Emitter) keepsGoGenerics(n *ast.Node) bool {
	tps := n.TypeParameters()
	if len(tps) == 0 {
		return false
	}
	// Only top-level functions become Go generic functions; a function
	// declared in a block is a closure, and closures cannot be generic.
	if n.Parent == nil || !ast.IsSourceFile(n.Parent) {
		return false
	}
	if v, ok := e.plan.keepGeneric[n]; ok {
		return v
	}
	savedErase := e.m.eraseTypeParams
	e.m.eraseTypeParams = false
	pop := e.pushTypeParams(n)
	probe := e.signature(n)
	pop()
	e.m.eraseTypeParams = savedErase
	// A type parameter seen only as a callback's result (fn: () => T) cannot
	// be inferred from a callback that returns nothing (T = void): erase it.
	var inferable []string
	for _, pt := range probe.types {
		if ps, _, ok := parseGoFuncSig(strings.TrimPrefix(pt, "...")); ok {
			inferable = append(inferable, ps...)
			continue
		}
		inferable = append(inferable, pt)
	}
	paramStr := strings.Join(inferable, " ")
	keep := true
	for _, tp := range tps {
		if !containsGoIdent(paramStr, GoName(tp.Name().Text())) {
			keep = false
			break
		}
	}
	if keep && e.passesTypeParamArrayDynamically(n) {
		keep = false
	}
	e.plan.keepGeneric[n] = keep
	return keep
}

// passesTypeParamArrayDynamically reports whether generic function n passes
// an array of one of its type parameters (T[]) to a function value called
// dynamically (stack[i](items), fn(items)): the callee sees the array as
// []Value, which Go can give it only as a copy, losing its writes. Erasing
// n's type parameters keeps such arrays []Value from the start.
func (e *Emitter) passesTypeParamArrayDynamically(n *ast.Node) bool {
	if n.Body() == nil {
		return false
	}
	own := map[*ast.Symbol]bool{}
	for _, tp := range n.TypeParameters() {
		if sym := e.c.GetSymbolAtLocation(tp.Name()); sym != nil {
			own[sym] = true
		}
	}
	isOwnParamArray := func(arg *ast.Node) bool {
		el := e.m.arrayElement(e.typeOf(arg))
		return el != nil && el.Flags()&checker.TypeFlagsTypeParameter != 0 && own[el.Symbol()]
	}
	dynamicCallee := func(callee *ast.Node) bool {
		callee = ast.SkipParentheses(callee)
		if ast.IsElementAccessExpression(callee) {
			return true
		}
		if !ast.IsIdentifier(callee) {
			return false
		}
		sym := e.c.GetSymbolAtLocation(callee)
		if sym == nil || sym.Flags&ast.SymbolFlagsFunction != 0 {
			return false
		}
		return sym.Flags&(ast.SymbolFlagsVariable|ast.SymbolFlagsProperty) != 0
	}
	found := false
	var walk func(x *ast.Node) bool
	walk = func(x *ast.Node) bool {
		if found {
			return true
		}
		if ast.IsCallExpression(x) && dynamicCallee(x.Expression()) && x.Arguments() != nil {
			for _, a := range x.Arguments() {
				if isOwnParamArray(a) {
					found = true
					return true
				}
			}
		}
		return x.ForEachChild(walk)
	}
	walk(n.Body())
	return found
}

// erasedSignature is the Go signature of a function declaration whose type
// parameters are erased.
func (e *Emitter) erasedSignature(n *ast.Node) signature {
	savedErase, savedTP := e.m.eraseTypeParams, e.m.inScopeTP
	e.m.eraseTypeParams = true
	defer func() { e.m.eraseTypeParams, e.m.inScopeTP = savedErase, savedTP }()
	return e.signature(n)
}

// isProxyVariable reports whether d is a variable initialized with
// new Proxy(...): whatever type it is annotated with, every access goes
// through the proxy's traps, so it is held dynamically.
// castWriteLocal reports a const that asserts a dynamic value to an object
// type (`const m = args as { value: number }`), or reads one from a
// dynamic object (`const state = context.state`), and then writes its
// properties: the writes must reach the original object, so the local stays
// dynamic instead of becoming a struct copy.
func (e *Emitter) castWriteLocal(d *ast.Node) bool {
	if d == nil || !ast.IsVariableDeclaration(d) || d.Type() != nil || !ast.IsIdentifier(d.Name()) ||
		d.Parent == nil || d.Parent.Flags&ast.NodeFlagsConst == 0 {
		return false
	}
	init := d.Initializer()
	for init != nil && ast.IsParenthesizedExpression(init) {
		init = init.Expression()
	}
	if init == nil {
		return false
	}
	switch {
	case ast.IsAsExpression(init) || init.Kind == ast.KindTypeAssertionExpression:
		if e.m.goType(e.typeOf(init.Expression())) != Dyn {
			return false
		}
	case ast.IsPropertyAccessExpression(init) || ast.IsElementAccessExpression(init):
		// A property of a dynamic object (context.state): the local is the
		// object itself, not a typed copy, so writes through it reach it.
		if e.m.goType(e.typeOf(init.Expression())) != Dyn {
			return false
		}
	default:
		return false
	}
	if t := e.m.goType(e.c.GetTypeAtLocation(d.Name())); !strings.HasPrefix(t, "*") || strings.HasPrefix(t, "*rt.") {
		return false
	}
	if v, ok := e.castLocals[d]; ok {
		return v
	}
	sym := e.c.GetSymbolAtLocation(d.Name())
	scope := d.Parent
	for scope != nil && !ast.IsBlock(scope) && !ast.IsSourceFile(scope) {
		scope = scope.Parent
	}
	found := false
	if sym != nil && scope != nil {
		var visit func(x *ast.Node) bool
		visit = func(x *ast.Node) bool {
			if found {
				return true
			}
			if ast.IsBinaryExpression(x) && ast.IsAssignmentOperator(x.AsBinaryExpression().OperatorToken.Kind) {
				l := x.AsBinaryExpression().Left
				if (ast.IsPropertyAccessExpression(l) || ast.IsElementAccessExpression(l)) && ast.IsIdentifier(l.Expression()) &&
					e.c.GetSymbolAtLocation(l.Expression()) == sym {
					found = true
				}
			}
			x.ForEachChild(visit)
			return found
		}
		visit(scope)
	}
	if e.castLocals == nil {
		e.castLocals = map[*ast.Node]bool{}
	}
	e.castLocals[d] = found
	return found
}

func isProxyVariable(d *ast.Node) bool {
	if d == nil || !ast.IsVariableDeclaration(d) || d.Initializer() == nil {
		return false
	}
	x := d.Initializer()
	for ast.IsParenthesizedExpression(x) || ast.IsAsExpression(x) || ast.IsSatisfiesExpression(x) {
		x = x.Expression()
	}
	return ast.IsNewExpression(x) && ast.IsIdentifier(x.Expression()) && x.Expression().Text() == "Proxy"
}

// optionalSlot reports an expression used as a value whose contextual type
// takes undefined (an optional property of an object literal, an optional
// parameter's argument).
func (e *Emitter) optionalSlot(x *ast.Node) bool {
	p := x.Parent
	switch {
	case p == nil:
		return false
	case ast.IsShorthandPropertyAssignment(p):
	case ast.IsPropertyAssignment(p) && p.Initializer() == x:
	case ast.IsCallExpression(p) && p.Expression() != x:
	default:
		return false
	}
	var ctx *checker.Type
	if ast.IsShorthandPropertyAssignment(p) {
		if obj := p.Parent; obj != nil && ast.IsObjectLiteralExpression(obj) {
			if ot := e.c.GetContextualType(obj, checker.ContextFlagsNone); ot != nil {
				if prop := e.c.GetPropertyOfType(ot, p.Name().Text()); prop != nil {
					return prop.Flags&ast.SymbolFlagsOptional != 0
				}
			}
		}
		return false
	}
	ctx = e.c.GetContextualType(x, checker.ContextFlagsNone)
	if ctx == nil {
		return false
	}
	if ctx.Flags()&checker.TypeFlagsUndefined != 0 {
		return true
	}
	if ctx.Flags()&checker.TypeFlagsUnion != 0 {
		for _, u := range ctx.Types() {
			if u.Flags()&checker.TypeFlagsUndefined != 0 {
				return true
			}
		}
	}
	return false
}

// isEnumObject reports an expression whose value is an enum object (an
// enum, or a variable holding one): its members are constants.
func (e *Emitter) isEnumObject(n *ast.Node) bool {
	if t := e.c.GetTypeAtLocation(n); t != nil && t.Symbol() != nil {
		return t.Symbol().Flags&ast.SymbolFlagsEnum != 0
	}
	return false
}
