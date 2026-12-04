# scriptgo Task List

Implementation roadmap based on [PLAN.md](PLAN.md) to automatically transpile Pi Coding Agent's core TypeScript to Go and bind PiG's Go libraries.

## Working Rules

- **Status markers**: `[x]` completed, `[-]` in progress, `[ ]` pending.
- **Repository scope**: Items without a prefix belong to `scriptgo`. Items prefixed with `[pi-scriptgo]` belong to the Pi porting repository.
- **Workflow**: Add parity examples or unit tests per task and verify zero regressions with `scripts/test-examples.sh` and `scriptgo scan` before moving on. Never patch upstream Pi TypeScript source.

---

## Completed Foundation

- [x] Embed `typescript-go` (`v7.0.2`) in-process via git submodule + shim module; create `build` / `scan` CLI
- [x] Primitive types (`number`, `string`, `boolean`, `void`), arithmetic/comparison/logical ops, IEEE 754 literal constant folding (`examples/basics.ts`)
- [x] Function declarations, arrow functions, closures, optional/default/rest (`...rest`) parameters (`examples/params.ts`)
- [x] Classes (fields, constructors, parameter properties, methods, getters/setters, static members) (`examples/classes.ts`)
- [x] Single class inheritance (`<Class>Like` interfaces, embedded base structs, `self` virtual dispatch, `super`, `instanceof`) (`examples/inheritance.ts`)
- [x] Multi-module emission into a single Go package, name collision avoidance, ES module evaluation order (`init_<stem>()`), default/namespace imports (`examples/modules/`)
- [x] Optional chaining (`?.`) and nullish coalescing (`??`) (`examples/chains.ts`)
- [x] Object/array destructuring in declarations and parameters (nested, renamed, defaults) (`examples/destructuring.ts`)
- [x] `Array<T>`, insertion-ordered `Map<K, V>` / `Set<T>`, array spread (`examples/sets.ts`)
- [x] Regular expressions via `github.com/dlclark/regexp2` (`examples/regex.ts`)
- [x] `Error` and basic `throw` / `try` / `catch` / `finally` (`examples/errors.ts`)

---

## Phase 1: Core Syntax and Standard Built-ins (Clear `tui` Blockers)

Resolve all unsupported syntax (excluding external imports) reported by `scriptgo scan` on Pi's `tui` package (47 files).

### 1.1 Types and Operations
- [x] **Tuples and `Record<string, V>`** (`gen/emit/types.go`, `gen/emit/expr.go`, `rt/record.go`, `examples/records.ts`)
  - Verified `??` / `||` across `Record` lookups and mismatched types; `examples/records.ts` matches Node 24.

### 1.2 Control Flow, Modules, and Calls
- [x] **`return` / `break` / `continue` inside `try` / `catch` / `finally`** (`gen/emit/stmt.go`, `rt/errors.go`)
  - Implemented via named return values and exit-reason tags without extra helper functions; `examples/errors.ts` matches Node 24.
- [x] **Complete `export` syntax** (`gen/emit/program.go`, `gen/emit/emit.go`, `gen/emit/classes.go`, `gen/emit/calls.go`)
  - `export { a, b as c }`, `export * from`, `export * as ns from`, `export type`, anonymous default exports, `new ns.Class()`, overload signatures; `examples/modules/` matches Node 24.
- [x] **Generalized calls and expressions** (`gen/emit/calls.go`, `gen/emit/expr.go`, `examples/calls.ts`)
  - Callback values (`arr.map(fn)`, `filter(Boolean)`, `map(String)`, `replace(re, fn)`), spread arguments (`fn(...args)`, `push(...arr)`, `Math.max(...nums)`, `console.log(...vals)`), parenthesized/expression callees, tagged template literals; `examples/calls.ts` matches Node 24.
- [x] **Broaden `in` and `delete` operators** (`gen/emit/expr.go`, `gen/emit/stmt.go`, `rt/dynamic.go`, `rt/console.go`)
  - Support `"key" in obj` and `delete obj[k]` / `delete obj.k` for both `*rt.Record[V]` and `rt.Value`.

