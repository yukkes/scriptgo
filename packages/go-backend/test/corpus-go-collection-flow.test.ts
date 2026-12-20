import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  ["514-array-find-some-every", 23, 191],
  ["517-array-hof-index-args", 11, 75],
  ["520-map-basics", 17, 148],
  ["529-map-seeded", 12, 66],
  ["531-record-array-hofs", 8, 78],
  ["536-map-seed-array", 9, 60],
  ["538-map-set-for-of", 31, 233],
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

test("an aliased array with a hole cannot use the dense callback proof", () => {
  const input = put(
    "sparse-find.ts",
    `type Row = { value: number };
const rows: Row[] = [{ value: 2 }, { value: 5 }];
const alias = rows;
alias.length = 4;
const hit = rows.find((r) => r.value === 1);
if (hit !== undefined) console.log(hit.value);
`,
  );
  expect(cli("build", input, "--emit=ir", "-o", join(dir, "sparse-find.json"))).toMatchObject({
    status: 0,
    stderr: "",
  });
  const output = put("sparse-find.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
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
