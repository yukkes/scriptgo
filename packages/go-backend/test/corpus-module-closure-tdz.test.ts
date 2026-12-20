import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

const memo = `
const cache = new Map<string, number>();
const memo = (key: string): number => {
  const hit = cache.get(key);
  if (hit !== undefined) return hit;
  const value = key.length * 10;
  cache.set(key, value);
  return value;
};
console.log(memo("abc"), memo("abc"), cache.size);
`;

test("a module const function is called only after its proved closure initializer", () => {
  const input = put("module-closure-memo.ts", memo);
  const output = join(dir, "memo.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "module-closure-memo")).toBe("30 30 1\n");
});

test("a real early module closure read leaves the existing output untouched", () => {
  const input = put(
    "module-closure-early.ts",
    `
function before(): number { return callEarly("before"); }
console.log("startup", before());
const callEarly = (name: string): number => name.length;
`,
  );
  const output = put("module-closure-early.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:TDZ global callEarly|binding accessed before initialization)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("moving a read before its initialization or duplicating a write defeats the module proof", () => {
  const input = put("module-closure-malformed.ts", memo);
  const ir = join(dir, "module-closure-malformed.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const binding = mod.globals!.find((g) => g.name === "memo")!;
  expect(binding.tdz).toBe(true);
  const ctor = mod.functions.find((f) => f.name.startsWith("%init."))!;
  const unwrap = (s: IrStmt): IrStmt =>
    s.kind === "block" && !s.labels?.length && s.body.length === 1 ? unwrap(s.body[0]!) : s;
  const i = ctor.body.findIndex((s) => {
    const child = unwrap(s);
    return child.kind === "assign" && child.localId === binding.id;
  });
  expect(i).toBeGreaterThanOrEqual(0);
  expect(ctor.body.length - 1).toBeGreaterThan(i);
  expect(() => emitGoModule(mod)).not.toThrow();
  const insert = (before: number, s: IrStmt) => ({
    ...mod,
    functions: mod.functions.map((f) =>
      f === ctor ? { ...f, body: [...f.body.slice(0, before), s, ...f.body.slice(before)] } : f,
    ),
  });
  const diagnostic = /TDZ global memo|binding accessed before initialization/;
  expect(() => emitGoModule(insert(i, ctor.body.at(-1)!))).toThrow(diagnostic);
  expect(() => emitGoModule(insert(i + 1, ctor.body[i]!))).toThrow(diagnostic);
});
