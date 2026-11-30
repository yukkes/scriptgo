package emit

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// WorkspaceTypeEntry records an exported Go type emitted by a workspace package
// so downstream workspace packages can bind to the exact emitted Go type.
type WorkspaceTypeEntry struct {
	PkgName        string
	GoTypeSuffix   string // e.g. "*SpanOptions", "SomeUnion", "BaseLike"
	NewFuncSuffix  string // e.g. "NewFoo", or "" for non-classes
	TypeParamCount int
	StructFields   []structField
}

// WorkspaceUnionEntry records an exported discriminated union emitted by a
// workspace package so downstream packages reuse the exact union interface and
// its variant structs without trying to define methods on foreign types.
type WorkspaceUnionEntry struct {
	PkgName   string
	Name      string
	TagProp   string
	TagMethod string
	Variants  map[string]string // tag value -> "$PKG.Variant" or already-qualified name
}

type emittedFuncSig struct {
	paramTypes []string
	retType    string
	typeParams []string
}

// WorkspaceFuncEntry records the emitted Go signature of an exported top-level
// function from a workspace package so callers in downstream packages match its
// exact parameter/return types (including anonymous struct params like *pkg.Obj7).
type WorkspaceFuncEntry struct {
	PkgName    string
	ParamTypes []string // local types marked with "$PKG." prefix where package-owned
	RetType    string
	TypeParams []string
}

type wsFuncSigInfo struct {
	spec       *BindingSpec
	paramTypes []string
	retType    string
	typeParams []string
}

// WorkspaceTypes tracks exported Go types and function signatures emitted by
// earlier workspace packages in the build order.
type WorkspaceTypes struct {
	BySym    map[*ast.Symbol]WorkspaceTypeEntry
	ByName   map[string]WorkspaceTypeEntry // key: pkgName + "|" + goStructName
	Unions   []WorkspaceUnionEntry
	FuncSigs map[*ast.Symbol]WorkspaceFuncEntry
	// Names maps each exported top-level declaration to its emitted Go name.
	Names map[*ast.Symbol]string
	// ModuleInits maps a module's source file to its exported init function,
	// so importers initialize only the modules they import, as ES modules do.
	ModuleInits map[string]string
}

func NewWorkspaceTypes() *WorkspaceTypes {
	return &WorkspaceTypes{
		BySym:       map[*ast.Symbol]WorkspaceTypeEntry{},
		ByName:      map[string]WorkspaceTypeEntry{},
		FuncSigs:    map[*ast.Symbol]WorkspaceFuncEntry{},
		Names:       map[*ast.Symbol]string{},
		ModuleInits: map[string]string{},
	}
}

func isExportedGoIdent(name string) bool {
	return len(name) > 0 && name[0] >= 'A' && name[0] <= 'Z'
}

func isPortableGoType(t string) bool {
	if t == "" || t == "float64" || t == "string" || t == "bool" || t == Dyn || t == "rt.Void" {
		return true
	}
	if strings.HasPrefix(t, "rt.") || strings.HasPrefix(t, "*rt.") {
		// Check type arguments inside brackets if any.
		if i := strings.IndexByte(t, '['); i >= 0 && strings.HasSuffix(t, "]") {
			inner := t[i+1 : len(t)-1]
			for _, part := range strings.Split(inner, ",") {
				if !isPortableGoType(strings.TrimSpace(part)) {
					return false
				}
			}
		}
		return true
	}
	bare := strings.TrimPrefix(t, "*")
	return strings.Contains(bare, ".")
}

