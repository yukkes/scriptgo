import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveImmediateArrayStateReads } from "../../compiler/src/backend/go/array-state-reads.js";
import { proveClosedReduceCallbacks } from "../../compiler/src/backend/go/checked-reduce-callbacks.js";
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
  const input = put(
    "sparse-reduce.ts",
    `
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
`,
  );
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

  call.args[0] = {
    kind: "call",
    callee: "may-mutate-array",
    args: [],
    type: acc.type,
    loc: acc.loc,
  };
  expect(proveImmediateArrayStateReads(mod).has(get)).toBe(false);
  call.args[0] = acc;

  const callee = call.callee;
  call.callee = {
    kind: "call",
    callee: "may-mutate-array",
    args: [],
    type: callee.type,
    loc: callee.loc,
  };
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

const checkedInline = `
function seed(): number { console.log("seed"); return 0; }
function left(): void {
  const items = [1, 2, 3];
  let visits = 0;
  try {
    console.log("not logged", items.reduce((a, value, i, live) => {
      visits++;
      console.log("left", i, value);
      if (value === 2) throw new TypeError("left callback");
      live[2] = 9;
      return a + value;
    }, seed()));
  } catch (error) {
    if (error instanceof TypeError) console.log(error.name, error.message);
  } finally {
    console.log("finally left", visits);
  }
}
left();
let rightVisits = 0;
try {
  [1, 2, 3, 4].reduceRight((a, value, i) => {
    rightVisits++;
    console.log("right", i, value);
    if (value === 2) throw 9;
    return a + value;
  });
  console.log("unreachable right");
} catch {
  console.log("caught right");
} finally {
  console.log("finally right", rightVisits);
}
const empty: number[] = [];
try {
  empty.reduce((a, x) => {
    console.log("unreachable empty callback");
    if (x > 0) throw 1;
    return a + x;
  });
} catch (error) {
  if (error instanceof TypeError) console.log(error.name, error.message);
}
`;

test("checked reducers propagate a direct closure throw and preserve both cursor directions", () => {
  const input = put("checked-inline-reduce.ts", checkedInline);
  expect(compare(input, "checked-inline-reduce")).toBe(
    "seed\nleft 0 1\nleft 1 2\nTypeError left callback\nfinally left 2\n" +
      "right 2 3\nright 1 2\ncaught right\nfinally right 2\n" +
      "TypeError Reduce of empty array with no initial value\n",
  );
});

test("an indirect throwing reducer stays unsupported and leaves existing output intact", () => {
  const input = put(
    "indirect-checked-reduce.ts",
    `
function reducer(acc: number, value: number): number {
  if (value === 2) throw new TypeError("callback!");
  return acc + value;
}
try { [1, 2, 3].reduceRight(reducer, 0); } catch { console.log("caught"); }
`,
  );
  const output = put("indirect-checked-reduce.go", "preserve this output");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.error).toBeUndefined();
  expect(result.status).toBe(1);
  expect(result.stderr).toContain("SC3002");
  expect(result.stderr).toContain("closure of a throwing function");
  expect(readFileSync(output, "utf8")).toBe("preserve this output");
});

test("the checked ABI proof rejects nonclosure inputs, writes, and helper values", () => {
  const program = put("checked-inline-shape.ts", checkedInline);
  const json = join(dir, "checked-reduce-shape.ir.json");
  const result = cli("build", program, "--emit=ir", "-o", json);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(json, "utf8")) as IrModule;
  const plan = [...proveClosedReduceCallbacks(mod).values()].find((p) => p.slots.length === 2);
  if (!plan) throw new Error("the typed split reducer was not admitted");
  const call = [...plan.callers.keys()][0];
  const slot = plan.slots[0];
  if (!call || !slot) throw new Error("the reducer lost its direct closure");
  const closure = call.args[slot.index];
  const loop = plan.helper.body.at(-2);
  const entry = mod.functions.find((f) => f.name === mod.entry);
  if (closure?.kind !== "closure" || loop?.kind !== "for" || !entry)
    throw new Error("the reducer IR shape changed");

  call.args[slot.index] = {
    kind: "varRef",
    localId: "escaping-value",
    type: closure.type,
    loc: closure.loc,
  };
  expect(proveClosedReduceCallbacks(mod).has(plan.helper.name)).toBe(false);
  call.args[slot.index] = closure;

  loop.body.unshift({ kind: "assign", localId: slot.id, value: closure, loc: closure.loc });
  expect(proveClosedReduceCallbacks(mod).has(plan.helper.name)).toBe(false);
  loop.body.shift();

  entry.body.push({
    kind: "exprStmt",
    expr: { ...closure, fnName: plan.helper.name },
    loc: closure.loc,
  });
  expect(proveClosedReduceCallbacks(mod).has(plan.helper.name)).toBe(false);
  entry.body.pop();
  expect(proveClosedReduceCallbacks(mod).has(plan.helper.name)).toBe(true);
});
