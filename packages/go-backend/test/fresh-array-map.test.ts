import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveClosedArrayCallbacks } from "../../compiler/src/backend/go/checked-array-callbacks.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import { proveFreshArrayMaps } from "../../compiler/src/backend/go/fresh-array-map.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const live = `interface Part { id: string }
function clone(xs: Part[]): Part[] { return [...xs]; }
const transform = (p: Part, i: number, receiver: Part[]): Part => {
  console.log("visit", i, p === undefined ? "-" : p.id);
  const alias = receiver;
  if (i === 0) {
    alias[1] = {id: "injected"};
    alias[8] = {id: "outside"};
  }
  if (i === 1) {
    receiver[1] = {id: "replaced"};
    alias.length = 3;
    alias[3] = {id: "renewed"};
  }
  return p;
};
function run(label: string, xs: Part[]): void {
  const mapped = xs.map(transform);
  const first = mapped[0];
  if (first !== undefined) first.id = "shared";
  const sourceFirst = xs[0];
  const second = mapped[1];
  console.log(label, mapped.length, 2 in mapped, 3 in mapped, 4 in mapped, 5 in mapped,
    second === undefined ? "-" : second.id, sourceFirst === undefined ? "-" : sourceFirst.id);
}
const seed: Part[] = [{id: "a"}];
seed[4] = {id: "e"};
seed.length = 6;
run("spread", clone(seed));
run("slice", seed.slice());
`;
const abrupt = `interface Part { id: string }
function run(label: string, source: Part[]): void {
  let output: string[] = ["old"];
  try {
    output = source.map(function(p, i, a): string {
      const v = p === undefined ? "undefined" : p.id;
      console.log(label, "visit", i, v);
      if (i === 0) a[2] = { id: "changed" };
      if (i === 1) throw "stop";
      return v;
    });
    console.log(label, "mapped", output.length, 1 in output, 2 in output);
  } catch {
    console.log(label, "caught", output.join("|"), 2 in source);
  } finally {
    console.log(label, "finally");
  }
}
const seed: Part[] = [{id: "a"}];
seed[3] = {id: "d"};
run("own-undefined", [...seed]);
run("hole", seed.slice());
run("payload", [{id: "a"}, {id: "b"}, {id: "c"}]);
`;
const sparse = `interface Part { id: string }
const label = (p: Part): string => p === undefined ? "missing" : p.id;
function run(length: number): void {
  const source: Part[] = [];
  source.length = length;
  if (length > 1000) source[1000] = {id: "middle"};
  const result = source.map(label);
  console.log("bounds", result.length, 0 in result, 1000 in result, 4095 in result);
}
run(0);
run(4096);
try { run(-1); } catch { console.log("range"); }
`;
const escaped = `interface Part { id: string }
const turn = (p: Part): string => {
  if (p === undefined) throw "stop";
  return p.id;
};
const seed: Part[] = [{id: "a"}];
seed[4] = {id: "e"};
try { [...seed].map(turn); } catch { console.log("caught"); }
`;

