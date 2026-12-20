import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "closed-alias",
    `
const rows = new Map<string, number[]>();
rows.set("evens", [2, 4, 6]);
rows.set("odds", [1, 3, 5]);
const evens = rows.get("evens");
if (evens !== undefined) {
  evens.push(8, -0, NaN);
  console.log(evens.join(","));
}
const saved = rows.get("evens");
if (saved !== undefined) console.log("stored grew too:", saved.length);
const absent = rows.get("missing");
if (absent !== undefined) console.log(absent.join("/"));
else console.log("missing");
`,
    "2,4,6,8,0,NaN\nstored grew too: 6\nmissing\n",
  ],
  [
    "replaced-alias",
    `
const rows = new Map<number, number[]>();
rows.set(-0, [5]);
const old = rows.get(0);
rows.set(0, [11, 12]);
const current = rows.get(0);
if (old !== undefined) {
  old.push(8);
  console.log(old.join("|"));
}
if (current !== undefined) {
  current.push(13);
  console.log(current.join("|"));
}
`,
    "5|8\n11|12|13\n",
  ],
])("closed numeric Map arrays keep a proved append and join alias: %s", (name, ts, stdout) => {
  const input = put("map-bounded-number-array-" + name + ".ts", ts);
  const output = join(dir, "map-bounded-number-array-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, name)).toBe(stdout);
});

test.each([
  [
    "repeated",
    `
const rows = new Map<string, number[]>();
rows.set("row", [2]);
const row = rows.get("row");
if (row !== undefined) {
  for (let i = 0; i < 5; i += 1) row.push(i);
  console.log(row.join(","));
}
`,
  ],
  [
    "escaped",
    `
const rows = new Map<string, number[]>();
rows.set("row", [2]);
const row = rows.get("row");
function overwrite(value: number[]): void { value[109] = 5; }
if (row !== undefined) {
  overwrite(row);
  console.log(row.join(","));
}
`,
  ],
])("a Map array with an unproved append or escaped write uses checked joins: %s", (name, ts) => {
  const input = put("map-checked-number-array-" + name + ".ts", ts);
  const output = join(dir, "map-checked-number-array-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinNumberArrayChecked");
  const expected = name === "repeated" ? "2,0,1,2,3,4\n" : "2" + ",".repeat(109) + "5\n";
  expect(runGo(output, input, "map-checked-number-array-" + name)).toBe(expected);
});

test("a Map array exceeding the static width cap falls back to a checked join", () => {
  const literals = Array(257).fill("1").join(",");
  const input = put(
    "map-oversized.ts",
    `
const rows = new Map<string, number[]>();
rows.set("oversized", [${literals}]);
const row = rows.get("oversized");
if (row !== undefined) console.log(row.join(","));
`,
  );
  const output = join(dir, "map-oversized.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinNumberArrayChecked");
  expect(runGo(output, input, "map-oversized")).toBe(literals + "\n");
});
