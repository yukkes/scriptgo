package emit

import (
	"regexp"
	"sort"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
)

// wsContext links the plans of one workspace build. Every TypeScript type has
// exactly one owning workspace package, the one that declares it; the other
// packages refer to the owner's Go type instead of minting their own, so a
// value crosses package boundaries without conversion and each type is
// emitted once (smaller binaries, no duplicated structs or helpers).
type wsContext struct {
	plans  []*Plan
	byFile map[*ast.SourceFile]*Plan
	// laterHits counts the times a plan met a type owned by a package that
	// comes after it. Delegation to an owner is abandoned when the owner's
	// answer would depend on such a type (an instantiation with consumer
	// types), because the owner cannot import its dependents.
	laterHits int
	// hooks is the program's run-time member replacements (hooks.go).
	hooks *hookSet
}

// LinkWorkspace connects the per-package plans of a workspace build. plans
// must be in dependency order: a package may only depend on earlier ones.
func LinkWorkspace(plans []*Plan, cfg *Config) {
	ws := &wsContext{byFile: map[*ast.SourceFile]*Plan{}}
	for i, p := range plans {
		p.ws = ws
		p.wsIndex = i
		p.wsAlias = workspaceAlias(cfg, i)
		p.goPackage = cfg.Workspace[i].GoPackage
		ws.plans = append(ws.plans, p)
		for sf := range p.byFile {
			ws.byFile[sf] = p
		}
	}
	for _, p := range plans {
		p.resolveWorkspaceImports()
	}
	for _, p := range plans {
		p.markWorkspaceDerivedBases()
	}
}

// markWorkspaceDerivedBases marks a non-generic class in an earlier workspace
// package as derived when a class in this package extends it, so virtual
// methods (like Editor.renderTopBorder overridden by CustomEditor) dispatch
// polymorphically across workspace package boundaries.
func (p *Plan) markWorkspaceDerivedBases() {
	for cls := range p.classes {
		ext := p.extendsExpression(cls)
		if ext == nil || p.base[cls] != nil || !ast.IsIdentifier(ext) {
			continue
		}
		sym := p.c.GetSymbolAtLocation(ext)
		ref, ok := p.boundSyms[sym]
		if !ok || ref.isNamespace || !strings.HasPrefix(ref.spec.Alias, "ws_") {
			continue
		}
		owner := p.planByAlias(ref.spec.Alias)
		if owner == nil || owner == p {
			continue
		}
		if bdecl := owner.declarationOf(sym); bdecl != nil && ast.IsClassDeclaration(bdecl) && len(owner.classTypeParams(bdecl)) == 0 {
			owner.derived[bdecl] = true
		}
	}
}

