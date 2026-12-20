import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "record",
    `
type Point = { x: number; label: string };
function show(p?: Point): number {
  if (p === undefined) return 0;
  return p.x;
}
function setIfPresent(p?: Point): number {
  if (p !== undefined) {
    p.x += 7;
    return p.x;
  }
  return 0;
}
const point: Point = { x: 5, label: "い" };
console.log(show(), show(undefined), show(point));
console.log(setIfPresent(undefined), setIfPresent(point), point.x);
`,
    "0 0 5\n0 12 12\n",
  ],
  [
    "identity",
    `
type Point = { x: number };
function equal(a?: Point, b?: Point): boolean { return a === b; }
function present(p?: Point): boolean { return !!p; }
function read(p?: Point): number { return p === undefined ? -1 : p.x; }
const one: Point = { x: 4 };
const two: Point = { x: 4 };
console.log(equal(one, one), equal(one, two), equal(), equal(one));
console.log(present(one), present(), read(one), read());
`,
    "true false true false\ntrue false 4 -1\n",
  ],
])(
  "optional plain record preserves guarded reads, aliases and value identity: %s",
  (name, ts, stdout) => {
    const input = put("optional-record-" + name + ".ts", ts);
    const output = join(dir, "optional-record-" + name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(readFileSync(output, "utf8")).toMatch(/type sgUnion\d+ = \*sgRecord\d+/);
    expect(runGo(output, input, "optional-record-" + name)).toBe(stdout);
  },
);

test.each([
  [
    "captured",
    `
type Point = { x: number };
function read(p?: Point): number {
  const reset = () => { p = undefined; };
  if (p !== undefined) {
    reset();
    return p.x;
  }
  return 0;
}
console.log(read({ x: 4 }));
`,
  ],
  [
    "unguarded",
    `
type Point = { x: number };
function unsafe(p?: Point): number { return p!.x; }
console.log(unsafe());
`,
  ],
])("unsafe optional record reads are refused without replacing output: %s", (name, ts) => {
  const input = put("unproved-record-" + name + ".ts", ts);
  const output = put("unproved-record-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    name === "unguarded"
      ? /SC3002.*synthesized TypeScript error without an exception target/
      : /SC3002.*(?:captured value|error\.nodeThrow|stable presence guard)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed optional record narrowing requires the pinned presence guard", () => {
  const input = put(
    "record-guard.ts",
    `
type Point = { x: number };
function show(p?: Point): number {
  if (p === undefined) return 0;
  return p.x;
}
console.log(show(), show({x: 1}));
`,
  );
  const path = join(dir, "record-guard.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", path);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(path, "utf8")) as IrModule;
  const f = mod.functions.find((x) => x.name === "show")!;
  expect(f.body[0]?.kind).toBe("if");
  expect(f.body[1]?.kind).toBe("return");
  expect(() => emitGoModule(mod)).not.toThrow();
  const corrupt = {
    ...mod,
    functions: mod.functions.map((x) => (x === f ? { ...x, body: x.body.slice(1) } : x)),
  };
  expect(() => emitGoModule(corrupt)).toThrow(
    /optional record narrowing without a stable presence guard/,
  );
  const sharedRead = {
    ...mod,
    functions: mod.functions.map((x) => (x === f ? { ...x, body: [x.body[1]!, ...x.body] } : x)),
  };
  expect(() => emitGoModule(sharedRead)).toThrow(
    /optional record narrowing without a stable presence guard/,
  );
});
