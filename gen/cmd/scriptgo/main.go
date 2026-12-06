// Command scriptgo translates TypeScript to Go.
//
//	scriptgo build [-c scriptgo.json] <entry.ts> -o <dir>   write one Go file per module into <dir>
//	scriptgo scan [-v] [-c scriptgo.json] <file.ts>...      report constructs the emitter does not handle
//	scriptgo bindgen [-c scriptgo.json] [--check] [-o dir] <file.ts>...
//
// It type-checks the input with typescript-go in this process: the same
// checker as TypeScript 7, with no checker server to talk to.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/collections"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/diagnosticwriter"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs/osvfs"
	"github.com/microsoft/typescript-go/shim/scriptgo/emit"
)

func projectDir(files []string) string {
	if len(files) > 0 {
		dir := filepath.Dir(files[0])
		for {
			if _, err := os.Stat(filepath.Join(dir, "node_modules")); err == nil {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	cwd, _ := os.Getwd()
	return cwd
}

func newProgram(files []string) *compiler.Program {
	return newProgramWithConfig(files, nil)
}

func newProgramWithConfig(files []string, cfg *emit.Config) *compiler.Program {
	cwd := projectDir(files)
	fs := bundled.WrapFS(osvfs.FS())
	host := compiler.NewCompilerHost(cwd, fs, bundled.LibPath(), nil, nil)
	opts := &core.CompilerOptions{
		Strict:                     core.TSTrue,
		Target:                     core.ScriptTargetES2024,
		Module:                     core.ModuleKindESNext,
		ModuleResolution:           core.ModuleResolutionKindBundler,
		Lib:                        []string{"lib.es2024.d.ts", "lib.esnext.disposable.d.ts", "lib.dom.d.ts"},
		AllowImportingTsExtensions: core.TSTrue,
		ResolveJsonModule:          core.TSTrue,
		NoEmit:                     core.TSTrue,
		SkipLibCheck:               core.TSTrue,
	}
	if cfg != nil && len(cfg.CompilerOptions) > 0 {
		applyCompilerOptions(opts, cfg, host)
	}
	if cfg != nil && len(cfg.Workspace) > 0 {
		pm := &collections.OrderedMap[string, []string]{}
		for _, w := range cfg.Workspace {
			if w.Name == "" {
				continue
			}
			dir := w.Dir
			if !filepath.IsAbs(dir) && cfg.BaseDir != "" {
				dir = filepath.Join(cfg.BaseDir, dir)
			}
			dir, _ = filepath.Abs(dir)
			relDir, err := filepath.Rel(cwd, dir)
			if err != nil {
				relDir = dir
			}
			relDir = filepath.ToSlash(relDir)
			pm.Set(w.Name, []string{relDir + "/index.ts"})
			wild := []string{relDir + "/*.ts", relDir + "/*/index.ts"}
			for _, sub := range w.Subpaths {
				wild = append(wild, relDir+"/"+strings.Trim(sub, "/")+"/*.ts")
			}
			pm.Set(w.Name+"/*", wild)
		}
		opts.BaseUrl = cwd
		opts.Paths = pm
	}
	if _, err := os.Stat(filepath.Join(cwd, "node_modules", "@types", "node")); err == nil {
		opts.Types = []string{"node"}
	}
	paths := tspath.ComparePathsOptions{CurrentDirectory: cwd, UseCaseSensitiveFileNames: true}
	config := tsoptions.NewParsedCommandLine(opts, files, paths)
	return compiler.NewProgram(compiler.ProgramOptions{Host: host, Config: config})
}

// applyCompilerOptions lays the config's tsconfig-style compilerOptions over
// opts: every option the config sets replaces scriptgo's default.
func applyCompilerOptions(opts *core.CompilerOptions, cfg *emit.Config, host compiler.CompilerHost) {
	name := filepath.Join(cfg.BaseDir, "scriptgo.json")
	text := `{"compilerOptions": ` + string(cfg.CompilerOptions) + `, "files": []}`
	json, diags := tsoptions.ParseConfigFileTextToJson(name, tspath.Path(name), text)
	if len(diags) > 0 {
		fmt.Fprintln(os.Stderr, "scriptgo: invalid compilerOptions in", name)
		return
	}
	parsed := tsoptions.ParseJsonConfigFileContent(json, host, cfg.BaseDir, nil, name, nil, nil, nil)
	overlayOptions(opts, parsed.CompilerOptions())
}

// overlayOptions copies every field set (non-zero) in from into to.
func overlayOptions(to, from *core.CompilerOptions) {
	if from == nil {
		return
	}
	dst := reflect.ValueOf(to).Elem()
	src := reflect.ValueOf(from).Elem()
	for i := 0; i < src.NumField(); i++ {
		if !dst.Field(i).CanSet() || src.Field(i).IsZero() {
			continue
		}
		dst.Field(i).Set(src.Field(i))
	}
}

// goFileName is the Go file a module is written to. go build ignores files
// whose names start with "_" or "." (_namespaces/ts.ts), and treats _test
// and _<GOOS>/_<GOARCH> suffixes specially; such stems get a prefix.
func goFileName(stem string) string {
	if strings.HasPrefix(stem, "_") || strings.HasPrefix(stem, ".") {
		stem = "m" + stem
	}
	return stem + ".go"
}

func absAll(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i], _ = filepath.Abs(f)
	}
	return out
}

func loadConfig(explicit string, firstFile string) (*emit.Config, error) {
	if explicit != "" {
		return emit.LoadConfig(explicit)
	}
	if firstFile != "" {
		abs, _ := filepath.Abs(firstFile)
		cand := filepath.Join(filepath.Dir(abs), "scriptgo.json")
		if _, err := os.Stat(cand); err == nil {
			return emit.LoadConfig(cand)
		}
	}
	return nil, nil
}

func build(args []string) int {
	var cfgPath, entry, out string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-c":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "scriptgo: -c requires a path")
				return 1
			}
			i++
			cfgPath = args[i]
		case "-o":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "scriptgo: -o requires a directory")
				return 1
			}
			i++
			out = args[i]
		default:
			entry = args[i]
		}
	}
	if entry == "" && cfgPath == "" || out == "" {
		fmt.Fprintln(os.Stderr, "usage: scriptgo build [-c scriptgo.json] [<entry.ts>] -o <dir>")
		return 1
	}
	cfg, err := loadConfig(cfgPath, entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, "scriptgo:", err)
		return 1
	}
	if cfg != nil && len(cfg.Workspace) > 0 {
		return buildWorkspace(cfg, out)
	}
	if entry == "" {
		fmt.Fprintln(os.Stderr, "usage: scriptgo build [-c scriptgo.json] <entry.ts> -o <dir>")
		return 1
	}
	files := absAll([]string{entry})
	program := newProgramWithConfig(files, cfg)
	ctx := context.Background()
	if program.GetSourceFile(files[0]) == nil {
		fmt.Fprintln(os.Stderr, "scriptgo: cannot read", entry)
		return 1
	}
	c, release := program.GetTypeChecker(ctx)
	defer release()
	plan := emit.NewPlan(program, c)
	if cfg != nil {
		plan.SetConfig(cfg)
	}
	var diags []*ast.Diagnostic
	for _, m := range plan.Modules {
		diags = append(diags, program.GetSyntacticDiagnostics(ctx, m.File)...)
		diags = append(diags, program.GetSemanticDiagnostics(ctx, m.File)...)
	}
	if len(diags) > 0 {
		cwd, _ := os.Getwd()
		diagnosticwriter.FormatDiagnosticsWithColorAndContext(os.Stderr, diagnosticwriter.FromASTDiagnostics(diags),
			&diagnosticwriter.FormattingOptions{NewLine: "\n", ComparePathsOptions: tspath.ComparePathsOptions{CurrentDirectory: cwd}})
		return 2
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	old, _ := filepath.Glob(filepath.Join(out, "*.go"))
	for _, f := range old {
		os.Remove(f)
	}
	failed := 0
	for _, m := range plan.Modules {
		e := emit.New(plan, m)
		src := []byte(e.EmitFile(m.File.FileName() == files[0]))
		if formatted, err := formatGo(src); err == nil {
			src = formatted
		} else {
			fmt.Fprintln(os.Stderr, "scriptgo: generated code does not parse:", m.Stem, err)
		}
		if err := os.WriteFile(filepath.Join(out, goFileName(m.Stem)), src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, u := range e.Unsupported {
			fmt.Fprintf(os.Stderr, "%s:%d: unsupported %s: %s\n", u.File, u.Line, u.Kind, u.Text)
		}
		failed += len(e.Unsupported)
	}
	if typesSrc := plan.EmitTypesFile(); typesSrc != "" {
		src := []byte(typesSrc)
		if formatted, err := formatGo(src); err == nil {
			src = formatted
		} else {
			fmt.Fprintln(os.Stderr, "scriptgo: generated types file does not parse:", err)
		}
		if err := os.WriteFile(filepath.Join(out, "scriptgo_types.go"), src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if failed > 0 {
		return 3
	}
	return 0
}

func collectWorkspaceFiles(cfg *emit.Config) []string {
	var allFiles []string
	for _, w := range cfg.Workspace {
		dir := w.Dir
		if !filepath.IsAbs(dir) && cfg.BaseDir != "" {
			dir = filepath.Join(cfg.BaseDir, dir)
		}
		filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			relSlash := filepath.ToSlash(rel)
			for _, ex := range w.Exclude {
				ex = strings.TrimSuffix(filepath.ToSlash(ex), "/")
				if relSlash == ex || strings.HasPrefix(relSlash, ex+"/") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".ts") && (w.Tests || !strings.HasSuffix(path, ".test.ts")) {
				abs, _ := filepath.Abs(path)
				allFiles = append(allFiles, abs)
			}
			return nil
		})
	}
	return allFiles
}

func buildWorkspace(cfg *emit.Config, outRoot string) int {
	allFiles := collectWorkspaceFiles(cfg)
	if len(allFiles) == 0 {
		fmt.Fprintln(os.Stderr, "scriptgo: no TypeScript files found in workspace")
		return 1
	}
	phase("load and parse")
	program := newProgramWithConfig(allFiles, cfg)
	phase("program")
	ctx := context.Background()
	c, release := program.GetTypeChecker(ctx)
	defer release()
	phase("checker")

	cfg = emit.ExpandShards(program, c, cfg)

	// Every package's plan exists before any is emitted: a package takes the
	// Go type of each type another package declares from that package's plan,
	// and may add types to it, so types files are written last.
	plans := make([]*emit.Plan, len(cfg.Workspace))
	for i := range cfg.Workspace {
		plans[i] = emit.NewPackagePlan(program, c, cfg, i)
	}
	phase("plans")
	emit.LinkWorkspace(plans, cfg)
	phase("link")

	// Every module's type errors at once, on all of the program's checkers
	// in parallel (the same diagnostics GetSemanticDiagnostics gives).
	var files []*ast.SourceFile
	for _, plan := range plans {
		for _, m := range plan.Modules {
			files = append(files, m.File)
		}
	}
	semantic := program.GetSemanticDiagnosticsWithoutNoEmitFiltering(ctx, files)
	for _, f := range files {
		semantic[f] = append(compiler.FilterNoEmitSemanticDiagnostics(semantic[f], program.Options()), program.GetIncludeProcessorDiagnostics(f)...)
	}
	phase("diagnostics")

	failed := 0
	for i, w := range cfg.Workspace {
		plan := plans[i]
		var diags []*ast.Diagnostic
		for _, m := range plan.Modules {
			diags = append(diags, program.GetSyntacticDiagnostics(ctx, m.File)...)
			for _, d := range semantic[m.File] {
				// vitest does not type-check tests: a test package keeps
				// assignability errors (a model id the catalog no longer
				// lists), and the Go compiler rejects what cannot work.
				if w.Tests && (d.Code() == 2345 || d.Code() == 2322) {
					continue
				}
				diags = append(diags, d)
			}
		}
		phase("diagnostics " + w.OutDir)
		if len(diags) > 0 {
			cwd, _ := os.Getwd()
			diagnosticwriter.FormatDiagnosticsWithColorAndContext(os.Stderr, diagnosticwriter.FromASTDiagnostics(diags),
				&diagnosticwriter.FormattingOptions{NewLine: "\n", ComparePathsOptions: tspath.ComparePathsOptions{CurrentDirectory: cwd}})
			return 2
		}
		pkgOut := filepath.Join(outRoot, w.OutDir)
		if err := os.MkdirAll(pkgOut, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		old, _ := filepath.Glob(filepath.Join(pkgOut, "*.go"))
		for _, f := range old {
			os.Remove(f)
		}
		entryAbs := ""
		if w.Entry != "" {
			if filepath.IsAbs(w.Entry) {
				entryAbs = filepath.Clean(w.Entry)
			} else {
				// Relative to the package's source directory, or else to the
				// configuration file.
				dir := w.Dir
				if !filepath.IsAbs(dir) {
					dir = filepath.Join(cfg.BaseDir, dir)
				}
				entryAbs = filepath.Clean(filepath.Join(dir, w.Entry))
				if _, err := os.Stat(entryAbs); err != nil {
					entryAbs = filepath.Clean(filepath.Join(cfg.BaseDir, w.Entry))
				}
			}
		}
		for _, m := range plan.Modules {
			e := emit.New(plan, m)
			isEntry := entryAbs != "" && filepath.Clean(m.File.FileName()) == entryAbs
			writeGo(filepath.Join(pkgOut, goFileName(m.Stem)), []byte(e.EmitFile(isEntry)), m.Stem)
			for _, u := range e.Unsupported {
				fmt.Fprintf(os.Stderr, "%s:%d: unsupported %s: %s\n", u.File, u.Line, u.Kind, u.Text)
			}
			failed += len(e.Unsupported)
		}
		phase("emit " + w.OutDir)
	}
	for i := len(cfg.Workspace) - 1; i >= 0; i-- {
		w, plan := cfg.Workspace[i], plans[i]
		pkgOut := filepath.Join(outRoot, w.OutDir)
		if typesSrc := plan.EmitTypesFile(); typesSrc != "" {
			src := []byte(typesSrc)
			if formatted, err := formatGo(src); err == nil {
				src = formatted
			} else {
				fmt.Fprintln(os.Stderr, "scriptgo: generated types file does not parse:", w.OutDir, err)
			}
			if err := os.WriteFile(filepath.Join(pkgOut, "scriptgo_types.go"), src, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}
	if writeWait() {
		return 1
	}
	phase("types files")
	if failed > 0 {
		return 3
	}
	return 0
}

func scan(args []string) int {
	verbose := false
	var cfgPath string
	var files []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-v":
			verbose = true
		case "-c":
			if i+1 < len(args) {
				i++
				cfgPath = args[i]
			}
		default:
			files = append(files, args[i])
		}
	}
	var cfg *emit.Config
	var err error
	if len(files) == 0 {
		if cfgPath == "" {
			fmt.Fprintln(os.Stderr, "usage: scriptgo scan [-v] [-c scriptgo.json] [<file.ts>...]")
			return 1
		}
		cfg, err = emit.LoadConfig(cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "scriptgo:", err)
			return 1
		}
		files = collectWorkspaceFiles(cfg)
		if len(files) == 0 {
			fmt.Fprintln(os.Stderr, "scriptgo: no TypeScript files found in workspace")
			return 1
		}
	} else {
		cfg, err = loadConfig(cfgPath, files[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "scriptgo:", err)
			return 1
		}
		files = absAll(files)
	}
	program := newProgramWithConfig(files, cfg)
	ctx := context.Background()
	c, release := program.GetTypeChecker(ctx)
	defer release()
	var plans []*emit.Plan
	if cfg != nil && len(cfg.Workspace) > 0 {
		plans = make([]*emit.Plan, len(cfg.Workspace))
		for i := range cfg.Workspace {
			plans[i] = emit.NewPackagePlan(program, c, cfg, i)
		}
		emit.LinkWorkspace(plans, cfg)
	} else {
		plan := emit.NewPlan(program, c)
		if cfg != nil {
			plan.SetConfig(cfg)
		}
		plans = []*emit.Plan{plan}
	}
	wanted := map[string]bool{}
	for _, f := range files {
		wanted[f] = true
	}
	byKind := map[string]int{}
	total, statements, modules, typedExprs, dynExprs := 0, 0, 0, 0, 0
	for _, plan := range plans {
		for _, m := range plan.Modules {
			if !wanted[m.File.FileName()] {
				continue
			}
			modules++
			statements += len(m.File.Statements.Nodes)
			e := emit.New(plan, m)
			e.EmitFile(false)
			typedExprs += e.TypedExprs
			dynExprs += e.DynExprs
			for _, u := range e.Unsupported {
				byKind[u.Kind]++
				total++
				if verbose {
					fmt.Fprintf(os.Stderr, "%s:%d: %s: %s\n", u.File, u.Line, u.Kind, u.Text)
				}
			}
		}
	}
	type kind struct {
		Kind  string `json:"kind"`
		Count int    `json:"count"`
	}
	var kinds []kind
	for k, n := range byKind {
		kinds = append(kinds, kind{k, n})
	}
	sort.Slice(kinds, func(i, j int) bool {
		if kinds[i].Count != kinds[j].Count {
			return kinds[i].Count > kinds[j].Count
		}
		return kinds[i].Kind < kinds[j].Kind
	})
	typedPct := 100.0
	if typedExprs+dynExprs > 0 {
		typedPct = float64(int(float64(typedExprs)*1000.0/float64(typedExprs+dynExprs)+0.5)) / 10.0
	}
	report := map[string]any{
		"files":              modules,
		"topLevelStatements": statements,
		"blockedUnits":       total,
		"typedExprs":         typedExprs,
		"dynamicExprs":       dynExprs,
		"typedPercent":       typedPct,
		"byKind":             kinds,
	}
	out, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(out))
	return 0
}

