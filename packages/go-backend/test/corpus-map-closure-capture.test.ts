import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test("a capture of an initialized unmodified Map binding retains its map identity", () => {
  const input = put(
    "map-closure-capture.ts",
    `
function invert(src: Map<string, number>): Map<number, string> {
  const out = new Map<number, string>();
  src.forEach((v, k) => { out.set(v, k); });
  return out;
}
const input = new Map<string, number>();
input.set("old", 6);
input.set("new", 6);
input.set("other", 8);
const output = invert(input);
console.log("inverse", output.get(6) ?? "missing", output.get(8) ?? "missing", output.size);
`,
  );
  const output = join(dir, "map-closure-capture.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "map-closure-capture")).toBe("inverse new other 2\n");
});

test.each([
  [
    "reassign",
    `
function invert(src: Map<string, number>): Map<number, string> {
  let out = new Map<number, string>();
  src.forEach((v, k) => { out.set(v, k); });
  out = new Map<number, string>(); return out;
}
const input = new Map<string, number>();
input.set("old", 6);
input.set("new", 6);
input.set("other", 8);
const output = invert(input);
console.log("inverse", output.get(6) ?? "missing", output.get(8) ?? "missing", output.size);
`,
  ],
  [
    "early-closure",
    `
function readTooEarly(): number {
  const read = () => out.size;
  const first = read();
  const out = new Map<string, number>();
  return first + out.size;
}
console.log(readTooEarly());
`,
  ],
])("unproved map-closure-capture leaves the previous output untouched: %s", (name, ts) => {
  const input = put("map-closure-capture-unproved-" + name + ".ts", ts);
  const output = put("map-closure-capture-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:captured value of type map|TDZ binding|binding accessed before initialization)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("moving closure creation before its boxed Map initialization is refused", () => {
  const input = put(
    "guard-adversarial.ts",
    `
function invert(src: Map<string, number>): Map<number, string> {
  const out = new Map<number, string>();
  src.forEach((v, k) => { out.set(v, k); });
  return out;
}
const input = new Map<string, number>();
input.set("old", 6);
input.set("new", 6);
input.set("other", 8);
const output = invert(input);
console.log("inverse", output.get(6) ?? "missing", output.get(8) ?? "missing", output.size);
`,
  );
  const ir = join(dir, "guard-adversarial.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  expect(() => emitGoModule(mod)).not.toThrow();
  const invert = mod.functions.find((f) => f.name === "invert")!;
  expect(invert.body[0]?.kind).toBe("varDecl");
  expect(invert.body[1]?.kind).toBe("exprStmt");
  const bad = {
    ...mod,
    functions: mod.functions.map((f) =>
      f === invert ? { ...f, body: [f.body[1]!, f.body[0]!, ...f.body.slice(2)] } : f,
    ),
  };
  expect(() => emitGoModule(bad)).toThrow(/captured value of type map/);
});
