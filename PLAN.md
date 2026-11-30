# scriptgo Plan

A compiler that mechanically translates TypeScript programs into straightforward, idiomatic Go code.
Its initial goal is to **automate porting Pi Coding Agent (Pi) into a small, fast Go binary and tracking upstream releases** by transpiling Pi's core TypeScript code with zero patches and binding external npm dependencies to the same Go libraries used by the manual Go port, PiG.

**Status**: Started on 2026-11-29. Phases 1–5 on the `scriptgo` side are complete (core syntax, standard built-ins, static structs and discriminated unions, `scriptgo.json` package bindings and `bindgen`, cooperative scheduler for `async`/`await` and generators, multi-package workspaces, `Buffer`/`JSON`, and split `rt/node/*` built-in modules including `fetch`). All 21 parity examples match Node 24 byte-for-byte, `go test ./...` passes, and unused modules (such as `net/http`) are verified not to be linked. In `pi-scriptgo`, Milestone 1 (`tui`) and all four external adapter categories (A–D) are complete, and full-workspace code generation across all 8 Pi 1.7.0 packages succeeds with zero patches to Pi TypeScript.

**Repository Responsibilities**:
- **`scriptgo` (this repository)**: General-purpose TypeScript-to-Go generator (`gen/`), core runtime and Node built-in modules (`rt/`), unsupported-construct scanner (`scan`), and binding surface generator/checker (`bindgen`). Contains no application-specific rules or hardcoded package names.
- **`pi-scriptgo`**: Automated Pi porting pipeline. Checks out upstream Pi tags, transpiles the core with `scriptgo`, binds PiG's Go libraries through thin Go adapters, and builds and verifies the single binary.

---

## Principles

1. **Mechanically transpile the core; use native Go libraries for external dependencies.**
   - Core application TypeScript is translated mechanically from the AST and type information with zero patches. No manual edits or AI rewrites are applied to core application source.
   - External npm dependencies are not compiled from JS/TS; instead, the same Go libraries used by PiG (standard library, established Go packages, and pure-Go ports) are bound via thin Go adapters (§2.8).
2. **Keep the compiler general-purpose (with strict isolation for any temporary workarounds).** No application-specific special cases (package names or hardcoded types) belong in the generator or runtime core. Project-specific bindings are supplied externally via `scriptgo.json` and adapter packages (§2.8). If any Pi-specific workaround is temporarily needed during development, isolate it cleanly so it can be separated into `pi-scriptgo` later.
3. **Generate straightforward Go.** Aim for the structure a human writing Go (like PiG) would produce, without multiplying functions:
   - One TypeScript function becomes one Go function.
   - TypeScript classes become Go structs, interfaces, and methods.
   - Preserve source identifier names wherever possible.
4. **Generate directly from the TypeScript AST and type checker.** Do not use `scriptc`'s lowered typed IR (§1.2).
5. **Run `typescript-go` in-process.** The generator is written in Go, eliminating IPC latency (§2.9).
6. **Rely on Go's garbage collector.** Do not emit reference-counting code (§2.6).
7. **Never silently fall back to dynamic behavior for unsupported syntax.** Report exact source locations and kinds, and fail the build (or emit explicit errors only in verification mode).
8. **Deterministic builds.** Identical inputs must always produce byte-identical Go sources and reproducible binaries.

---

## 1. Background and Context

### 1.1 Positioning of Automated Porting

Two existing approaches to compiling Pi (4 core packages / 8 workspace packages, ~130K LOC, ~30 npm dependencies) into a native binary each have clear trade-offs. `scriptgo` combines their strengths:

| Aspect | Full compilation via `scriptc` (`pi-scriptc`) | Manual Go port (`PiG`) | Automated porting via `scriptgo` (this plan) |
|---|---|---|---|
| **Core code** | TS to LLVM IR (171 patches) | Manually rewritten in Go | **Zero-patch automated translation from TS to idiomatic Go** |
| **npm dependencies** | Compiled as JS/TS alongside core | Replaced with Go libraries and pure-Go ports | **Same Go libraries as PiG, bound via thin adapters** |
| **Machine code (`.text`)** | 161 MB (203 MB binary) | 25.8 MB (63 MB binary) | **Target ≤ 40 MB** |
| **Runtime stability** | Crashes where `.d.ts` diverges from runtime values (e.g., TypeBox) | Stable Go types | **Handled safely via binding boundaries and dynamic value rules (§2.2)** |
| **Tracking upstream** | Re-applying patches + long builds (~6 min) | Manually porting thousands of lines per release | **Core updates tracked automatically; update only changed dependency APIs** |

