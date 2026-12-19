import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveDenseArrayReads } from "../../compiler/src/backend/go/dense-array-reads.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { everyStmtChild } from "../../compiler/src/ir/traverse.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "101-arithmetic",
    "14\n20\n2.5\nInfinity\n-Infinity\nNaN\n1\n-1\n1.5\n1024\n1.4142135623730951\n0.25\n3\n",
  ],
  ["300-if-else", "big\nexactly ten\npositive\na or b\nboth\n"],
  ["301-while", "4950\n[0][1][2][3]\n"],
  ["2937-bitwise-hot-loop", ""],
])("unmodified upstream corpus input %s agrees with Node", (name, expected) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const output = runGo(source, entry, name);
  if (expected) expect(output).toBe(expected);
  else expect(output).toMatch(/^\d+\n$/);
});

test("unchanged upstream integer-bitwise arithmetic agrees with Node through both dense cursors", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const source = join(dir, "2973.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "2973").split("\n")).toHaveLength(192);
});

test.each([
  ["303-break-continue", 11],
  ["305-truthiness", 51],
])("unchanged upstream %s preserves exact control and scalar values", (name, lines) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, name).split("\n")).toHaveLength(lines + 1);
});

test("a typed missing-return fence is rejected if loop mutation makes it reachable", () => {
  const input = join(root, "tests", "corpus", "303-break-continue.ts");
  const ir = join(dir, "303.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const fn = mod.functions.find((f) => f.sourceName === "firstMultiple");
  const loop = fn?.body.find((s) => s.kind === "while");
  expect(loop?.cond).toMatchObject({ kind: "boolLit", value: true });
  if (loop?.cond.kind !== "boolLit") throw new Error("expected original literal loop");
  loop.cond.value = false;
  expect(() => emitGoModule(mod)).toThrow(/runtime fence SC9002/);
});

test("unchanged upstream closed arithmetic loops preserve rounding and signed zero", () => {
  const entry = join(root, "tests", "corpus", "5321-integer-closed-arithmetic-loops.ts");
  const source = join(dir, "5321.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "5321").split("\n")).toHaveLength(23);
});

test("dense cursor proof refuses the unchanged loop shape when the array becomes mutable", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const ir = join(dir, "2973.ir.json");
  const result = cli("build", entry, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const valid = proveDenseArrayReads(mod);
  expect(valid.size).toBe(2);
  let changed = false;
  const replaceOne = (stmt: IrStmt): boolean => {
    const first = stmt.kind === "for" ? stmt.body[0] : undefined;
    const read = first?.kind === "varDecl" ? first.init : null;
    if (!changed && stmt.kind === "for" && read?.kind === "arrayGet" && valid.has(read)) {
      // Add an otherwise well-typed delete with the same array/cursor as
      // the original read. Future iterations can no longer assume density.
      stmt.body.push({
        kind: "arrayDelete",
        arr: { ...read.arr },
        index: { ...read.index },
        loc: stmt.loc,
      });
      changed = true;
    }
    return everyStmtChild(stmt, () => true, replaceOne);
  };
  for (const fn of mod.functions) fn.body.every(replaceOne);
  expect(changed).toBe(true);
  expect(proveDenseArrayReads(mod).size).toBe(1);
  expect(() => emitGoModule(mod)).toThrow(/an array read without a state-1 or dense cursor proof/);
});

test("unchanged upstream 2997 verifies integer and float32 Math semantics", () => {
  const input = join(root, "tests", "corpus", "2997-math-integer-float.ts");
  const output = join(dir, "2997-math-integer-float.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "2997-math-integer-float");
  expect(stdout.split("\n")).toHaveLength(11);
  expect(stdout.endsWith("31 6 1.5 cabf\n")).toBe(true);
});

test("typed Math round, sign, floor, ceil and abs preserve midpoint direction and signed zeros", () => {
  const input = put(
    "math-midpoints.ts",
    `
function show(x: number): void {
  console.log(Math.round(x), Math.floor(x), Math.ceil(x), Math.sign(x), Math.abs(x));
}
show(0.49999999999999994);
show(-0.5);
show(-0.5000000000000001);
show(-0);
show(Infinity);
show(0 / 0);
`,
  );
  const output = join(dir, "math-midpoints.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "math-midpoints")).toBe(
    "0 0 1 1 0.49999999999999994\n-0 -1 -0 -1 0.5\n-1 -1 -0 -1 0.5000000000000001\n-0 -0 -0 -0 0\nInfinity Infinity Infinity 1 Infinity\nNaN NaN NaN NaN NaN\n",
  );
});

test("a missing transcendental is not silently replaced by different rounding", () => {
  const input = put(
    "unsupported-log.ts",
    "function log(x: number): number { return Math.log(x); } console.log(log(2));",
  );
  const output = put("unsupported-log.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*math\.log/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed numeric inspection preserves signed zero unlike string conversion", () => {
  const entry = put(
    "number-inspect-text.ts",
    `
function observe(x: number | boolean): void { console.log("inspect", x); }
observe(-0); observe(0); observe(0 / 0); observe(1 / 0); observe(-1 / 0);
observe(1e-7); observe(1e21); observe(true);
console.log("coerce", String(-0), String(0));
`,
  );
  const source = join(dir, "number-inspect-text.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(source, "utf8")).toContain("core.InspectNumberText");
  expect(runGo(source, entry, "number-inspect-text")).toBe(
    "inspect -0\ninspect 0\ninspect NaN\ninspect Infinity\ninspect -Infinity\ninspect 1e-7\ninspect 1e+21\ninspect true\ncoerce 0 0\n",
  );
});

test("bounded numeric spread preserves empty, signed zero, NaN and operand effects", () => {
  const input = put(
    "dense-minmax.ts",
    `
const empty: number[] = [];
const finite: number[] = [1, 7, -3, 0];
const signed: number[] = [-0, 0];
const negative: number[] = [NaN, -Infinity];
console.log("empty", Math.max(...empty), Math.min(...empty));
console.log("finite", Math.min(...finite), Math.max(...finite));
console.log("signed zero", 1 / Math.min(...signed), 1 / Math.max(...signed));
console.log("poison", Math.min(...negative), Math.max(...negative));
function fresh(): number[] { return [1e300, 3, -Infinity]; }
console.log(Math.min(...fresh()), Math.max(...fresh()));
function side(n: number): number { console.log("argument", n); return n; }
function effects(): number[] { return [side(NaN), side(-0), side(5)]; }
console.log("end", Math.max(...effects()));
`,
  );
  const output = join(dir, "dense-minmax.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "dense-minmax")).toBe(
    "empty -Infinity Infinity\nfinite -3 7\nsigned zero -Infinity Infinity\npoison NaN NaN\n-Infinity 1e+300\nargument NaN\nargument -0\nargument 5\nend NaN\n",
  );
});

test.each([
  ["sparse-minmax.ts", "const a: number[] = [1, 2]; a.length = 4; console.log(Math.min(...a));"],
  [
    "borrowed-minmax.ts",
    "function f(a: number[]): number { return Math.max(...a); } console.log(f([1]));",
  ],
  [
    "large-minmax.ts",
    `const a: number[] = [${Array.from({ length: 257 }, (_, i) => i).join(",")}]; console.log(Math.max(...a));`,
  ],
])("unproved numeric spread preserves output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*without a bounded dense numeric source/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed f16round trunc and sqrt preserve binary64 observations", () => {
  const input = put(
    "half-rounding.ts",
    `
const scalars = [
  0, -0, Infinity, -Infinity, NaN, 5e-324, -5e-324, -0.9, 7.9,
  2 ** -25, -(2 ** -25), 2 ** -24, -(2 ** -24), 2 ** -14 - 2 ** -25,
  1 + 2 ** -11, 1 + 2 ** -11 + 2 ** -52, 1 + 3 * 2 ** -11,
  65504, 65519.99999, 65520, -65520, -9, 9, 1e300,
];
for (const n of scalars) console.log("typed", Math.f16round(n), Math.trunc(n), Math.sqrt(n));
`,
  );
  const output = join(dir, "half-rounding.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.RoundFloat16");
  expect(generated).toContain("core.SquareRoot");
  expect(generated).toContain("core.Truncate");
  expect(runGo(output, input, "half-rounding")).toBe(
    "typed 0 0 0\ntyped -0 -0 -0\ntyped Infinity Infinity Infinity\ntyped -Infinity -Infinity NaN\ntyped NaN NaN NaN\ntyped 0 0 2.2227587494850775e-162\ntyped -0 -0 NaN\ntyped -0.89990234375 -0 NaN\ntyped 7.8984375 7 2.8106938645110393\ntyped 0 0 0.00017263349150062197\ntyped -0 -0 NaN\ntyped 5.960464477539063e-8 0 0.000244140625\ntyped -5.960464477539063e-8 -0 NaN\ntyped 0.00006103515625 0 0.007810592418479683\ntyped 1 1 1.0002441108299513\ntyped 1.0009765625 1 1.0002441108299516\ntyped 1.001953125 1 1.0007321538503697\ntyped 65504 65504 255.93749236874226\ntyped 65504 65519 255.96874807288486\ntyped Infinity 65520 255.9687480924185\ntyped -Infinity -65520 NaN\ntyped -9 -9 NaN\ntyped 9 9 3\ntyped Infinity 1e+300 1e+150\n",
  );
});

test("pure nested bitwise expressions preserve signed shifts, overflow and effectful fallback", () => {
  const input = put(
    "pure-bitwise-effects.ts",
    `
let n = 0;
function lhs(): number { n = 7; return n; }
function rhs(): number { n = 2; return n; }
let x = 1;
const possibilities = [0, -0, -1.2, 0xffff_ffff, 2 ** 63, -(2 ** 63), NaN, Infinity, 2 ** 64 + 4096];
for (const y of possibilities) {
  console.log((y ^ (y << 13)) >>> 0, (~(y | (y >>> 7))) >> x);
  console.log((y << (y >> 3)) | (y & ((0xffffffff << 2) >> x)));
  console.log(~((0xffffffff << 31) >> (x & 31)), ((0xffffffff << 31) >>> 31) >>> 0);
  x += 1;
}
console.log((lhs() ^ (n << 4)) >>> rhs(), n);
console.log((n ^ (lhs() << 4)) >>> rhs(), n);
`,
  );
  const output = join(dir, "pure-bitwise-effects.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.Uint32Bits");
  expect(generated).toContain("core.Uint32Literal(4294967295)");
  expect(generated).toContain("core.ShiftRightUnsigned");
  const actual = runGo(output, input, "pure-bitwise-effects");
  expect(actual.split("\n")).toHaveLength(30);
  expect(actual.endsWith("29 2\n28 2\n")).toBe(true);
});
