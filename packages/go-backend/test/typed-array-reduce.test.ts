import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveImmediateArrayStateReads } from "../../compiler/src/backend/go/array-state-reads.js";
import type { IrExpr, IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../compiler/src/ir/traverse.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();
const fixture = join(root, "tests/corpus/516-array-reduce.ts");

function compare(input: string, stem: string): string {
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, input, stem);
}

test("the unchanged upstream reduce fixture preserves both directions, accumulators and TypeError", () => {
  const output = compare(fixture, "standard-reduce");
  expect(output.trimEnd().split("\n")).toHaveLength(19);
  expect(output.match(/TypeError: Reduce of empty array with no initial value/g)).toHaveLength(2);
});

test("a cached reduce bound observes live writes but excludes newly appended positions", () => {
  const input = put("sparse-reduce.ts", `
const a: number[] = [];
a[1] = 2;
a[3] = 4;
a.length = 6;
console.log("left", a.reduce((acc, value, i) => {
  console.log(i, value);
  if (i === 1) a[2] = 7;
  if (i === 3) a[6] = 10;
  return acc + value;
}, 0), a.length);
const b: number[]=[];
b[0]=1;b[2]=3;b[4]=5;b.length=6;
console.log("right", b.reduceRight((acc, value, i) => {
  console.log(i, value);
  if (i === 2) b[0] = 10;
  return acc - value;
}));
const holes: number[] = [];
holes.length = 3;
try { holes.reduce((a,b)=>a+b); }
catch (e) { if (e instanceof TypeError) console.log(e.name, e.message); }
`);
  expect(compare(input, "sparse-reduce")).toBe(
    "1 2\n2 7\n3 4\nleft 13 7\n2 3\n0 10\nright -8\n" +
      "TypeError Reduce of empty array with no initial value\n",
  );
});

test("a guarded read cannot cross a computed callee, receiver or effectful earlier operand", () => {
  const json = join(dir, "reduce-shape.ir.json");
  const result = cli("build", fixture, "--emit=ir", "-o", json);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(json, "utf8")) as IrModule;
  const found: Array<{
    call: Extract<IrExpr, { kind: "callValue" }>;
    get: Extract<IrExpr, { kind: "arrayGet" }>;
  }> = [];
  const visitExpr = (e: IrExpr): boolean => {
    if (e.kind === "ternary" && e.then.kind === "callValue") {
      const get = e.then.args[1];
      if (get?.kind === "arrayGet") found.push({ call: e.then, get });
    }
    return everyExprChild(e, visitExpr, visitStmt);
  };
  const visitStmt = (s: IrStmt): boolean => everyStmtChild(s, visitExpr, visitStmt);
  mod.functions.forEach((fn) => fn.body.every(visitStmt));
  const sample = found[0];
  if (!sample) throw new Error("upstream fixture lost its conditional callback shape");
  const { call, get } = sample;
  const acc = call.args[0];
  if (!acc) throw new Error("reduce callback lost its accumulator");
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(true);

  call.args[0] = { kind: "call", callee: "may-mutate-array", args: [], type: acc.type, loc: acc.loc };
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(false);
  call.args[0] = acc;

  const callee = call.callee;
  call.callee = { kind: "call", callee: "may-mutate-array", args: [], type: callee.type, loc: callee.loc };
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(false);
  call.callee = callee;

  call.receiver = get.arr;
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(false);
  delete call.receiver;
  const index = get.index;
  get.index = { kind: "numLit", value: 0, type: index.type, loc: index.loc };
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(false);
  get.index = index;
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(true);
});
