// scriptgo generator.
//
//   node gen/src/main.ts build <entry.ts> -o <dir>   write <dir>/main.go
//   node gen/src/main.ts scan <file.ts>...           report unsupported constructs
//
// Both commands type-check the input with the TypeScript compiler API in this
// process; there is no type-checker server to talk to.
import { mkdirSync, writeFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { join, resolve } from "node:path";
import ts from "typescript";
import { Emitter, type Unsupported } from "./emit.ts";

const OPTIONS: ts.CompilerOptions = {
  strict: true,
  target: ts.ScriptTarget.ES2023,
  module: ts.ModuleKind.ESNext,
  moduleResolution: ts.ModuleResolutionKind.Bundler,
  lib: ["lib.es2023.d.ts", "lib.dom.d.ts"],
  allowImportingTsExtensions: true,
  noEmit: true,
  skipLibCheck: true,
};

function classNamesOf(program: ts.Program): Set<string> {
  const names = new Set<string>();
  for (const sf of program.getSourceFiles()) {
    if (sf.isDeclarationFile) continue;
    for (const s of sf.statements) if (ts.isClassDeclaration(s) && s.name) names.add(s.name.text);
  }
  return names;
}

function build(entry: string, out: string): void {
  const program = ts.createProgram([resolve(entry)], OPTIONS);
  const diagnostics = ts.getPreEmitDiagnostics(program);
  if (diagnostics.length > 0) {
    console.error(ts.formatDiagnostics(diagnostics, ts.createCompilerHost(OPTIONS)));
    process.exit(2);
  }
  const sf = program.getSourceFile(resolve(entry))!;
  const emitter = new Emitter(program, program.getTypeChecker(), sf, classNamesOf(program));
  const go = emitter.emitFile();
  mkdirSync(out, { recursive: true });
  const file = join(out, "main.go");
  writeFileSync(file, go);
  try {
    execFileSync("gofmt", ["-w", file], { stdio: "inherit" });
  } catch {
    // gofmt reports the syntax error itself; keep the unformatted file for reading.
  }
  report(emitter.unsupported);
  if (emitter.unsupported.length > 0) process.exit(3);
}

function scan(files: string[]): void {
  const program = ts.createProgram(files.map((f) => resolve(f)), { ...OPTIONS, noResolve: false });
  const checker = program.getTypeChecker();
  const classes = classNamesOf(program);
  const all: Unsupported[] = [];
  let statements = 0;
  for (const f of files) {
    const sf = program.getSourceFile(resolve(f));
    if (!sf) continue;
    statements += sf.statements.length;
    const emitter = new Emitter(program, checker, sf, classes);
    emitter.emitFile();
    all.push(...emitter.unsupported);
  }
  const byKind = new Map<string, number>();
  for (const u of all) byKind.set(u.kind, (byKind.get(u.kind) ?? 0) + 1);
  console.log(JSON.stringify({ files: files.length, topLevelStatements: statements, unsupported: all.length,
    byKind: Object.fromEntries([...byKind].sort((a, b) => b[1] - a[1])) }, null, 2));
}

function report(items: Unsupported[]): void {
  for (const u of items) console.error(`${u.file}:${u.line}: unsupported ${u.kind}: ${u.text}`);
}

const [command, ...rest] = process.argv.slice(2);
if (command === "build") {
  const o = rest.indexOf("-o");
  if (o < 0 || !rest[0]) throw new Error("usage: build <entry.ts> -o <dir>");
  build(rest[0], rest[o + 1]!);
} else if (command === "scan") {
  scan(rest);
} else {
  console.error("usage: main.ts build <entry.ts> -o <dir> | scan <file.ts>...");
  process.exit(1);
}
