import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { noOwnUndefinedArrays } from "../../compiler/src/backend/go/native-array-map.js";
import { nativeArraySorts } from "../../compiler/src/backend/go/native-array-sort.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  ["5362-array-sort-comparator-throws", 24, "SortNativeChecked"],
  ["5460-locale-compare-contractions", 2, "MapArrayPresentChecked"],
] as const)(
  "unchanged upstream %s exercises shared checked array callback semantics",
  (stem, rows, helper) => {
    const input = join(root, "tests/corpus", stem + ".ts");
    const output = join(dir, stem + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(readFileSync(output, "utf8")).toContain(helper);
    expect(runGo(output, input, stem).trimEnd().split("\n")).toHaveLength(rows);
  },
);

test("typed casts do not detach Error subtype, and numeric increment keeps old negative zero", () => {
  const input = put(
    "numeric-and-error.ts",
    `
function subtype(n: number): number {
  if (n === 0) throw new RangeError("range");
  let x = -0;
  console.log(x++, x, --x);
  return x;
}
console.log(subtype(1));
try { subtype(0); }
catch (e) {
  if (e instanceof RangeError) { console.log(e.name, e.message); }
}
`,
  );
  const output = join(dir, "numeric-and-error.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "numeric-and-error")).toBe("-0 1 0\n0\nRangeError range\n");
});

test("own undefined refutes the native shortcut even for same-representation array slots", () => {
  const input = join(root, "tests/corpus", "5460-locale-compare-contractions.ts");
  const ir = join(dir, "native-map-proof.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const helper = mod.functions.find(
    (fn) =>
      fn.params[0]?.type.kind === "array" &&
      fn.params[0].type.elem.kind === "string" &&
      fn.name.startsWith("%arr.map."),
  );
  const slot = helper?.body[2];
  if (slot?.kind !== "arraySetLength") throw new Error("missing pinned map helper IR");
  // A non-mutating reservation is not the same as adding own undefined.
  helper!.body[2] = {
    kind: "arraySetUndefined",
    arr: slot.arr,
    index: { kind: "numLit", value: 0, type: { kind: "f64" }, loc: slot.loc },
    loc: slot.loc,
  };
  expect(() => emitGoModule(mod)).toThrow(/throwing function|array read/);
});

test("own-undefined through an optional record array refutes the identical Go storage", () => {
  const input = join(root, "tests/corpus", "5460-locale-compare-contractions.ts");
  const ir = join(dir, "native-map-optional-alias.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const source = mod.functions.find(
    (f) =>
      f.name.startsWith("%arr.map.") &&
      f.params[0]?.type.kind === "array" &&
      f.params[0].type.elem.kind === "record",
  );
  const concrete = source?.params[0]?.type;
  if (concrete?.kind !== "array") throw new Error("record array map fixture lost its input");
  const marker = "u_test_reference_alias";
  expect(noOwnUndefinedArrays(mod, nativeArraySorts(mod))(concrete)).toBe(true);
  (mod.unions ??= []).push({ id: marker, arms: [concrete.elem, { kind: "undefinedT" }] });
  // Retain the original helper exactly. This independent store has an
  // IR optional view, but its Go array uses the same element type.
  const entry = mod.functions.find((f) => f.name === mod.entry)!;
  entry.body.push({
    kind: "arraySetUndefined",
    arr: {
      kind: "varRef",
      localId: "testOptionalAlias",
      loc: entry.loc,
      type: { kind: "array", elem: { kind: "union", unionId: marker } },
    },
    index: { kind: "numLit", value: 0, loc: entry.loc, type: { kind: "f64" } },
    loc: entry.loc,
  });
  expect(noOwnUndefinedArrays(mod, nativeArraySorts(mod))(concrete)).toBe(false);
  expect(
    noOwnUndefinedArrays(
      mod,
      nativeArraySorts(mod),
    )({
      kind: "array",
      elem: { kind: "string" },
    }),
  ).toBe(true);
});
