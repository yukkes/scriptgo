import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

const global_record = `
type Point = { x: number; y: number };
const pts = new Map<string, Point>();
pts.set("origin", { x: 0, y: 0 });
pts.set("origin", { x: 9, y: 7 });
const o = pts.get("origin");
if (o !== undefined) {
  console.log(o.x, o.y);
  o.x = 100;
}
const again = pts.get("origin");
if (again !== undefined) console.log("aliased:", again.x);
const missing = pts.get("missing");
if (missing !== undefined) console.log("unexpected:", missing.x);
else console.log("missing");
`;

const global_array = `
const table = new Map<string, number[]>();
table.set("yes", [12, 5]);
const row = table.get("yes");
if (row !== undefined) {
  console.log("values", row.length, row[0] ?? -1, row[9] ?? -1);
  row[0] = 18;
}
const saved = table.get("yes");
if (saved !== undefined) console.log("saved", saved[0] ?? -1);
const missing = table.get("none");
if (missing !== undefined) console.log("unexpected", missing.length);
else console.log("missing");
`;

const mutable_global = `
type Point = { x: number };
const pts = new Map<string, Point>();
pts.set("origin", { x: 5 });
let o = pts.get("origin");
function invalidate(): void { o = undefined; }
if (o !== undefined) {
  invalidate();
  console.log(o.x);
}
`;

const unguarded_global = `
type Point = { x: number };
const pts = new Map<string, Point>();
const o = pts.get("missing");
console.log((o as Point).x);
`;

test.each([
  ["record", global_record, "9 7\naliased: 100\nmissing\n"],
  ["array", global_array, "values 2 12 -1\nsaved 18\nmissing\n"],
])("an initialized module const can guard optional native references: %s", (name, ts, stdout) => {
  const input = put("global-optional-" + name + ".ts", ts);
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, name)).toBe(stdout);
});

test.each([
  ["mutable", mutable_global],
  ["unguarded", unguarded_global],
])("an unproved global optional reference preserves previous output: %s", (name, ts) => {
  const input = put("global-optional-unproved-" + name + ".ts", ts);
  const output = put("global-optional-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    name === "unguarded"
      ? /SC3002.*synthesized TypeScript error without an exception target/
      : /SC3002.*(?:without a stable presence guard|error\.nodeThrow|exception that can escape)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("global optional reference: another write or an unguarded occurrence removes the proof", () => {
  const input = put("global-malformed.ir.ts", global_record);
  const ir = join(dir, "global-malformed.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const binding = mod.globals!.find((g) => g.name === "o")!;
  const init = mod.functions.find((f) => f.name.startsWith("%init."))!;
  const i = init.body.findIndex((s) => s.kind === "assign" && s.localId === binding.id);
  expect(i).toBeGreaterThanOrEqual(0);
  const guard = init.body[i + 1]!;
  expect(guard.kind).toBe("if");
  if (guard.kind !== "if") throw new Error("expected an exact frontend guard");
  expect(() => emitGoModule(mod)).not.toThrow();
  const extra = (node: (typeof init.body)[number]) => ({
    ...mod,
    functions: mod.functions.map((f) =>
      f === init ? { ...f, body: [...f.body.slice(0, i + 1), node, ...f.body.slice(i + 1)] } : f,
    ),
  });
  expect(() => emitGoModule(extra(init.body[i]!))).toThrow(
    /exception that can escape|without a stable presence guard|error\.nodeThrow/,
  );
  expect(() => emitGoModule(extra(guard.then[0]!))).toThrow(
    /synthesized TypeScript error without an exception target/,
  );
});
