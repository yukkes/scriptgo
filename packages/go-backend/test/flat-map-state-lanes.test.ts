import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { denseFlatMapFlow } from "../../compiler/src/backend/go/dense-flatmap-flow.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const slots = `interface Part { id: string }
function inspect(label: string, a: Part[]): void {
  const names = a.flatMap((p) => p === undefined ? ["-", "-"] : [p.id]);
  console.log(label, names.length, 0 in names, 1 in names, 2 in names, 3 in names, 4 in names, names.join("|"));
}
const source: Part[] = [];
source[1] = {id: "b"};
source[3] = {id: "d"};
source.length = 5;
inspect("spread", [...source]);
inspect("slice", source.slice());
`;
const nested = `interface Part { n: number }
function inspect(a: Part[]): void {
  const rows = a.flatMap(p => p === undefined ? [[-1, -2], [-3]] : [[p.n, p.n + 1]]);
  const first = rows[0];
  const second = rows[1];
  console.log(rows.length, first === undefined ? "-" : first.join("|"), second === undefined ? "-" : second.join("|"));
}
const source: Part[] = [];
source[1] = {n: 7};
source.length = 3;
inspect([...source]);
inspect(source.slice());
`;
const aliases = `interface Part { id: string }
function inspect(a: Part[]): void {
  const rows = a.flatMap(p => p === undefined ? [{id:"none"}] : [p,p]);
  const first=rows[1];
  const second=rows[2];
  if(first !== undefined) first.id="changed";
  console.log(rows.length,second===undefined?"-":second.id);
}
const held:Part={id:"old"};
const seed:Part[]=[];
seed[1]=held;
seed.length=3;
inspect([...seed]);
console.log("held", held.id);
`;
const abrupt = `interface Part { id: string }
function run(label: string, a: Part[]): void {
  let previous: string[] = ["old"];
  try {
    previous = a.flatMap((p) => [p.id, p.id]);
    console.log(label,"flat",previous.join("|"));
  } catch (err) {
    console.log(label, "caught", err instanceof TypeError, previous.join("|"));
  } finally {
    console.log(label, "finally");
  }
}
const source:Part[]=[{id:"a"}];
source[2]={id:"c"};
source.length=4;
run("spread",[...source]);
run("slice",source.slice());
`;
const borrowed = `interface Part { id: string }
function loose(a: Part[], returned: string[]): void {
  const values=a.flatMap(p=>p === undefined ? returned : [p.id]);
  console.log(values.length, values.join("|"));
}
const source:Part[]=[];
source[1]={id:"b"};
const row=["after"];
row.length=3;
loose([...source],row);
`;
const unsupportedEffects = `interface Part { id: string }
function mark(value: string): string { console.log("mark", value); return value; }
function run(a: Part[]): void {
  let previous: string[] = ["old"];
  try {
    previous=a.flatMap(p=>[mark("start"),p.id,mark("end")]);
    console.log("flat",previous.join("|"));
  } catch (err) {
    console.log("caught",err instanceof TypeError,previous.join("|"));
  }
}
const seed:Part[]=[{id:"a"}];
seed[2]={id:"c"};
run([...seed]);
run(seed.slice());
`;

function irOf(stem: string, program: string): IrModule {
  const input = put(stem + ".ts", program);
  const output = join(dir, stem + ".ir.json");
  const r = cli("build", input, "--emit=ir", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return JSON.parse(readFileSync(output, "utf8")) as IrModule;
}
function compare(stem: string, program: string) {
  const input = put(stem + ".ts", program);
  const output = join(dir, stem + ".go");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".SetBuilderEnd(");
  return runGo(output, input, stem);
}

test("both flatMap lanes flatten independently; outer holes skip and own undefined runs its mapper", () => {
  expect(compare("flat-map-dual-lane", slots)).toBe(
    "spread 8 true true true true true -|-|b|-|-|d|-|-\nslice 2 true true false false false b|d\n",
  );
  const p = denseFlatMapFlow(irOf("flat-map-dual-lane-witness", slots));
  expect([p.appends.size, p.reads.size, p.returns.size, p.branches.size]).toEqual([2, 2, 1, 2]);
});

test("flatMap flattens exactly one level and preserves repeated references, including the owner's alias", () => {
  expect(compare("flat-map-only-one-level", nested)).toBe("5 -1|-2 -3\n1 7|8 -\n");
  expect(compare("flat-map-shared-records", aliases)).toBe("4 changed\nheld changed\n");
});

test("a throwing initializer exits through the existing completion boundary without assigning a partial flatMap result", () => {
  expect(compare("flat-map-split-projection-failure", abrupt)).toBe(
    "spread caught true old\nspread finally\nslice flat a|a|c|c\nslice finally\n",
  );
});

test("one unproved branch prevents granting any flattened-array witness", () => {
  const original = irOf("flat-map-split-negative", slots);
  const locate = (mod: IrModule) => {
    const fn = mod.functions.find((f) => f.name.startsWith("%arr.loop."));
    const out = fn?.body[1];
    const loop = fn?.body[2];
    const outer = loop?.kind === "for" ? loop.body[0] : undefined;
    const split = outer?.kind === "if" ? outer.then[0] : undefined;
    const source = split?.kind === "if" ? split.else_?.at(-3) : undefined;
    if (
      !fn ||
      out?.kind !== "varDecl" ||
      out.init?.kind !== "arrayLit" ||
      split?.kind !== "if" ||
      split.cond.kind !== "bin" ||
      split.cond.right.kind !== "numLit" ||
      !split.else_ ||
      source?.kind !== "varDecl" ||
      !source.init
    )
      throw new Error("pinned split flatMap shape changed");
    return {
      out,
      outType: out.init.type,
      split,
      tag: split.cond.right,
      source,
      sourceInit: source.init,
    };
  };
  const aliased = structuredClone(original);
  const alias = locate(aliased);
  alias.source.init = {
    kind: "varRef",
    localId: alias.out.localId,
    type: alias.outType,
    loc: alias.source.loc,
  };
  const wrongArm = structuredClone(original);
  locate(wrongArm).tag.value = 2;
  const missing = structuredClone(original);
  const row = locate(missing);
  row.split.else_ = null;
  for (const bad of [aliased, wrongArm, missing, { ...original, foreignElementKeys: ["*"] }]) {
    const p = denseFlatMapFlow(bad);
    expect([
      p.appends.size,
      p.reads.size,
      p.returns.size,
      p.branches.size,
      p.projected.size,
    ]).toEqual([0, 0, 0, 0, 0]);
  }
  expect(() => emitGoModule(aliased)).toThrow(
    /array mutation at a noncanonical or unchecked index/,
  );
});

test.each([
  ["borrowed-inner", borrowed, /array mutation at a noncanonical or unchecked index/],
  ["throwing-open-callback", unsupportedEffects, /closure of a throwing function/],
])("unsupported %s still leaves the existing output intact", (stem, program, reason) => {
  const input = put(stem + ".ts", program);
  const output = put(stem + ".go", "old output\n");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect(r.status).toBe(1);
  expect(r.stderr).toMatch(/SC3002/);
  expect(r.stderr).toMatch(reason);
  expect(readFileSync(output, "utf8")).toBe("old output\n");
});
