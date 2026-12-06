# scriptgo

[![CI](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/scriptgo)](go.mod)

**English** | [日本語](README_ja.md)

**A TypeScript-to-Go compiler that turns real-world TypeScript into readable, standalone Go binaries**

`scriptgo` compiles TypeScript directly to idiomatic Go using [`typescript-go`](https://github.com/microsoft/typescript-go)'s type checker in-process — no embedded JavaScript VM, no custom bytecode, and no state-machine mangling of `async` functions.
Functions, classes, interfaces, and discriminated unions map 1-to-1 to Go code you can actually read and debug.
It compiles the entire TypeScript compiler (`tsc`) itself and matches Node.js on **5,907 / 5,907** TypeScript conformance tests.

```ts
// TypeScript input
interface User {
  name: string;
  score?: number;
}

async function greetAll(users: User[]): Promise<string[]> {
  const out: string[] = [];
  for (const u of users) {
    await Promise.resolve();
    out.push(`${u.name}: ${u.score ?? 0}`);
  }
  return out;
}
```

```go
// Generated Go output (verbatim from `scriptgo build`)
func greetAll(users *rt.Array[*User]) *rt.Promise[*rt.Array[string]] {
	return rt.RunAsync(func() *rt.Array[string] {
		out := rt.NewArray[string]()
		for _, u := range users.Items {
			rt.Await(rt.PromiseResolveVoid())
			out.Push(u.name + ": " + rt.NumberToString(u.score.Or(0.0)))
		}
		return out
	})
}
```

> 📖 **Technical Deep Dive (GitHub Pages · EN / JA)**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — architecture diagrams, cooperative async scheduler, DAG package sharding, and real-world benchmarks.

---

## 📌 Contents
- [Features](#features)
- [How it works](#how-it-works)
  - [1. Direct AST-to-Go compilation with in-process type checking](#1-direct-ast-to-go-compilation-with-in-process-type-checking)
  - [2. Single-threaded JS async semantics on Go goroutines](#2-single-threaded-js-async-semantics-on-go-goroutines)
  - [3. Native Go bindings for npm dependencies](#3-native-go-bindings-for-npm-dependencies)
- [Quick start](#quick-start)
- [Parity and benchmarks](#parity-and-benchmarks)
- [CLI commands](#cli-commands)
- [Repository layout](#repository-layout)
- [Testing](#testing)
- [Related project](#related-project)

---

## Features

| # | Feature | In short | More |
|:---:|---|---|---|
| **①** | **Readable 1-to-1 Go output** | Functions, classes, interfaces, and unions compile directly to Go structs, interfaces, and methods with original names preserved. | [How it works](#1-direct-ast-to-go-compilation-with-in-process-type-checking) |
| **②** | **Proven on `tsc` itself** | Compiles the full TypeScript compiler (`tsc`) cleanly and matches Node.js on **5,907 / 5,907** conformance cases. | [Parity & benchmarks](#parity-and-benchmarks) |
| **③** | **Native `async`/`await` & generators** | Cooperative single-token scheduler preserves JS microtask order without splitting `async` functions into state machines. | [Async scheduler](#2-single-threaded-js-async-semantics-on-go-goroutines) |
| **④** | **Zero-IPC type checking** | Embeds `microsoft/typescript-go` (`v7.0.2`) directly in the compiler binary — no Node.js process needed to compile. | [How it works](#1-direct-ast-to-go-compilation-with-in-process-type-checking) |
| **⑤** | **Modular Node.js runtime** | Built-ins (`fs`, `path`, `http`, `fetch`, `crypto`, `stream`, `worker_threads`, etc.) live in separate `rt/node/*` packages so unused modules are never linked. | [Repository layout](#repository-layout) |
| **⑥** | **npm-to-Go package bindings** | Map external npm packages to native Go libraries via `scriptgo.json` and verify exact API coverage with `scriptgo bindgen --check`. | [Package bindings](#3-native-go-bindings-for-npm-dependencies) |

---

## How it works

```mermaid
flowchart LR
    TS["TypeScript source<br/>(single file or workspace)"]
    CFG["scriptgo.json<br/>(npm → Go bindings)"]
    CHK["typescript-go<br/>(in-process AST + Type Checker)"]
    EMIT["gen/emit<br/>(1-to-1 Go emitter)"]
    GO["Generated Go packages<br/>+ rt / rt/node/*"]
    BIN["Standalone native binary<br/>(go build)"]

    TS --> CHK
    CFG --> EMIT
    CHK --> EMIT
    EMIT --> GO
    GO --> BIN
```

### 1. Direct AST-to-Go compilation with in-process type checking
`scriptgo` embeds `typescript-go` directly inside the compiler binary and walks the typed AST straight into Go source files — one Go file per TypeScript module, one Go package per workspace package:
- Interfaces, object literals, optional primitives (`rt.Opt[T]`), and discriminated unions emit typed Go structs and sealed interfaces instead of generic maps.
- Dynamic JavaScript behavior (undeclared properties, property insertion order, `any` values, ES5 constructor functions) falls back selectively to `rt` helpers so static paths stay fast and compact.

### 2. Single-threaded JS async semantics on Go goroutines
JavaScript guarantees that only one turn runs at a time and microtasks drain in strict order.
Instead of rewriting `async` functions or generators into unreadable state machines, `scriptgo` runs them on Go goroutines coordinated by a **single-token cooperative scheduler** (`rt.RunAsync`, `rt.Await`). Only one goroutine holds the execution token at a time, giving full JS semantics (`Promise`, `AbortSignal`, synchronous `Generator`, `AsyncGenerator` / `for await`) with plain linear Go code.

### 3. Native Go bindings for npm dependencies
Real TypeScript applications depend on npm packages. `scriptgo.json` lets you bind any npm package specifier to a Go package adapter.
Running `scriptgo bindgen -c scriptgo.json --check` scans the TypeScript AST to extract the exact symbols and signatures your project actually calls, and verifies that your Go adapters cover every one of them.

---

## Quick start

Requires **Go 1.27+** (and **Node.js 24+** if you want to run parity tests against Node).

### 1. Clone and build the compiler

```bash
git clone --recursive https://github.com/yukkes/scriptgo.git
cd scriptgo

go build -o .work/bin/scriptgo ./gen/cmd/scriptgo
```

### 2. Compile and run a TypeScript file

```bash
# Transpile examples/basics.ts into a Go package
.work/bin/scriptgo build examples/basics.ts -o .work/out/basics

# Run the generated Go program
go run ./.work/out/basics
```

### 3. Compile a multi-package workspace

```bash
.work/bin/scriptgo build -c examples/workspace/scriptgo.json -o .work/out/workspace
go run ./.work/out/workspace/app
```

---

## Parity and benchmarks

`scriptgo` is validated continuously against Node.js 24 across unit examples, the TypeScript compiler itself, and a full-scale production application ([`pi-scriptgo`](https://github.com/yukkes/pi-scriptgo)):

| Suite | Result | Details |
|---|---|---|
| **TypeScript `tsc` conformance** (`scripts/tsc-compare.py --limit 0`) | **5,907 / 5,907 identical** | Same exit code, diagnostics, and emitted files as Node.js running the exact same `tsc` source |
| **End-to-end language examples** (`scripts/test-examples.sh`) | **36 / 36 identical** | Byte-for-byte stdout match against Node.js 24 (`async`, `generators`, `classes`, `enums`, `namespaces`, `regex`, `using`, `nodeapi`, `workspace`, etc.) |
| **Converted `tscgo` full-lib `--noEmit`** (`examples/basics.ts`) | **2.21 s** (Node: 0.94 s) | Parse 0.61 s · Bind 0.20 s · Check 1.37 s · `.text` **11.78 MiB** |
| **Converted `tscgo` `--lib es2020` per case** | **305 ms** (Node: 363 ms) | Faster than Node.js on CLI invocation |

---

## CLI commands

| Command | What it does |
|---|---|
| `scriptgo build [-c scriptgo.json] <entry.ts> -o <dir>` | Compiles a TypeScript entry point (or workspace configured in `scriptgo.json`) into Go source files under `<dir>`. |
| `scriptgo scan [-v] [-c scriptgo.json] <file.ts>...` | Scans a TypeScript codebase and reports any unsupported constructs and static typing coverage. |
| `scriptgo bindgen [-c scriptgo.json] [--check] [-o dir] <file.ts>...` | Extracts the exact external npm API surface used by the TypeScript code and verifies (`--check`) that Go binding adapters match. |

---

## Repository layout

| Path | Description |
|---|---|
| `gen/` | Compiler CLI (`gen/cmd/scriptgo`) and TypeScript-to-Go code generator (`gen/emit`). |
| `rt/` | Core JavaScript runtime (`Array`, `Map`, `Set`, `Record`, `Opt`, `RegExp`, `Bytes`, `JSON`, `Promise`, `Generator`, `Intl`, cooperative event loop). |
| `rt/node/` | Modular Node.js built-in packages (`fs`, `path`, `os`, `url`, `events`, `util`, `process`, `child_process`, `stream`, `readline`, `tty`, `crypto`, `zlib`, `http`, `fetch`, `buffer`, `perf_hooks`, `worker_threads`, etc.). |
| `examples/` | 36 end-to-end TypeScript examples verified against Node.js 24. |
| `scripts/` | Parity and self-build scripts (`test-examples.sh`, `tsc-selfbuild.sh`, `tsc-compare.py`, `conformance-check.py`). |
| `third_party/typescript-go/` | `microsoft/typescript-go` submodule. |
| [`PLAN.md`](PLAN.md) / [`TASKS.md`](TASKS.md) | Architecture notes, design decisions, and roadmap. |

---

## Testing

```bash
# Run Go unit tests for compiler and runtime
go test ./gen/... ./rt/...

# Run all 36 TypeScript-to-Go parity examples against Node.js 24
./scripts/test-examples.sh

# Self-build the TypeScript compiler (tsc) into Go and compare against Node.js
./scripts/tsc-selfbuild.sh
python3 ./scripts/tsc-compare.py --limit 200   # quick sample (~12s warm)
python3 ./scripts/tsc-compare.py --limit 0     # full 5,907 conformance cases
```

---

## Related project

- [`pi-scriptgo`](https://github.com/yukkes/pi-scriptgo) — Automated zero-patch Go port of Pi Coding Agent (`@earendil-works/pi`) built with `scriptgo`.
