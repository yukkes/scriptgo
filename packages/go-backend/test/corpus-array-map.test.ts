import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test("a closed dense scalar map preserves order and supports proven plain mapped text", () => {
  const input = put(
    "closed-map.ts",
    `
const numbers = [1, 2, 3];
const labels = numbers.map((n) => "n" + n);
console.log(labels[0], labels[2]);
console.log(labels[7], labels[1]);
`,
  );
  const output = join(dir, "closed-map.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).toContain(".GetPresent(");
  expect(go).not.toContain(".ResizeValid(");
  expect(runGo(output, input, "closed-map")).toBe("n1 n3\nundefined n2\n");
});

test.each([
  [
    "chains",
    `
const nums = [1, 2, 3];
const keep = nums.filter((n) => n > 1);
const flags = nums.map((n) => "n" + n).map((s) => s.length > 1);
console.log("flags", flags.length, flags[1]);
console.log("keep", keep.length, nums.length);
const rows = [[1, 2], [3]];
const lengths = rows.map((r) => r.length);
console.log("rows", lengths[0], lengths[1]);
`,
    "flags 3 true\nkeep 2 3\nrows 2 1\n",
  ],
  [
    "consumers",
    `
const nums = [1, 2, 3];
const keep = nums.filter((n) => n > 1);
const labels = nums.map((n) => "n" + n);
console.log("keep", keep.length, nums.length);
console.log(labels[0], labels[2]);
const rows = [[1, 2], [3]];
const lengths = rows.map((r) => r.length);
console.log("rows", lengths[0], lengths[1]);
`,
    "keep 2 3\nn1 n3\nrows 2 1\n",
  ],
])(
  "closed pure array helpers retain cached length, order and fresh outputs: %s",
  (name, ts, stdout) => {
    const input = put(name + ".ts", ts);
    const output = join(dir, name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    const go = readFileSync(output, "utf8");
    expect(go).toContain(".GetPresent(");
    expect(go).not.toContain(".ResizeValid(");
    expect(runGo(output, input, name)).toBe(stdout);
  },
);

test.each([
  [
    "effectful-map",
    `
const source = [1, 2];
let seen = 0;
const result = source.map((n) => { seen += n; return n; });
console.log("result", result.length, seen);
`,
    "result 2 3\n",
  ],
  [
    "borrowed-row",
    `
const row = [1, 2];
const source = [row, [3]];
const lengths = source.map((r) => r.length);
console.log("lengths", lengths[0], lengths[1]);
`,
    "lengths 2 1\n",
  ],
  [
    "borrowed-map",
    `
function transform(source: number[]): number[] { return source.map((n) => n * 2); }
console.log("n", transform([1]).length);
`,
    "n 1\n",
  ],
  [
    "aliased-map",
    `
const values = [1, 2, 3];
const alias = values;
alias[0] = 5;
const result = values.map((n) => n * 2);
console.log("n", result[0]);
`,
    "n 10\n",
  ],
])("typed map with callbacks, aliases, or borrowed inputs matches Node: %s", (name, ts, stdout) => {
  const input = put(name + ".ts", ts);
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, name)).toBe(stdout);
});

test.each([
  [
    "optional-map",
    `
const values: (number | undefined)[] = [1, undefined, 3];
const result = values.map((n) => n === undefined ? 0 : n * 2);
console.log("n", result.length);
`,
  ],
])("optional-map outside the supported slot ABI preserves the previous output: %s", (name, ts) => {
  const input = put("unproved-" + name + ".ts", ts);
  const output = put("unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:validated length|potential format string|array length assignment \(RangeError\)|noncanonical or unchecked index)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("exact optional numeric and Boolean console fields keep their Node spellings", () => {
  const input = put(
    "optional-console-scalars.ts",
    `
const values = [1, -0, 0/0];
const flags = [true, false];
console.log(values[0], values[3]);
console.log(values[1], values[2]);
console.log(flags[0], flags[2], flags[1]);
`,
  );
  const output = join(dir, "optional-console-scalars.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "optional-console-scalars")).toBe(
    "1 undefined\n-0 NaN\ntrue undefined false\n",
  );
});

test("an optional string can be reused as format and argument without recursively replacing it", () => {
  const input = put(
    "optional-console-percent.ts",
    `const fields = ["%s"];
console.log(fields[0], fields[0]);`,
  );
  const output = join(dir, "optional-console-percent.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "optional-console-percent")).toBe("%s\n");
});

test("an observed mapped Text field retains the real substitution semantics", () => {
  const input = put(
    "format-labels.ts",
    `
const numbers = [1, 2, 3];
const labels = numbers.map((n) => "n%s" + n);
console.log(labels[0], labels[2]);
`,
  );
  const output = join(dir, "format-labels.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "format-labels")).toBe("nn%s31\n");
});
