# Experimental Go backend

`scriptc build input.ts --emit=go -o main.go` uses the existing ScriptC
TypeScript checker and lowering, then emits Go from the typed IR. The
`--backend=go` shorthand selects the same artifact. The default executable
backend is unchanged. This experiment emits source only; it does not select a
Go toolchain or link an executable.

The initial subset is deliberately small: numeric and boolean functions, a
static initializer, direct calls and recursion, conditional statements,
selected numeric operators, and single-number `console.log`. Unsupported
expressions and statements fail before replacing the requested file. Go
executables for this subset require neither Node.js nor the C runtime.

Build the workspace compiler first, then run the integration test from the
repository root with Go on PATH:

```sh
pnpm install --frozen-lockfile
pnpm --filter @scriptc/compiler build
pnpm vitest run packages/go-backend/test/fib.test.ts
(cd packages/go-runtime && go test ./...)
```

To link the example locally, put the generated source in a Go module and add
the local runtime with a `replace` directive, as the integration test does.
The test builds the executable with no CGO or dependency downloads and runs
the same TypeScript input with Node.js to compare the observable result.