### 1.2 Why Not Use `scriptc`'s IR

`scriptc`'s typed IR breaks down source structure to generate fast LLVM native code:

- **Monomorphization**: Duplicates generic functions for every combination of type arguments.
- **Per-site helper functions**: Generates candidate-class dispatch helpers at every dynamic property access (21 MB).
- **Method duplication**: Compiles methods twice (normal body and `prototype` wrapper, 18 MB).
- **`async` splitting**: Splits `async` functions into ramp/resume state machines (30 MB).
- **Multi-pass comparison**: Lowers the same program multiple ways and picks the pass with fewer rejections.
- **Reference counting**: 54% of all function calls are refcount increments/decrements.

Generating Go from this IR would carry the same code bloat into Go. Most of the gap between `scriptc`'s 161 MB and PiG's 25.8 MB comes from code-generation strategy rather than language differences.

### 1.3 Go Binary Characteristics

- **Function metadata (`.gopclntab`)**: In PiG (63 MB binary), alongside 25.8 MB of `.text`, `.gopclntab` takes 18.1 MB (~70%), `.rodata` 10.1 MB, and type info 5.3 MB. Because metadata scales with function count, avoiding function duplication, state-machine splitting, and per-site helpers directly controls binary size.
- **Linker dead-code elimination (DCE)**: Calling `reflect.Value.Method` or `MethodByName` disables the Go linker's reachability analysis and retains all exported methods in the binary. Method-name reflection is strictly forbidden so unused APIs in large Go libraries are pruned by the linker.

---

## 2. Design

```
Upstream Pi TypeScript source (0 patches) + dependency .d.ts
   │
   │  Parse & type-check in-process via typescript-go
   ▼
TypeScript AST + Type Info
   │
   ├─► scriptgo scan / bindgen (unsupported syntax report & used API surface extraction)
   │
   │  scriptgo code generator (gen/)
   ▼
Generated Go source (1 Go package per workspace package)
   + scriptgo runtime (rt/: built-ins, cooperative scheduler, split Node APIs)
   + binding adapters (deps/: bridge used npm APIs to Go implementations)
   + Go libraries shared with PiG (regexp2, flock, x/image, wazero, aws-sdk-go-v2, pure-Go ports...)
   │
   │  go build -trimpath
   ▼
Single native executable
```

### 2.1 Translation Rules

| TypeScript Construct | Generated Go | Status |
|---|---|---|
| Functions & closures | One Go function; supports optional params, defaults, and rest params (`...rest`) | **Done** |
| Classes & inheritance | Structs and methods; getters/setters, static members, parameter properties. Class hierarchies use `<Class>Like` interfaces + embedded base struct + `self` virtual dispatch | **Done** |
| Modules & initialization | One `.go` file per TS module; filename prefix only on collisions. Generates `init_<stem>()` run once in ES module import order | **Done** |
| Workspaces | One Go package per npm workspace package for `go build` caching; exported symbols capitalized | **Done** |
| Optional chaining & destructuring | `?.` (short-circuiting property/index/call) and nested object/array destructuring with defaults & rest | **Done** |
| Collections & RegExp | `Array<T>` (`*rt.Array[T]`), insertion-ordered `Map`/`Set`, `RegExp` (`dlclark/regexp2`), `Intl.Segmenter` | **Done** |
| Tuples & `Record<string, V>` | Homogeneous tuples as `*rt.Array[T]`, heterogeneous as `*rt.Array[rt.Value]`; JS key-ordered `*rt.Record[V]` | **Done** |
| Object types & interfaces | Named `interface`/`type` and anonymous object types map to Go `struct` pointers with spread and structural conversion (§2.3) | **Done** |
| Generics | Mapped to Go type parameters where expressible; unbound/non-Go-expressible type params erase to `rt.Value` with zero function duplication | **Done** |
| Union types | `T \| undefined` maps to value type `rt.Opt[T]`; discriminated unions map to sealed interface + branch structs; other unions map to `rt.Value` (§2.3) | **Done** |
| `throw` / `try` / `finally` | `panic` + `defer`/`recover`. `return`/`break`/`continue` inside `try` use named returns and control tags without extra helper functions | **Done** |
| `async` / `await` | Single-token cooperative scheduler with `rt.Promise[T]`, `AbortSignal`, and top-level `await`, without state-machine splitting (§2.5) | **Done** |
| Generators / `AsyncGenerator` | Cooperative token-passing `rt.Generator[T]` and `rt.AsyncGenerator[T]` supporting `yield`, `yield*`, `for await`, and `finally` on early `break` (§2.5) | **Done** |
| Package bindings & Node built-ins | `scriptgo.json` + `bindgen` external Go bindings and split `rt/node/*` modules (`fs`, `path`, `os`, `url`, `events`, `util`, `process`, `child_process`, `stream`, `readline`, `tty`, `crypto`, `zlib`, `http`, `fetch`, `buffer`, `perf_hooks`, `worker_threads`) | **Done** |

