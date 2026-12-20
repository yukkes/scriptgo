import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import { proveInlineArrayMapWrites } from "../../compiler/src/backend/go/inline-array-map-writes.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const ordinary = `interface Part { id: string }
function inspect(label: string, a: Part[]): void {
  const names = a.map((p) => p === undefined ? "-" : p.id);
  console.log(label, names.length, 0 in names, 1 in names, 2 in names, 3 in names, 4 in names, names.join("|"));
}
const source: Part[] = [];
source[1] = {id: "b"};
source[3] = {id: "d"};
source.length = 5;
inspect("spread", [...source]);
inspect("slice", source.slice());
`;
const fused = `interface Part { id: string }
function inspect(label: string, a: Part[]): void {
  const names = a.map((p) => p === undefined ? "-" : p.id).map((s) => s === "-" ? "_" : s);
  console.log(label, names.length, 0 in names, 1 in names, 2 in names, 3 in names, 4 in names, names.join("|"));
}
const source: Part[] = [];
source[1] = {id: "b"};
source[3] = {id: "d"};
source.length = 5;
inspect("spread", [...source]);
inspect("slice", source.slice());
`;
const ownership = `interface Part { id: string }
function inspect(label: string, a: Part[]): void {
  const copy=a.map((p)=>p);
  const zero=copy[0];
  const one=copy[1];
  console.log(label, copy.length, 0 in copy, 1 in copy, 2 in copy,
    zero === undefined ? "-" : zero.id, one === undefined ? "-" : one.id);
  if (one !== undefined) one.id = "alias";
  const original = a[1];
  console.log("same", original === undefined ? "-" : original.id);
}
const source: Part[] = [];
source[1] = {id:"b"};
source.length=3;
inspect("spread",[...source]);
inspect("slice", source.slice());
`;
const flat = `interface Part { id: string }
function inspect(label: string, a: Part[]): void {
  const names = a.flatMap((p) => p === undefined ? ["-", "-"] : [p.id]);
  console.log(label, names.length, 0 in names, 1 in names, 2 in names, 3 in names, 4 in names, names.join("|"));
}
const source: Part[] = [];
source[1] = {id: "b"};
source[3] = {id: "d"};
source.length = 5;
inspect("spread", [...source]);
inspect("slice", source.slice());
`;

function irOf(stem: string, program: string): IrModule {
  const entry = put(stem + ".ts", program);
  const path = join(dir, stem + ".ir");
  const r = cli("build", entry, "--emit=ir", "-o", path);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return JSON.parse(readFileSync(path, "utf8")) as IrModule;
}
function compare(stem: string, program: string) {
  const entry = put(stem + ".ts", program);
  const output = join(dir, stem + ".go");
  const r = cli("build", entry, "--emit=go", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, entry, stem);
}

test("the actual two-arm inline map writes the old cursor into a fresh result and keeps trailing holes", () => {
  expect(compare("inline-indexed-map", ordinary)).toBe(
    "spread 5 true true true true true -|b|-|d|-\nslice 5 false true false true false |b||d|\n",
  );
  const ir = irOf("inline-indexed-map-witness", ordinary);
  expect(ir.functions.some((f) => f.name.startsWith("%arr.loop."))).toBe(true);
  const proof = proveInlineArrayMapWrites(ir);
  expect([proof.writes.size, proof.finishes.size]).toEqual([2, 1]);
});

test("a truly fused pair of maps keeps the same cursor and exposes neither intermediate result nor holes", () => {
  expect(compare("inline-fused-indexed-map", fused)).toBe(
    "spread 5 true true true true true _|b|_|d|_\nslice 5 false true false true false |b||d|\n",
  );
  const ir = irOf("inline-fused-indexed-map-witness", fused);
  expect(ir.functions.some((f) => f.name.startsWith("%arr.fused."))).toBe(true);
  expect(proveInlineArrayMapWrites(ir).finishes.size).toBe(1);
});

test("the pre-existing ordinary map path keeps a returned own undefined and shared records", () => {
  expect(compare("map-result-own-undefined-control", ownership)).toBe(
    "spread 3 true true true - b\nsame alias\nslice 3 false true false - alias\nsame alias\n",
  );
});

test("unproved output counters, aliases and extents are fenced; output proof never licenses a raw input read", () => {
  const ir = irOf("inline-indexed-map-mutants", ordinary);
  const locate = (mod: IrModule) => {
    const f = mod.functions.find((fn) => fn.name.startsWith("%arr.loop."));
    const loop = f?.body[3];
    const size = f?.body[4];
    const has = loop?.kind === "for" ? loop.body[0] : undefined;
    const state = has?.kind === "if" ? has.then[0] : undefined;
    const first = state?.kind === "if" ? state.then.at(-1) : undefined;
    if (
      loop?.kind !== "for" ||
      loop.update?.kind !== "assign" ||
      size?.kind !== "arraySetLength" ||
      size.length.kind !== "ternary" ||
      size.length.then.kind !== "bin" ||
      size.length.then.right.kind !== "numLit" ||
      has?.kind !== "if" ||
      state?.kind !== "if" ||
      first?.kind !== "arraySet"
    )
      throw new Error("pinned inline map proof shape changed");
    return {
      loop,
      update: loop.update,
      size,
      spanOffset: size.length.then.right,
      has,
      state,
      first,
    };
  };
  const wrongIndex = structuredClone(ir);
  const store = locate(wrongIndex).first;
  store.index = { kind: "numLit", value: -1, type: { kind: "f64" }, loc: store.loc };
  const wrongLength = structuredClone(ir);
  locate(wrongLength).spanOffset.value = 1;
  const changed = structuredClone(ir);
  const bound = locate(changed);
  bound.state.then.unshift(structuredClone(bound.update));
  const exposed = structuredClone(ir);
  const alias = locate(exposed);
  alias.state.then.unshift({
    kind: "exprStmt",
    expr: structuredClone(alias.first.arr),
    loc: alias.first.loc,
  });
  const repeated = structuredClone(ir);
  const double = locate(repeated);
  double.state.then.unshift(double.first);
  for (const bad of [
    wrongIndex,
    wrongLength,
    changed,
    exposed,
    repeated,
    { ...ir, foreignElementKeys: ["*"] },
  ]) {
    const result = proveInlineArrayMapWrites(bad);
    expect([result.writes.size, result.finishes.size]).toEqual([0, 0]);
  }
  expect(() => emitGoModule(wrongIndex)).toThrow(
    /array mutation at a noncanonical or unchecked index/,
  );
  const raw = structuredClone(ir);
  const premise = locate(raw);
  premise.state.cond = structuredClone(premise.has.cond);
  expect(proveInlineArrayMapWrites(raw).writes.size).toBe(2);
  expect(() => emitGoModule(raw)).toThrow(/array read without a state-1 or dense cursor proof/);
});

test("a different flatMap builder is still refused without replacing an existing Go output", () => {
  const input = put("inline-map-flat-negative.ts", flat);
  const output = put("inline-map-flat-negative.go", "existing output\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).toBe(1);
  expect(result.stderr).toMatch(/SC3002.*array mutation at a noncanonical or unchecked index/);
  expect(readFileSync(output, "utf8")).toBe("existing output\n");
});
