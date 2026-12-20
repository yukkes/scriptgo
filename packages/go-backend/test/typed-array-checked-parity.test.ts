import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveClosedArrayCallbacks } from "../../compiler/src/backend/go/checked-array-callbacks.js";
import { goTagFlow } from "../../compiler/src/backend/go/go-tag-flow.js";
import { guardedUnionRetags } from "../../compiler/src/backend/go/guarded-union-retag.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();
const corpus = join(root, "tests/corpus", "7184-reduce-runtime-accumulator.ts");

function compare(input: string, stem: string): string {
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, input, stem);
}

test("the unchanged 7184 reducer keeps missing initial values and runtime accumulator types", () => {
  expect(compare(corpus, "reduce-runtime-accumulator")).toBe(
    "undefined undefined\nnumber NaN\nstring fallback\nundefined!\nundefined!\nundefinedba\n",
  );
});

test("a scalar partial retag only uses the immediate proved tag and preserves the rejecting helper", () => {
  const out = join(dir, "retag-shape.ir.json");
  const result = cli("build", corpus, "--emit=ir", "-o", out);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(out, "utf8")) as IrModule;
  const helper = mod.functions.find((f) => {
    const arm = f.body[0];
    return (
      f.name.startsWith("%union.retag.") &&
      arm?.kind === "if" &&
      arm.then[0]?.kind === "return" &&
      arm.then[0].value?.kind === "unionRetype"
    );
  });
  const then = helper?.body[0];
  const rejected = helper?.body[1];
  const arm = then?.kind === "if" ? then.then[0] : undefined;
  const retag = arm?.kind === "return" ? arm.value : undefined;
  if (
    !helper ||
    then?.kind !== "if" ||
    then.cond.kind !== "unionIsTag" ||
    retag?.kind !== "unionRetype" ||
    retag.value.kind !== "varRef" ||
    rejected?.kind !== "if" ||
    rejected.then[0]?.kind !== "throw"
  )
    throw new Error("fixture no longer has a guarded partial retag with a throwing arm");
  const proof = guardedUnionRetags(mod);
  expect(proof.proven.get(retag)).toMatchObject({
    kind: "unionWrap",
    value: { kind: "unionNarrow", tag: then.cond.tag },
  });
  expect(proof.skipped.has(helper.name)).toBe(false);

  then.cond.negated = true;
  expect(guardedUnionRetags(mod).proven.has(retag)).toBe(false);
  then.cond.negated = false;

  const read = retag.value.localId;
  retag.value.localId = "different.0";
  expect(guardedUnionRetags(mod).proven.has(retag)).toBe(false);
  retag.value.localId = read;

  then.then.unshift({
    kind: "exprStmt",
    expr: { kind: "numLit", value: 3, type: { kind: "f64" }, loc: retag.loc },
    loc: retag.loc,
  });
  expect(guardedUnionRetags(mod).proven.has(retag)).toBe(false);
  then.then.shift();
  expect(guardedUnionRetags(mod).proven.has(retag)).toBe(true);
});

test("find and findLast still visit holes and stop immediately on a checked callback throw", () => {
  const input = put(
    "checked-find.ts",
    `
const forward: number[] = [3];
forward.length = 4;
forward[3] = 6;
try {
  console.log("unreached forward", forward.find((value, i) => {
    console.log("left", i, value === undefined ? "hole" : "value");
    if (i === 1) throw new TypeError("left finder");
    return false;
  }));
} catch (error) {
  if (error instanceof TypeError) console.log(error.name, error.message);
} finally {
  console.log("left finally");
}
try {
  const reverse: number[] = [3];
  reverse.length = 4;
  reverse[3] = 6;
  reverse.findLast((value, i) => {
    console.log("right", i, value === undefined ? "hole" : "value");
    if (i === 2) throw 7;
    return false;
  });
  console.log("unreached reverse");
} catch {
  console.log("caught right");
} finally {
  console.log("right finally");
}
`,
  );
  expect(compare(input, "checked-find")).toBe(
    "left 0 value\nleft 1 hole\nTypeError left finder\nleft finally\n" +
      "right 3 value\nright 2 hole\ncaught right\nright finally\n",
  );
});

