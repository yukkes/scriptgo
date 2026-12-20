import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "row-alias",
    `
function change(row?: number[]): void {
  if (row !== undefined) row[0] = 99;
}
function first(row?: number[]): number {
  if (row === undefined) return -1;
  return row.length === 0 ? -1 : row[0] ?? -1;
}
const values = new Map<string, number[]>();
const row = [8, 11];
values.set("hit", row);
change(values.get("hit"));
console.log("alias", row[0], first(values.get("hit")), first(values.get("miss")));
console.log("length", values.get("hit")?.length ?? -1, values.get("miss")?.length ?? -1);
values.set("hit", [4, 7, 10]);
console.log("replace", row.length, values.get("hit")?.length ?? -1, first(values.get("hit")));
`,
    "alias 99 99 -1\nlength 2 -1\nreplace 2 3 4\n",
  ],
  [
    "row-holes",
    `
function show(row?: number[]): void {
  if (row === undefined) { console.log("missing"); return; }
  console.log("slots", row.length, row[1] === undefined, row[3] ?? -1);
}
const row: number[] = [7];
row[3] = 18;
const table = new Map<number, number[]>();
table.set(-0, row);
show(table.get(0));
show(table.get(1));
`,
    "slots 4 true 18\nmissing\n",
  ],
])(
  "typed scalar-array Map values retain alias, optional length and sparse reads: %s",
  (name, ts, stdout) => {
    const input = put("map-array-" + name + ".ts", ts);
    const output = join(dir, name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(runGo(output, input, name)).toBe(stdout);
  },
);

test.each([
  [
    "optional-elements",
    `
const table = new Map<string, (number | undefined)[]>();
table.set("yes", [1, undefined]);
console.log(table.size);
`,
  ],
])("unproved scalar-array Map operations preserve previous output: %s", (name, ts) => {
  const input = put("map-array-unproved-" + name + ".ts", ts);
  const output = put("map-array-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:Map outside scalar, plain record or scalar array values|Array\.push without a bounded|exception that can escape)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("checked Map array reads distinguish a missing key, a sparse hole and a present value", () => {
  const input = put(
    "map-sparse.ts",
    `
function show(row?: number[]): void {
  if (row === undefined) { console.log("missing"); return; }
  console.log("slots", row.length, 1 in row, 3 in row, row[1], row[3]);
}
const row: number[] = [7];
row[3] = 18;
const table = new Map<number, number[]>();
table.set(-0, row);
show(table.get(0));
show(table.get(1));
`,
  );
  const output = join(dir, "map-sparse.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "map-sparse")).toBe("slots 4 false true undefined 18\nmissing\n");
});

test("a checked append retains the optional typed Map array's identity", () => {
  const input = put(
    "map-array-checked-push.ts",
    `
function append(row?: number[]): number {
  if (row === undefined) return -1;
  return row.push(5);
}
const table = new Map<string, number[]>();
table.set("yes", [1]);
console.log(append(table.get("yes")));
`,
  );
  const output = join(dir, "map-array-checked-push.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".PushChecked(");
  expect(runGo(output, input, "map-array-checked-push")).toBe("2\n");
});