// ExportWorkspaceTypes records all exported Go classes, structs, and unions
// emitted by this package into out.
func (p *Plan) ExportWorkspaceTypes(pkgName string, out *WorkspaceTypes) {
	if out == nil || pkgName == "" {
		return
	}
	for decl, cls := range p.classes {
		if !isExportedGoIdent(cls) {
			continue
		}
		if decl.Name() == nil {
			continue
		}
		sym := p.c.GetSymbolAtLocation(decl.Name())
		if sym == nil {
			continue
		}
		suffix := "*" + cls
		if p.inHierarchy(decl) {
			suffix = cls + "Like"
		}
		out.BySym[sym] = WorkspaceTypeEntry{
			PkgName:        pkgName,
			GoTypeSuffix:   suffix,
			NewFuncSuffix:  "New" + cls,
			TypeParamCount: len(decl.TypeParameters()),
		}
	}
	for sym, stName := range p.structBySym {
		if !isExportedGoIdent(stName) {
			continue
		}
		if d := p.declarationOf(sym); d == nil || p.external(d) {
			continue
		}
		if _, exists := out.BySym[sym]; !exists {
			var fields []structField
			if st := p.structs[stName]; st != nil {
				fields = st.fields
			}
			out.BySym[sym] = WorkspaceTypeEntry{
				PkgName:      pkgName,
				GoTypeSuffix: "*" + stName,
				StructFields: fields,
			}
		}
	}
	for sym, uName := range p.unionBySym {
		if !isExportedGoIdent(uName) {
			continue
		}
		if d := p.declarationOf(sym); d == nil || p.external(d) {
			continue
		}
		if _, exists := out.BySym[sym]; !exists {
			out.BySym[sym] = WorkspaceTypeEntry{
				PkgName:      pkgName,
				GoTypeSuffix: uName,
			}
		}
	}
	// Collect all package-owned exported type identifiers so we can qualify
	// them in exported function signatures.
	localTypes := map[string]bool{}
	for _, cls := range p.classes {
		if isExportedGoIdent(cls) {
			localTypes[cls] = true
			localTypes[cls+"Like"] = true
		}
	}
	for stName := range p.structs {
		if isExportedGoIdent(stName) && !strings.Contains(stName, ".") {
			localTypes[stName] = true
		}
	}
	for uName, u := range p.unions {
		if !isExportedGoIdent(uName) || strings.Contains(uName, ".") {
			continue
		}
		localTypes[uName] = true
		variants := map[string]string{}
		allExported := true
		for tag, st := range u.variants {
			if strings.Contains(st.name, ".") {
				variants[tag] = st.name
			} else if isExportedGoIdent(st.name) {
				variants[tag] = "$PKG." + st.name
			} else {
				allExported = false
				break
			}
		}
		if allExported && len(variants) > 0 {
			out.Unions = append(out.Unions, WorkspaceUnionEntry{
				PkgName:   pkgName,
				Name:      uName,
				TagProp:   u.tagProp,
				TagMethod: u.tagMethod,
				Variants:  variants,
			})
		}
	}
	for stName, st := range p.structs {
		if !isExportedGoIdent(stName) || strings.Contains(stName, ".") {
			continue
		}
		qfields := make([]structField, len(st.fields))
		for i, f := range st.fields {
			qf := f
			qf.typ = markLocalTypes(f.typ, localTypes, nil)
			qfields[i] = qf
		}
		// Also export every package-owned struct by name so downstream packages
		// can construct/convert into anonymous parameter structs like *pkg.Obj7.
		out.ByName[pkgName+"|"+stName] = WorkspaceTypeEntry{
			PkgName:      pkgName,
			GoTypeSuffix: "*" + stName,
			StructFields: qfields,
		}
	}
	for _, m := range p.Modules {
		if !m.IsJSON {
			out.ModuleInits[filepath.Clean(m.File.FileName())] = "I" + m.InitFunc[1:]
		}
	}
	for node, name := range p.names {
		if !isExportedGoIdent(name) || node.Name() == nil || !ast.IsIdentifier(node.Name()) {
			continue
		}
		if sym := p.c.GetSymbolAtLocation(node.Name()); sym != nil {
			out.Names[sym] = name
		}
	}
	for sym, fn := range p.exportedFuncs {
		tpSet := map[string]bool{}
		for _, tp := range fn.typeParams {
			tpSet[tp] = true
		}
		qualParams := make([]string, len(fn.paramTypes))
		for i, pt := range fn.paramTypes {
			qualParams[i] = markLocalTypes(pt, localTypes, tpSet)
		}
		qualRet := markLocalTypes(fn.retType, localTypes, tpSet)
		out.FuncSigs[sym] = WorkspaceFuncEntry{
			PkgName:    pkgName,
			ParamTypes: qualParams,
			RetType:    qualRet,
			TypeParams: fn.typeParams,
		}
	}
}

// markLocalTypes prefixes bare identifiers that name a type owned by this
// package with "$PKG." so downstream packages can substitute their import alias.
func markLocalTypes(t string, localTypes, tpSet map[string]bool) string {
	if t == "" {
		return ""
	}
	isId := func(b byte) bool {
		return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
	}
	var out strings.Builder
	for i := 0; i < len(t); {
		if isId(t[i]) {
			j := i
			for j < len(t) && isId(t[j]) {
				j++
			}
			word := t[i:j]
			prevIsDot := i > 0 && t[i-1] == '.'
			if !prevIsDot && !tpSet[word] && localTypes[word] {
				out.WriteString("$PKG.")
			}
			out.WriteString(word)
			i = j
		} else {
			out.WriteByte(t[i])
			i++
		}
	}
	return out.String()
}

