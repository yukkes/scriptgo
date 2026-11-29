// Command scriptgo translates TypeScript to Go.
//
//	scriptgo build <entry.ts> -o <dir>   write one Go file per module into <dir>
//	scriptgo scan [-v] <file.ts>...      report the constructs the emitter does not handle
//
// It type-checks the input with typescript-go in this process: the same
// checker as TypeScript 7, with no checker server to talk to.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"sort"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/diagnosticwriter"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs/osvfs"
	"github.com/microsoft/typescript-go/shim/scriptgo/emit"
)

func newProgram(files []string) *compiler.Program {
	cwd, _ := os.Getwd()
	fs := bundled.WrapFS(osvfs.FS())
	host := compiler.NewCompilerHost(cwd, fs, bundled.LibPath(), nil, nil)
	opts := &core.CompilerOptions{
		Strict:                     core.TSTrue,
		Target:                     core.ScriptTargetES2024,
		Module:                     core.ModuleKindESNext,
		ModuleResolution:           core.ModuleResolutionKindBundler,
		Lib:                        []string{"lib.es2024.d.ts", "lib.dom.d.ts"},
		AllowImportingTsExtensions: core.TSTrue,
		NoEmit:                     core.TSTrue,
		SkipLibCheck:               core.TSTrue,
	}
	paths := tspath.ComparePathsOptions{CurrentDirectory: cwd, UseCaseSensitiveFileNames: true}
	config := tsoptions.NewParsedCommandLine(opts, files, paths)
	return compiler.NewProgram(compiler.ProgramOptions{Host: host, Config: config})
}

func absAll(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i], _ = filepath.Abs(f)
	}
	return out
}

func build(entry, out string) int {
	files := absAll([]string{entry})
	program := newProgram(files)
	ctx := context.Background()
	if program.GetSourceFile(files[0]) == nil {
		fmt.Fprintln(os.Stderr, "scriptgo: cannot read", entry)
		return 1
	}
	c, release := program.GetTypeChecker(ctx)
	defer release()
	plan := emit.NewPlan(program, c)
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
		if formatted, err := format.Source(src); err == nil {
			src = formatted
		} else {
			fmt.Fprintln(os.Stderr, "scriptgo: generated code does not parse:", m.Stem, err)
		}
		if err := os.WriteFile(filepath.Join(out, m.Stem+".go"), src, 0o644); err != nil {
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
		if formatted, err := format.Source(src); err == nil {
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

func scan(files []string) int {
	verbose := len(files) > 0 && files[0] == "-v"
	if verbose {
		files = files[1:]
	}
	files = absAll(files)
	program := newProgram(files)
	ctx := context.Background()
	c, release := program.GetTypeChecker(ctx)
	defer release()
	plan := emit.NewPlan(program, c)
	wanted := map[string]bool{}
	for _, f := range files {
		wanted[f] = true
	}
	byKind := map[string]int{}
	total, statements, modules, typedExprs, dynExprs := 0, 0, 0, 0, 0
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

func main() {
	args := os.Args[1:]
	switch {
	case len(args) >= 4 && args[0] == "build" && args[2] == "-o":
		os.Exit(build(args[1], args[3]))
	case len(args) >= 2 && args[0] == "scan":
		os.Exit(scan(args[1:]))
	}
	fmt.Fprintln(os.Stderr, "usage: scriptgo build <entry.ts> -o <dir> | scriptgo scan <file.ts>...")
	os.Exit(1)
}
