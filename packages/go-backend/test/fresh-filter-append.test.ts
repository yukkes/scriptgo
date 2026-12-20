import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import { proveFreshFilterAppends } from "../../compiler/src/backend/go/fresh-filter-append.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
function compare(stem: string, src: string) {
  const input = put(stem + ".ts", src);
  const output = join(dir, stem + ".go");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, input, stem);
}

test("filter observes current presence but snapshots length and the value before its callback", () => {
  const result = compare(
    "filter-source-mutation",
    `
function clone(xs: number[]): number[] { return [...xs]; }
const keep = (value: number, index: number, receiver: number[]): boolean => {
  console.log("visit", index, value === undefined ? -1 : value, receiver.length);
  if (index === 0) { receiver[1] = 2; receiver[7] = 33; }
  if (index === 1) { receiver[1] = 8; receiver.length = 3; receiver[4] = 11; receiver[7] = 33; }
  return index === 1 ? value === 2 : true;
};
function run(label: string, xs: number[]): void {
  const out = xs.filter(keep);
  console.log(label, 2 in xs, out.length, out.join("|"), xs.length, xs[1]);
}
const sparse: number[] = [4];
sparse[4] = 11;
run("spread", clone(sparse));
run("slice", sparse.slice());
`,
  );
  expect(result).toBe(
    "visit 0 4 5\nvisit 1 2 8\nvisit 2 -1 8\nvisit 4 11 8\nspread true 4 4|2||11 8 8\n" +
      "visit 0 4 5\nvisit 1 2 8\nvisit 4 11 8\nslice false 3 4|2|11 8 8\n",
  );
});

test("filter supports a sparse dynamic bound and does not bypass an invalid resize", () => {
  const result = compare(
    "filter-sparse-bounds",
    `
const keep = (value: number): boolean => value !== undefined && value >= 0;
function within(length: number): number {
  const xs: number[] = [];
  xs.length = length;
  if (length > 33) xs[33] = 7;
  return xs.filter(keep).length;
}
console.log("empty", within(0), "sparse", within(4096));
try { within(-1); } catch { console.log("length error"); }
`,
  );
  expect(result).toBe("empty 0 sparse 1\nlength error\n");
});

test("a checked filter stops on predicate throw without publishing the partial result", () => {
  const result = compare(
    "filter-checked-abrupt-stop",
    `
function keep(value: number, index: number, receiver: number[]): boolean {
  console.log("check", index, value);
  if (index === 0) receiver[2] = 88;
  if (index === 1) throw "stop";
  return true;
}
const source: number[] = [3, 8, 9];
let output: number[] = [99];
try {
  output = source.filter(keep);
  console.log("unexpected result", output.length);
} catch {
  console.log("caught", output.join("|"), source.join("|"));
}
`,
  );
  expect(result).toBe("check 0 3\ncheck 1 8\ncaught 99 3|8|88\n");
});

test("a typed filter's output-write proof does not admit a changed cursor or double append", () => {
  const input = put(
    "filter-append-negative.ts",
    `
const ok = (x: number): boolean => x === undefined || x > 1;
function expand(xs: number[]): number[] { return [...xs]; }
const base: number[] = [1];
base[2] = 3;
const source = expand(base);
console.log(source.filter(ok).length);
`,
  );
  const ir = join(dir, "filter-append-negative.ir.json");
  const compiled = cli("build", input, "--emit=ir", "-o", ir);
  expect([compiled.error, compiled.status, compiled.stderr]).toEqual([undefined, 0, ""]);
  const original: IrModule = JSON.parse(readFileSync(ir, "utf8"));
  expect(proveFreshFilterAppends(original).writes.size).toBe(2);
  expect(emitGoModule(original)).toContain(".SetUndefined(");
  const locate = (mod: IrModule) => {
    const fn = mod.functions.find((f) => f.name.startsWith("%arr.filter."));
    const loop = fn?.body[2];
    const has = loop?.kind === "for" ? loop.body[0] : undefined;
    const predicate = has?.kind === "if" ? has.then[1] : undefined;
    const choice = predicate?.kind === "if" ? predicate.then[0] : undefined;
    if (loop?.kind !== "for" || choice?.kind !== "if") throw new Error("filter fixture changed");
    return { loop, choice };
  };
  const wrongStep = structuredClone(original);
  const { loop } = locate(wrongStep);
  if (loop.update?.kind !== "assign" || loop.update.value.kind !== "bin")
    throw new Error("fixture lost the filter cursor");
  const old = loop.update.value.right;
  if (old.kind !== "numLit") throw new Error("fixture lost the cursor increment");
  old.value = 0;
  const twice = structuredClone(original);
  const { choice } = locate(twice);
  if (choice.then[0]?.kind !== "arraySetUndefined")
    throw new Error("fixture lost an own-undefined store");
  choice.then.push(structuredClone(choice.then[0]));
  for (const bad of [wrongStep, twice]) {
    expect(proveFreshFilterAppends(bad).writes.size).toBe(0);
    expect(() => emitGoModule(bad)).toThrow(/array mutation at a noncanonical or unchecked index/);
  }
  const foreign = { ...original, foreignElementKeys: ["*"] };
  expect(proveFreshFilterAppends(foreign).writes.size).toBe(0);
  expect(() => emitGoModule(foreign)).toThrow(/array spread outside a bounded fresh literal/);
});