// NewPackagePlan creates an emission Plan scoped to one workspace package
// (cfg.Workspace[idx]). Other workspace packages are automatically bound as
// external Go package imports so cross-package imports compile to separate Go
// packages with Go's build cache.
func NewPackagePlan(program *compiler.Program, c *checker.Checker, cfg *Config, idx int, wsTypes ...*WorkspaceTypes) *Plan {
	w := cfg.Workspace[idx]
	pkgDir := w.Dir
	if !filepath.IsAbs(pkgDir) && cfg.BaseDir != "" {
		pkgDir = filepath.Join(cfg.BaseDir, pkgDir)
	}
	pkgDir = filepath.Clean(pkgDir) + string(filepath.Separator)

	goPkgName := "main"
	if w.Entry == "" {
		goPkgName = sanitizeIdent(filepath.Base(w.OutDir))
	}

	p := newEmptyPlan(program, c)
	p.PackageName = goPkgName
	p.Exported = goPkgName != "main"

	stems := map[string]int{}
	addMod := func(sf *ast.SourceFile, isJSON bool) {
		if p.byFile[sf] != nil {
			return
		}
		stem := stemOf(sf.FileName())
		if isJSON {
			stem = "json_" + stem
		}
		if stems[stem] > 0 {
			stem = stemOf(filepath.Dir(sf.FileName())) + "_" + stem
		}
		for stems[stem] > 0 {
			stem += "_"
		}
		stems[stem]++
		m := &Module{File: sf, Stem: stem, InitFunc: "init_" + stem, IsJSON: isJSON}
		if isJSON {
			m.JSONVar = "jsonVal_" + stem
		}
		p.Modules = append(p.Modules, m)
		p.byFile[sf] = m
	}
	for _, sf := range program.GetSourceFiles() {
		if sf.IsDeclarationFile || program.IsSourceFileDefaultLibrary(sf.Path()) || strings.Contains(sf.FileName(), "/node_modules/") {
			continue
		}
		if !strings.HasPrefix(filepath.Clean(sf.FileName()), pkgDir) {
			continue
		}
		addMod(sf, strings.HasSuffix(sf.FileName(), ".json"))
	}
	// Also include JSON files imported via relative paths (even outside pkgDir, e.g. ../package.json).
	for _, m := range append([]*Module(nil), p.Modules...) {
		if m.IsJSON {
			continue
		}
		for _, s := range m.File.Statements.Nodes {
			if !ast.IsImportDeclaration(s) || ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			spec := s.AsImportDeclaration().ModuleSpecifier
			if spec == nil || !ast.IsStringLiteral(spec) {
				continue
			}
			if sym := c.ResolveExternalModuleName(spec); sym != nil && sym.ValueDeclaration != nil && ast.IsSourceFile(sym.ValueDeclaration) {
				if target := sym.ValueDeclaration.AsSourceFile(); strings.HasSuffix(target.FileName(), ".json") {
					addMod(target, true)
				}
			}
		}
	}

	// Build a merged config that includes synthetic bindings for all other
	// workspace packages (matched both by npm name and by resolved source dir).
	merged := &Config{
		Bindings: map[string]*BindingSpec{},
		BaseDir:  cfg.BaseDir,
	}
	for k, v := range cfg.Bindings {
		merged.Bindings[k] = v
	}
	for j, other := range cfg.Workspace {
		if j == idx {
			continue
		}
		otherDir := other.Dir
		if !filepath.IsAbs(otherDir) && cfg.BaseDir != "" {
			otherDir = filepath.Join(cfg.BaseDir, otherDir)
		}
		otherDir = filepath.Clean(otherDir) + string(filepath.Separator)
		spec := &BindingSpec{
			Package:   other.GoPackage,
			Alias:     "ws_" + sanitizeIdent(other.Name),
			dynSet:    map[string]bool{},
			workspace: true,
		}
		if other.Name != "" {
			merged.Bindings[other.Name] = spec
		}
		p.wsDirBindings[otherDir] = spec
	}
	merged.normalize()

	p.assignNames()
	p.linkClasses()
	p.collectImplementedInterfaces()
	if len(wsTypes) > 0 && wsTypes[0] != nil {
		wt := wsTypes[0]
		registerWSStruct := func(spec *BindingSpec, ent WorkspaceTypeEntry, qualName string) {
			if len(ent.StructFields) == 0 {
				return
			}
			fmap := map[string]structField{}
			for _, f := range ent.StructFields {
				fmap[f.tsName] = f
			}
			p.structs[qualName] = &structInfo{name: qualName, fields: ent.StructFields, fieldMap: fmap}
		}
		for sym, ent := range wt.BySym {
			if ent.PkgName == w.Name {
				continue
			}
			spec := merged.Bindings[ent.PkgName]
			if spec == nil {
				continue
			}
			gt := spec.Alias + "." + ent.GoTypeSuffix
			qual := spec.Alias + "." + ent.GoTypeSuffix
			if strings.HasPrefix(ent.GoTypeSuffix, "*") {
				qual = spec.Alias + "." + ent.GoTypeSuffix[1:]
				gt = "*" + qual
				registerWSStruct(spec, ent, qual)
			}
			nf := ""
			if ent.NewFuncSuffix != "" {
				nf = spec.Alias + "." + ent.NewFuncSuffix
			}
			p.boundTypes[sym] = &boundClassInfo{
				spec:           spec,
				goType:         gt,
				newFunc:        nf,
				typeParamCount: ent.TypeParamCount,
			}
		}
		byNameKeys := make([]string, 0, len(wt.ByName))
		for k := range wt.ByName {
			byNameKeys = append(byNameKeys, k)
		}
		sort.Strings(byNameKeys)
		for _, k := range byNameKeys {
			ent := wt.ByName[k]
			if ent.PkgName == w.Name {
				continue
			}
			spec := merged.Bindings[ent.PkgName]
			if spec == nil {
				continue
			}
			qual := spec.Alias + "." + strings.TrimPrefix(ent.GoTypeSuffix, "*")
			// Qualify any local field types referencing the same workspace package.
			var qfields []structField
			for _, f := range ent.StructFields {
				qf := f
				qf.typ = strings.ReplaceAll(qf.typ, "$PKG.", spec.Alias+".")
				qfields = append(qfields, qf)
			}
			entCopy := ent
			entCopy.StructFields = qfields
			registerWSStruct(spec, entCopy, qual)
			p.typesImports[spec.Alias] = spec.Package
			// An anonymous object shape already emitted upstream is reused, so
			// values flow across packages without conversion.
			if bare := strings.TrimPrefix(ent.GoTypeSuffix, "*"); strings.HasPrefix(bare, "Obj") && len(qfields) > 0 {
				if key := shapeKey(qfields); p.structByShape[key] == "" {
					p.structByShape[key] = qual
				}
			}
		}
		for _, ue := range wt.Unions {
			if ue.PkgName == w.Name {
				continue
			}
			spec := merged.Bindings[ue.PkgName]
			if spec == nil {
				continue
			}
			qualU := spec.Alias + "." + ue.Name
			u := &unionInfo{
				name:      qualU,
				tagProp:   ue.TagProp,
				tagMethod: ue.TagMethod,
				variants:  map[string]*structInfo{},
			}
			var vNames []string
			okAll := true
			for tag, vName := range ue.Variants {
				qv := strings.ReplaceAll(vName, "$PKG.", spec.Alias+".")
				st := p.structs[qv]
				if st == nil {
					okAll = false
					break
				}
				u.variants[tag] = st
				vNames = append(vNames, qv)
			}
			if !okAll {
				continue
			}
			sort.Strings(vNames)
			key := ue.TagProp + "|" + strings.Join(vNames, ",")
			p.unions[qualU] = u
			p.wsUnionsByKey[key] = &boundClassInfo{spec: spec, goType: qualU}
			p.typesImports[spec.Alias] = spec.Package
		}
		for sym, fn := range wt.FuncSigs {
			if fn.PkgName == w.Name {
				continue
			}
			spec := merged.Bindings[fn.PkgName]
			if spec == nil {
				continue
			}
			ps := make([]string, len(fn.ParamTypes))
			for i, pt := range fn.ParamTypes {
				ps[i] = strings.ReplaceAll(pt, "$PKG.", spec.Alias+".")
			}
			p.wsFuncSigs[sym] = &wsFuncSigInfo{
				spec:       spec,
				paramTypes: ps,
				retType:    strings.ReplaceAll(fn.RetType, "$PKG.", spec.Alias+"."),
				typeParams: fn.TypeParams,
			}
		}
	}
	if len(wsTypes) > 0 && wsTypes[0] != nil {
		p.wsNames = wsTypes[0].Names
		p.wsModuleInits = wsTypes[0].ModuleInits
	}
	p.SetConfig(merged)
	p.collectWorkspaceImports()
	return p
}

