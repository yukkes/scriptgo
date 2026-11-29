package emit

import (
	"encoding/json"
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/compiler"
)

// Config is the contents of scriptgo.json.
type Config struct {
	Bindings  map[string]*BindingSpec `json:"bindings"`
	Workspace []WorkspacePkg          `json:"workspace,omitempty"`
	BaseDir   string                  `json:"-"`
}

// WorkspacePkg describes one npm workspace package to emit as its own Go package.
type WorkspacePkg struct {
	Name      string `json:"name"`      // npm package name, e.g. "@pi/tui"
	Dir       string `json:"dir"`       // TS source root relative to scriptgo.json
	GoPackage string `json:"goPackage"` // Go import path, e.g. "pi-scriptgo/gen/tui"
	OutDir    string `json:"outDir"`    // Output directory relative to -o
	Entry     string `json:"entry"`     // Optional entry TS file (marks package main)
}

// BindingSpec maps one npm package name to a Go adapter package.
type BindingSpec struct {
	Package string            `json:"package"`
	Alias   string            `json:"alias,omitempty"`
	Dir     string            `json:"dir,omitempty"`
	Types   map[string]string `json:"types,omitempty"`
	Dynamic []string          `json:"dynamic,omitempty"`
	dynSet  map[string]bool
}

// UnmarshalJSON accepts either a Go package path string or a full object.
func (b *BindingSpec) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		b.Package = s
		return nil
	}
	type raw BindingSpec
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	*b = BindingSpec(r)
	return nil
}

// LoadConfig reads a scriptgo.json file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(path)
	cfg.BaseDir = filepath.Dir(abs)
	cfg.normalize()
	return &cfg, nil
}

func (c *Config) normalize() {
	if c == nil {
		return
	}
	used := map[string]int{}
	var keys []string
	for k := range c.Bindings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b := c.Bindings[k]
		if b.Alias == "" {
			b.Alias = "bind_" + sanitizeIdent(k)
		}
		if used[b.Alias] > 0 {
			b.Alias = fmt.Sprintf("%s_%d", b.Alias, used[b.Alias])
		}
		used[b.Alias]++
		b.dynSet = map[string]bool{}
		for _, d := range b.Dynamic {
			b.dynSet[d] = true
		}
	}
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" || (out[0] >= '0' && out[0] <= '9') {
		out = "pkg_" + out
	}
	return out
}

// GoExportName converts a JS/TS identifier into an exported Go identifier
// (leading uppercase letter) for binding adapters and cross-package exports.
func GoExportName(name string) string {
	if name == "" {
		return "X"
	}
	safe := strings.ReplaceAll(name, "$", "S_")
	var b strings.Builder
	upperNext := true
	for i, r := range safe {
		if r == '-' || r == '.' || r == '/' {
			upperNext = true
			continue
		}
		if i == 0 && !(unicode.IsLetter(r)) {
			b.WriteByte('X')
			if unicode.IsDigit(r) || r == '_' {
				b.WriteRune(r)
			}
			upperNext = false
			continue
		}
		if upperNext {
			b.WriteRune(unicode.ToUpper(r))
			upperNext = false
		} else {
			b.WriteRune(r)
		}
	}
	res := b.String()
	if res == "" {
		return "X"
	}
	return res
}

type boundImportRef struct {
	spec        *BindingSpec
	pkgName     string
	exportName  string // "default" for default import, "*" for namespace import, or exported name
	isNamespace bool
	isDefault   bool
}

type boundClassInfo struct {
	spec    *BindingSpec
	goType  string // e.g. "*bind_mini_util.Formatter"
	newFunc string // e.g. "bind_mini_util.NewFormatter"
}