// resolveWorkspaceImports points each value imported from another workspace
// package at the declaration it finally names, through any re-exports: the
// owner's Go name for it (which may carry a module prefix), or, for a
// re-exported npm binding (export { Marked } from "marked"), that binding.
func (p *Plan) resolveWorkspaceImports() {
	for sym, ref := range p.boundSyms {
		if ref.isNamespace || !strings.HasPrefix(ref.spec.Alias, "ws_") {
			continue
		}
		target := p.c.GetAliasedSymbol(sym)
		if target == nil {
			continue
		}
		d := p.declarationOf(target)
		if d == nil {
			continue
		}
		f := ast.GetSourceFileOfNode(d)
		if owner := p.ws.byFile[f]; owner != nil {
			if owner == p {
				delete(p.boundSyms, sym)
				continue
			}
			if owner.wsAlias != ref.spec.Alias {
				ownerSpec := p.wsFileBindings[f]
				if ownerSpec == nil {
					ownerSpec = &BindingSpec{
						Package: owner.goPackage,
						Alias:   owner.wsAlias,
						dynSet:  map[string]bool{},
					}
				}
				ref.spec = ownerSpec
			}
			if name := owner.nameOf(d); name != "" {
				ref.exportName = name
			}
			if target.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsInterface|ast.SymbolFlagsTypeAlias) != 0 {
				p.registerBoundType(target, ref.spec, ref.exportName)
			}
			continue
		}
		if pkg := npmPackageOf(f.FileName()); pkg != "" {
			if spec := p.lookupBinding(pkg); spec != nil {
				ref.spec = spec
				ref.pkgName = pkg
				ref.exportName = target.Name
				if target.Flags&ast.SymbolFlagsClass != 0 {
					p.registerBoundType(target, spec, target.Name)
				}
			}
		}
	}

	// Also bind symbols imported through a same-package barrel (e.g.
	// `import { f } from "./index"` where `./index` re-exports `f` from an
	// earlier workspace package or shard).
	ownerSpecOf := func(owner *Plan, f *ast.SourceFile) *BindingSpec {
		if spec := p.wsFileBindings[f]; spec != nil {
			return spec
		}
		if p.config != nil {
			for _, b := range p.config.Bindings {
				if b.Alias == owner.wsAlias {
					return b
				}
			}
		}
		return &BindingSpec{Package: owner.goPackage, Alias: owner.wsAlias, dynSet: map[string]bool{}}
	}
	for _, m := range p.Modules {
		for _, s := range m.File.Statements.Nodes {
			if !ast.IsImportDeclaration(s) || ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			id := s.AsImportDeclaration()
			if id.ImportClause == nil {
				continue
			}
			ic := id.ImportClause.AsImportClause()
			bindSym := func(sym *ast.Symbol) {
				if sym == nil || p.boundSyms[sym] != nil {
					return
				}
				target := p.c.GetAliasedSymbol(sym)
				if target == nil {
					return
				}
				d := p.declarationOf(target)
				if d == nil {
					return
				}
				f := ast.GetSourceFileOfNode(d)
				owner := p.ws.byFile[f]
				if owner == nil || owner == p {
					return
				}
				spec := ownerSpecOf(owner, f)
				name := owner.nameOf(d)
				if name == "" {
					name = target.Name
				}
				p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: spec.Package, exportName: name}
				if target.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsInterface|ast.SymbolFlagsTypeAlias) != 0 {
					p.registerBoundType(target, spec, name)
				}
			}
			if ic.Name() != nil {
				bindSym(p.c.GetSymbolAtLocation(ic.Name()))
			}
			if ic.NamedBindings != nil && ast.IsNamedImports(ic.NamedBindings) {
				for _, el := range ic.NamedBindings.AsNamedImports().Elements.Nodes {
					is := el.AsImportSpecifier()
					if is.IsTypeOnly {
						continue
					}
					bindSym(p.c.GetSymbolAtLocation(is.Name()))
				}
			}
		}
	}
}