### 2.2 Trust Boundaries for Types

Type decisions follow a single deterministic rule (no multi-pass trial lowering). Values fall into three tiers:

1. **Annotated values inside the program → static Go types**:
   When `typescript-go` resolves a type representable under §2.1 and §2.3, emit a static Go type (`float64`, `string`, `bool`, `*Class`, `*Struct`, `*rt.Array[T]`, etc.).
2. **Bound external packages (`scriptgo.json`) → adapter-declared Go types**:
   For packages bound to Go libraries, the Go adapter's signature is authoritative (§2.8). Concrete Go return types stay statically typed at call sites, avoiding `rt.Value` contagion. Conversely, APIs whose `.d.ts` contradicts runtime values (such as TypeBox's `'~unsafe'`) declare `rt.Value` in the adapter to avoid runtime crashes.
3. **Unbound `.d.ts`, `any`, `unknown`, `as` casts, external inputs (`JSON.parse`, etc.) → `rt.Value`**:
   Unverified values stay in `rt.Value`. Crossing from `rt.Value` into a static type checks/converts at the boundary and throws only on operations that would also throw in JavaScript.

### 2.3 Mapping Object Types and Unions

Because Pi heavily uses union types (~2,840 sites) and object spreads (~1,280 sites), keeping them statically typed is critical for both code size and performance:

- **Interfaces and object type literals**:
  - Fixed-property `interface` and `type` declarations emit Go `struct` pointers.
  - Anonymous object types (e.g., `{ a: string; b?: number }` in parameters or return types) emit a canonical struct type keyed by normalized field names and types.
  - Structural assignments between distinct struct types emit a single thin package-local conversion helper (`conv_A_to_B`).
  - Object spread (`{ ...base, timeout: 1000 }`) expands to a shallow struct copy plus field overrides when the source is a known struct, falling back to dynamic property merging only for dynamic sources.
- **Nullish unions (`T | undefined | null`)**:
  - Pointer, interface, and function types represent nullish directly with Go `nil`.
  - Optional primitives (`number | undefined`, `string | undefined`, `boolean | undefined`) use value-type `rt.Opt[T]` (`{ V T; Ok bool }`) to avoid boxing into `rt.Value`.
- **Discriminated unions**:
  - Unions sharing a literal discriminant property (e.g., `{ type: "text"; text: string } | { type: "tool_use"; ... }`) emit a sealed Go interface and branch structs.
  - `switch (msg.type)` and `if (msg.type === "text")` narrow directly to Go type assertions.
  - Heterogeneous unions without a discriminant (`string | number`) map to `rt.Value`.

### 2.4 Dynamic Values (`rt.Value`)

- **Single representation**: Dynamic values use `rt.Value` (`= any`), distinguishing `Undefined`, `Null`, primitives, collections, and generated structs inside the runtime.
- **Single runtime helper call per site**: Dynamic property access, operators, and calls emit a single call (`rt.GetProp`, `rt.Add`, `rt.CallDynamic`) rather than inline type switches.
- **Minimal class dispatch tables**: `GetField`/`SetField` dispatch methods are generated only for classes that can actually flow into `rt.Value`, keeping dead methods prunable by the Go linker.

### 2.5 Asynchronous Execution (`async`/`await`/Generators) and Event Loop

`async` functions and `AsyncGenerator`s used for LLM streaming and agent loops are implemented without splitting functions into state machines:

- **Cooperative single-token scheduler**:
  - A single execution token ensures at most one JS goroutine runs at a time, reproducing JS's single-threaded event loop.
  - An `async` function runs in a goroutine returning `*rt.Promise[T]`. On `await p`, it releases the token until `p` settles, then resumes in microtask queue order.
  - Benefits: (1) no function splitting, keeping `.gopclntab` compact and stack traces readable; (2) no data races or locks on `Map`/structs; (3) Node-compatible microtask ordering.
- **Bridging blocking Go I/O**:
  - `fetch` (`net/http`), file I/O, child processes, and LLM streaming run concurrently on background goroutines outside the JS token via `rt.Async` / `rt.AsyncVoid`, posting completions back to the event loop.
- **Generators and `AsyncGenerator`**:
  - Synchronous generators and `async function*` / `for await` share the same cooperative token handoff, including immediate `finally` execution on early `break`.

### 2.6 Memory, Data Representation, and Go Library Interop

No reference counting is emitted; values rely on Go's GC and use zero-copy-friendly representations for Go libraries:

| Concept | Go Representation & Strategy |
|---|---|
| Memory & cycles | Go garbage collector |
| `WeakRef` / `FinalizationRegistry` | Go standard `weak.Pointer` and `runtime.AddCleanup` |
| `WeakMap` / `WeakSet` | Weakly keyed table without retaining keys strongly |
| Numbers | `float64`; stringification matches JS `Number.prototype.toString`; literal constant expressions folded with IEEE 754 semantics at compile time |
| Strings | Go UTF-8 `string` for zero-copy interop with `net/http`, `regexp2`, `os`, and Go libraries; UTF-16 length/indexing handled in runtime helpers with O(1) ASCII fast path |
| Arrays (`T[]`) | `*rt.Array[T]` wrapping `Items []T` for zero-copy slice access |
| Byte buffers (`Uint8Array`/`Buffer`) | `*rt.Bytes` wrapping `[]byte` for zero-copy handoff to `x/image`, `crypto`, `net/http`, and `wazero` |

### 2.7 Runtime (`rt/`) and Node Built-in Modules

- **Built-ins**: `Array`, `Map`, `Set`, `Record`, `Error` (with subclassing), `RegExp`, `Date`, `JSON`, `Math`, `Promise`, `Symbol`, `Intl.Segmenter`, `console`, `structuredClone`.
- **Node built-in modules (`rt/node/*`)**: `node:fs`, `node:fs/promises`, `node:path`, `node:os`, `node:process`, `node:child_process`, `node:crypto`, `node:http`/`https`, `node:stream`, `node:readline`, `node:url`, `node:util`, `node:events`, `node:zlib`, `node:tty`, `node:buffer`, `node:perf_hooks`, `node:worker_threads`, `node:module`, `node:assert/strict`, `node:timers/promises`, `node:string_decoder`.
- **Dead-package exclusion**: Only imported Node modules are emitted in Go `import` blocks, preventing unused packages like `net/http` from being linked.
- **`fetch`**: Implemented over `net/http` in a separate `rt/node/fetch` package with a 10 s connect timeout matching Node (`undici`) and PiG.

### 2.8 Package Bindings (Using PiG's Go Libraries)

Rather than encoding library-specific rules in the compiler, external npm packages are bound via a **two-layer thin Go adapter architecture**:

1. **Configuration (`scriptgo.json`)**:
   Maps npm package names (and subpaths) to Go adapter package paths in the consumer repository (`pi-scriptgo`).
2. **Used API surface extraction (`scriptgo bindgen`)**:
   Extracts only the functions, classes, methods, and types actually imported and called by the TypeScript program, generates Go adapter stubs (`-o`), and checks adapters for missing symbols on upstream updates (`--check`).
3. **Runtime adapter helpers**:
   - `rt.Must(val, err)` / `rt.Must0(err)`: convert Go errors into JS `Error` panics.
   - `rt.Async(fn)` / `rt.AsyncVoid(fn)`: run blocking Go operations off the JS token and return `*rt.Promise[T]`.
   - `rt.Context(signal)`: bridge JS `AbortSignal` to Go `context.Context`.
4. **Unbound dependency detection**:
   Value imports from npm packages missing from `scriptgo.json` are flagged by `scan` and `build`; type-only imports (`import type`) are erased cleanly.

#### Four Dependency Categories in `pi-scriptgo`