// collectWorkspaceImports binds relative imports that cross into another
// workspace package (in addition to bare npm-name imports handled by bindings).
func (p *Plan) collectWorkspaceImports() {
	if len(p.wsDirBindings) == 0 {
		return
	}
	for _, m := range p.Modules {
		for _, s := range m.File.Statements.Nodes {
			if !ast.IsImportDeclaration(s) || ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			id := s.AsImportDeclaration()
			if id.ModuleSpecifier == nil || !ast.IsStringLiteral(id.ModuleSpecifier) {
				continue
			}
			spec := p.workspaceSpecForSpecifier(id.ModuleSpecifier)
			if spec == nil {
				continue
			}
			p.wsDepInits[m] = append(p.wsDepInits[m], wsDepInit{spec: spec, fn: p.wsInitFor(id.ModuleSpecifier)})
			clause := id.ImportClause
			if clause == nil {
				continue
			}
			ic := clause.AsImportClause()
			if ic.Name() != nil {
				if sym := p.c.GetSymbolAtLocation(ic.Name()); sym != nil {
					p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: id.ModuleSpecifier.Text(), exportName: "default", isDefault: true}
				}
			}
			if ic.NamedBindings != nil {
				switch {
				case ast.IsNamespaceImport(ic.NamedBindings):
					if sym := p.c.GetSymbolAtLocation(ic.NamedBindings.AsNamespaceImport().Name()); sym != nil {
						p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: id.ModuleSpecifier.Text(), exportName: "*", isNamespace: true}
					}
				case ast.IsNamedImports(ic.NamedBindings):
					for _, el := range ic.NamedBindings.AsNamedImports().Elements.Nodes {
						is := el.AsImportSpecifier()
						if is.IsTypeOnly {
							continue
						}
						orig := is.Name().Text()
						if is.PropertyName != nil {
							orig = is.PropertyName.Text()
						}
						if sym := p.c.GetSymbolAtLocation(is.Name()); sym != nil {
							ref := &boundImportRef{spec: spec, pkgName: id.ModuleSpecifier.Text(), exportName: orig}
							p.boundSyms[sym] = ref
							if target := p.c.GetAliasedSymbol(sym); target != nil {
								ref.goName = p.wsNames[target]
								if npm := p.npmSpecForSymbol(target); npm != nil {
									ref.spec, ref.goName = npm, ""
									ref.exportName = target.Name
									p.registerBoundType(target, npm, target.Name)
									continue
								}
								p.registerBoundType(target, spec, orig)
							}
						}
					}
				}
			}
		}
	}
}

