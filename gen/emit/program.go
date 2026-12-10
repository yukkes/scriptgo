package emit

import (
	"path/filepath"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// Module is one TypeScript source file of the program, emitted as one Go
// file of the program's Go package.
type Module struct {
	File *ast.SourceFile
	// Stem names the Go file and prefixes the names that would collide.
	Stem string
	// InitFunc runs the module's top-level code once, after the modules it
	// imports, which is the evaluation order of ES modules.
	InitFunc string
	IsJSON   bool
	JSONVar  string
}

// Plan holds what every file's emitter needs to know about the others: the
// modules, and the Go name of each top-level declaration.
type Plan struct {
	// hookCache is the program's run-time member replacements (hooks.go)
	// outside a workspace build.
	hookCache   *hookSet
	Modules     []*Module
	PackageName string
	Exported    bool
	program     *compiler.Program
	c           *checker.Checker
	byFile      map[*ast.SourceFile]*Module
	names       map[*ast.Node]string
	classes     map[*ast.Node]string
	// base maps a class declaration to the program class it extends;
	// derived marks the classes something extends.
	base         map[*ast.Node]*ast.Node
	derived      map[*ast.Node]bool
	varOverrides map[*ast.Node]map[string]int // rootBase -> methodName -> minParamCount when overrides differ in arity
	// structs, unions and converters generated across all modules.
	usedNames   map[string]bool
	implemented map[*ast.Symbol]bool
	// predShapes holds the signatures of anonymous object types narrowed by
	// a type predicate: these stay dynamic (see collectPredicateShapes).
	predShapes map[string]bool
	// predShapeNames holds their property names alone (shapeNames): a cheap
	// test that rules most types out before shapeSig formats any type.
	predShapeNames map[string]bool
	shapeSigs      map[*checker.Type]string
	// accessorTargets holds the declarations (file:pos) of named types that
	// an object literal with accessors is assignable to: they stay dynamic.
	accessorTargets map[string]bool
	structs         map[string]*structInfo
	structOrder     []string
	structBySym     map[*ast.Symbol]string
	structByShape   map[string]string
	resolving       map[*checker.Type]bool
	familyRoots     map[*ast.Symbol]*ast.Symbol
	familyJoin      map[*ast.Symbol]*ast.Symbol
	familyMembers   map[*ast.Symbol][]*ast.Symbol // chain root -> the family's shared root (nil until built)
	ctorUndefWrites map[string]bool               // names constructor functions set to undefined (`this.x = undefined`); nil until built
	argcFns         map[*ast.Node]bool
	localRenames    map[*ast.Node]string
	localFuncEnvs   map[*ast.Node]string // see localFuncEnvName
	topRefs         map[*ast.Node]map[string]bool
	anonSeq         int
	// typeNames are the names of the program's named types (anonname.go).
	typeNames map[string]bool
	// programInterfaces lists the non-generic interfaces the program declares
	// (paramSuperStruct), built on first use.
	programInterfaces []*ast.Symbol
	interfacesListed  bool
	fileTypeRefs      map[*ast.SourceFile]map[string]bool
	unions            map[string]*unionInfo
	unionOrder        []string
	unionByKey        map[string]string
	structUnions      map[string][]*unionInfo
	convNames         map[string]string
	convBodies        map[string]string
	convPairs         map[string][2]*structInfo // struct->struct conversions, for sameLayout
	convOrder         []string
	adaptSeq          int                    // adapter cache variables (adaptCacheVar)
	litSeq            int                    // object-literal key order variables (litKeysVar)
	nsVars            map[*ast.Symbol]string // namespace object variables (namespaceVar)
	ctorFuncVars      map[string]bool        // cached *rt.CtorFunc package variables (ctorFuncVar)
	litKeys           []string               // auxiliary package vars emitted in types file
	classFields       map[string][]structField
	classMethods      map[string][]classMethodInfo
	classGetters      map[string][]structField
	classSetters      map[string][]structField
	dynClasses        map[string]bool
	dynClassOrder     []string
	config            *Config
	nodeDefaults      map[string]*BindingSpec
	boundSyms         map[*ast.Symbol]*boundImportRef
	boundTypes        map[*ast.Symbol]*boundClassInfo
	boundBases        map[string]boundBaseRef // className -> embedded bound base
	typesImports      map[string]string       // alias -> goPkgPath used in scriptgo_types.go
	wsDirBindings     map[string]*BindingSpec
	wsFileBindings    map[*ast.SourceFile]*BindingSpec
	wsDepInits        map[*Module][]wsDep
	// ws links the plans of one workspace build: a type declared in another
	// workspace package is represented the way its owning package represents
	// it, so every package agrees on one Go type per TypeScript type.
	ws          *wsContext
	wsIndex     int
	wsAlias     string
	goPackage   string
	ownM        *typeMapper
	qualStructs map[string]*structInfo
	// namedShapes maps the shape of each named struct of this package, and
	// of every struct of earlier workspace packages (scanned up to
	// shapeScan[plan]), to its Go name: an anonymous object type of that
	// shape is that type (structs.go sharedShape).
	namedShapes map[string][]shapeCand
	shapeScan   map[*Plan]int
	// structTypes is the TypeScript type each struct was made for.
	structTypes  map[string]*checker.Type
	sharedByType map[*checker.Type]string
	// tests marks a package built from test files: its structs may use types
	// only its _test.go files declare, so other packages do not share them.
	tests            bool
	qualUnions       map[string]*unionInfo
	keepGeneric        map[*ast.Node]bool
	classKeepGeneric   map[*ast.Node]bool
	roArrayParam       map[*ast.Node]bool
	dynRecordParam     map[*ast.Node]bool
	fieldsOnlyParam    map[*ast.Node]bool
	fnUsedAsVal        map[*ast.Symbol]bool
}

// SetConfig attaches a scriptgo.json configuration to the plan and indexes
// bound package imports.
func (p *Plan) SetConfig(cfg *Config) {
	p.config = cfg
	p.collectBoundImports()
}

func newEmptyPlan(program *compiler.Program, c *checker.Checker) *Plan {
	return &Plan{
		PackageName:      "main",
		program:          program,
		c:                c,
		byFile:           map[*ast.SourceFile]*Module{},
		names:            map[*ast.Node]string{},
		familyRoots:      map[*ast.Symbol]*ast.Symbol{},
		classes:          map[*ast.Node]string{},
		base:             map[*ast.Node]*ast.Node{},
		derived:          map[*ast.Node]bool{},
		varOverrides:     map[*ast.Node]map[string]int{},
		usedNames:        map[string]bool{},
		implemented:      map[*ast.Symbol]bool{},
		predShapes:       map[string]bool{},
		predShapeNames:   map[string]bool{},
		shapeSigs:        map[*checker.Type]string{},
		accessorTargets:  map[string]bool{},
		structs:          map[string]*structInfo{},
		structBySym:      map[*ast.Symbol]string{},
		structByShape:    map[string]string{},
		resolving:        map[*checker.Type]bool{},
		unions:           map[string]*unionInfo{},
		unionByKey:       map[string]string{},
		structUnions:     map[string][]*unionInfo{},
		convNames:        map[string]string{},
		convBodies:       map[string]string{},
		convPairs:        map[string][2]*structInfo{},
		classFields:      map[string][]structField{},
		classMethods:     map[string][]classMethodInfo{},
		classGetters:     map[string][]structField{},
		classSetters:     map[string][]structField{},
		dynClasses:       map[string]bool{},
		nodeDefaults:     defaultNodeBindings(),
		boundSyms:        map[*ast.Symbol]*boundImportRef{},
		boundTypes:       map[*ast.Symbol]*boundClassInfo{},
		boundBases:       map[string]boundBaseRef{},
		typesImports:     map[string]string{},
		wsDirBindings:    map[string]*BindingSpec{},
		wsFileBindings:   map[*ast.SourceFile]*BindingSpec{},
		wsDepInits:       map[*Module][]wsDep{},
		qualStructs:      map[string]*structInfo{},
		namedShapes:      map[string][]shapeCand{},
		structTypes:      map[string]*checker.Type{},
		sharedByType:     map[*checker.Type]string{},
		shapeScan:        map[*Plan]int{},
		qualUnions:       map[string]*unionInfo{},
		keepGeneric:      map[*ast.Node]bool{},
		classKeepGeneric: map[*ast.Node]bool{},
		roArrayParam:     map[*ast.Node]bool{},
		dynRecordParam:   map[*ast.Node]bool{},
		fieldsOnlyParam:  map[*ast.Node]bool{},
	}
}

// classKeepsGenerics reports whether a generic class declaration is emitted
// with Go type parameters. When none of its type parameters appear in its Go
// fields, constructor, methods, or generic base type arguments (e.g. a phantom
// type parameter like Validator<T>), the class is emitted non-generically so
// instances convert across instantiations freely as in TypeScript.
func (p *Plan) classKeepsGenerics(n *ast.Node) bool {
	if n == nil || !ast.IsClassDeclaration(n) || len(n.TypeParameters()) == 0 {
		return false
	}
	if p.ws != nil {
		if sf := ast.GetSourceFileOfNode(n); sf != nil {
			if owner := p.ws.byFile[sf]; owner != nil && owner != p {
				return owner.classKeepsGenerics(n)
			}
		}
	}
	if v, ok := p.classKeepGeneric[n]; ok {
		return v
	}
	// Guard against re-entry while probing member types.
	p.classKeepGeneric[n] = true
	keep := p.probeClassGenerics(n)
	p.classKeepGeneric[n] = keep
	return keep
}

// classTypeParams returns n's type parameters if n is emitted as a Go generic
// class, or nil otherwise.
func (p *Plan) classTypeParams(n *ast.Node) []*ast.Node {
	if !p.classKeepsGenerics(n) {
		return nil
	}
	return n.TypeParameters()
}

func (p *Plan) probeClassGenerics(n *ast.Node) bool {
	tps := n.TypeParameters()
	tpNames := make(map[string]bool, len(tps))
	for _, tp := range tps {
		tpNames[GoName(tp.Name().Text())] = true
	}
	m := &typeMapper{
		c:               p.c,
		plan:            p,
		classOf:         p.className,
		classType:       p.classType,
		isLib:           p.isLibSymbol,
		inScopeTP:       tpNames,
		eraseTypeParams: false,
	}
	mentionsTP := func(gt string) bool {
		for name := range tpNames {
			if containsGoIdent(gt, name) {
				return true
			}
		}
		return false
	}
	if base := p.base[n]; base != nil && p.classKeepsGenerics(base) {
		cd := n.AsClassDeclaration()
		if cd.HeritageClauses != nil {
			for _, hc := range cd.HeritageClauses.Nodes {
				if hc.AsHeritageClause().Token != ast.KindExtendsKeyword {
					continue
				}
				for _, t := range hc.AsHeritageClause().Types.Nodes {
					eta := t.AsExpressionWithTypeArguments()
					if eta.TypeArguments != nil {
						for _, ta := range eta.TypeArguments.Nodes {
							if mentionsTP(m.goType(p.c.GetTypeFromTypeNode(ta))) {
								return true
							}
						}
					}
				}
			}
		}
	}
	for _, member := range n.Members() {
		if ast.HasSyntacticModifier(member, ast.ModifierFlagsStatic) {
			continue
		}
		switch {
		case ast.IsPropertyDeclaration(member):
			if ast.HasSyntacticModifier(member, ast.ModifierFlagsAmbient) && member.Initializer() == nil && !ast.IsIdentifier(member.Name()) {
				continue
			}
			if mentionsTP(m.goType(p.c.GetTypeAtLocation(member.Name()))) {
				return true
			}
		case ast.IsConstructorDeclaration(member):
			if member.Body() == nil {
				continue
			}
			for _, param := range member.Parameters() {
				if mentionsTP(m.goType(p.c.GetTypeAtLocation(param.Name()))) {
					return true
				}
			}
		case ast.IsMethodDeclaration(member), ast.IsGetAccessorDeclaration(member), ast.IsSetAccessorDeclaration(member):
			if member.Body() == nil {
				continue
			}
			if sig := p.c.GetSignatureFromDeclaration(member); sig != nil {
				for _, param := range sig.Parameters() {
					if mentionsTP(m.goType(p.c.GetTypeOfSymbol(param))) {
						return true
					}
				}
				if mentionsTP(m.goType(p.c.GetReturnTypeOfSignature(sig))) {
					return true
				}
			}
		}
	}
	return false
}

// NewPlan collects the program's own source files: every file that is not a
// default library, a declaration file, or a file under node_modules.
func NewPlan(program *compiler.Program, c *checker.Checker) *Plan {
	p := newEmptyPlan(program, c)
	preserveConstEnums = program.Options().PreserveConstEnums.IsTrue()
	stems := map[string]int{}
	for _, sf := range program.GetSourceFiles() {
		if sf.IsDeclarationFile || program.IsSourceFileDefaultLibrary(sf.Path()) || strings.Contains(sf.FileName(), "/node_modules/") {
			continue
		}
		stem := stemOf(sf.FileName())
		if stems[stem] > 0 {
			stem = stemOf(filepath.Dir(sf.FileName())) + "_" + stem
		}
		for stems[stem] > 0 {
			stem += "_"
		}
		stems[stem]++
		m := &Module{File: sf, Stem: stem, InitFunc: "init_" + stem}
		p.Modules = append(p.Modules, m)
		p.byFile[sf] = m
	}
	p.assignNames()
	p.linkClasses()
	p.collectImplementedInterfaces()
	p.collectPredicateShapes()
	p.collectAccessorTargets()
	p.collectBoundImports()
	return p
}

// linkClasses records which program class each class extends and detects
// method overrides whose parameter counts differ across a hierarchy.
func (p *Plan) linkClasses() {
	for decl := range p.classes {
		if b := p.extendsExpression(decl); b != nil {
			if base := p.declarationOf(p.c.GetSymbolAtLocation(b)); base != nil && p.classes[base] != "" {
				p.base[decl] = base
				p.derived[base] = true
			}
		}
	}
	// Collect min and max param counts per (rootBase, methodName).
	type arity struct{ min, max int }
	seen := map[*ast.Node]map[string]arity{}
	for decl := range p.classes {
		if !p.inHierarchy(decl) {
			continue
		}
		root := p.rootBase(decl)
		if seen[root] == nil {
			seen[root] = map[string]arity{}
		}
		for _, m := range decl.Members() {
			if !ast.IsMethodDeclaration(m) || ast.HasSyntacticModifier(m, ast.ModifierFlagsStatic) || m.Name() == nil || !ast.IsIdentifier(m.Name()) {
				continue
			}
			mn := m.Name().Text()
			n := len(m.Parameters())
			if cur, ok := seen[root][mn]; ok {
				if n < cur.min {
					cur.min = n
				}
				if n > cur.max {
					cur.max = n
				}
				seen[root][mn] = cur
			} else {
				seen[root][mn] = arity{min: n, max: n}
			}
		}
	}
	for root, ms := range seen {
		for mn, a := range ms {
			if a.min != a.max {
				if p.varOverrides[root] == nil {
					p.varOverrides[root] = map[string]int{}
				}
				p.varOverrides[root][mn] = a.min
			}
		}
	}
}

func (p *Plan) rootBase(decl *ast.Node) *ast.Node {
	for p.base[decl] != nil {
		decl = p.base[decl]
	}
	return decl
}

func (p *Plan) varOverrideArity(decl *ast.Node, methodName string) (int, bool) {
	if decl == nil || !p.inHierarchy(decl) {
		return 0, false
	}
	if ms := p.varOverrides[p.rootBase(decl)]; ms != nil {
		n, ok := ms[methodName]
		return n, ok
	}
	return 0, false
}

// extendsExpression is the expression after `extends`, or nil.
func (p *Plan) extendsExpression(decl *ast.Node) *ast.Node {
	var clauses *ast.NodeList
	switch decl.Kind {
	case ast.KindClassDeclaration:
		clauses = decl.AsClassDeclaration().HeritageClauses
	case ast.KindClassExpression:
		clauses = decl.AsClassExpression().HeritageClauses
	default:
		return nil
	}
	if clauses == nil {
		return nil
	}
	for _, h := range clauses.Nodes {
		hc := h.AsHeritageClause()
		if hc.Token == ast.KindExtendsKeyword && len(hc.Types.Nodes) > 0 {
			return hc.Types.Nodes[0].Expression()
		}
	}
	return nil
}

// inHierarchy reports whether a class extends a program class or is
// extended by one. Such a class is held through its interface, so a method
// called on it dispatches to the most derived override.
func (p *Plan) inHierarchy(decl *ast.Node) bool {
	return p.base[decl] != nil || p.derived[decl]
}

// classType is the Go type of a value of the class a symbol declares: a
// pointer to its struct, or its interface when the class is in a hierarchy.
func (p *Plan) classType(s *ast.Symbol) string {
	decl := p.declarationOf(s)
	name := p.classes[decl]
	switch {
	case name == "":
		return ""
	case p.inHierarchy(decl):
		return name + "Like"
	}
	return "*" + name
}

func stemOf(path string) string {
	base := filepath.Base(path)
	for _, ext := range []string{".d.ts", ".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".json"} {
		if strings.HasSuffix(base, ext) {
			base = strings.TrimSuffix(base, ext)
			break
		}
	}
	var b strings.Builder
	for _, r := range base {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	s := b.String()
	if s == "" || s[0] >= '0' && s[0] <= '9' {
		s = "m_" + s
	}
	return s
}

// assignNames gives each top-level declaration its Go name: the source name
// when it is unique across the program, and the module stem joined to it
// when two modules declare the same name.
func (p *Plan) assignNames() {
	type decl struct {
		node     *ast.Node
		name     string
		m        *Module
		exported bool
	}
	var decls []decl
	count := map[string]int{}
	add := func(n *ast.Node, name string, m *Module, exported bool) {
		decls = append(decls, decl{n, name, m, exported})
		gn := GoName(name)
		if p.Exported && exported {
			gn = GoExportName(name)
		}
		count[gn]++
	}
	var addStmts func(m *Module, stmts []*ast.Node, prefix string, outerExp bool)
	addStmts = func(m *Module, stmts []*ast.Node, prefix string, outerExp bool) {
		for _, s := range stmts {
			exp := outerExp && ast.HasSyntacticModifier(s, ast.ModifierFlagsExport)
			switch {
			case flatNamespace(s) && !namespaceMerged(s):
				inner, pre := namespaceBody(s, prefix)
				addStmts(m, inner, pre, exp)
			case ast.IsFunctionDeclaration(s):
				if s.Body() == nil {
					continue
				}
				if s.Name() != nil {
					add(s, prefix+s.Name().Text(), m, exp)
				} else if ast.HasSyntacticModifier(s, ast.ModifierFlagsDefault) {
					add(s, prefix+"default", m, exp)
				}
			case ast.IsClassDeclaration(s):
				if s.Name() != nil {
					add(s, prefix+s.Name().Text(), m, exp)
				} else if ast.HasSyntacticModifier(s, ast.ModifierFlagsDefault) {
					add(s, prefix+"default", m, exp)
				}
			case ast.IsVariableStatement(s):
				for _, d := range s.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
					if ast.IsIdentifier(d.Name()) {
						add(d, prefix+d.Name().Text(), m, exp)
						continue
					}
					forEachBinding(d.Name(), func(el *ast.Node) { add(el, prefix+el.Name().Text(), m, exp) })
				}
			case ast.IsExportAssignment(s) && !s.AsExportAssignment().IsExportEquals:
				add(s, "default", m, true)
			case emitsEnumObject(s) && p.firstEnumDeclaration(s) == s:
				add(s, prefix+s.Name().Text(), m, exp)
			}
		}
	}
	for _, m := range p.Modules {
		addStmts(m, m.File.Statements.Nodes, "", true)
	}
	for _, d := range decls {
		name := GoName(d.name)
		if p.Exported && d.exported {
			name = GoExportName(d.name)
		}
		// A class takes two names, the struct and its constructor New<Name>.
		// (a struct named for an interface may already hold the name:
		// let SourceMapSource: new () => SourceMapSource)
		if count[name] > 1 || (d.name == "default" && !p.Exported) || p.usedNames[name] {
			name = d.m.Stem + "_" + d.name
			if p.Exported && d.exported {
				// Other packages must be able to name it.
				name = GoExportName(d.m.Stem) + "_" + d.name
			}
		}
		p.names[d.node] = name
		p.usedNames[name] = true
		if ast.IsClassDeclaration(d.node) {
			p.classes[d.node] = name
			p.usedNames["New"+name] = true
			p.usedNames[name+"Like"] = true
		}
	}
}

// declarationOf follows import aliases to the declaration a symbol names.
func (p *Plan) declarationOf(s *ast.Symbol) *ast.Node {
	if s == nil {
		return nil
	}
	if s.Flags&ast.SymbolFlagsAlias != 0 {
		// A type-only import merged with a local value of the same name
		// (import { Src }; let Src: new () => Src): the local value.
		if vd := s.ValueDeclaration; vd != nil && !ast.IsAliasSymbolDeclaration(vd) {
			return vd
		}
		if target := p.c.GetAliasedSymbol(s); target != nil {
			s = target
		}
	}
	// An overloaded function is emitted from its implementation, the
	// declaration with a body.
	if s.Flags&ast.SymbolFlagsFunction != 0 && len(s.Declarations) > 1 {
		for _, d := range s.Declarations {
			if ast.IsFunctionDeclaration(d) && d.Body() != nil {
				return d
			}
		}
	}
	if s.ValueDeclaration != nil {
		return s.ValueDeclaration
	}
	if len(s.Declarations) > 0 {
		return s.Declarations[0]
	}
	return nil
}

// nameOf is the Go name of a top-level declaration, or "" for a local one.
func (p *Plan) nameOf(decl *ast.Node) string {
	return p.names[decl]
}

// className is the Go type name of the class a symbol declares, or "".
func (p *Plan) className(s *ast.Symbol) string {
	return p.classes[p.declarationOf(s)]
}

// moduleOf is the plan module a module specifier resolves to, or nil.
func (p *Plan) moduleOf(specifier *ast.Node) *Module {
	s := p.c.ResolveExternalModuleName(specifier)
	if s == nil || s.ValueDeclaration == nil || !ast.IsSourceFile(s.ValueDeclaration) {
		return nil
	}
	return p.byFile[s.ValueDeclaration.AsSourceFile()]
}

// external reports whether decl lies outside the program's own modules, in a
// package under node_modules or a library the runtime does not provide.
func (p *Plan) external(decl *ast.Node) bool {
	f := ast.GetSourceFileOfNode(decl)
	return f != nil && p.byFile[f] == nil && !p.program.IsSourceFileDefaultLibrary(f.Path())
}

// forEachBinding visits the binding elements that bind a name in a pattern.
func forEachBinding(pattern *ast.Node, f func(el *ast.Node)) {
	if !ast.IsBindingPattern(pattern) {
		return
	}
	for _, el := range pattern.AsBindingPattern().Elements.Nodes {
		if ast.IsOmittedExpression(el) || el.Name() == nil {
			continue
		}
		if ast.IsBindingPattern(el.Name()) {
			forEachBinding(el.Name(), f)
		} else if el.Name() != nil {
			f(el)
		}
	}
}
