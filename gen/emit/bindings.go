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
	// CompilerOptions are tsconfig-style compiler options ("strict": false,
	// "target": "es5", "lib": [...]) laid over scriptgo's defaults.
	CompilerOptions json.RawMessage `json:"compilerOptions,omitempty"`
	// InterfaceFamilies maps every program interface that extends another
	// to the Go struct of its root ancestor (structs.go familyRoot), so a
	// value converted between related interfaces (Node, Expression,
	// Identifier) keeps its identity; members the root does not declare are
	// held dynamically.
	InterfaceFamilies bool `json:"interfaceFamilies,omitempty"`
	// MethodStructs (opt-in) maps a named, non-generic interface with at
	// least two methods (mostly methods) to a Go struct of function fields,
	// so its methods are called directly instead of looked up dynamically.
	// It assumes callers respect the interface's types: a value an untyped
	// caller passes (a JS extension) is converted to the declared parameter
	// types, so an ill-typed argument is coerced rather than kept as is.
	MethodStructs bool `json:"methodStructs,omitempty"`
	BaseDir         string          `json:"-"`
}

// WorkspacePkg describes one npm workspace package to emit as its own Go package.
type WorkspacePkg struct {
	Name      string   `json:"name"`               // npm package name, e.g. "@pi/tui"
	Dir       string   `json:"dir"`                // TS source root relative to scriptgo.json
	GoPackage string   `json:"goPackage"`          // Go import path, e.g. "pi-scriptgo/gen/tui"
	OutDir    string   `json:"outDir"`             // Output directory relative to -o
	Entry     string   `json:"entry"`              // Optional entry TS file (marks package main)
	Exclude   []string `json:"exclude,omitempty"`  // Relative paths/prefixes under Dir to skip
	Tests     bool     `json:"tests,omitempty"`    // Include *.test.ts files (a test suite package)
	Subpaths  []string `json:"subpaths,omitempty"` // Extra subdir patterns for wildcard imports (e.g. "providers", "components")
	Shards    int      `json:"shards,omitempty"`   // Optional DAG shard count (>1 splits into synthetic Go packages)
	files     map[*ast.SourceFile]bool
}

// BindingSpec maps one npm package name to a Go adapter package.
type BindingSpec struct {
	Package  string            `json:"package"`
	Alias    string            `json:"alias,omitempty"`
	Dir      string            `json:"dir,omitempty"`
	Types    map[string]string `json:"types,omitempty"`
	RetTypes map[string]string `json:"retTypes,omitempty"`
	Dynamic  []string          `json:"dynamic,omitempty"`
	// DynamicMembers are members of the package's types that are always
	// accessed dynamically (rt.GetProp/SetProp/CallMethod) because programs
	// replace them at runtime, like process.stdout.write.
	DynamicMembers []string `json:"dynamicMembers,omitempty"`
	// Submodules are members of the module that are another module
	// (node:fs's promises is node:fs/promises): ns.promises.f(...) calls
	// that module's binding.
	Submodules map[string]string `json:"submodules,omitempty"`
	// ModuleObject marks a package with a Module() function giving the
	// module object (Node built-ins that register one).
	ModuleObject bool `json:"moduleObject,omitempty"`
	// Default names the Go value that is the module's default export, when
	// that is an object whose members are called (typebox's default export
	// is Type): import T from "m"; T.f() calls <Default>.F().
	Default   string `json:"default,omitempty"`
	dynSet    map[string]bool
	dynMember map[string]bool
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
	interfaceFamilies = cfg.InterfaceFamilies
	methodStructs = cfg.MethodStructs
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
		b.dynMember = map[string]bool{}
		for _, d := range b.DynamicMembers {
			b.dynMember[d] = true
		}
	}
}