func (p *Plan) workspaceSpecForSpecifier(specifier *ast.Node) *BindingSpec {
	if p.config != nil && ast.IsStringLiteral(specifier) {
		if b := p.config.Bindings[specifier.Text()]; b != nil {
			for _, ws := range p.wsDirBindings {
				if ws.Package == b.Package {
					return b
				}
			}
		}
	}
	sym := p.c.ResolveExternalModuleName(specifier)
	if sym == nil || sym.ValueDeclaration == nil || !ast.IsSourceFile(sym.ValueDeclaration) {
		return nil
	}
	sf := sym.ValueDeclaration.AsSourceFile()
	if p.byFile[sf] != nil {
		return nil
	}
	cleaned := filepath.Clean(sf.FileName())
	for dir, spec := range p.wsDirBindings {
		if strings.HasPrefix(cleaned, dir) {
			return spec
		}
	}
	return nil
}

func (p *Plan) memberGoName(name string) string {
	if p.Exported {
		return GoExportName(name)
	}
	return GoName(name)
}

// wsDepInit is an import of another workspace package's module: the module's
// exported init function, or "" to initialize the whole package.
type wsDepInit struct {
	spec *BindingSpec
	fn   string
}

// wsInitFor returns the exported init function of the workspace module a
// specifier resolves to, or "".
func (p *Plan) wsInitFor(specifier *ast.Node) string {
	sym := p.c.ResolveExternalModuleName(specifier)
	if sym == nil || sym.ValueDeclaration == nil || !ast.IsSourceFile(sym.ValueDeclaration) {
		return ""
	}
	return p.wsModuleInits[filepath.Clean(sym.ValueDeclaration.AsSourceFile().FileName())]
}