function irOf(stem: string, program: string): IrModule {
  const entry = put(stem + ".ts", program);
  const output = join(dir, stem + ".ir.json");
  const r = cli("build", entry, "--emit=ir", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return JSON.parse(readFileSync(output, "utf8")) as IrModule;
}
function compare(stem: string, program: string) {
  const entry = put(stem + ".ts", program);
  const output = join(dir, stem + ".go");
  const r = cli("build", entry, "--emit=go", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, entry, stem);
}

test("ordinary map retains indices, initial length, own undefined and alias-visible records", () => {
  expect(compare("map-live-index-and-ownership", live)).toBe(
    "visit 0 a\nvisit 1 injected\nvisit 2 -\nvisit 3 renewed\nspread 6 true true false false injected shared\n" +
      "visit 0 shared\nvisit 1 injected\nvisit 3 renewed\nslice 6 false true false false injected shared\n",
  );
});

test("closed map callback throws before the next iteration and does not assign a partial result", () => {
  expect(compare("map-checked-abrupt", abrupt)).toBe(
    "own-undefined visit 0 a\nown-undefined visit 1 undefined\nown-undefined caught old true\nown-undefined finally\n" +
      "hole visit 0 a\nhole visit 2 changed\nhole visit 3 d\nhole mapped 4 false true\nhole finally\n" +
      "payload visit 0 a\npayload visit 1 b\npayload caught old true\npayload finally\n",
  );
});

test("bounded sparse map keeps the unmapped tail as holes and does not bypass RangeError", () => {
  expect(compare("map-sparse-length", sparse)).toBe(
    "bounds 0 false false false\nbounds 4096 false true false\nrange\n",
  );
});

test("invalid cursor, result resize, callback alias, or union-retag premise voids the map proof", () => {
  const original = irOf("map-negative", live);
  const locate = (mod: IrModule) => {
    const helper = mod.functions.find((f) => f.name.startsWith("%arr.map."));
    const loop = helper?.body[3];
    const finish = helper?.body[4];
    const has = loop?.kind === "for" ? loop.body[0] : undefined;
    const saved = has?.kind === "if" ? has.then[0] : undefined;
    const store = has?.kind === "if" ? has.then[1] : undefined;
    if (
      !helper ||
      loop?.kind !== "for" ||
      finish?.kind !== "arraySetLength" ||
      saved?.kind !== "varDecl" ||
      saved.init?.kind !== "callValue" ||
      store?.kind !== "if" ||
      store.cond.kind !== "unionIsTag" ||
      store.then[0]?.kind !== "arraySetUndefined" ||
      store.else_?.[0]?.kind !== "arraySet" ||
      store.else_[0].value.kind !== "ternary" ||
      loop.update?.kind !== "assign" ||
      loop.update.value.kind !== "bin" ||
      loop.update.value.right.kind !== "numLit"
    )
      throw new Error("pinned optional map shape changed");
    return {
      helper,
      step: loop.update.value.right,
      finish,
      apply: saved.init,
      valueTest: store.cond,
    };
  };
  const ok = proveFreshArrayMaps(original);
  expect(ok.writes.size).toBe(2);
  expect(ok.finishes.size).toBe(1);
  expect(ok.projected.size).toBe(1);
  expect(emitGoModule(original)).toContain(".SetUndefined(");
  const wrongStep = structuredClone(original);
  locate(wrongStep).step.value = 2;
  const wrongSize = structuredClone(original);
  const resize = locate(wrongSize).finish;
  resize.length = { kind: "numLit", value: 0, type: { kind: "f64" }, loc: resize.loc };
  const alias = structuredClone(original);
  const use = locate(alias);
  use.apply.args[2] = structuredClone(use.finish.arr);
  const tag = structuredClone(original);
  locate(tag).valueTest.negated = true;
  const foreign = { ...original, foreignElementKeys: ["*"] };
  for (const bad of [wrongStep, wrongSize, alias, tag, foreign]) {
    const rejected = proveFreshArrayMaps(bad);
    expect([rejected.writes.size, rejected.finishes.size, rejected.projected.size]).toEqual([
      0, 0, 0,
    ]);
  }
  expect(() => emitGoModule(wrongStep)).toThrow(
    /array mutation at a noncanonical or unchecked index/,
  );
  const checked = irOf("map-closed-contract", abrupt);
  expect(
    proveClosedArrayCallbacks(checked, new Set(), proveFreshArrayMaps(checked).helpers).size,
  ).toBe(1);
});

test("an escaping throwing mapper is diagnosed without replacing prior output", () => {
  const entry = put("map-escaping-throw.ts", escaped);
  const output = put("map-escaping-throw.go", "previous output\n");
  const r = cli("build", entry, "--emit=go", "-o", output);
  expect(r.status).toBe(1);
  expect(r.stderr).toMatch(/SC3002.*closure of a throwing function/);
  expect(readFileSync(output, "utf8")).toBe("previous output\n");
});
