import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import { proveFreshArrayMaps } from "../../compiler/src/backend/go/fresh-array-map.js";
import { proveMapFunctionAdapters } from "../../compiler/src/backend/go/map-function-adapter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const identity = `interface Part { n: number }
function mapAll<T, U>(source: T[], mapper: (item: T) => U): U[] {
  return source.map(mapper);
}
function source(): Part[] {
  console.log("source");
  const sparse: Part[] = [{n: 2}];
  sparse[2] = {n: 5};
  sparse.length = 4;
  return sparse;
}
function run(): void {
  let value = 1;
  const result = mapAll(source(), (p) => {
    value += p.n;
    console.log("next", value);
    return value;
  });
  console.log("end", value, result.length, 0 in result, 1 in result, 2 in result, 3 in result, result.join("|"));
}
run();
`;
const projection = `interface Part { n: number }
function mapAll<T, U>(source: T[], mapper: (item: T) => U): U[] {
  return source.map(mapper);
}
function run(label: string, xs: Part[]): void {
  let output: number[] = [99];
  try {
    output = mapAll(xs, (p) => {
      const n = p.n;
      console.log(label, "seen", n);
      return n;
    });
    console.log(label, "mapped", output.length, 1 in output, output.join("|"));
  } catch (err) {
    console.log(label, "caught", err instanceof TypeError, output.join("|"));
  } finally {
    console.log(label, "finally");
  }
}
const seed: Part[] = [{n: 3}];
seed[3] = {n: 7};
run("own", [...seed]);
run("hole", seed.slice());
`;
const open = `interface Part { n: number }
function mapAll<T, U>(source: T[], mapper: (item: T) => U): U[] {
  return source.map(mapper);
}
const seed: Part[] = [{n: 8}];
seed[2] = {n: 9};
const callback = (item: Part): number => item.n;
console.log(mapAll(seed, callback).length);
`;
const throwing = `interface Part { n: number }
function mapAll<T, U>(source: T[], mapper: (item: T) => U): U[] {
  return source.map(mapper);
}
const seed: Part[] = [{n: 8}];
seed[2] = {n: 9};
try {
  console.log(mapAll(seed, (p) => {
    if (p.n === 8) throw "own callback";
    return p.n;
  }).length);
} catch {
  console.log("caught");
}
`;
function irOf(stem: string, program: string): IrModule {
  const entry = put(stem + ".ts", program);
  const output = join(dir, stem + ".ir.json");
  const result = cli("build", entry, "--emit=ir", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return JSON.parse(readFileSync(output, "utf8")) as IrModule;
}
function compare(stem: string, program: string) {
  const entry = put(stem + ".ts", program);
  const output = join(dir, stem + ".go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.MapArrayTypedProjection(");
  return runGo(output, entry, stem);
}

test("a one-use optional mapper view calls the original closure, preserving its captured cell", () => {
  expect(compare("map-adapter-original-closure", identity)).toBe(
    "source\nnext 3\nnext 8\nend 8 4 true false true false 3||8|\n",
  );
});

test("a one-use optional mapper view skips holes but throws the original projection's TypeError", () => {
  expect(compare("map-adapter-projection-abrupt", projection)).toBe(
    "own seen 3\nown caught true 99\nown finally\nhole seen 3\nhole seen 7\nhole mapped 4 false 3|||7\nhole finally\n",
  );
});

test("observing this or identity, rebinding the callback, and changing the optional tag invalidate the adapter witness", () => {
  const original = irOf("map-adapter-proofs", identity);
  const proof = (mod: IrModule) => proveMapFunctionAdapters(mod, proveFreshArrayMaps(mod).helpers);
  const locate = (mod: IrModule) => {
    const owner = mod.functions.find((f) => f.name.startsWith("mapAll%"));
    const map = owner?.body[0]?.kind === "return" ? owner.body[0].value : undefined;
    const bridge = map?.kind === "call" ? map.args[1] : undefined;
    const ctor =
      bridge?.kind === "call" ? mod.functions.find((f) => f.name === bridge.callee) : undefined;
    const impl = ctor ? mod.functions.find((f) => f.name === ctor.name + ".impl") : undefined;
    const apply = impl?.body[0]?.kind === "return" ? impl.body[0].value : undefined;
    const arg = apply?.kind === "callValue" ? apply.args[0] : undefined;
    if (
      !owner ||
      map?.kind !== "call" ||
      bridge?.kind !== "call" ||
      !ctor ||
      !impl ||
      arg?.kind !== "ternary" ||
      arg.cond.kind !== "unionIsTag"
    )
      throw new Error("pinned map function adapter shape changed");
    return { owner, map, bridge, ctor, impl, tag: arg.cond };
  };

  const plan = proof(original);
  expect(plan.sites.size).toBe(1);
  expect(plan.skipped.size).toBe(2);
  expect(emitGoModule(original)).toContain("core.MapArrayTypedProjection(");
  const usesThis = structuredClone(original);
  const targetName = [...proof(usesThis).sites.values()][0]!.targets[0];
  const target = usesThis.functions.find((f) => f.name === targetName)!;
  target.body.unshift({
    kind: "exprStmt",
    expr: { kind: "libCall", fn: "dyn.this", args: [], type: { kind: "dyn" }, loc: target.loc },
    loc: target.loc,
  });
  const exposed = structuredClone(original);
  const g = locate(exposed);
  exposed.functions.push({
    ...g.ctor,
    name: "%test.escape.fn.view",
    body: [
      {
        kind: "return",
        value: {
          ...g.bridge,
          args: [
            {
              kind: "varRef",
              localId: g.ctor.params[0]!.localId,
              type: g.ctor.params[0]!.type,
              loc: g.ctor.loc,
            },
          ],
        },
        loc: g.ctor.loc,
      },
    ],
  });
  const rebound = structuredClone(original);
  const body = locate(rebound);
  const callback = body.bridge.args[0];
  if (callback?.kind !== "varRef") throw new Error("pinned mapper parameter is not a varRef");
  const source = body.map.args[0]!;
  body.map.args[0] = {
    kind: "seqExpr",
    stmts: [
      {
        kind: "assign",
        localId: callback.localId,
        value: structuredClone(callback),
        loc: body.map.loc,
      },
    ],
    result: source,
    type: source.type,
    loc: source.loc,
  };
  const swapped = structuredClone(original);
  const guard = locate(swapped).tag;
  guard.tag = 1 - guard.tag;
  for (const unsupported of [usesThis, exposed, rebound, swapped]) {
    const refused = proof(unsupported);
    expect([refused.sites.size, refused.skipped.size]).toEqual([0, 0]);
  }
});

test.each([
  ["observable-mapper-value", open, /function identity adapters/],
  [
    "throwing-mapper-value",
    throwing,
    /closure of a throwing function|without a non-throwing original callback/,
  ],
])("unproved %s cannot replace an existing Go output", (label, program, reason) => {
  const entry = put(label + ".ts", program);
  const output = put(label + ".go", "previous output\n");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect(result.status).toBe(1);
  expect(result.stderr).toMatch(/SC3002/);
  expect(result.stderr).toMatch(reason);
  expect(readFileSync(output, "utf8")).toBe("previous output\n");
});