// collectBoundImports indexes imports that resolve to configured bindings.
func (p *Plan) collectBoundImports() {
	if p.config == nil || len(p.config.Bindings) == 0 {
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
			pkgName := id.ModuleSpecifier.Text()
			spec, ok := p.config.Bindings[pkgName]
			if !ok {
				continue
			}
			clause := id.ImportClause
			if clause == nil {
				continue
			}
			ic := clause.AsImportClause()
			if ic.Name() != nil {
				if sym := p.c.GetSymbolAtLocation(ic.Name()); sym != nil {
					p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: pkgName, exportName: "default", isDefault: true}
				}
			}
			if ic.NamedBindings != nil {
				switch {
				case ast.IsNamespaceImport(ic.NamedBindings):
					nb := ic.NamedBindings.AsNamespaceImport()
					if sym := p.c.GetSymbolAtLocation(nb.Name()); sym != nil {
						p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: pkgName, exportName: "*", isNamespace: true}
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
							p.boundSyms[sym] = &boundImportRef{spec: spec, pkgName: pkgName, exportName: orig}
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

func (p *Plan) registerBoundType(target *ast.Symbol, spec *BindingSpec, exportName string) {
	if target == nil || target.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsInterface) == 0 {
		return
	}
	goName := GoExportName(exportName)
	goType := "*" + spec.Alias + "." + goName
	if custom, ok := spec.Types[exportName]; ok {
		if strings.HasPrefix(custom, "*") {
			goType = "*" + spec.Alias + "." + custom[1:]
		} else {
			goType = spec.Alias + "." + custom
		}
	}
	p.boundTypes[target] = &boundClassInfo{
		spec:    spec,
		goType:  goType,
		newFunc: spec.Alias + ".New" + goName,
	}
}

// isBoundType reports whether goType belongs to a bound Go adapter package.
func (p *Plan) isBoundType(goType string) *BindingSpec {
	if p == nil || p.config == nil {
		return nil
	}
	bare := strings.TrimPrefix(goType, "*")
	dot := strings.IndexByte(bare, '.')
	if dot <= 0 {
		return nil
	}
	alias := bare[:dot]
	for _, b := range p.config.Bindings {
		if b.Alias == alias {
			return b
		}
	}
	return nil
}

// ---- bindgen ----------------------------------------------------------

// UsedSymbol describes one symbol imported from an external package and how
// the TS program uses it.
type UsedSymbol struct {
	Name    string   `json:"name"`
	GoName  string   `json:"goName"`
	Kind    string   `json:"kind"` // "func", "class", "var"
	Params  []string `json:"params,omitempty"`
	Ret     string   `json:"ret,omitempty"`
	Methods []string `json:"methods,omitempty"`
	Sites   []string `json:"sites,omitempty"`
}

// PackageSurface is the extracted API surface of one external npm package.
type PackageSurface struct {
	Package   string       `json:"package"`
	GoPackage string       `json:"goPackage,omitempty"`
	Symbols   []UsedSymbol `json:"symbols"`
}

// ExtractBindings inspects all program source files and returns the exact
// external package symbols used by the program, along with their Go types.
func ExtractBindings(program *compiler.Program, c *checker.Checker, cfg *Config) []PackageSurface {
	plan := NewPlan(program, c)
	if cfg != nil {
		plan.SetConfig(cfg)
	}
	type symAcc struct {
		name    string
		goName  string
		kind    string
		params  []string
		ret     string
		methods map[string]string // goMethod -> signature
		sites   map[string]bool
	}
	byPkg := map[string]map[string]*symAcc{}
	add := func(pkg, name, kind, site string) *symAcc {
		if byPkg[pkg] == nil {
			byPkg[pkg] = map[string]*symAcc{}
		}
		a := byPkg[pkg][name]
		if a == nil {
			a = &symAcc{name: name, goName: GoExportName(name), kind: kind, methods: map[string]string{}, sites: map[string]bool{}}
			byPkg[pkg][name] = a
		}
		if site != "" {
			a.sites[site] = true
		}
		return a
	}

	for _, m := range plan.Modules {
		e := New(plan, m)
		// Map local imported symbols -> (pkgName, exportName, isNamespace)
		type impInfo struct {
			pkg         string
			exportName  string
			isNamespace bool
		}
		localImp := map[*ast.Symbol]impInfo{}
		for _, s := range m.File.Statements.Nodes {
			if !ast.IsImportDeclaration(s) || ast.IsTypeOnlyImportOrExportDeclaration(s) {
				continue
			}
			id := s.AsImportDeclaration()
			if id.ModuleSpecifier == nil || !ast.IsStringLiteral(id.ModuleSpecifier) {
				continue
			}
			spec := id.ModuleSpecifier.Text()
			if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || plan.moduleOf(id.ModuleSpecifier) != nil {
				continue
			}
			ic := id.ImportClause
			if ic == nil {
				continue
			}
			cnode := ic.AsImportClause()
			if cnode.Name() != nil {
				if sym := c.GetSymbolAtLocation(cnode.Name()); sym != nil {
					localImp[sym] = impInfo{pkg: spec, exportName: "default"}
				}
			}
			if cnode.NamedBindings != nil {
				switch {
				case ast.IsNamespaceImport(cnode.NamedBindings):
					if sym := c.GetSymbolAtLocation(cnode.NamedBindings.AsNamespaceImport().Name()); sym != nil {
						localImp[sym] = impInfo{pkg: spec, exportName: "*", isNamespace: true}
					}
				case ast.IsNamedImports(cnode.NamedBindings):
					for _, el := range cnode.NamedBindings.AsNamedImports().Elements.Nodes {
						is := el.AsImportSpecifier()
						if is.IsTypeOnly {
							continue
						}
						orig := is.Name().Text()
						if is.PropertyName != nil {
							orig = is.PropertyName.Text()
						}
						if sym := c.GetSymbolAtLocation(is.Name()); sym != nil {
							localImp[sym] = impInfo{pkg: spec, exportName: orig}
						}
					}
				}
			}
		}

		var visit func(n *ast.Node) bool
		visit = func(n *ast.Node) bool {
			// Skip import declarations themselves and type annotations.
			if ast.IsImportDeclaration(n) || ast.IsTypeNode(n) {
				return false
			}
			switch {
			case ast.IsNewExpression(n):
				ne := n.AsNewExpression()
				var info impInfo
				var ok bool
				if ast.IsIdentifier(ne.Expression) {
					info, ok = localImp[c.GetSymbolAtLocation(ne.Expression)]
				} else if ast.IsPropertyAccessExpression(ne.Expression) && ast.IsIdentifier(ne.Expression.Expression()) {
					if ns, nsOk := localImp[c.GetSymbolAtLocation(ne.Expression.Expression())]; nsOk && ns.isNamespace {
						info, ok = impInfo{pkg: ns.pkg, exportName: ne.Expression.Name().Text()}, true
					}
				}
				if ok && !info.isNamespace {
					site := fmt.Sprintf("%s:%d", filepath.Base(m.File.FileName()), e.lineNumber(n))
					a := add(info.pkg, info.exportName, "class", site)
					if sig := c.GetResolvedSignature(n); sig != nil && len(a.params) == 0 {
						for _, param := range sig.Parameters() {
							pt := e.m.goType(c.GetTypeOfSymbol(param))
							if pt == "" {
								pt = Dyn
							}
							a.params = append(a.params, GoName(param.Name)+" "+pt)
						}
						a.ret = "*" + GoExportName(info.exportName)
					}
				}
			case ast.IsCallExpression(n):
				ce := n.AsCallExpression()
				var info impInfo
				var ok bool
				if ast.IsIdentifier(ce.Expression) {
					info, ok = localImp[c.GetSymbolAtLocation(ce.Expression)]
				} else if ast.IsPropertyAccessExpression(ce.Expression) && ast.IsIdentifier(ce.Expression.Expression()) {
					if ns, nsOk := localImp[c.GetSymbolAtLocation(ce.Expression.Expression())]; nsOk && ns.isNamespace {
						info, ok = impInfo{pkg: ns.pkg, exportName: ce.Expression.Name().Text()}, true
					}
				}
				if ok && !info.isNamespace {
					site := fmt.Sprintf("%s:%d", filepath.Base(m.File.FileName()), e.lineNumber(n))
					a := add(info.pkg, info.exportName, "func", site)
					if sig := c.GetResolvedSignature(n); sig != nil && len(a.params) == 0 && a.ret == "" {
						for _, param := range sig.Parameters() {
							pt := e.m.goType(c.GetTypeOfSymbol(param))
							if pt == "" {
								pt = Dyn
							}
							a.params = append(a.params, GoName(param.Name)+" "+pt)
						}
						a.ret = e.m.goType(c.GetReturnTypeOfSignature(sig))
					}
				}
			case ast.IsPropertyAccessExpression(n):
				if ast.IsIdentifier(n.Expression()) {
					if ns, nsOk := localImp[c.GetSymbolAtLocation(n.Expression())]; nsOk && ns.isNamespace {
						if p := n.Parent; p != nil && ((ast.IsCallExpression(p) && p.Expression() == n) || (ast.IsNewExpression(p) && p.Expression() == n)) {
							break
						}
						site := fmt.Sprintf("%s:%d", filepath.Base(m.File.FileName()), e.lineNumber(n))
						a := add(ns.pkg, n.Name().Text(), "var", site)
						if a.ret == "" {
							a.ret = e.goTypeOf(n)
						}
					}
				}
			case ast.IsIdentifier(n):
				if info, ok := localImp[c.GetSymbolAtLocation(n)]; ok && !info.isNamespace {
					p := n.Parent
					if p != nil && ((ast.IsCallExpression(p) && p.Expression() == n) || (ast.IsNewExpression(p) && p.Expression() == n)) {
						break
					}
					site := fmt.Sprintf("%s:%d", filepath.Base(m.File.FileName()), e.lineNumber(n))
					a := add(info.pkg, info.exportName, "var", site)
					if a.ret == "" {
						a.ret = e.goTypeOf(n)
					}
				}
			}
			n.ForEachChild(visit)
			return false
		}
		m.File.AsNode().ForEachChild(visit)
	}

	var pkgs []string
	for k := range byPkg {
		pkgs = append(pkgs, k)
	}
	sort.Strings(pkgs)
	var out []PackageSurface
	for _, pkg := range pkgs {
		ps := PackageSurface{Package: pkg}
		if cfg != nil && cfg.Bindings[pkg] != nil {
			ps.GoPackage = cfg.Bindings[pkg].Package
		}
		var names []string
		for k := range byPkg[pkg] {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			a := byPkg[pkg][name]
			var sites []string
			for s := range a.sites {
				sites = append(sites, s)
			}
			sort.Strings(sites)
			ps.Symbols = append(ps.Symbols, UsedSymbol{
				Name:   a.name,
				GoName: a.goName,
				Kind:   a.kind,
				Params: a.params,
				Ret:    a.ret,
				Sites:  sites,
			})
		}
		out = append(out, ps)
	}
	return out
}

// EmitBindingStub generates a Go adapter stub file for one external package.
func EmitBindingStub(surf PackageSurface, goPkgName string) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("// Binding adapter stub for npm package %q.\n", surf.Package))
	b.WriteString(fmt.Sprintf("package %s\n\n", goPkgName))
	b.WriteString("import \"scriptgo/rt\"\n\nvar _ rt.Value\n\n")
	for _, sym := range surf.Symbols {
		switch sym.Kind {
		case "class":
			b.WriteString(fmt.Sprintf("type %s struct{}\n\n", sym.GoName))
			b.WriteString(fmt.Sprintf("func New%s(%s) *%s {\n", sym.GoName, strings.Join(sym.Params, ", "), sym.GoName))
			b.WriteString(fmt.Sprintf("\tpanic(\"unimplemented: new %s.%s\")\n}\n\n", surf.Package, sym.Name))
		case "func":
			ret := ""
			if sym.Ret != "" {
				ret = " " + sym.Ret
			}
			b.WriteString(fmt.Sprintf("func %s(%s)%s {\n", sym.GoName, strings.Join(sym.Params, ", "), ret))
			b.WriteString(fmt.Sprintf("\tpanic(\"unimplemented: %s.%s\")\n}\n\n", surf.Package, sym.Name))
		default:
			t := sym.Ret
			if t == "" {
				t = Dyn
			}
			b.WriteString(fmt.Sprintf("var %s %s\n\n", sym.GoName, t))
		}
	}
	return b.String()
}