// workspaceAlias is the Go import alias of workspace package i: ws_ and
// its npm name without the scope (@acme/pi-ai is ws_pi_ai), or with it when
// another package has the same unscoped name.
func workspaceAlias(cfg *Config, i int) string {
	unscoped := func(name string) string {
		if strings.HasPrefix(name, "@") {
			if _, rest, ok := strings.Cut(name, "/"); ok {
				return rest
			}
		}
		return name
	}
	nameOf := func(w WorkspacePkg) string {
		if w.Name != "" {
			return w.Name
		}
		return filepath.Base(w.OutDir)
	}
	name := nameOf(cfg.Workspace[i])
	short := unscoped(name)
	for j, other := range cfg.Workspace {
		if j != i && unscoped(nameOf(other)) == short {
			return "ws_" + sanitizeIdent(name)
		}
	}
	return "ws_" + sanitizeIdent(short)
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

// defaultNodeBindings returns the built-in Node.js module bindings. Programs
// only import the Go packages for Node modules they actually reference, so
// unused modules (like net/http) are never linked.
func defaultNodeBindings() map[string]*BindingSpec {
	specs := map[string]*BindingSpec{
		"path": {ModuleObject: true,
			Package: "scriptgo/rt/node/path",
			Types:   map[string]string{"ParsedPath": "*ParsedPath"},
		},
		"os":     {Package: "scriptgo/rt/node/os", ModuleObject: true},
		"url":    {Package: "scriptgo/rt/node/url", ModuleObject: true, Types: map[string]string{"URL": "*URL", "URLSearchParams": "*URLSearchParams"}},
		"events": {Package: "scriptgo/rt/node/events", Types: map[string]string{"EventEmitter": "*EventEmitter"}},
		"util":   {Package: "scriptgo/rt/node/util"},
		"fs": {ModuleObject: true,
			Package:    "scriptgo/rt/node/fs",
			Types:      map[string]string{"Stats": "*Stats", "ReadStream": "*ReadStream", "WriteStream": "*WriteStream"},
			Dynamic:    []string{"readFileSync", "readdirSync", "mkdirSync"},
			Submodules: map[string]string{"promises": "fs/promises"},
		},
		"fs/promises": {ModuleObject: true,
			Package:  "scriptgo/rt/node/fspromises",
			Types:    map[string]string{"Stats": "*Stats"},
			RetTypes: map[string]string{"readFile": "*rt.Promise[rt.Value]", "readdir": "*rt.Promise[rt.Value]", "open": "*rt.Promise[rt.Value]", "mkdir": "*rt.Promise[rt.Value]"},
		},
		"process": {Package: "scriptgo/rt/node/process", DynamicMembers: []string{"write", "on"}},
		"child_process": {
			Package: "scriptgo/rt/node/childprocess",
			Types:   map[string]string{"ChildProcess": "*ChildProcess", "SpawnSyncResult": "*SpawnSyncResult", "SpawnSyncReturns": "*SpawnSyncResult"},
			Dynamic: []string{"execFileSync", "execSync"},
		},
		"stream":   {Package: "scriptgo/rt/node/stream", Types: map[string]string{"Readable": "*Readable", "Writable": "*Writable", "PassThrough": "*PassThrough"}},
		"readline": {Package: "scriptgo/rt/node/readline", Types: map[string]string{"Interface": "*Interface"}},
		"tty":      {Package: "scriptgo/rt/node/tty", Types: map[string]string{"ReadStream": "*ReadStream", "WriteStream": "*WriteStream"}},
		"crypto": {ModuleObject: true,
			Package: "scriptgo/rt/node/crypto",
			Types:   map[string]string{"Hash": "*Hash"},
			Dynamic: []string{"digest"},
		},
		"zlib":          {Package: "scriptgo/rt/node/zlib"},
		"http":          {Package: "scriptgo/rt/node/http", Types: map[string]string{"Server": "*Server", "IncomingMessage": "*IncomingMessage", "ServerResponse": "*ServerResponse"}},
		"https":         {Package: "scriptgo/rt/node/http", Types: map[string]string{"Server": "*Server", "IncomingMessage": "*IncomingMessage", "ServerResponse": "*ServerResponse"}},
		"buffer":        {Package: "scriptgo/rt/node/buffer", Types: map[string]string{"Buffer": "*rt.Bytes"}},
		"module":        {Package: "scriptgo/rt/node/module", Types: map[string]string{"RequireFunc": "*RequireFunc", "Module": "*Module"}},
		"perf_hooks":    {Package: "scriptgo/rt/node/perfhooks"},
		"assert/strict": {Package: "scriptgo/rt/node/assertstrict"},
		"assert":        {Package: "scriptgo/rt/node/assert", Dynamic: []string{"strict"}},
		"test": {
			Package: "scriptgo/rt/node/testrunner",
			Types:   map[string]string{"TestContext": "*Context", "SuiteContext": "*Context", "MockTracker": "*MockTracker", "Mock": "*MockFunction", "MockTimers": "*MockTimers"},
		},
		"string_decoder":    {Package: "scriptgo/rt/node/stringdecoder", Types: map[string]string{"StringDecoder": "*StringDecoder"}},
		"timers/promises":   {Package: "scriptgo/rt/node/timerspromises"},
		"readline/promises": {Package: "scriptgo/rt/node/readlinepromises", Types: map[string]string{"Interface": "*Interface"}},
		"stream/promises":   {Package: "scriptgo/rt/node/streampromises"},
		"worker_threads":    {Package: "scriptgo/rt/node/workerthreads", Types: map[string]string{"Worker": "*Worker"}},
		"v8":                {Package: "scriptgo/rt/node/v8", Types: map[string]string{"GCProfiler": "*GCProfiler"}, Dynamic: []string{"getHeapStatistics"}, DynamicMembers: []string{"stop"}},
		"vm":                {Package: "scriptgo/rt/node/vm", Dynamic: []string{"runInNewContext"}},
	}
	out := map[string]*BindingSpec{}
	for name, spec := range specs {
		spec.Alias = "node_" + sanitizeIdent(name)
		spec.dynSet = map[string]bool{}
		for _, d := range spec.Dynamic {
			spec.dynSet[d] = true
		}
		spec.dynMember = map[string]bool{}
		for _, d := range spec.DynamicMembers {
			spec.dynMember[d] = true
		}
		out[name] = spec
		out["node:"+name] = spec
	}
	return out
}

func (p *Plan) lookupBinding(pkgName string) *BindingSpec {
	if p.config != nil && p.config.Bindings != nil {
		if spec, ok := p.config.Bindings[pkgName]; ok {
			return spec
		}
		// Match workspace package subpath imports (e.g. "@scope/pkg/subpath").
		for k, spec := range p.config.Bindings {
			if strings.HasPrefix(spec.Alias, "ws_") && strings.HasPrefix(pkgName, k+"/") {
				return spec
			}
		}
	}
	if p.nodeDefaults != nil {
		if spec, ok := p.nodeDefaults[pkgName]; ok {
			return spec
		}
	}
	return nil
}

// collectBoundImports indexes imports that resolve to configured bindings or
// built-in Node.js modules.
func (p *Plan) collectBoundImports() {
	for _, m := range p.Modules {
		for _, s := range m.File.Statements.Nodes {
			if ast.IsExportDeclaration(s) && !ast.IsTypeOnlyImportOrExportDeclaration(s) {
				ed := s.AsExportDeclaration()
				if ed.ModuleSpecifier != nil && ast.IsStringLiteral(ed.ModuleSpecifier) {
					if spec := p.lookupBinding(ed.ModuleSpecifier.Text()); spec != nil && ed.ExportClause != nil && ast.IsNamedExports(ed.ExportClause) {
						for _, el := range ed.ExportClause.AsNamedExports().Elements.Nodes {
							es := el.AsExportSpecifier()
							if es.IsTypeOnly {
								continue
							}
							orig := es.Name().Text()
							if es.PropertyName != nil {
								orig = es.PropertyName.Text()
							}
							if sym := p.c.GetSymbolAtLocation(es.Name()); sym != nil && sym.Flags&ast.SymbolFlagsAlias != 0 {
								if target := p.c.GetAliasedSymbol(sym); target != nil {
									p.registerBoundType(target, spec, orig)
								}
							}
						}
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
			pkgName := id.ModuleSpecifier.Text()
			spec := p.lookupBinding(pkgName)
			if spec == nil {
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

func (p *Plan) registerBoundType(target *ast.Symbol, spec *BindingSpec, exportName string) *boundClassInfo {
	if target == nil || target.Flags&(ast.SymbolFlagsClass|ast.SymbolFlagsInterface) == 0 {
		return nil
	}
	// An interface is a shape, not an adapter type: another workspace
	// package's interface is that package's struct (see foreignOwner), and an
	// npm package's interface is mapped structurally from its declaration
	// unless the binding names a Go type for it.
	if target.Flags&ast.SymbolFlagsClass == 0 {
		if _, ok := spec.Types[exportName]; !ok || strings.HasPrefix(spec.Alias, "ws_") {
			return nil
		}
	}
	goName := GoExportName(exportName)
	goType := "*" + spec.Alias + "." + goName
	if custom, ok := spec.Types[exportName]; ok {
		if strings.Contains(custom, ".") {
			goType = custom
		} else if strings.HasPrefix(custom, "*") {
			goType = "*" + spec.Alias + "." + custom[1:]
		} else {
			goType = spec.Alias + "." + custom
		}
	}
	bi := &boundClassInfo{
		spec:    spec,
		goType:  goType,
		newFunc: spec.Alias + ".New" + goName,
	}
	p.boundTypes[target] = bi
	return bi
}

// lookupBoundType returns the boundClassInfo for sym, lazily resolving types
// declared inside an ambient `declare module "<pkg>"` matching a binding.
func (p *Plan) lookupBoundType(sym *ast.Symbol) *boundClassInfo {
	if p == nil || sym == nil {
		return nil
	}
	if bi, ok := p.boundTypes[sym]; ok {
		return bi
	}
	for _, decl := range sym.Declarations {
		for cur := decl.Parent; cur != nil; cur = cur.Parent {
			if cur.Kind == ast.KindModuleDeclaration {
				md := cur.AsModuleDeclaration()
				if md.Name() != nil && ast.IsStringLiteral(md.Name()) {
					if spec := p.lookupBinding(md.Name().Text()); spec != nil {
						if _, ok := spec.Types[sym.Name]; ok {
							return p.registerBoundType(sym, spec, sym.Name)
						}
					}
				}
			}
		}
	}
	return nil
}

// isBoundType reports whether goType belongs to a bound Go adapter package
// (either configured in scriptgo.json or a built-in Node runtime package).
func (p *Plan) isBoundType(goType string) *BindingSpec {
	if p == nil {
		return nil
	}
	bare := strings.TrimPrefix(goType, "*")
	dot := strings.IndexByte(bare, '.')
	if dot <= 0 {
		return nil
	}
	alias := bare[:dot]
	if p.config != nil {
		for _, b := range p.config.Bindings {
			if b.Alias == alias {
				return b
			}
		}
	}
	for _, b := range p.nodeDefaults {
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

func isWorkspaceSpec(cfg *Config, spec string) bool {
	for _, w := range cfg.Workspace {
		if w.Name != "" && (spec == w.Name || strings.HasPrefix(spec, w.Name+"/")) {
			return true
		}
	}
	return false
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
			if !ast.IsImportDeclaration(s) || isTypeOnlyImportOrExport(s) {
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
			if plan.nodeDefaults != nil && plan.nodeDefaults[spec] != nil {
				continue
			}
			if cfg != nil && isWorkspaceSpec(cfg, spec) {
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