// npmPackageOf is the npm package name a node_modules file belongs to.
func npmPackageOf(file string) string {
	i := strings.LastIndex(file, "/node_modules/")
	if i < 0 {
		return ""
	}
	parts := strings.Split(file[i+len("/node_modules/"):], "/")
	if len(parts) >= 2 && strings.HasPrefix(parts[0], "@") {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// mapper is the plan-level type mapper used when another package asks this
// package (the owner) how it represents a type.
func (p *Plan) mapper() *typeMapper {
	if p.ownM == nil {
		p.ownM = &typeMapper{
			c:         p.c,
			plan:      p,
			classOf:   p.className,
			classType: p.classType,
			isLib:     p.isLibSymbol,
			onBoundUse: func(spec *BindingSpec) {
				p.typesImports[spec.Alias] = spec.Package
			},
			onFetchUse: func() {
				p.typesImports["node_fetch"] = "scriptgo/rt/node/fetch"
			},
			eraseTypeParams: true,
		}
	}
	return p.ownM
}

// isLibSymbol reports whether s is a name the runtime implements: declared
// by the default libraries or @types (other packages may only augment it
// with interface declarations, as @aws-sdk/types does for Blob).
func (p *Plan) isLibSymbol(s *ast.Symbol) bool {
	if s == nil || len(s.Declarations) == 0 {
		return false
	}
	lib := false
	for _, d := range s.Declarations {
		f := ast.GetSourceFileOfNode(d)
		if p.program.IsSourceFileDefaultLibrary(f.Path()) || isRuntimeTypes(f.FileName()) || isAmbientGlobalValue(d) {
			lib = true
			continue
		}
		if !ast.IsInterfaceDeclaration(d) {
			return false
		}
	}
	return lib
}

// typeOwnerSymbol is the symbol whose declaration decides which package owns
// a type: the type alias it was written as, else its own symbol.
func typeOwnerSymbol(t *checker.Type) *ast.Symbol {
	if al := t.Alias(); al != nil && al.Symbol() != nil {
		return al.Symbol()
	}
	return t.Symbol()
}

// foreignOwner returns the earlier workspace package that declares t, or nil
// when t is declared in this package, outside the workspace, or in a later
// package (which this package cannot import; that case is counted).
func (p *Plan) foreignOwner(t *checker.Type) *Plan {
	if p.ws == nil || t == nil {
		return nil
	}
	s := typeOwnerSymbol(t)
	if s == nil || len(s.Declarations) == 0 {
		return nil
	}
	f := ast.GetSourceFileOfNode(s.Declarations[0])
	owner := p.ws.byFile[f]
	if owner == nil || owner == p {
		return nil
	}
	if owner.wsIndex > p.wsIndex {
		p.ws.laterHits++
		return nil
	}
	return owner
}

// delegate asks owner for the name of its struct or union for t and returns
// it qualified for this package, or "" when the owner cannot represent t
// without depending on a later package.
func (p *Plan) delegate(owner *Plan, resolve func(*Plan) string) string {
	before := p.ws.laterHits
	name := resolve(owner)
	if name == "" || p.ws.laterHits != before {
		p.ws.laterHits = before
		return ""
	}
	// The owner's name may itself be another earlier package's type.
	return p.qualify(owner, name)
}

var goPredeclaredTypes = map[string]bool{
	"bool": true, "string": true, "float64": true, "float32": true, "int": true, "int8": true, "int16": true,
	"int32": true, "int64": true, "uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "byte": true, "rune": true, "any": true, "error": true, "func": true, "interface": true,
	"struct": true, "map": true, "chan": true, "complex64": true, "complex128": true,
}

var identRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// qualify rewrites a Go type written in owner's package so it can be written
// in this package: owner-local names get owner's import alias.
func (p *Plan) qualify(owner *Plan, t string) string {
	if owner == nil || owner == p || t == "" {
		return t
	}
	locs := identRe.FindAllStringIndex(t, -1)
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		start, end := loc[0], loc[1]
		b.WriteString(t[last:start])
		id := t[start:end]
		qualified := start > 0 && t[start-1] == '.'
		isPkg := end < len(t) && t[end] == '.'
		if !qualified && !isPkg && !goPredeclaredTypes[id] {
			b.WriteString(owner.wsAlias + ".")
		}
		b.WriteString(id)
		last = end
	}
	b.WriteString(t[last:])
	return b.String()
}

// planByAlias finds the workspace plan imported under alias.
func (p *Plan) planByAlias(alias string) *Plan {
	if p.ws == nil {
		return nil
	}
	for _, o := range p.ws.plans {
		if o.wsAlias == alias {
			return o
		}
	}
	return nil
}

// splitQualified splits "alias.Name" into its parts.
func splitQualified(name string) (string, string, bool) {
	dot := strings.IndexByte(name, '.')
	if dot <= 0 {
		return "", "", false
	}
	return name[:dot], name[dot+1:], true
}

// foreignStruct is the structInfo of another workspace package's struct as
// seen from this package (field types qualified), or nil.
func (p *Plan) foreignStruct(name string) *structInfo {
	if st, ok := p.qualStructs[name]; ok {
		return st
	}
	alias, local, ok := splitQualified(name)
	if !ok {
		return nil
	}
	owner := p.planByAlias(alias)
	if owner == nil {
		return nil
	}
	src := owner.structs[local]
	if src == nil {
		return nil
	}
	st := &structInfo{name: name, fieldMap: map[string]structField{}, src: src}
	for _, f := range src.fields {
		f.typ = p.qualify(owner, f.typ)
		st.fields = append(st.fields, f)
		st.fieldMap[f.tsName] = f
	}
	p.qualStructs[name] = st
	return st
}

// unionOf returns the discriminated union named t, local or of another
// workspace package, or nil.
func (p *Plan) unionOf(t string) *unionInfo {
	if p == nil {
		return nil
	}
	if u := p.unions[t]; u != nil {
		return u
	}
	if u, ok := p.qualUnions[t]; ok {
		return u
	}
	alias, local, ok := splitQualified(t)
	if !ok {
		return nil
	}
	owner := p.planByAlias(alias)
	if owner == nil {
		return nil
	}
	src := owner.unions[local]
	if src == nil {
		p.qualUnions[t] = nil
		return nil
	}
	u := &unionInfo{name: t, tagProp: src.tagProp, tagMethod: src.tagMethod, variants: map[string]*structInfo{}}
	for tag, v := range src.variants {
		u.variants[tag] = p.foreignStruct(alias + "." + v.name)
	}
	p.qualUnions[t] = u
	return u
}

// knownAliases maps every import alias a generated file may use to its Go
// package path: bindings, Node modules, and the other workspace packages.
func (p *Plan) knownAliases() map[string]string {
	out := map[string]string{}
	for _, spec := range p.nodeDefaults {
		out[spec.Alias] = spec.Package
	}
	if p.config != nil {
		for _, spec := range p.config.Bindings {
			out[spec.Alias] = spec.Package
		}
	}
	out["node_fetch"] = "scriptgo/rt/node/fetch"
	if p.ws != nil {
		for _, o := range p.ws.plans {
			if o != p {
				out[o.wsAlias] = o.goPackage
			}
		}
		delete(out, p.wsAlias)
	}
	return out
}

// usedAliasImports returns import lines for every known alias that body uses
// as a package qualifier and that is not already in have.
func (p *Plan) usedAliasImports(body string, have map[string]bool) []string {
	var out []string
	known := p.knownAliases()
	var aliases []string
	for a := range known {
		aliases = append(aliases, a)
	}
	sort.Strings(aliases)
	for _, a := range aliases {
		if have[a] {
			continue
		}
		if usesQualifier(body, a) {
			out = append(out, "\t"+a+" \""+known[a]+"\"")
			have[a] = true
		}
	}
	return out
}

// usesQualifier reports whether body contains alias used as `alias.X` with
// a word boundary before it.
func usesQualifier(body, alias string) bool {
	needle := alias + "."
	for i := 0; ; {
		j := strings.Index(body[i:], needle)
		if j < 0 {
			return false
		}
		k := i + j
		if k == 0 || !isIdentByte(body[k-1]) {
			return true
		}
		i = k + len(needle)
	}
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// declaredInWorkspace reports whether decl is in a source file of some
// workspace package's plan.
func (p *Plan) declaredInWorkspace(decl *ast.Node) bool {
	if p.ws == nil || decl == nil {
		return false
	}
	return p.ws.byFile[ast.GetSourceFileOfNode(decl)] != nil
}

// declaredInPackage reports whether s is declared only in npm package files
// (under node_modules), excluding the runtime's own @types libraries.
func (p *Plan) declaredInPackage(s *ast.Symbol) bool {
	if len(s.Declarations) == 0 {
		return false
	}
	for _, d := range s.Declarations {
		f := ast.GetSourceFileOfNode(d)
		if f == nil || !strings.Contains(f.FileName(), "/node_modules/") || isRuntimeTypes(f.FileName()) {
			return false
		}
	}
	return true
}

// isWorkspaceType reports whether a Go type names a type of another
// workspace package (compiled by scriptgo, unlike a bound adapter type).
func isWorkspaceType(t string) bool {
	t = strings.TrimPrefix(t, "*")
	return strings.HasPrefix(t, "ws_")
}

// isRuntimeTypes reports whether a declaration file describes the platform
// the runtime implements: @types packages, and undici-types (the fetch and
// web API types @types/node is built on).
func isRuntimeTypes(name string) bool {
	if strings.Contains(name, "/node_modules/@types/") || strings.Contains(name, "/node_modules/undici-types/") {
		return true
	}
	// TypeScript's own lib.*.d.ts, when resolved from an installed compiler.
	base := name[strings.LastIndex(name, "/")+1:]
	return strings.Contains(name, "/node_modules/@typescript/") && strings.HasPrefix(base, "lib.") && strings.HasSuffix(base, ".d.ts")
}

// isAmbientGlobalValue reports a global variable or function a script
// declaration file declares (declare var process: ...): nothing in the
// program implements it, so it is the host's, as the default library's are.
func isAmbientGlobalValue(d *ast.Node) bool {
	f := ast.GetSourceFileOfNode(d)
	if f == nil || !f.IsDeclarationFile || ast.IsExternalModule(f) {
		return false
	}
	switch {
	case ast.IsVariableDeclaration(d):
		return d.Parent != nil && d.Parent.Parent != nil && d.Parent.Parent.Parent == f.AsNode()
	case ast.IsFunctionDeclaration(d):
		return d.Parent == f.AsNode()
	}
	return false
}
