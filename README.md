# scriptgo

[![CI](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml/badge.svg)](https://github.com/yukkes/scriptgo/actions/workflows/ci.yml)
[![Docs EN/JA](https://img.shields.io/badge/docs-EN%20%2F%20JA-2563eb?logo=githubpages&logoColor=white)](https://yukkes.github.io/pi-scriptgo/)
[![Go Version](https://img.shields.io/github/go-mod/go-version/yukkes/scriptgo)](go.mod)

A TypeScript-to-Go compiler that generates idiomatic, readable Go code directly from the TypeScript AST and type checker (`typescript-go`).

📖 **Technical Deep Dive (GitHub Pages · EN / JA)**: [https://yukkes.github.io/pi-scriptgo/](https://yukkes.github.io/pi-scriptgo/) — architecture, cooperative async scheduler, DAG package sharding, and real-world Pi 1.8.0 benchmarks.

## Overview

`scriptgo` compiles TypeScript programs into straightforward Go packages without lowering through a custom IR or duplicating functions per instantiation:

- **1-to-1 structure**: TypeScript functions map to Go functions; classes map to Go structs, interfaces, and methods; source identifiers are preserved.
- **In-process type checking**: Embeds [`microsoft/typescript-go`](https://github.com/microsoft/typescript-go) (`v7.0.2`) directly in the compiler process with zero IPC overhead.
- **Static structs and discriminated unions**: Interfaces, object type literals, spreads, optional primitives (`rt.Opt[T]`), and discriminated unions emit typed Go structs and sealed interfaces rather than falling back to dynamic maps.
- **Cooperative single-token async scheduler**: `async`/`await`, `Promise`, `AbortSignal`, synchronous generators, and `AsyncGenerator` (`for await`) run on a cooperative scheduler that preserves JavaScript single-threaded microtask ordering without splitting functions into state machines.
- **Package bindings (`scriptgo.json` + `bindgen`)**: Bind external npm packages to native Go libraries through thin Go adapters, while `scriptgo bindgen` extracts the exact API surface used by the TypeScript codebase and verifies adapter completeness (`--check`).
- **Modular Node runtime (`rt/node/*`)**: Split Node built-in modules (`fs`, `path`, `os`, `url`, `events`, `util`, `process`, `child_process`, `stream`, `readline`, `tty`, `crypto`, `zlib`, `http`, `fetch`, `buffer`, `perf_hooks`, `worker_threads`, etc.) so unused modules such as `net/http` are never linked into binaries that do not import them.
- **Workspace support**: Emits one Go package per workspace package for incremental `go build` caching.

## Repository Layout

- `gen/` — Compiler CLI (`scriptgo build`, `scriptgo scan`, `scriptgo bindgen`) and Go code generator (`gen/emit`).
- `rt/` — Core JavaScript runtime (`Array`, `Map`, `Set`, `Record`, `Opt`, `RegExp`, `Bytes`, `JSON`, `Promise`, `Generator`, `Intl.Segmenter`, cooperative event loop) and split `rt/node/*` built-in modules.
- `examples/` — 30 end-to-end TypeScript examples verified byte-for-byte against Node.js 24 (`scripts/test-examples.sh`).
- `third_party/typescript-go/` — `typescript-go` submodule.
- [`PLAN.md`](PLAN.md) — Architecture, design decisions, and roadmap.
- [`TASKS.md`](TASKS.md) — Detailed implementation checklist and milestones.

## Quick Start

Requires Go 1.27+ and (for parity tests) Node.js 24+.

```bash
# Build the compiler CLI
go build -o .work/bin/scriptgo ./gen/cmd/scriptgo

# Compile a single TypeScript entry point into a Go package
.work/bin/scriptgo build examples/basics.ts -o .work/out/basics
go run ./.work/out/basics

# Compile a multi-package workspace configured via scriptgo.json
.work/bin/scriptgo build -c examples/workspace/scriptgo.json -o .work/out/workspace
go run ./.work/out/workspace/app

# Scan a TypeScript project for unsupported constructs and static typing ratio
.work/bin/scriptgo scan examples/structs.ts

# Inspect or verify external npm binding API surfaces
.work/bin/scriptgo bindgen -c scriptgo.json --check
```

## Testing

```bash
# Run Go runtime unit tests
go test ./gen/... ./rt/...

# Run all 30 TypeScript-to-Go parity examples against Node.js
./scripts/test-examples.sh
```

## Related Project

- [`pi-scriptgo`](https://github.com/yukkes/pi-scriptgo) — Automated zero-patch Go port of Pi Coding Agent (`@earendil-works/pi`) built with `scriptgo` and Go libraries from PiG.