### 1.3 Standard Built-in Objects and Methods
- [x] **Remaining `String` and `RegExp` methods** (`gen/emit/calls.go`, `rt/strings.go`, `rt/regexp.go`, `examples/builtins.ts`)
  - `matchAll`, string+callback `replace`/`replaceAll`, limited `split`, `trimStart`/`trimEnd`, positional `indexOf`/`lastIndexOf`/`includes`/`startsWith`/`endsWith`, `codePointAt`, `isWellFormed`, `String.fromCharCode`/`fromCodePoint` (target lib updated to ES2024).
- [x] **Remaining `Array`, `Map`, and `Set` methods** (`gen/emit/calls.go`, `gen/emit/stmt.go`, `rt/collections.go`, `examples/builtins.ts`)
  - `Array.from`, `Array.isArray`, stable `sort`, `splice`, `unshift`, `shift`, `reverse`, `concat`, `fill`, `find`/`findIndex`/`findLastIndex`, `flatMap`, `new Map([...])`, `Map.keys()`/`values()`, `Set.values()`, destructuring `for-of`.
- [x] **Globals, `Number`, `Math`, `Object`, `Symbol`** (`gen/emit/calls.go`, `rt/number.go`, `rt/dynamic.go`, `examples/builtins.ts`)
  - `Number.isFinite`/`isNaN`/`isSafeInteger`/`parseInt`/`parseFloat`, `toFixed`, `toString(radix)`, global `isFinite`/`parseFloat`, `Math.random`/`sign`, `Object.keys`/`values`/`entries`/`assign`/`freeze`, `Symbol`/`Symbol.for`, `structuredClone`.
- [x] **`Intl.Segmenter` built-in** (`rt/segmenter.go`, `gen/emit/`, `examples/builtins.ts`)
  - Grapheme (including ZWJ emoji, flags, combining marks), word, and sentence segmentation + `.containing()`, verified against Node 24.
- [x] **Zero syntax blockers in Pi `tui` package**
  - Verified `scriptgo scan` across all 47 files (858 top-level statements) of Pi 1.7.0 `tui` reports **0** `blockedUnits` aside from external npm imports.

---

## Phase 2: Static Object Types and Discriminated Unions

Map object types, spreads, and discriminated unions to static Go types to minimize `rt.Value` fallback ([PLAN.md §2.3](PLAN.md)).

- [x] **Named `interface` and object `type` structs** (`gen/emit/structs.go`, `gen/emit/types.go`, `gen/emit/program.go`, `gen/emit/expr.go`, `examples/structs.ts`)
- [x] **Anonymous object types and structural conversion helpers** (`gen/emit/structs.go`, `gen/emit/expr.go`, `examples/structs.ts`)
- [x] **Object spread and rest properties (`{ ...a, x: 1 }` / `const { x, ...rest } = a`)** (`gen/emit/expr.go`, `gen/emit/destructure.go`, `rt/opt.go`, `examples/structs.ts`)
- [x] **Static optional primitives (`rt.Opt[T]`)** (`rt/opt.go`, `gen/emit/types.go`, `gen/emit/expr.go`)
- [x] **Discriminated unions and control-flow narrowing** (`gen/emit/structs.go`, `gen/emit/types.go`, `gen/emit/expr.go`, `gen/emit/calls.go`, `examples/unions.ts`)
- [x] **`rt.Value` boundary validation and minimal dynamic class property tables** (`gen/emit/structs.go`, `gen/emit/classes.go`, `gen/emit/expr.go`)
- [x] **Static typing ratio metrics in `scriptgo scan`** (`gen/cmd/scriptgo/main.go`, `gen/emit/emit.go`, `gen/emit/expr.go`)

---

## Phase 3: Package Bindings and `tui` Milestone Verification (Milestone 1)

Implement external package bindings via thin Go adapters ([PLAN.md §2.8](PLAN.md)) and validate size and parity on Pi's `tui` package.

