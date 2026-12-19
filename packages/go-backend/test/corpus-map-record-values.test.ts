import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "map-record",
    `
type Point = { x: number; name: string };
function bump(p?: Point): void {
  if (p !== undefined) p.x += 5;
}
function score(p?: Point): number {
  return p === undefined ? -1 : p.x;
}
function scan(src: Map<string, Point>): number {
  let total = 0;
  src.forEach((value) => { total += value.x; });
  return total;
}
const origin: Point = { x: 2, name: "A" };
const table = new Map<string, Point>();
table.set("origin", origin);
bump(table.get("origin"));
console.log("aliased", origin.x, score(table.get("origin")), score(table.get("miss")));
console.log("before", scan(table), table.has("origin"));
table.set("origin", { x: 8, name: "B" });
table.set("other", { x: 1, name: "C" });
console.log("after", origin.x, scan(table), table.get("missing") === undefined);
console.log(table.delete("origin"), scan(table), table.has("origin"));
`,
    "aliased 7 7 -1\nbefore 7 true\nafter 7 9 true\ntrue 1 false\n",
  ],
  [
    "numeric-keys",
    `
type Point = { x: number };
function read(p?: Point): number { return p === undefined ? -1 : p.x; }
const a: Point = { x: 7 };
const b: Point = { x: 4 };
const map = new Map<number, Point>();
map.set(NaN, a);
map.set(-0, b);
console.log("keys", read(map.get(NaN)), read(map.get(0)), read(map.get(3)));
a.x = 11;
console.log("aliases", read(map.get(NaN)), map.size);
`,
    "keys 7 4 -1\naliases 11 2\n",
  ],
  [
    "local",
    `
type Point = { x: number };
function inspect(map: Map<string, Point>, key: string): number {
  const got = map.get(key);
  if (got === undefined) return -1;
  return got.x;
}
function conditional(map: Map<string, Point>, key: string): number {
  const got = map.get(key);
  return got !== undefined ? got.x : -1;
}
const table = new Map<string, Point>();
table.set("found", { x: 18 });
console.log(inspect(table, "found"), inspect(table, "missing"), conditional(table, "found"));
`,
    "18 -1 18\n",
  ],
])(
  "plain reference Map values preserve aliases and optional guarded reads: %s",
  (name, ts, stdout) => {
    const input = put(name + ".ts", ts);
    const output = join(dir, name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(runGo(output, input, name)).toBe(stdout);
  },
);

test.each([
  [
    "unproved-key",
    `
type Point = { x: number };
const m = new Map<boolean, Point>();
m.set(true, { x: 1 });
console.log(m.size);
`,
  ],
  [
    "unproved-nested-array",
    `
const m = new Map<string, number[][]>();
m.set("row", [[1, 2]]);
console.log(m.size);
`,
  ],
])("unsupported Map reference types leave output unchanged: %s", (name, ts) => {
  const input = put(name + ".ts", ts);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:collection key outside number and string|a Map outside scalar, plain record or scalar array values)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a local record guard only starts after its initializer completes", () => {
  const input = put(
    "map-record-local-guard.ts",
    `
type Point = { x: number };
function inspect(map: Map<string, Point>, key: string): number {
  const got = map.get(key);
  if (got === undefined) return -1;
  return got.x;
}
function conditional(map: Map<string, Point>, key: string): number {
  const got = map.get(key);
  return got !== undefined ? got.x : -1;
}
const table = new Map<string, Point>();
table.set("found", { x: 18 });
console.log(inspect(table, "found"), inspect(table, "missing"), conditional(table, "found"));
`,
  );
  const path = join(dir, "map-record-local-guard.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", path);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(path, "utf8")) as IrModule;
  const f = mod.functions.find((x) => x.name === "inspect")!;
  expect(f.body[0]?.kind).toBe("varDecl");
  expect(f.body[1]?.kind).toBe("if");
  expect(() => emitGoModule(mod)).not.toThrow();
  const bad = {
    ...mod,
    functions: mod.functions.map((x) =>
      x === f ? { ...x, body: [x.body[1]!, x.body[0]!, ...x.body.slice(2)] } : x,
    ),
  };
  expect(() => emitGoModule(bad)).toThrow(
    /optional record narrowing without a stable presence guard/,
  );
});

test("optional Map record projection evaluates each key once", () => {
  const input = put(
    "map-record-chain.ts",
    `
type Point = { x: number; name: string };
const table = new Map<string, Point>();
table.set("hit", { x: 9, name: "林" });
let calls = 0;
function key(name: string): string { calls += 1; return name; }
console.log("chain", table.get(key("hit"))?.name ?? "none", table.get(key("miss"))?.x ?? -1, calls);
`,
  );
  const output = join(dir, "map-record-chain.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "map-record-chain")).toBe("chain 林 -1 2\n");
});