func bindgen(args []string) int {
	check := false
	var cfgPath, outDir string
	var files []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--check":
			check = true
		case "-c":
			if i+1 < len(args) {
				i++
				cfgPath = args[i]
			}
		case "-o":
			if i+1 < len(args) {
				i++
				outDir = args[i]
			}
		default:
			files = append(files, args[i])
		}
	}
	var cfg *emit.Config
	var err error
	if len(files) == 0 {
		if cfgPath == "" {
			fmt.Fprintln(os.Stderr, "usage: scriptgo bindgen [-c scriptgo.json] [--check] [-o dir] [<file.ts>...]")
			return 1
		}
		cfg, err = emit.LoadConfig(cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "scriptgo:", err)
			return 1
		}
		files = collectWorkspaceFiles(cfg)
		if len(files) == 0 {
			fmt.Fprintln(os.Stderr, "scriptgo: no TypeScript files found in workspace")
			return 1
		}
	} else {
		cfg, err = loadConfig(cfgPath, files[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "scriptgo:", err)
			return 1
		}
		files = absAll(files)
	}
	var program *compiler.Program
	if cfg != nil && len(cfg.Workspace) > 0 {
		program = newProgramWithConfig(files, cfg)
	} else {
		program = newProgram(files)
	}
	ctx := context.Background()
	c, release := program.GetTypeChecker(ctx)
	defer release()
	surfaces := emit.ExtractBindings(program, c, cfg)

	if outDir != "" {
		for _, surf := range surfaces {
			pkgName := strings.TrimPrefix(filepath.Base(surf.Package), "@")
			pkgName = strings.ReplaceAll(pkgName, "-", "")
			dir := filepath.Join(outDir, pkgName)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			stub := []byte(emit.EmitBindingStub(surf, pkgName))
			if formatted, err := formatGo(stub); err == nil {
				stub = formatted
			}
			if err := os.WriteFile(filepath.Join(dir, "binding.go"), stub, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}

	if check {
		var missing []string
		for _, surf := range surfaces {
			if cfg == nil || cfg.Bindings[surf.Package] == nil {
				missing = append(missing, fmt.Sprintf("%s: no binding configured in scriptgo.json", surf.Package))
				continue
			}
			b := cfg.Bindings[surf.Package]
			dir := b.Dir
			if dir != "" && !filepath.IsAbs(dir) && cfg.BaseDir != "" {
				dir = filepath.Join(cfg.BaseDir, dir)
			}
			if dir == "" {
				continue
			}
			m, err := emit.CheckBindingDir(surf, dir)
			if err != nil {
				fmt.Fprintln(os.Stderr, "scriptgo:", err)
				return 1
			}
			missing = append(missing, m...)
		}
		if len(missing) > 0 {
			for _, msg := range missing {
				fmt.Fprintln(os.Stderr, "missing binding:", msg)
			}
			return 4
		}
		fmt.Println("ok: all bindings verified")
		return 0
	}

	out, _ := json.MarshalIndent(surfaces, "", "  ")
	fmt.Println(string(out))
	return 0
}

// phase prints how long the step since the previous call took, when
// SCRIPTGO_TIMING is set.
var phaseStart = time.Now()

func phase(name string) {
	if os.Getenv("SCRIPTGO_TIMING") == "" {
		return
	}
	now := time.Now()
	fmt.Fprintf(os.Stderr, "scriptgo: %-28s %6.2fs\n", name, now.Sub(phaseStart).Seconds())
	phaseStart = now
}

func main() {
	args := os.Args[1:]
	// SCRIPTGO_CPUPROFILE=file writes a CPU profile of the run.
	if f := os.Getenv("SCRIPTGO_CPUPROFILE"); f != "" {
		out, err := os.Create(f)
		if err == nil {
			pprof.StartCPUProfile(out)
			exit := func(code int) { pprof.StopCPUProfile(); out.Close(); os.Exit(code) }
			if len(args) >= 1 && args[0] == "build" {
				exit(build(args[1:]))
			}
		}
	}
	if len(args) >= 1 {
		switch args[0] {
		case "build":
			os.Exit(build(args[1:]))
		case "scan":
			os.Exit(scan(args[1:]))
		case "bindgen":
			os.Exit(bindgen(args[1:]))
		}
	}
	fmt.Fprintln(os.Stderr, "usage: scriptgo build [-c scriptgo.json] <entry.ts> -o <dir> | scriptgo scan [-v] <file.ts>... | scriptgo bindgen [-c scriptgo.json] [--check] [-o dir] <file.ts>...")
	os.Exit(1)
}

// writeGo formats and writes a generated file in the background (gofmt is
// independent of the emitter, which is not safe for concurrent use);
// writeWait waits for every write and reports whether one failed.
var (
	writeSem    = make(chan struct{}, runtime.GOMAXPROCS(0))
	writeWG     sync.WaitGroup
	writeFailed atomic.Bool
)

func writeGo(path string, src []byte, what string) {
	writeWG.Add(1)
	writeSem <- struct{}{}
	go func() {
		defer func() { <-writeSem; writeWG.Done() }()
		if formatted, err := formatGo(src); err == nil {
			src = formatted
		} else {
			fmt.Fprintln(os.Stderr, "scriptgo: generated code does not parse:", what, err)
		}
		if err := os.WriteFile(path, src, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			writeFailed.Store(true)
		}
	}()
}

func writeWait() bool {
	writeWG.Wait()
	return writeFailed.Load()
}
