import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "scalar",
    `
const n = 4;
const arr = Array.from({length: n}, (_, i) => i*2);
console.log(arr.length, arr[0], arr[3]);
console.log(Array.from({length: 2.9}, (_, i) => "#"+(i+1)).join("|"));
`,
    "4 0 6\n#1|#2\n",
  ],
  [
    "arity-effects",
    `
let calls = 0;
const three = 3;
console.log(Array.from({length: three}, (value, i) => {
  calls++;
  return typeof value === "undefined" ? i + 1 : -1;
}).join("|"));
console.log("calls", calls);
console.log(Array.from({length: 2}, () => "x").join(""));
console.log(Array.from({length: 2.9}, (value) => typeof value === "undefined" ? 1 : 0).length);
console.log(Array.from({length: -2}, () => 99).length);
console.log(Array.from({length: 0}, () => 99).length);
`,
    "1|2|3\ncalls 3\nxx\n2\n0\n0\n",
  ],
  [
    "caught",
    `
try {
  console.log(Array.from({length: 3}, (_, i) => i * 2).join("|"));
  throw "after";
} catch (e) { if (typeof e === "string") console.log(e); }
`,
    "0|2|4\nafter\n",
  ],
  [
    "boundary",
    `
const good = Array.from({ length: 256.75 }, (_, i) => i * 2);
console.log("last", good.length, good[255]);
`,
    "last 256 510\n",
  ],
])(
  "bounded Array.from preserves cached count, callback arguments and observable effects: %s",
  (name, ts, stdout) => {
    const input = put("from-" + name + ".ts", ts);
    const output = join(dir, "from-" + name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    const go = readFileSync(output, "utf8");
    expect(go).toContain(".PushBounded(");
    expect(runGo(output, input, "from-" + name)).toBe(stdout);
  },
);

test.each([
  [
    "unbounded",
    `
function arity(n: number): number {
  return Array.from({ length: n }, (_, i) => i).length;
}
console.log(arity(3));
`,
  ],
  [
    "over-cap",
    `
console.log(Array.from({ length: 257 }, (_, i) => i).length);
`,
  ],
  [
    "known-plus-unknown",
    `
function arity(n: number): number {
  return Array.from({ length: n }, (_, i) => i).length;
}
console.log(Array.from({ length: 3 }, (_, i) => i).length, arity(3));
`,
  ],
])("an unproved Array.from length does not replace output: %s", (name, ts) => {
  const input = put("unproved-from-" + name + ".ts", ts);
  const output = put("unproved-from-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:Array\.from without a bounded finite length and typed scalar mapper|throwing call nested in an expression)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
