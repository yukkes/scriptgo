package emit

import (
	"path/filepath"
	"strings"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// NewPackagePlan creates an emission Plan scoped to one workspace package
// (cfg.Workspace[idx]). Other workspace packages are automatically bound as
// external Go package imports so cross-package imports compile to separate Go
// packages with Go's build cache.
func NewPackagePlan(program *compiler.Program, c *checker.Checker, cfg *Config, idx int) *Plan {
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
	p.tests = w.Tests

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
		initFunc := "init_" + stem
		if p.Exported {
			// Other packages initialize exactly the modules they import.
			initFunc = "Init_" + stem
		}
		m := &Module{File: sf, Stem: stem, InitFunc: initFunc, IsJSON: isJSON}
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
		if w.files != nil {
			if !w.files[sf] {
				continue
			}
		} else if !strings.HasPrefix(filepath.Clean(sf.FileName()), pkgDir) {
			continue
		}
		addMod(sf, strings.HasSuffix(sf.FileName(), ".json"))
	}
	// Also include the files the package's modules import by relative path
	// from outside pkgDir and outside every other workspace package: JSON
	// (../package.json) and sources (a test importing ../examples/x.ts or
	// ../scripts/y.ts), and what those import in turn.
	var otherDirs []string
	otherFiles := map[*ast.SourceFile]bool{}
	for j, other := range cfg.Workspace {
		if j == idx {
			continue
		}
		if other.files != nil {
			for sf := range other.files {
				otherFiles[sf] = true
			}
			continue
		}
		d := other.Dir
		if !filepath.IsAbs(d) && cfg.BaseDir != "" {
			d = filepath.Join(cfg.BaseDir, d)
		}
		otherDirs = append(otherDirs, filepath.Clean(d)+string(filepath.Separator))
	}
	inOther := func(sf *ast.SourceFile) bool {
		if otherFiles[sf] {
			return true
		}
		name := filepath.Clean(sf.FileName())
		for _, d := range otherDirs {
			if strings.HasPrefix(name, d) {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(p.Modules); i++ {
		m := p.Modules[i]
		if m.IsJSON {
			continue
		}
		for _, s := range m.File.Statements.Nodes {
			var spec *ast.Node
			switch {
			case ast.IsImportDeclaration(s) && !ast.IsTypeOnlyImportOrExportDeclaration(s):
				spec = s.AsImportDeclaration().ModuleSpecifier
			case ast.IsExportDeclaration(s) && !ast.IsTypeOnlyImportOrExportDeclaration(s):
				spec = s.AsExportDeclaration().ModuleSpecifier
			}
			if spec == nil || !ast.IsStringLiteral(spec) || !strings.HasPrefix(spec.Text(), ".") {
				continue
			}
			sym := c.ResolveExternalModuleName(spec)
			if sym == nil || sym.ValueDeclaration == nil || !ast.IsSourceFile(sym.ValueDeclaration) {
				continue
			}
			target := sym.ValueDeclaration.AsSourceFile()
			name := target.FileName()
			switch {
			case strings.HasSuffix(name, ".json"):
				addMod(target, true)
			case target.IsDeclarationFile || strings.Contains(name, "/node_modules/") || (w.files == nil && strings.HasPrefix(filepath.Clean(name), pkgDir)) || (w.files != nil && w.files[target]) || inOther(target):
			default:
				addMod(target, false)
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
			Package: other.GoPackage,
			Alias:   workspaceAlias(cfg, j),
			dynSet:  map[string]bool{},
		}
		bindKey := other.Name
		if bindKey == "" {
			bindKey = spec.Package
		}
		merged.Bindings[bindKey] = spec
		if other.files != nil {
			for sf := range other.files {
				p.wsFileBindings[sf] = spec
			}
		} else {
			p.wsDirBindings[otherDir] = spec
		}
	}
	merged.normalize()

	p.assignNames()
	p.linkClasses()
	p.collectImplementedInterfaces()
	p.collectPredicateShapes()
	p.collectAccessorTargets()
	p.SetConfig(merged)
	p.collectWorkspaceImports()
	return p
}

// collectWorkspaceImports binds relative imports that cross into another
// workspace package (in addition to bare npm-name imports handled by bindings).
func (p *Plan) collectWorkspaceImports() {
	if len(p.wsDirBindings) == 0 && len(p.wsFileBindings) == 0 {
		return
	}
	for _, m := range p.Modules {
		for _, s := range m.File.Statements.Nodes {
			if ast.IsExportDeclaration(s) && !ast.IsTypeOnlyImportOrExportDeclaration(s) {
				ed := s.AsExportDeclaration()
				if ed.ModuleSpecifier != nil && ast.IsStringLiteral(ed.ModuleSpecifier) {
					if spec := p.workspaceSpecForSpecifier(ed.ModuleSpecifier); spec != nil && !isTypeOnlyImportOrExport(s) {
						var target *ast.SourceFile
						if sym := p.c.ResolveExternalModuleName(ed.ModuleSpecifier); sym != nil && sym.ValueDeclaration != nil && ast.IsSourceFile(sym.ValueDeclaration) {
							target = sym.ValueDeclaration.AsSourceFile()
						}
						p.wsDepInits[m] = append(p.wsDepInits[m], wsDep{spec: spec, file: target})
					}
				}
				continue
			}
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
			var target *ast.SourceFile
			if sym := p.c.ResolveExternalModuleName(id.ModuleSpecifier); sym != nil && sym.ValueDeclaration != nil && ast.IsSourceFile(sym.ValueDeclaration) {
				target = sym.ValueDeclaration.AsSourceFile()
			}
			if !isTypeOnlyImportOrExport(s) {
				p.wsDepInits[m] = append(p.wsDepInits[m], wsDep{spec: spec, file: target})
			}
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
							p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: id.ModuleSpecifier.Text(), exportName: orig}
							if target := p.c.GetAliasedSymbol(sym); target != nil {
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
	if spec := p.wsFileBindings[sf]; spec != nil {
		return spec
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

// wsDep is an import of another workspace package's module.
type wsDep struct {
	spec *BindingSpec
	file *ast.SourceFile
}