| Category | Representative npm Packages | Underlying Go Libraries (shared with PiG) | Approach |
|---|---|---|---|
| **A. Established & stdlib Go libraries** | `proper-lockfile`, `@silvia-odwyer/photon-node`, `quickjs-wasi`, `@aws-sdk/client-bedrock-runtime`, `undici` / proxy agents | `github.com/gofrs/flock`, `golang.org/x/image`, `github.com/tetratelabs/wazero`, `aws-sdk-go-v2`, `net/http` | Depend directly in `go.mod` and write thin adapters for the used API surface |
| **B. PiG pure-Go ports** | `yaml`, `minimatch`, `brace-expansion`, `diff`, `semver`, `ignore`, `cross-spawn`, `hosted-git-info`, `marked`, `highlight.js`, `lovely-mermaid`, `get-east-asian-width`, `chalk`, `typebox`, `partial-json` | PiG (MIT) Go packages + `alecthomas/chroma/v2` | Mechanically sync from a pinned PiG commit with `LICENSE.PiG` and SHA-256 `SOURCE` manifest, plus thin adapters |
| **C. LLM provider SDKs** | `openai`, `@anthropic-ai/sdk`, `@google/genai` | **No official Go SDKs — thin custom `net/http` + shared SSE parser (like PiG)** | Transparently serialize request JSON and stream SSE events directly over `net/http` (§6.1) |
| **D. Runtime JS extension loader** | `jiti` | Node subprocess host bridge (default, like PiG) + optional `//go:build goja` embedded engine | Avoids bloating the default binary while supporting an optional single-binary mode |

### 2.9 Integrating `typescript-go`

- **Version & layout**: `typescript-go` (`typescript/v7.0.2`, Go 1.26) is vendored as a git submodule at `third_party/typescript-go`.
- **Internal API shim**: Uses module path `github.com/microsoft/typescript-go/shim/scriptgo` (the same shim pattern used by `oxc-project/tsgolint`) to call `typescript-go`'s `internal/` packages directly in-process.
- **Maintainability**: Direct `checker` usage is isolated inside `gen/emit` to localize upgrades across TypeScript versions.

---

## 3. Automated Upstream Tracking Flow (`pi-scriptgo`)

Once complete, tracking new Pi releases requires **zero manual edits or AI rewrites for core updates**:

1. **Fetch**: Check out the new upstream Pi release tag (TypeScript source + lockfile). No patch directory exists.
2. **Verify**:
   - Run `scriptgo scan` across all workspace packages to ensure zero unsupported TS constructs.
   - Run `scriptgo bindgen --check` to detect newly added dependencies or newly called symbols on existing dependencies.
3. **Transpile & build**: Run `scriptgo build` and `go build -trimpath` to produce the single binary.
4. **Handling diffs (never patch Pi TS)**:
   - **Core logic changes only** → builds automatically.
   - **New external dependency APIs** → update only the corresponding thin adapter in `pi-scriptgo/deps/` guided by `bindgen --check`, and verify parity against Node.
   - **New unsupported TS construct** → implement the general rule in `scriptgo`.
5. **Validate**: Run Node-vs-Go parity tests, E2E tests, `.text` size gate, startup time, and RSS checks before publishing a release.

---

## 4. Success Criteria and Testing

### 4.1 Targets

| Criterion | `scriptgo` Standalone Target | `pi-scriptgo` Target |
|---|---|---|
| **Correctness** | All examples and unit tests match Node stdout and exit code | Builds with **0 patches** to Pi source; passes Node parity suite |
| **Readability** | 1-to-1 correspondence between TS functions/classes and Go functions/structs | Readable generated Go code with original function names in stack traces |
| **Binary size** | Typed Go machine code within 2× handwritten Go | `.text` section **≤ 40 MB** (PiG baseline: 25.8 MB; `scriptc`: 161 MB) |
| **Speed & memory** | Transpile ~1,000 files in a few seconds | `--version` **≤ 200 ms**; idle TUI RSS **≤ 80 MB** |
| **Determinism** | Byte-identical Go output for identical inputs | Reproducible builds on standard CI runners (4 vCPU / 16 GB) |

### 4.2 Test Layers

