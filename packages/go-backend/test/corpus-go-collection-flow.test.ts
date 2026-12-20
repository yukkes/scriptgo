import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveClosedScalarMaps } from "../../compiler/src/backend/go/closed-scalar-map.js";
import { proveInlineArrayMapWrites } from "../../compiler/src/backend/go/inline-array-map-writes.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  ["500-array-basics", 16, 114],
  ["501-array-push-pop", 14, 87],
  ["514-array-find-some-every", 23, 191],
  ["517-array-hof-index-args", 11, 75],
  ["520-map-basics", 17, 148],
  ["529-map-seeded", 12, 66],
  ["531-record-array-hofs", 8, 78],
  ["536-map-seed-array", 9, 60],
  ["538-map-set-for-of", 31, 233],
  ["540-tuples-basics", 22, 230],
  ["542-union-element-arrays", 7, 44],
])(
  "the unchanged upstream collection program matches actual Node output: %s",
  (name, lines, bytes) => {
    const input = join(root, "tests", "corpus", name + ".ts");
    const output = join(dir, name + ".go");
    expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
    const result = runGo(output, input, name);
    expect(result.split("\n")).toHaveLength(lines + 1);
    expect(Buffer.byteLength(result)).toBe(bytes);
  },
);

test("raw optional formatting distinguishes undefined from its inspected string spelling", () => {
  const input = put(
    "optional-format.ts",
    `const fields = ["%j", "undefined"];
console.log(fields[0], fields[2]);
console.log(fields[0], fields[1]);`,
  );
  const output = join(dir, "optional-format.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "optional-format")).toBe('undefined\n"undefined"\n');
});

test("find visits an aliased hole and propagates the predicate's real TypeError", () => {
  const failure = "Cannot read properties of undefined (reading 'value')";
  const input = put(
    "sparse-find.ts",
    `type Row = { value: number };
const rows: Row[] = [{ value: 2 }, { value: 5 }];
const alias = rows;
alias.length = 4;
const hit = rows.find((r) => r.value === 1);
if (hit !== undefined) console.log(hit.value);`,
  );
  const output = join(dir, "sparse-find.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "sparse-find", 1)).toBe("");
  const executable = join(dir, "sparse-find" + (process.platform === "win32" ? ".exe" : ""));
  const native = spawnSync(executable, [], { cwd: dir, encoding: "utf8", timeout: 15_000 });
  expect([native.error, native.status]).toEqual([undefined, 1]);
  expect(native.stderr).toContain("TypeError: " + failure);

  const caught = put(
    "caught-sparse-find.ts",
    `type Row = { value: number };
const rows: Row[] = [{ value: 2 }, { value: 5 }];
const alias = rows;
alias.length = 4;
try {
  rows.find((r, i) => {
    console.log("visit", i, r === undefined ? "hole" : "value");
    return r.value === 1;
  });
  console.log("unreached after find");
} catch (e) {
  if (e instanceof TypeError) console.log(e.name, e.message);
}`,
  );
  const caughtGo = join(dir, "caught-sparse-find.go");
  expect(cli("build", caught, "--emit=go", "-o", caughtGo)).toMatchObject({
    status: 0,
    stderr: "",
  });
  expect(runGo(caughtGo, caught, "caught-sparse-find")).toBe(
    "visit 0 value\nvisit 1 value\nvisit 2 hole\nTypeError " + failure + "\n",
  );
});

test("a record text field with an unproved later write cannot retain the join bound", () => {
  const input = put(
    "unbounded-record-text.ts",
    `type Row = { id: string };
const rows: Row[] = [{ id: "a" }, { id: "b" }];
function adjust(value: string): void { rows[0]!.id = value; }
adjust("updated");
console.log(rows.map((r) => r.id).join(","));
`,
  );
  const output = put("unbounded-record-text.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a hole introduced through an alias prevents a dense Map seed read", () => {
  const input = put(
    "sparse-tuple-seed.ts",
    `const pairs: [string, number][] = [["x",1]];
const alias=pairs;
alias.length=2;
const seeded=new Map(pairs);
console.log(seeded.size);
`,
  );
  const output = put("sparse-tuple-seed.go", "unchanged\n");
  expect(cli("build", input, "--emit=ir", "-o", join(dir, "sparse-tuple-seed.json"))).toMatchObject(
    { status: 0, stderr: "" },
  );
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("nested array writes preserve row aliases and leave holes unoccupied", () => {
  const input = put(
    "owned-row-alias.ts",
    `const rows: number[][] = [[1], [2]];
const alias = rows;
const row = alias[0]!;
row[row.length] = 3;
alias[0][0] = 7;
row.length = 4;
console.log(rows[0][0], rows[0][1], rows[0].length, 2 in row, rows[0][2]);
`,
  );
  const output = join(dir, "owned-row-alias.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "owned-row-alias")).toBe("7 3 4 false undefined\n");
});

test.each([
  ["hole", "alias.length = 0; alias.length = 1;"],
  ["invalid-length", "alias.length = 4294967296;"],
  ["opaque-effect", "function shrink() { alias.length = 0; } shrink();"],
])("an absent nested row after %s cannot retain a presence proof", (name, mutate) => {
  const input = put(
    "invalidated-row-" + name + ".ts",
    `const rows: number[][] = [[1]];
const alias = rows;
${mutate}
console.log(rows[0].length);`,
  );
  const output = put("invalidated-row-" + name + ".go", "unchanged\n");
  expect(
    cli("build", input, "--emit=ir", "-o", join(dir, "invalidated-" + name + ".json")),
  ).toMatchObject({ status: 0, stderr: "" });
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({
    status: 1,
    stderr: expect.stringContaining("SC3002"),
  });
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("pop observes the current length through aliases and distinguishes holes and present undefined", () => {
  const input = put(
    "pop-sparse-slots.ts",
    `const items: (number | undefined)[] = [9, 0, undefined];
const alias = items;
items.length = 4;
console.log(2 in alias, 3 in alias, alias.length);
console.log(items.pop(), alias.length, 2 in alias, 3 in alias);
console.log(items.pop(), alias.length, 2 in alias);
console.log(items.pop(), alias.length);
console.log(items.pop(), items.pop(), alias.length);`,
  );
  const output = join(dir, "pop-sparse-slots.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "pop-sparse-slots")).toBe(
    "true false 4\nundefined 3 true false\nundefined 2 false\n0 1\n9 undefined 0\n",
  );
});

test.each([
  ["empty-call", "console.log(bounds([])[0]);"],
  ["indirect-target", "const access = bounds; console.log(access([6])[0]);"],
])("closed borrow facts cannot ignore another %s", (id, other) => {
  const input = put(
    "unsafe-borrow-" + id + ".ts",
    `function bounds(xs: number[]): [number, number] {
  let low = xs[0];
  let high = xs[0];
  for (const x of xs) {
    if (x < low) low = x;
    if (x > high) high = x;
  }
  return [low, high];
}
console.log(bounds([3, 1, 4])[0]);
${other}`,
  );
  const output = put("unsafe-borrow-" + id + ".go", "unchanged\n");
  expect(cli("build", input, "--emit=ir", "-o", join(dir, id + ".json"))).toMatchObject({
    status: 0,
    stderr: "",
  });
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({
    status: 1,
    stderr: expect.stringContaining("SC3002"),
  });
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("optional record arrays distinguish a hole from present undefined through an alias", () => {
  const input = put(
    "optional-record-array-slots.ts",
    `type Item = { v: number };
const items: (Item | undefined)[] = [{ v: 2 }, undefined];
const alias = items;
alias.length = 3;
let total = 0;
for (const item of items) if (item !== undefined) total += item.v;
console.log(total, 1 in alias, 2 in alias, items[2] === undefined);`,
  );
  const output = join(dir, "optional-record-array-slots.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "optional-record-array-slots")).toBe("2 true false true\n");
});

test.each([
  [
    "mutating-callback",
    `const alias = items;
const mapped = items.map((item, index) => {
  if (index === 0) alias.length = 0;
  return item === undefined ? -1 : item.v;
});`,
    "3 true false false false 2,,\n",
  ],
  [
    "sparse-source",
    `items.length = 4;
const mapped = items.map((item) => item === undefined ? -1 : item.v);`,
    "4 true true true false 2,-1,5,\n",
  ],
])(
  "typed nullable map keeps the original sparse result without claiming dense bounds: %s",
  (name, operation, expected) => {
    const input = put(
      name + ".ts",
      `type Item = { v: number };
const items: (Item | undefined)[] = [{ v: 2 }, undefined, { v: 5 }];
${operation}
console.log(mapped.length, 0 in mapped, 1 in mapped, 2 in mapped, 3 in mapped, mapped.join(","));`,
    );
    const output = join(dir, name + ".go");
    const ir = join(dir, name + ".json");
    expect(cli("build", input, "--emit=ir", "-o", ir)).toMatchObject({ status: 0, stderr: "" });
    const module: IrModule = JSON.parse(readFileSync(ir, "utf8"));
    const dense = proveClosedScalarMaps(module);
    expect([dense.maps.size, dense.resultLimits.size]).toEqual([0, 0]);
    const indexed = proveInlineArrayMapWrites(module);
    expect([indexed.writes.size, indexed.finishes.size]).toEqual([1, 1]);
    expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
    expect(runGo(output, input, name)).toBe(expected);
  },
);
