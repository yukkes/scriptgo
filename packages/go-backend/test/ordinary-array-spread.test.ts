import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
function compare(stem: string, ts: string) {
  const input = put(stem + ".ts", ts);
  const out = join(dir, stem + ".go");
  const r = cli("build", input, "--emit=go", "-o", out);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(out, "utf8")).toContain(".AppendOrdinarySpread(");
  return runGo(out, input, stem);
}

test("spread materializes actual holes and slice preserves them at checked dynamic lengths", () => {
  expect(
    compare(
      "spread-dynamic-length",
      `
function visit(length: number): void {
  const source: number[] = [7];
  source.length = length;
  source[3] = 9;
  const cut = source.slice();
  const copied = [...source];
  console.log(source.length, cut.length, copied.length, 1 in cut, 1 in copied, 5 in cut, 5 in copied, copied.join("|"));
}
visit(6);
visit(1);
`,
    ),
  ).toBe("6 6 6 false true false true 7|||9||\n4 4 4 false true false false 7|||9\n");
});

test("mixed spread snapshots each operand before the next effect mutates its source", () => {
  expect(
    compare(
      "spread-effect-order",
      `
function effect(target: number[]): number {
  console.log("mutate", target.length);
  target.length = 1;
  target[0] = 8;
  return 99;
}
const xs: number[] = [4];
xs[2] = 6;
const alias = xs;
const copy = [...xs, effect(alias), ...alias];
console.log(copy.join("|"), 1 in copy, alias.length, xs.join("|"));
`,
    ),
  ).toBe("mutate 3\n4||6|99|8 true 1 8\n");
});

test("spread preserves record identity and dense own slots reach callbacks", () => {
  expect(
    compare(
      "spread-record-callbacks",
      `
interface Row { n: number }
function copy(xs: Row[]): Row[] { return [...xs]; }
const row: Row = {n: 7};
const source: Row[] = [row];
source[2] = row;
const spread = copy(source);
const cut = source.slice();
row.n = 19;
let total = 0;
spread.forEach((entry) => { total += entry === undefined ? 100 : entry.n; });
cut.forEach((entry) => { total += entry === undefined ? 500 : entry.n; });
console.log(1 in source, 1 in spread, 1 in cut, total);
`,
    ),
  ).toBe("false true false 176\n");
});

test("an assumed ordinary spread cannot bypass prototype or foreign-element metadata", () => {
  const ts = put(
    "guard-spread.ts",
    `
function copy(xs: number[]): number[] { return [...xs]; }
console.log(copy([1]).length);
`,
  );
  const path = join(dir, "guard-spread.ir.json");
  const r = cli("build", ts, "--emit=ir", "-o", path);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  const data: IrModule = JSON.parse(readFileSync(path, "utf8"));
  expect(emitGoModule(data)).toContain(".AppendOrdinarySpread(");
  expect(() => emitGoModule({ ...data, prototypeOverrideArrayKinds: [1] })).toThrow(
    /array spread outside a bounded fresh literal/,
  );
  expect(() => emitGoModule({ ...data, foreignElementKeys: ["*"] })).toThrow(
    /array spread outside a bounded fresh literal/,
  );
});

test("a call operand outside the proved ordinary-array lane cannot overwrite previous output", () => {
  const ts = put(
    "unproved-call-spread.ts",
    `
function getValues(): number[] { return [1]; }
console.log([...getValues()].length);
`,
  );
  const out = put("unproved-call-spread.go", "keep original\n");
  const r = cli("build", ts, "--emit=go", "-o", out);
  expect(r.status).toBe(1);
  expect(r.stderr).toMatch(/SC3002.*array spread outside a bounded fresh literal/);
  expect(readFileSync(out, "utf8")).toBe("keep original\n");
});