1. **Compiler parity suite (`scripts/test-examples.sh`)**: Runs all `examples/*.ts`, `examples/*/main.ts`, and `examples/workspace/` under both Node 24 and compiled Go binaries, verifying byte-for-byte stdout and exit code parity.
2. **Binding adapter parity tests**: Compares each Go adapter directly against the real npm package under Node for identical inputs.
3. **Static codebase scanning (`scriptgo scan`)**: Tracks unsupported construct counts and static-vs-dynamic typing ratios quantitatively across Pi packages.
4. **End-to-end comparison tests**: Verifies `--version`, non-interactive `-p` execution against a mock LLM SSE server, RPC mode, and TUI startup against Node Pi.

---

## 5. Roadmap

Detailed checklists and acceptance criteria are tracked in [TASKS.md](TASKS.md).

- **Completed (Phases 1–5 & Phase 6.1–6.5)**:
  - In-process `typescript-go` CLI (`build`, `scan`, `bindgen`)
  - Full core TypeScript syntax, static structs, discriminated unions, `rt.Opt[T]`, `async`/`await`, generators, workspaces, `Buffer`/`JSON`, and split `rt/node/*` modules (21/21 parity examples passing)
  - Milestone 1 (`tui`): 0-patch build, 100% Node 24 parity, unstripped `.text` at 1.81× PiG (within 2× gate)
  - All 4 adapter categories (A, B, C, D) implemented and verified in `pi-scriptgo`
- **Remaining (Phase 6.6–6.7)**:
  - Milestone 2: Compile all 8 Pi 1.7.0 workspace packages into a single `pi` binary with 0 patches, pass E2E tests, and verify `.text` ≤ 40 MB, `--version` ≤ 200 ms, and idle RSS ≤ 80 MB
  - Automated upstream tracking CI (Linux runner) and zero-patch retro-testing across Pi tags `1.5.0`–`1.7.0`

---

## 6. Resolved Design Decisions

1. **LLM Provider SDKs (`openai`, `@anthropic-ai/sdk`, `@google/genai`) → Custom thin `net/http` + shared SSE parser (no official Go SDKs)**:
   - **Binary size**: Official Go SDKs bundle tens of megabytes of generated types, serializers, and metadata. Direct `net/http` keeps `.text` and `.gopclntab` lean, matching PiG.
   - **Transparency & upstream tracking**: Pi's `packages/ai` already constructs full JSON request payloads (including provider extensions like `thinking`, `cache_control`, and OpenRouter fields). Forwarding JSON directly over `net/http` and streaming SSE events preserves unknown fields automatically across upstream releases.
   - **Exception (AWS Bedrock)**: `@aws-sdk/client-bedrock-runtime` requires SigV4 signing, AWS credential chains, and binary EventStream framing, so it uses minimal `aws-sdk-go-v2` subpackages just like PiG.
2. **Optional primitives (`number | undefined`, etc.) → `rt.Opt[T]`**:
   Value type `{ V T; Ok bool }` avoids heap allocations and dynamic boxing.
3. **Runtime extensions (`jiti`) → Node subprocess bridge by default + optional `//go:build goja` embedded engine**:
   Matches PiG's lightweight default while providing a single-binary `goja` build tag option.
4. **Unpaired UTF-16 surrogates → Keep Go UTF-8 `string`**:
   Prioritizes zero-copy interop with Go libraries without introducing WTF-8.

---

## 7. Risks and Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| Excessive fallback to `rt.Value` on unions or structural types | Larger code and slower runtime | Track static typing ratio via `scan`; prioritize static structs and discriminated unions (§2.3) |
| Mismatch between external `.d.ts` declarations and runtime values (e.g., TypeBox `~unsafe`) | Runtime type-check panics at boundaries | Declare `rt.Value` in the adapter for affected fields/returns (§2.2) |
| Binary bloat from large Go libraries (e.g., AWS SDK) | Binary exceeds size target | Forbid method-name reflection so Go linker DCE works; import only minimal subpackages (§1.3, §2.8) |
| Goroutine concurrency bugs or microtask drift in `async` | Divergence from Node or concurrent map writes | Enforce single-token cooperative scheduling and microtask FIFO ordering (§2.5) |
| Upstream Pi releases change dependency versions or called APIs | Adapter build failure | Detect missing symbols via `bindgen --check`; update only thin adapters without touching Pi TS (§3) |
| `typescript-go` internal API changes | Maintenance cost on TS upgrades | Pin submodule tag and confine `checker` access to `gen/emit` (§2.9) |