// CheckBindingDir parses Go files in dir and reports any symbols from surf
// that are not exported by the Go adapter package.
func CheckBindingDir(surf PackageSurface, dir string) ([]string, error) {
	entries, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	exported := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range entries {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *goast.FuncDecl:
				if d.Recv == nil && d.Name.IsExported() {
					exported[d.Name.Name] = true
				}
			case *goast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *goast.TypeSpec:
						if s.Name.IsExported() {
							exported[s.Name.Name] = true
						}
					case *goast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								exported[n.Name] = true
							}
						}
					}
				}
			}
		}
	}
	var missing []string
	for _, sym := range surf.Symbols {
		switch sym.Kind {
		case "class":
			if !exported[sym.GoName] {
				missing = append(missing, fmt.Sprintf("%s: missing type %s (used at %s)", surf.Package, sym.GoName, strings.Join(sym.Sites, ", ")))
			}
			if !exported["New"+sym.GoName] {
				missing = append(missing, fmt.Sprintf("%s: missing constructor New%s (used at %s)", surf.Package, sym.GoName, strings.Join(sym.Sites, ", ")))
			}
		default:
			if !exported[sym.GoName] {
				missing = append(missing, fmt.Sprintf("%s: missing %s %s (used at %s)", surf.Package, sym.Kind, sym.GoName, strings.Join(sym.Sites, ", ")))
			}
		}
	}
	return missing, nil
}
