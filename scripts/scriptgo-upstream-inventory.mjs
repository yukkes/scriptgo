#!/usr/bin/env node
// Offline Git-tree inventory. Candidate discovery is not test collection.
import { execFileSync } from "node:child_process";

const upstream = "b018082e86cff76289138177031ac017014d9160";
const git = (...args) => execFileSync("git", args, { encoding: "utf8", maxBuffer: 32 << 20 });
const pinnedTree = git("rev-parse", "--verify", upstream + "^{tree}").trim();
const rows = git(
  "ls-tree",
  "-r",
  "-z",
  upstream,
  "--",
  "tests",
  "scripts",
  ".github/workflows",
  "package.json",
  "pnpm-lock.yaml",
  ".node-version",
  "packages/compiler/src/compat",
  "packages/compiler/surface-manifest.json",
  "vitest.config.ts",
)
  .split("\0")
  .filter(Boolean)
  .map((line) => {
    const tab = line.indexOf("\t");
    const [mode, type, oid] = line.slice(0, tab).split(" ");
    return { path: line.slice(tab + 1), mode, type, oid };
  });
const byPath = new Map(rows.map((row) => [row.path, row]));
function required(path) {
  const row = byPath.get(path);
  if (!row || row.type !== "blob") throw new Error("missing pinned file: " + path);
  return row;
}
// In the official harness, globSync '*.<ext>' and '*/main.<ext>' do not match
// dot-prefixed paths; only .ts/.js/.mjs/.cjs are launchers, not all input files.
const entryPattern =
  /^tests\/corpus\/(?:[^./][^/]*\.(?:ts|js|mjs|cjs)|[^./][^/]*\/main\.(?:ts|js|mjs|cjs))$/;
const entries = rows.filter(({ path, type }) => type === "blob" && entryPattern.test(path));
const fixed69 = entries.filter(({ path }) =>
  /^(?:(?:1\d\d|3\d\d|4\d\d|5\d\d)-[a-z][^/]*|2937-bitwise-hot-loop|2973-integer-bitwise-arithmetic|5321-integer-closed-arithmetic-loops)\.ts$/.test(
    path.slice("tests/corpus/".length),
  ),
);
if (fixed69.length !== 69) throw new Error("expected 69 established progress fixtures");
const ci = required(".github/workflows/ci.yml");
const ciYaml = git("show", upstream + ":" + ci.path);
const jobsPart = ciYaml.split(/(?:^|\n)jobs:\s*\n/)[1];
if (!jobsPart) throw new Error("jobs section missing in pinned workflow");
const ciJobIds = [...jobsPart.matchAll(/^  ([\w-]+):\s*(?:#.*)?$/gm)].map((m) => m[1]);
const anchors = [
  ".node-version",
  "package.json",
  "pnpm-lock.yaml",
  "vitest.config.ts",
  "scripts/ci-lanes.mjs",
  "scripts/ci-test.mjs",
  "scripts/ci-test-plan.mjs",
  "scripts/ci-quarantine.mjs",
  "tests/harness/README.md",
  "tests/harness/differential.test.ts",
  "tests/harness/llvm-differential.test.ts",
  "tests/harness/diagnostics.test.ts",
  "tests/harness/coverage.test.ts",
  "tests/harness/test262.test.ts",
  "tests/harness/island-conformance.test.ts",
  "tests/harness/island-conformance/known-failures.json",
  "tests/harness/flaky-quarantine.json",
  "tests/test262/upstream.json",
  "tests/test262/expectations.json",
  "packages/compiler/surface-manifest.json",
].map(required);
const quarantine = JSON.parse(
  git("show", upstream + ":tests/harness/flaky-quarantine.json"),
).entries;
const pinned = (path) => git("show", upstream + ":" + required(path).path);
const differential = "tests/harness/differential.test.ts";
const windowsRunner = "tests/harness/windows-differential.test.ts";
const linuxRunner = "tests/harness/linux-differential.test.ts";
const islandPolicy = "tests/harness/island-conformance/known-failures.json";
const winTable = /const WINDOWS_SKIPS: Record<string, string> = \{([\s\S]*?)\n\};/.exec(
  pinned(windowsRunner),
)?.[1];
const winRules = [
  ...(winTable ?? "").matchAll(/^\s*"([^"\n]+)":\s*(?:"([^"\n]+)"|'([^'\n]+)'),$/gm),
].map(([, caseId, double, single]) => ({ caseId, reason: double ?? single }));
if (
  winRules.length === 0 ||
  winRules.length !== [...(winTable ?? "").matchAll(/^\s*"[^"\n]+":/gm)].length
)
  throw new Error("unparsed Windows exclusion in the pinned runner");
const linux = pinned(linuxRunner);
const rosettaReason = /const ROSETTA_SPAWN_SKIP_REASON =\s*"([^"\n]+)";/.exec(linux)?.[1];
const rosetta = /const ROSETTA_SPAWN_SKIPS = new Set\(\[([\s\S]*?)\]\)/.exec(linux)?.[1];
const rosettaIds = [...(rosetta ?? "").matchAll(/^\s*"([^"\n]+)",$/gm)].map(([, caseId]) => caseId);
const defer = /const DEFERRED_CORPUS = new Set\(\["([^"\n]+)"\]\);/.exec(pinned(differential))?.[1];
if (!defer || !rosettaReason || rosettaIds.length === 0)
  throw new Error("unexpected pinned differential exclusion syntax");
const test262 = JSON.parse(git("show", upstream + ":tests/test262/upstream.json"));
if (!Array.isArray(test262.tests)) throw new Error("unexpected upstream Test262 pin");
const snapshot = {
  schema: "scriptgo-upstream-inventory/v1",
  upstream,
  pinnedTree,
  // These counts describe files or declared profile entries only.
  notACollectedTestDenominator: true,
  lanes: {
    workflow: ci,
    ciJobIds,
    workflows: rows.filter(({ path }) => path.startsWith(".github/workflows/")),
  },
  anchors,
  repositoryHarnessFiles: rows.filter(({ path }) => /^tests\/harness\/.*\.test\.ts$/.test(path)),
  differentialLauncherCandidates: entries,
  test262SelectedPaths: test262.tests,
  upstreamQuarantineEntries: quarantine,
  pinnedPolicySources: {
    differentialDeferred: {
      source: required(differential),
      caseId: defer,
      reason: "Upstream 0.6.1 deferral, also explicit in llvm-differential.test.ts",
    },
    windowsRunnerStaticSkips: { source: required(windowsRunner), items: winRules },
    emulatedAmd64RosettaStaticSkips: {
      source: required(linuxRunner),
      condition: "darwin/arm64 host and SCRIPTC_LINUX_TARGET starting with x86_64",
      reason: rosettaReason,
      caseIds: rosettaIds,
    },
    nodeIslandKnownDivergences: {
      source: required(islandPolicy),
      cases: JSON.parse(pinned(islandPolicy)),
    },
  },
  fixed69ProgressOnly: fixed69,
};
process.stdout.write(JSON.stringify(snapshot, null, 2) + "\n");