- [x] **`scriptgo.json` schema and loader** (`gen/emit/bindings.go`, `gen/cmd/scriptgo/main.go`)
- [x] **Bound package code generation** (`gen/emit/bindings.go`, `gen/emit/calls.go`, `gen/emit/expr.go`, `gen/emit/types.go`, `examples/bindings/`)
- [x] **`scriptgo bindgen` and `--check` verification mode** (`gen/emit/bindings.go`, `gen/cmd/scriptgo/main.go`)
- [x] **Runtime adapter helpers (`rt.Must`, `rt.Must0`, `rt.FromSlice`, `rt.ToSlice`)** (`rt/adapter.go`)
- [x] **`[pi-scriptgo]` Initial setup and `tui` dependency adapters**
  - Set up `go.mod`, `scriptgo.json`, `scripts/sync-pig.mjs` syncing PiG (`3fa677f2`) with `deps/LICENSE.PiG` and SHA-256 `deps/SOURCE`, plus `get-east-asian-width`, `marked`, and `marked-cjk-friendly` adapters and unit tests.
- [x] **`[pi-scriptgo]` Milestone 1 verification: `tui` build, parity, and `.text` size gate**
  - All 47 files of Pi 1.7.0 `tui` build with **0 patches** and 0 `go vet` warnings; `TestTUIParityWithNode` matches Node 24 byte-for-byte.
  - Unstripped `.a` archive `.text` total is 3.34 MiB (`gen/tui` 2.84 MiB + `deps` 0.20 MiB + `rt` 0.29 MiB) vs PiG `tui`+`widthx` 1.85 MiB = **1.81×** (linked: 0.72 MiB vs 2.71 MiB = 0.27×), meeting the **≤ 2.0×** gate.

---

## Phase 4: Async/Await, Generators, and Cooperative Scheduler

Reproduce JS single-threaded execution and microtask ordering without splitting functions into state machines ([PLAN.md §2.5](PLAN.md)).

- [x] **Single-token cooperative scheduler and timers** (`rt/loop.go`, `examples/async.ts`)
- [x] **`rt.Promise[T]` and `async`/`await` code generation** (`rt/promise.go`, `gen/emit/`, `examples/async.ts`)
- [x] **Blocking Go bridge (`rt.Async`/`rt.AsyncVoid`) and `AbortSignal` ↔ `context.Context`** (`rt/loop.go`, `rt/abort.go`, `examples/async.ts`)
- [x] **Synchronous generators (`function*`) and `AsyncGenerator` (`async function*` / `for await`)** (`rt/generator.go`, `gen/emit/`, `examples/generators.ts`)

---

## Phase 5: Multi-Package Workspaces and Node Built-in Runtime

Support monorepo workspace compilation and modular Node built-in packages ([PLAN.md §2.1, §2.7](PLAN.md)).

- [x] **Multi-package workspace output** (`gen/emit/workspace.go`, `gen/cmd/scriptgo/main.go`, `examples/workspace/`)
- [x] **`Uint8Array` / `Buffer` and `JSON`** (`rt/buffer.go`, `rt/json.go`, `gen/emit/`, `examples/buffers.ts`)
- [x] **Node built-ins: `fs`, `fs/promises`, `path`, `os`, `url`, `events`, `util`** (`rt/node/`, `examples/nodeapi/`)
- [x] **Node built-ins: `process`, `child_process`, `stream`, `readline`, `tty`, `buffer`** (`rt/node/`, `rt/node/node_test.go`, `examples/nodeapi/`)
- [x] **Node built-ins: `http`/`https`, `fetch`, `crypto`, `zlib`** (`rt/node/`, `rt/node/node_test.go`, `examples/nodeapi/`)
  - Verified 21/21 parity examples against Node 24, `go test ./...` passing, and 0 `net/http` symbols linked in `basics`/`nodeapi`.

---

## Phase 6: Full Pi Integration, E2E Verification, and Auto-Tracking CI (Milestone 2)

Assemble the full Pi binary in `pi-scriptgo`, validate PiG-level size and performance, and enable zero-patch upstream tracking ([PLAN.md §2.8, §3, §4](PLAN.md)).

- [x] **`[pi-scriptgo]` Full workspace `scan` and `bindgen` API surface extraction**
  - Achieved **0 unsupported constructs (100.00% pass)** across all 8 workspace packages (`schema`, `telemetry`, `tui`, `mcp`, `codemode`, `ai`, `agent`, `coding-agent`; 633 files / 9,274 top-level statements) of Pi 1.7.0, and locked the external API surface in `deps/BINDGEN_SURFACE.txt`.
