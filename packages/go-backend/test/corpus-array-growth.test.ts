import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 502 keeps live dense iteration order and bounded growth", () => {
  const input = join(root, "tests", "corpus", "502-array-for-of.ts");
  const output = join(dir, "upstream-502.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain(".PushBounded(");
  expect(runGo(output, input, "upstream-502")).toBe(
    "15\nn=1\nn=3\nrow: 1 2 2\nrow: 3 3\nrow: 6 1\n3 on\n3 tw\n5 th\nfirstRow called\n7\n8\nsaw 0\nsaw 1\nsaw 2\nsaw 3\n4\ndone\n",
  );
});

test("separate monotone chains are visited in the order they are appended", () => {
  const input = put(
    "two-growth-chains.ts",
    `
const a: number[] = [-2, 2];
for (const n of a) {
  if (n < 3) a.push(n + 2);
  console.log(n);
}
console.log(a.length);
`,
  );
  const output = join(dir, "two-growth-chains.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "two-growth-chains")).toBe("-2\n2\n0\n4\n2\n4\n6\n");
});

test.each([
  [
    "no-progress",
    `
const a: number[] = [0];
for (const n of a) { if (n < 3) a.push(n + 0); console.log(n); }
`,
  ],
  [
    "aliased-grow",
    `
const a: number[] = [0];
const alias = a;
for (const n of a) { if (n < 3) a.push(n + 1); console.log(n); }
console.log(alias.length);
`,
  ],
])("unproved live array growth preserves the previous output: %s", (name, ts) => {
  const input = put("unproved-array-growth-" + name + ".ts", ts);
  const output = put("unproved-array-growth-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*(?:dense cursor proof|Array\.push)/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
