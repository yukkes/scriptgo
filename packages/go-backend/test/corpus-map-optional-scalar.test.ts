import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "optional-values",
    `
const strings = new Map<string, string | undefined>();
strings.set("text", "text");
strings.set("explicit", undefined);
console.log("strings", strings.get("text") ?? "missing", strings.get("explicit") === undefined, strings.has("explicit"));
console.log("absent", strings.get("absent") === undefined, strings.has("absent"));
const numbers = new Map<number, number | undefined>();
numbers.set(-0, 0);
numbers.set(NaN, undefined);
console.log("numbers", numbers.get(0) ?? 7, numbers.get(NaN) === undefined, numbers.has(NaN));
numbers.set(NaN, 6);
console.log("overwrite", numbers.get(NaN) ?? -1, numbers.delete(0), numbers.has(0));
const bools = new Map<string, boolean | undefined>();
bools.set("false", false);
bools.set("unset", undefined);
console.log("bools", bools.get("false") ?? true, bools.get("unset") === undefined, bools.has("unset"));
`,
    "strings text true true\nabsent true false\nnumbers 0 true true\noverwrite 6 true false\nbools false true true\n",
  ],
  [
    "optional-seed-iteration",
    `
const start = new Map<string, number | undefined>([["unset", undefined], ["known", 5]]);
let total = 0;
let count = 0;
start.forEach((v, k) => {
  total += v ?? -1;
  count += 1;
  console.log("visit", k, v === undefined);
});
console.log("seed", start.has("unset"), total, count);
`,
    "visit unset true\nvisit known false\nseed true 4 2\n",
  ],
])(
  "optional scalar Map distinguishes stored undefined from missing membership: %s",
  (name, ts, stdout) => {
    const input = put("map-optional-scalar-" + name + ".ts", ts);
    const output = join(dir, "map-optional-scalar-" + name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(runGo(output, input, name)).toBe(stdout);
  },
);

test.each([
  [
    "unsupported-null",
    `
const values = new Map<string, string | null>();
values.set("null", null);
console.log(values.has("null"));
`,
  ],
  [
    "unsupported-mixed",
    `
const values = new Map<string, string | number>();
values.set("str", "text");
console.log(values.has("str"));
`,
  ],
])("unproved map-optional-scalar leaves the previous output untouched: %s", (name, ts) => {
  const input = put("map-optional-scalar-unproved-" + name + ".ts", ts);
  const output = put("map-optional-scalar-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*a Map outside scalar, plain record or scalar array values/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
