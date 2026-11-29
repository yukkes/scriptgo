// Command scriptgo translates TypeScript to Go.
//
//	scriptgo build <entry.ts> -o <dir>   write <dir>/main.go
//	scriptgo scan <file.ts>...           report the constructs the emitter does not handle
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
		Target:                     core.ScriptTargetES2023,
		Module:                     core.ModuleKindESNext,
		ModuleResolution:           core.ModuleResolutionKindBundler,
		Lib:                        []string{"lib.es2023.d.ts", "lib.dom.d.ts"},
		AllowImportingTsExtensions: core.TSTrue,
		NoEmit:                     core.TSTrue,
		SkipLibCheck:               core.TSTrue,
	}
	paths := tspath.ComparePathsOptions{CurrentDirectory: cwd, UseCaseSensitiveFileNames: true}
	config := tsoptions.NewParsedCommandLine(opts, files, paths)
	return compiler.NewProgram(compiler.ProgramOptions{Host: host, Config: config})
}

func classNames(p *compiler.Program) map[string]bool {
	names := map[string]bool{}
	for _, sf := range p.GetSourceFiles() {
		if sf.IsDeclarationFile {
			continue
		}
		for _, s := range sf.Statements.Nodes {
			if ast.IsClassDeclaration(s) && s.Name() != nil {
				names[s.Name().Text()] = true
			}
		}
	}
	return names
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
	sf := program.GetSourceFile(files[0])
	if sf == nil {
		fmt.Fprintln(os.Stderr, "scriptgo: cannot read", entry)
		return 1
	}
	diags := append(program.GetSyntacticDiagnostics(ctx, sf), program.GetSemanticDiagnostics(ctx, sf)...)
	if len(diags) > 0 {
		cwd, _ := os.Getwd()
		diagnosticwriter.FormatDiagnosticsWithColorAndContext(os.Stderr, diagnosticwriter.FromASTDiagnostics(diags),
			&diagnosticwriter.FormattingOptions{NewLine: "\n", ComparePathsOptions: tspath.ComparePathsOptions{CurrentDirectory: cwd}})
		return 2
	}
	c, release := program.GetTypeChecker(ctx)
	defer release()
	e := emit.New(program, c, sf, classNames(program))
	src := []byte(e.EmitFile())
	if formatted, err := format.Source(src); err == nil {
		src = formatted
	} else {
		fmt.Fprintln(os.Stderr, "scriptgo: generated code does not parse:", err)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := os.WriteFile(filepath.Join(out, "main.go"), src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, u := range e.Unsupported {
		fmt.Fprintf(os.Stderr, "%s:%d: unsupported %s: %s\n", u.File, u.Line, u.Kind, u.Text)
	}
	if len(e.Unsupported) > 0 {
		return 3
	}
	return 0
}

func scan(files []string) int {
	files = absAll(files)
	program := newProgram(files)
	ctx := context.Background()
	c, release := program.GetTypeChecker(ctx)
	defer release()
	names := classNames(program)
	byKind := map[string]int{}
	total, statements := 0, 0
	for _, f := range files {
		sf := program.GetSourceFile(f)
		if sf == nil {
			continue
		}
		statements += len(sf.Statements.Nodes)
		e := emit.New(program, c, sf, names)
		e.EmitFile()
		for _, u := range e.Unsupported {
			byKind[u.Kind]++
			total++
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
	report := map[string]any{"files": len(files), "topLevelStatements": statements, "blockedUnits": total, "byKind": kinds}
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