test("an indirect throwing finder remains a non-clobbering refusal", () => {
  const input = put(
    "indirect-checked-find.ts",
    `
function needle(value: number): boolean {
  if (value === 2) throw new TypeError("needle!");
  return false;
}
function choose(flag: boolean): (value: number) => boolean {
  return flag ? needle : (value) => value === 3;
}
function invoke(flag: boolean): void {
  try { [1, 2, 3].findLast(choose(flag)); } catch { console.log("caught"); }
}
invoke(true);
`,
  );
  const output = put("indirect-checked-find.go", "preserve this file");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.error).toBeUndefined();
  expect(result.status).toBe(1);
  expect(result.stderr).toContain("SC3002");
  expect(readFileSync(output, "utf8")).toBe("preserve this file");

  const ir = join(dir, "indirect-find.ir.json");
  expect(cli("build", input, "--emit=ir", "-o", ir).status).toBe(0);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const helper = mod.functions.find(({ name }) => name.startsWith("%arr.findLast."));
  if (!helper) throw new Error("fixture lost its indirect findLast helper");
  expect(proveClosedArrayCallbacks(mod).has(helper.name)).toBe(false);
});

test("a stored predicate keeps its ordinary closure ABI when short-circuiting proves its field read", () => {
  const input = put(
    "stored-checked-predicate.ts",
    `
type Part = { n: number };
const heavy = (value: Part | undefined): boolean => value !== undefined && value.n > 2;
const light = (value: Part | undefined): boolean => value === undefined || value.n < 3;
console.log(heavy(undefined), heavy({ n: 2 }), heavy({ n: 5 }));
console.log(light(undefined), light({ n: 2 }), light({ n: 5 }));
`,
  );
  expect(compare(input, "stored-checked-predicate")).toBe("false false true\ntrue true false\n");
});

test("the 9173 stable logical guard rejects a reversed guard, a distinct binding, or a mutation", () => {
  const fixture = join(root, "tests/corpus/9173-holed-array-fused-callbacks.ts");
  const out = join(dir, "stored-predicate-shape.ir.json");
  const result = cli("build", fixture, "--emit=ir", "-o", out);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(out, "utf8")) as IrModule;
  const fn = mod.functions.find((owner) => owner.sourceName === "heavy");
  const statement = fn?.body[0];
  const logical = statement?.kind === "return" ? statement.value : undefined;
  if (
    logical?.kind !== "logical" ||
    logical.left.kind !== "unionIsTag" ||
    logical.right.kind !== "bin" ||
    logical.right.left.kind !== "recordGet" ||
    logical.right.left.obj.kind !== "ternary" ||
    logical.right.left.obj.cond.kind !== "unionIsTag" ||
    logical.right.left.obj.cond.value.kind !== "varRef"
  )
    throw new Error("fixture no longer contains an optional record read in a guarded predicate");
  const guard = logical.left;
  const read = logical.right.left.obj;
  const check = read.cond;
  if (check.kind !== "unionIsTag" || check.value.kind !== "varRef")
    throw new Error("fixture lost its inner tag check");
  expect(goTagFlow(mod, new Map()).selected.get(read)?.kind).toBe("unionNarrow");

  guard.negated = false;
  expect(goTagFlow(mod, new Map()).selected.has(read)).toBe(false);
  guard.negated = true;

  const originalBinding = check.value.localId;
  check.value.localId = "different.0";
  expect(goTagFlow(mod, new Map()).selected.has(read)).toBe(false);
  check.value.localId = originalBinding;

  const before = logical.right;
  logical.right = {
    kind: "seqExpr",
    stmts: [{ kind: "assign", localId: originalBinding, value: guard.value, loc: read.loc }],
    result: before,
    type: before.type,
    loc: before.loc,
  };
  expect(goTagFlow(mod, new Map()).selected.has(read)).toBe(false);
});
