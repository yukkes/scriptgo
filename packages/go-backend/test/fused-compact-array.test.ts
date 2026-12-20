import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import { proveInlineArrayMapWrites } from "../../compiler/src/backend/go/inline-array-map-writes.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const numeric = `interface Part { n: number }
function inspect(label: string, a: Part[]): void {
 const values=a.map(p=>p===undefined?0:p.n).filter((n):boolean=>n!==2).map(n=>n*10);
 console.log(label,values.length,values.join("|"));
}
const source:Part[]=[];
source[1]={n:2};
source[3]={n:4};
source.length=5;
inspect("spread",[...source]);
inspect("slice",source.slice());
inspect("dense",[{n:2},{n:5}]);
`;
const text = `interface Part { id:string; n:number }
function inspect(label:string,a:Part[]):void{
 const values=a.filter((p):boolean=>p===undefined || p.n>1).map(p=>p===undefined?"-":p.id);
 console.log(label,values.length,values.join("|"));
}
const source:Part[]=[];
source[1]={id:"near",n:1};
source[3]={id:"far",n:5};
source.length=5;
inspect("spread",[...source]);
inspect("slice",source.slice());
`;
const ordered = `interface Part { n:number }
function inspect(a:Part[]):void{
 const values=a.map(p=>{
   const n=p===undefined?0:p.n;
   console.log("first",n);
   return n;
 }).filter((n):boolean=>{
   console.log("filter",n);
   return n!==2;
 }).map(n=>{
   console.log("last",n);
   return n*10;
 });
 console.log("result",values.length,values.join("|"));
}
const seed:Part[]=[{n:1}];
seed[2]={n:2};
inspect([...seed]);
`;
const abrupt = `interface Part { n:number }
function inspect(a:Part[]):void{
 let values:number[]=[99];
 try{
   values=a.map(p=>{
     const n=p===undefined?0:p.n;
     console.log("first",n);
     if(n===2) throw "stop";
     return n;
   }).filter((n):boolean=>{
     console.log("unexpected filter",n);
     return n!==2;
   }).map(n=>n*10);
 } catch {
   console.log("caught",values.join("|"));
 } finally {console.log("finally");}
}
const seed:Part[]=[{n:1}];
seed[2]={n:2};
seed[3]={n:3};
inspect([...seed]);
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
  return runGo(output, input, stem);
}

test("truly fused map/filter/map compacts both outer slot states under the original length", () => {
  expect(compare("fused-compact-numeric", numeric)).toBe(
    "spread 4 0|0|40|0\nslice 1 40\ndense 1 50\n",
  );
  const ir = irOf("fused-compact-numeric-witness", numeric);
  const plan = proveInlineArrayMapWrites(ir);
  expect(ir.functions.some((f) => f.name.startsWith("%arr.fused."))).toBe(true);
  expect([plan.compacts.size, plan.finishes.size]).toEqual([2, 0]);
});

test("inlined filter and its subsequent indexed map use the same output witness with distinct bounds", () => {
  expect(compare("fused-compact-text", text)).toBe("spread 4 -|-|far|-\nslice 1 far\n");
  const ir = irOf("fused-compact-text-witness", text);
  const plan = proveInlineArrayMapWrites(ir);
  expect([plan.compacts.size, plan.finishes.size]).toEqual([3, 1]);
});

test("side effects keep stage order when the frontend cannot fuse the callbacks", () => {
  expect(compare("fused-compact-order-control", ordered)).toBe(
    "first 1\nfirst 0\nfirst 2\nfilter 1\nfilter 0\nfilter 2\nlast 1\nlast 0\nresult 2 10|0\n",
  );
  const ir = irOf("fused-compact-order-witness", ordered);
  expect(ir.functions.some((f) => f.name.startsWith("%arr.fused."))).toBe(false);
  expect(proveInlineArrayMapWrites(ir).compacts.size).toBe(0);
});

test("a checked first stage throws before later stages and keeps the previous result", () => {
  expect(compare("fused-compact-abrupt-control", abrupt)).toBe(
    "first 1\nfirst 0\nfirst 2\ncaught 99\nfinally\n",
  );
  const ir = irOf("fused-compact-abrupt-witness", abrupt);
  expect(proveInlineArrayMapWrites(ir).compacts.size).toBe(0);
});

test("a second append, alternative destination, bad cursor or different index refutes both compact lanes", () => {
  const ir = irOf("fused-compact-negative", numeric);
  const locate = (mod: IrModule) => {
    const f = mod.functions.find((fn) => fn.name.startsWith("%arr.fused."));
    const loop = f?.body[2];
    const presence = loop?.kind === "for" ? loop.body[0] : undefined;
    const state = presence?.kind === "if" ? presence.then[0] : undefined;
    const eligible = state?.kind === "if" ? state.else_?.at(-1) : undefined;
    const store = eligible?.kind === "if" ? eligible.then.at(-1) : undefined;
    if (
      loop?.kind !== "for" ||
      loop.update?.kind !== "assign" ||
      loop.update.value.kind !== "bin" ||
      loop.update.value.right.kind !== "numLit" ||
      presence?.kind !== "if" ||
      state?.kind !== "if" ||
      eligible?.kind !== "if" ||
      store?.kind !== "arraySet" ||
      store.index.kind !== "arrIntrinsic"
    )
      throw new Error("pinned compact pipeline shape changed");
    return {
      loop,
      step: loop.update.value.right,
      presence,
      state,
      eligible,
      store,
      index: store.index,
    };
  };
  const wrongIndex = structuredClone(ir);
  const lost = locate(wrongIndex);
  lost.store.index = { kind: "numLit", value: -1, type: { kind: "f64" }, loc: lost.store.loc };
  const extra = structuredClone(ir);
  const chosen = locate(extra);
  chosen.eligible.then.unshift(structuredClone(chosen.store));
  const other = structuredClone(ir);
  const destination = locate(other);
  if (destination.presence.cond.kind !== "arrayHas") throw new Error("lost Has condition");
  destination.index.receiver = structuredClone(destination.presence.cond.arr);
  const rebound = structuredClone(ir);
  locate(rebound).step.value = 0;
  const escaped = structuredClone(ir);
  const exposed = locate(escaped);
  exposed.eligible.then.unshift({
    kind: "exprStmt",
    expr: structuredClone(exposed.store.arr),
    loc: exposed.store.loc,
  });
  for (const rejected of [wrongIndex, extra, other, rebound, escaped]) {
    expect(proveInlineArrayMapWrites(rejected).compacts.size).toBe(0);
  }
  expect(() => emitGoModule(wrongIndex)).toThrow(
    /array mutation at a noncanonical or unchecked index/,
  );
  const raw = structuredClone(ir);
  const witness = locate(raw);
  witness.state.cond = structuredClone(witness.presence.cond);
  expect(proveInlineArrayMapWrites(raw).compacts.size).toBe(2);
  expect(() => emitGoModule(raw)).toThrow(/array read without a state-1 or dense cursor proof/);
});
