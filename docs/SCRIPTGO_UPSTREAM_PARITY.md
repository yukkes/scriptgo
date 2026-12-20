# ScriptGo completion: upstream ScriptC test parity

The completion criterion is the **same official passed behavior as upstream ScriptC**, not the fixed 69-case subset. The baseline is upstream `vercel-labs/scriptc@b018082e86cff76289138177031ac017014d9160` (also the fork's upstream-sync `main` at this baseline). Compare an exact ScriptGo `develop` tree. Keep stock LLVM as the fork's default and as a separate control. Node remains the oracle wherever the upstream harness uses it; use the upstream assertions for other suites. Passing this criterion would not imply support for all TypeScript, JavaScript or Node behavior beyond what the baseline measures.

## Inventory and scope

From a clone containing that Git object, with the Node version pinned in `.node-version`:

```sh
git cat-file -t b018082e86cff76289138177031ac017014d9160
node scripts/scriptgo-upstream-inventory.mjs > upstream-inventory.json
node scripts/ci-test-plan.mjs 20 linux --items
```

The inventory reads pinned Git blobs, never the mutable checkout. It lists entry candidates for the two ordinary differential files (top-level `*.ts/js/mjs/cjs` and one-level `*/main.*`), at their Git blob IDs; recursive source/dependency files are inputs, not extra launchers. It also lists pinned harness files, CI job IDs and workflows, Test262 selection, and quarantine source. It **does not count official runnable tests**. Suite/profile collection can produce zero, one or multiple rows per source; host profile gates, required dependencies and per-job selection matter. The plan gives workloads, not case counts. Do not sum any of these values into a completion denominator.

| Official surface | Comparison / evidence required | Implementation state for Go measurement |
| --- | --- | --- |
| `tests/harness/differential.test.ts` | Stock LLVM and Go with identical source, defines, expected exit, run env, timeouts, and Node oracle. Compare stdout bytes, stderr bytes for exit 0 after upstream-only normalization, and expected exit for both. | Opt-in plain host adapter below; no full suite sweep is claimed. |
| `llvm-differential.test.ts` and platform lanes | Preserve release/dev, plain/sanitized, platform, ABI or other profile identity; compare observable behavior using the same platform oracle. Don't copy host runs into a target row. | Go profile mapping and outcomes unmeasured until collected. |
| Diagnostics, coverage, compile-front-end and contract tests | Preserve exact diagnostic code/source location/exit, coverage and declared frontend/IR contract. Include positive and intended-negative tests with the original expectation; a new backend refusal is not a pass. Verify no-clobber on a failed emission. | Upstream diagnostics/coverage gates and Go-specific tests are separate; the single shared frontend is not evidence of every downstream path. |
| npm and npm-shape-overlay, package/loader, server, dgram, fetch, Node APIs, node:test, and Node islands | Run the upstream pinned fixtures and generated profiles with the same package inputs, setup, arguments, Node variant, Node normalization and mode. Preserve the per-way island scoreboard and existing expected divergences. Missing Node APIs do not justify dropping rows. | Unmeasured across these named official groups; selected custom API probes are not substitutes. |
| Test262, THREE, effects and other generated or selected suites | Same pins, selected paths, harness, seeds/traces and oracle/assertions. Test262 here is upstream's selected profile, not all of Test262. | No full Go run recorded. |
| Self-host/native frontend, bootstrap, distribution, executable/library, cross and native platform jobs | Retain shared/frontend and stock LLVM gates, match the equivalent user-facing contract for Go, and prove an actual installed, relocated native/npm CLI emits/builds/runs Go. Keep native execution, emulated execution and build-only rows distinct. | A Node-hosted CLI result is **not** native package evidence. Native Go packaging still needs proof. |
| CI/tooling, surface manifests, fuzz and scheduled profile lanes | Retain upstream gates unchanged where no backend selection applies, and document the actual conditions, selected profiles and applicable backend behaviors. No invented workload or exception. | Inventory only until each lane is collected, mapped and checked. |

The official workflow drives plain Linux 20-way and sanitized Linux 30-way runs, with separate macOS and specialized workflows. Use the actual `validation_scope`, lane plan, runner, and workflow environment to reproduce each shard. Dedicated queue jobs and the smaller PR fast selection are routing, not permanent exclusions. Preserve the pin and version of Node, pnpm, runtime packs/toolchains and test dependencies (including ICU and libnode where required). Use the same compiler configuration, host/arch, region/locale, resource policy, prerequisites and oracle for each comparison pair. Keep remote CI task results and local runs distinct.

## Exceptions are not Go passes

Record the exact case/way, lane, upstream source reference, policy date where relevant, reason and any replacement evidence. Existing examples and their scope:

- The two ordinary differential suites defer `port-post-closed-cross-thread-bound.mjs` in the pinned runner. Conditional `@skip-darwin`, required ICU and libnode logic apply only as declared upstream. Missing a prerequisite that the official lane provisions is **unmeasured**, not outside.
- `flaky-quarantine.json` is machine-listed, including source reason and expiry; `ci-test.mjs` can let an all-quarantined failure pass **the job**, not the individual test. `llvm-differential.test.ts` also consults the dated quarantine in its runner. Never convert either mechanism to a Go pass. The date and reason must accompany any row treated as upstream-deferred.
- Upstream deliberately does not compare the uncaught-error stderr for declared nonzero exits in ordinary differential runs. Its `node:test` suite normalizes only the documented unstable reporter fields. Retain those exact rules; they are not general exclusions.
- Opt-in Linux/Windows and library-cross lanes keep their original conditions and explicit platform skip gates (see `tests/harness/README.md` and corresponding runners). The island-conformance known failures and inherited native divergences remain tied to their exact suite and way; they do not excuse new Go differences.
- LLVM text/assembly shape, C runtime RC traces, allocator implementation, and ASan/RC audit instrumentation are LLVM implementation checks, not interchangeable with Go. Keep the original LLVM checks enabled; itemize exact checks and group only by an identified invariant. Go needs separately measured equivalent behavior and where applicable its own memory/resource evidence (GC ownership, race testing, bounded resource cleanup). A Go race test is not ASan/LSan evidence. Any row without a substantiated mapping is **unmeasured**, not an assumed LLVM-only exclusion.

## Collect, compare and resume

1. Collect upstream case identities per official runner, lane, target, mode and shard. Include genuinely skipped cases and the reason. Capture the official case report; do not use fixture filenames or unfiltered Vitest totals to infer the denominator. Maintain a manifest of exact source/dependency and policy inputs, including generated parameters.
2. Run stock baseline and Go separately under the recorded profile, preserving raw reports, exit status, logs and artifact hashes. Keep collected-but-unrun cases. Run small serial shards with a resource floor; resume unfinished shards only where identity matches. A worker crash, missing result file or SIGKILL must never be replaced with a pass.
3. Classify each official row, keyed by upstream SHA, Go commit/tree, suite, stable case ID, target, mode/profile and test/dependency identity:
   - **Pass:** official baseline passes and Go satisfies the same expectation.
   - **Fail:** official baseline passes and Go refuses (including SC3002), skips instead, times out, or differs in a required assertion.
   - **Unmeasured:** baseline, matching Go observation, pairing, or required infrastructure is missing; record which. An unexplained baseline failure also belongs here until triaged, not in outside.
   - **Outside:** only a documented preexisting upstream exclusion for that exact lane or a reviewed LLVM-specific check with the retained original lane and recorded Go invariant/replacement. Don't invent exclusions to improve the ratio.
4. Report pass/fail/unmeasured/outside separately by lane. For measured upstream-pass cases, report Go passes against all collected upstream-pass cases including pending Go runs. Also disclose unresolved baseline and collection gaps; they block completion. No new exclusions, zero relevant unresolved failures or missing rows, no default LLVM regression, and the packaging proof are required. Track performance and uncompressed generated executable size separately using identical inputs, feature coverage, platform and linking/strip policy.

The fixed 69 fixtures remain an inexpensive **progress and regression** check only. They are direct children of `tests/corpus` at the pinned upstream commit whose filenames match `^(1\d\d|3\d\d|4\d\d|5\d\d)-[a-z].*\.ts$`, plus `2937-bitwise-hot-loop.ts`, `2973-integer-bitwise-arithmetic.ts` and `5321-integer-closed-arithmetic-loops.ts`. The inventory includes this full set and its blob IDs. This set excludes other ranges, JavaScript launchers and directory entrypoints by selection, not by compatibility scope.

## First executable slice and checkpoint format

After installing the pinned workspace and arranging the official native
linker/runtime pack, in a plain host lane (no `SCRIPTC_SAN=1`,
`SCRIPTC_TARGET` or speed override), use the **same** Vitest case filter and
upstream shard/options for both invocations. Save logs/exit codes as well as
the JSON; a filtered-out pending test isn't a skip. Build from the upstream
ref for the baseline, and the exact fork tree for the Go run.

```sh
# In the baseline worktree. Also run the same default lane in the fork to
# catch changes in stock LLVM behavior.
pnpm exec vitest run tests/harness/differential.test.ts -t '542-union-element-arrays[.]ts' \
  --reporter=json --outputFile=/absolute/receipts/llvm.json

# In the develop worktree; point at a verified, local Go executable.
SCRIPTGO_DIFFERENTIAL_BACKEND=go \
SCRIPTGO_DIFFERENTIAL_GO=/absolute/pinned/go/bin/go \
pnpm exec vitest run tests/harness/differential.test.ts -t '542-union-element-arrays[.]ts' \
  --reporter=json --outputFile=/absolute/receipts/go.json
```

The optional Go adapter changes only compile/build in this harness. Neither
toolchains nor source dependencies are downloaded by the Go build, and its
per-case scratch output is cleaned. The existing Node oracle, directives,
skip rules, comparison and exit expectations remain active. Unmapped speed,
sanitizer and cross lanes do not run as plain lane substitutes. These
commands do not yet adapt the other harnesses or prove the packaged CLI.

Normalize paired raw receipts into `scriptgo-parity-collection/v1` and
`scriptgo-parity-observations/v1` JSON before making a checkpoint. The
normalizer must retain exact case IDs (suite, item, mode/way) and separate
actual skips, unrun cases, timeouts and infrastructure errors. The included
ledger validates and joins these already-normalized rows; it cannot verify
handwritten observations or replace the raw receipts. In particular, the
pinned Vitest `list --json` suppresses declared skips; capture those with the
full official reporter/runner and reconcile before closing collection.
For one slice:

- Collection: `{schema, upstream, candidateTree, sliceIdentity, profile, cases}`.
  The two Git IDs are full hashes; `profile` identifies lane, target, mode
  and shard. A case is `{id, inputs}`. Only an itemized exception adds
  `outside: {scope, reason, upstreamEvidence, alternative}`.
- Observations (two files): `{schema, lane, source, sliceIdentity, receipt, cases}`.
  `lane` is `llvm` or `go`; `source` is the upstream Git commit or Go tree
  respectively. Cases are `{id, inputs, status, reason?}`; non-passes
  require a reason. SHA-256 values `inputs`, `sliceIdentity` and `receipt`
  identify fixture/dependency inputs, the recorded paired environment,
  and the raw observations/logs respectively. A missing case remains
  unmeasured. Store outputs with the source revisions; never overwrite a
  successful slice using a different tree/profile.

```sh
node scripts/scriptgo-parity-ledger.mjs collection.json llvm.normalized.json go.normalized.json > parity.json
```

For a raw per-shard checkpoint, pass both `--reporter=json` and
`--reporter=/absolute/path/to/scripts/scriptgo-parity-reporter.mjs`. Set
`SCRIPTGO_PARITY_RAW` to a fresh absolute JSONL file for each run, using
the **same reporter source** against the baseline and fork. It records
collection and each observed result as they occur, plus module, hook and
unhandled errors at run end. The shell exit status and run-end marker are
still required. The ledger never treats a crash or a filter-only pending
case as a successful test. A runtime skip, reported refusal, or timeout in
a selected Go test that upstream passes is a failed parity row.