- [x] **`[pi-scriptgo]` Category A adapters (established & stdlib Go libraries) + unit tests**
  - Implemented `proper-lockfile` (`gofrs/flock`), `@silvia-odwyer/photon-node` (`golang.org/x/image`), `quickjs-wasi` (`tetratelabs/wazero`), AWS Bedrock (`aws-sdk-go-v2` SigV4 + binary EventStream), and HTTP proxy agents / `undici` (`net/http`); all 5 suites in `TestCategoryAAdapters` pass.
- [x] **`[pi-scriptgo]` Category B synced PiG pure-Go packages + Node parity tests**
  - Mechanically synced 194 files from PiG (`3fa677f2`) via `scripts/sync-pig.mjs` with `LICENSE.PiG` and SHA-256 `SOURCE`; implemented adapters for `yaml`, `minimatch`, `diff`, `semver`, `ignore`, `cross-spawn`, `hosted-git-info`, `lovely-mermaid`, `typebox`/`typebox/compile`, `partial-json`, `chalk`, and `highlight.js` (`chroma/v2`); all 10 suites in `TestCategoryBParityWithNode` match Node 24 byte-for-byte.
- [x] **`[pi-scriptgo]` Category C custom thin HTTP/SSE LLM provider adapters**
  - Implemented `deps/llmsse`, `deps/openai`, `deps/anthropic`, and `deps/google-genai` directly over `net/http` (no official Go SDKs); verified OpenAI SSE, Anthropic SSE + `APIError`, and Gemini SSE in `TestCategoryCMockSSEAdapters`.
- [x] **`[pi-scriptgo]` Category D runtime extension host (`jiti`)**
  - Replaced the initial Node subprocess bridge and esbuild dependency with an in-process embedded `goja` engine + pure-Go TS/ESM/async-generator transpiler (`deps/jiti/engine.go`, `deps/jiti/transpile.go`); passes 77/77 bundled example extensions + 7/7 command checks with no Node.js binary on `PATH`.
- [x] **`[pi-scriptgo]` Milestone 2 verification: full Pi single binary, E2E suite, and size/perf gates**
  - Verified via `scripts/check-gates.sh --with-scan`, `test/extensions/run.sh`, and `test/e2e/run.sh`:
    1. Single `pi` binary builds with **0 patches** to upstream TypeScript source (`bindgen --check` ok, `scan` 0 blocked).
    2. All 43 E2E scenarios (mock OpenAI/Anthropic/Gemini SSE, RPC, sessions, TUI PTY, extensions), 77/77 bundled extensions (no Node.js), and cross-builds (`darwin/arm64` 40 MiB, `windows/amd64` 43 MiB) pass.
    3. Machine code `.text` **18.65 MiB** (19.56 MB ≤ 40 MB, below PiG's 25.8 MB baseline), `--version` **88.6 ms** median (≤ 200 ms), idle TUI RSS (3 s) **65.53 MiB** (≤ 80 MB).
- [x] **`[pi-scriptgo]` Automated upstream tracking CI and retro-test across Pi 1.5.0–1.8.0**
  - Added `.github/workflows/ci.yml` (both repos), `pi-scriptgo/.github/workflows/track-upstream.yml` (daily Linux tag check → `scripts/build-version.sh --prepare --verify` → Linux/macOS/Windows stripped release binaries, or automatic diagnostic issue on failure).
  - Verified the exact same zero-patch pipeline (`scripts/build-version.sh <ver> --verify -trimpath`) passes all gates, 77/77 extensions, and 43/43 E2E scenarios across Pi **1.5.0** (`.text` 18.21 MiB, 75.4 ms, 63.30 MiB RSS), **1.6.0** (`.text` 18.53 MiB, 77.6 ms, 64.58 MiB RSS), **1.7.0** (`.text` 18.65 MiB, 88.6 ms, 65.53 MiB RSS), and **1.8.0** (`.text` 18.73 MiB, 84.3 ms, 65.18 MiB RSS).
