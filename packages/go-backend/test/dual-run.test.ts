import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test } from "vitest";
import { dualRun } from "../../experimental/dual-run.js";
import { makeHarness } from "./harness.js";

const { dir, put, root, cli, runGo } = makeHarness();
const env = {
  SCRIPTC_BIN: fileURLToPath(new URL("dual-run-compiler.mjs", import.meta.url)),
  SCRIPTGO_DUAL_RUN_SCRATCH: dir,
};

test("the upstream Dual-Run API compares the native Go output of an unchanged corpus input", async () => {
  const result = await dualRun(join(root, "tests", "corpus", "303-break-continue.ts"), {
    cwd: dir,
    env,
  });
  expect(result.equal, result.diff).toBe(true);
  // The programmatic API normally normalizes node:test output. For this
  // lane's plain corpus programs also require streams and status to match.
  expect(result.native).toEqual(result.node);
  expect(result.native.exitCode).toBe(0);
  expect(result.native.stdout.split("\n")).toHaveLength(12);
});

test("upstream Dual-Run receives the Go backend diagnostic rather than a fake pass", async () => {
  const input = put("dual-run-refused.ts", 'const pattern = /x/; console.log(pattern.test("x"));');
  await expect(dualRun(input, { cwd: dir, env })).rejects.toMatchObject({
    name: "DualRunBuildError",
    stderr: expect.stringContaining("SC3002"),
  });
});

test.each([
  ["402-string-functions", "hi world!\nabababab\nhi xhi x\nnegative zero positive (42)\n"],
  ["403-void-and-params", "1 two true\nhaha?\nn=-1 early\nn=1 late\n"],
  ["404-rc-stress", null],
])("proven unformatted strings match unchanged upstream %s", async (name, expected) => {
  const result = await dualRun(join(root, "tests", "corpus", name + ".ts"), { cwd: dir, env });
  expect(result.equal, result.diff).toBe(true);
  expect(result.native).toEqual(result.node);
  expect(result.native.exitCode).toBe(0);
  if (expected !== null) expect(result.native.stdout).toBe(expected);
  else expect(result.native.stdout).toContain("left right\n");
});

test("typed primitive substitution strings can come from a parameter", async () => {
  const input = put(
    "dual-run-format-param.ts",
    'function show(s: string): void { console.log(s, "tail"); } show("%s");',
  );
  const result = await dualRun(input, { cwd: dir, env });
  expect(result.equal, result.diff).toBe(true);
  expect(result.native).toEqual({ ...result.node, stdout: "tail\n" });
  expect(result.native.exitCode).toBe(0);
});

test.each([
  [
    "direct",
    'function show(s: string, rewrite: boolean): void { if (rewrite) s = "plain"; console.log(s, "tail"); } show("%s", false);',
  ],
  [
    "return",
    'function show(s: string, rewrite: boolean): string { if (rewrite) s = "plain"; return s; } console.log(show("%s", false), "tail");',
  ],
])(
  "a conditional write does not prove the incoming format string percent-free: %s",
  async (name, source) => {
    const input = put("format-conditional-" + name + ".ts", source);
    const result = await dualRun(input, { cwd: dir, env });
    expect(result.equal, result.diff).toBe(true);
    expect(result.native).toEqual({ ...result.node, stdout: "tail\n" });
    expect(result.native.exitCode).toBe(0);
  },
);

test("a local string stays unformatted when its initializer and every loop update preserve it", async () => {
  const input = put(
    "format-loop-invariant.ts",
    `
function label(n: number): string {
  let s = "row";
  for (let i = 0; i < n; i++) s += ` +
      "`:${i}`" +
      `;
  return s;
}
for (let i = 0; i < 3; i++) console.log(label(i), i);
`,
  );
  const result = await dualRun(input, { cwd: dir, env });
  expect(result.equal, result.diff).toBe(true);
  expect(result.native).toEqual(result.node);
  expect(result.native.stdout).toBe("row 0\nrow:0 1\nrow:0:1 2\n");
});

test("local reassignment cannot hide an unknown format fragment", async () => {
  const input = put(
    "format-loop-unknown.ts",
    `
function show(suffix: string): void {
  let s = "row";
  s += suffix;
  console.log(s, "tail");
}
show("%s");
`,
  );
  const result = await dualRun(input, { cwd: dir, env });
  expect(result.equal, result.diff).toBe(true);
  expect(result.native).toEqual({ ...result.node, stdout: "rowtail\n" });
  expect(result.native.exitCode).toBe(0);
});

test("closed percent-free array strings log optional indices in original argument order", () => {
  const input = put(
    "plain-array-console.ts",
    `
const labels = ["n1", "n2"];
console.log(labels[0], labels[2]);
console.log(labels[2], labels[1]);
`,
  );
  const output = join(dir, "plain-array-console.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).not.toContain("formatPrimitives");
  expect(runGo(output, input, "plain-array-console")).toBe("n1 undefined\nundefined n2\n");
});

test.each([
  [
    "direct-format",
    `
const labels = ["%s", "word"];
console.log(labels[0], labels[1]);
`,
  ],
  [
    "changed-format",
    `
const labels = ["n1", "n2"];
labels[0] = "%s";
console.log(labels[0], labels[1]);
`,
  ],
])("unproved array text formatting preserves existing output: %s", (name, ts) => {
  const input = put("unsafe-array-console-" + name + ".ts", ts);
  const output = put("unsafe-array-console-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*potential format string/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
