import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

function compare(input: string, stem: string): string {
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, input, stem);
}

test("unchanged upstream 518 retains stable ordering, Map re-seeds and Latin collation", () => {
  const out = compare(join(root, "tests/corpus/518-array-sort.ts"), "518");
  expect(out).toContain("a 2\na 4\nb 1\nb 3\nc 5\n");
  expect(out).toContain("apple 2\nbanana 1\ncherry 1\n");
});

test("unchanged upstream 2701 preserves comparator mutations, identity and thrown outcomes", () => {
  const out = compare(join(root, "tests/corpus/2701-array-sort-snapshot.ts"), "2701");
  expect(out).toContain("true 1,2,3 1,2,3\n");
  expect(out).toContain("99,1,2,4\n");
  expect(out).toContain("true 3,1,2\n");
});

test("toSorted fills holes while sort keeps them and returns the same array", () => {
  const input = put(
    "sort-sparse-typed.ts",
    `
const a: number[] = [3];
a[3] = 1;
const b = a.toSorted((x, y) => x - y);
console.log(a === b, 1 in a, 2 in b, 3 in b, a.join("|"), b.join("|"));
const same = a.sort((x, y) => x - y);
console.log(a === same, 1 in a, 2 in a, 3 in a, a.join("|"));
`,
  );
  expect(compare(input, "sort-sparse-typed")).toBe(
    "false false true true 3|||1 1|3||\ntrue true false false 1|3||\n",
  );
});

test("direct dynamic Latin comparisons include canonical equivalents and contractions", () => {
  const input = put(
    "typed-locale-latin.ts",
    `
function cmp(a: string, b: string): number { return a.localeCompare(b); }
console.log(cmp("e\u0301", "é"), cmp("l·", "ŀ"), cmp("alpha", "Alpha"), cmp("alpha", "bravo"));
`,
  );
  expect(compare(input, "typed-locale-latin")).toBe("0 0 -1 -1\n");
});

test("a sort helper with the wrong ownership variant is not silently recognized", () => {
  const input = put(
    "altered-sort-template.ts",
    `
const values = [3, 1, 2];
console.log(values.sort((a, b) => a - b).join("|"));
`,
  );
  const ir = join(dir, "altered-sort-template.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const helper = mod.functions.find((fn) => fn.name.startsWith("%arr.sort."));
  const first = helper?.body[0];
  if (
    first?.kind !== "if" ||
    first.cond.kind !== "arrIntrinsic" ||
    first.cond.method !== "sortDense" ||
    first.cond.args[1]?.kind !== "boolLit"
  )
    throw new Error("fixture lost the original native sort template");
  first.cond.args[1].value = true;
  expect(() => emitGoModule(mod)).toThrow(/sortDense/);
});
