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

test("upstream Map snapshot, spreads, seeds and reducer match Node", () => {
  const out = compare(join(root, "tests/corpus/537-map-iter-drains.ts"), "537");
  expect(out).toContain("start|b|c|a|end\n");
  expect(out).toContain("count: 5\n");
});

test("mixed spreads snapshot each map in source order and keep value references", () => {
  const ts = put(
    "map-spread-order.ts",
    `
const m = new Map<string, number[]>();
const row = [7];
m.set("before", row);
function between(): string {
  m.delete("before");
  m.set("after", row);
  return "separator";
}
const keys = [...m.keys(), between(), ...m.keys()];
console.log(keys.join("|"));
const values = [...m.values()];
for (const shared of values) shared.push(9);
console.log(row.join("|"));
`,
  );
  expect(compare(ts, "map-spread-order")).toBe("before|separator|after\n7|9\n");
});

test("ordinary sparse arrays use their own spread contract, not the Map dense lane", () => {
  const input = put(
    "ordinary-not-map-spread.ts",
    `
function copy(xs: number[]): number[] { return [...xs]; }
const sparse = [7];
sparse[3] = 9;
const result = copy(sparse);
console.log(result.length, 1 in sparse, 1 in result, result.join("|"));
`,
  );
  expect(compare(input, "ordinary-not-map-spread")).toBe("4 false true 7|||9\n");
  const generated = readFileSync(join(dir, "ordinary-not-map-spread.go"), "utf8");
  expect(generated).toContain(".AppendOrdinarySpread(");
  expect(generated).not.toContain(".AppendDenseSpread(");
});

test("a lookalike drain with the live-entry filter removed is not a dense spread proof", () => {
  const input = put(
    "bad-map-drain.ts",
    `
const m = new Map<string, number>();
m.set("old", 1);
m.delete("old");
console.log([...m.keys()].length);
`,
  );
  const path = join(dir, "bad-map-drain.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", path);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(path, "utf8")) as IrModule;
  const helper = mod.functions.find((f) => f.name.startsWith("%map.keys."));
  const loop = helper?.body[1];
  const branch = loop?.kind === "for" ? loop.body[0] : undefined;
  if (branch?.kind !== "if") throw new Error("fixture lost the checked Map cursor");
  branch.cond = { kind: "boolLit", type: { kind: "bool" }, value: true, loc: branch.loc };
  expect(() => emitGoModule(mod)).toThrow(/array spread outside a bounded fresh literal/);
});
