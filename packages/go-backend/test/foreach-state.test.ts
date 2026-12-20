import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveImmediateArrayStateReads } from "../../compiler/src/backend/go/array-state-reads.js";
import { proveClosedArrayCallbacks } from "../../compiler/src/backend/go/checked-array-callbacks.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const mutation = `interface Part { n: number }
function clone(xs: Part[]): Part[] { return [...xs]; }
function run(label: string, source: Part[]): void {
  const alias = source;
  source.forEach((p, index, receiver) => {
    const same = receiver;
    console.log(label, index, p === undefined ? -1 : p.n);
    if (index === 0) {
      same[1] = { n: 2 };
      receiver[6] = { n: 60 };
    }
    if (index === 1) {
      receiver[1] = { n: 99 };
      same.length = 3;
      receiver[4] = { n: 44 };
      console.log("before write", p === undefined ? -1 : p.n);
    }
  });
  console.log("end", alias.length, 2 in alias, 3 in alias);
}
const seed: Part[] = [{ n: 1 }];
seed[4] = { n: 5 };
run("spread", clone(seed));
run("slice", seed.slice());
`;
const abrupt = `interface Part { n: number }
function run(xs: Part[]): void {
  try {
    xs.forEach((p, index, receiver) => {
      if (index === 0) receiver[2] = { n: 88 };
      const value = p === undefined ? -1 : p.n;
      console.log("visit", index, value);
      if (index === 1) throw "stop";
    });
    console.log("unexpected");
  } catch {
    console.log("caught", 2 in xs);
  } finally {
    console.log("finally");
  }
}
const sparse: Part[] = [{ n: 3 }];
sparse[3] = { n: 9 };
run([...sparse]);
run(sparse.slice());
run([{ n: 3 }, { n: 7 }, { n: 9 }]);
`;
const slowArmThrow = `interface Part { n: number }
function run(xs: Part[]): void {
  try {
    xs.forEach((p, index) => {
      if (p === undefined) throw "undefined";
      console.log("safe", index, p.n);
    });
    console.log("done");
  } catch {
    console.log("undefined caught");
  }
}
const seed: Part[] = [{ n: 3 }];
seed[2] = { n: 8 };
run([...seed]);
run(seed.slice());
`;
const escaped = `interface Part { n: number }
const callback = (p: Part): void => {
  if (p === undefined) throw "undefined";
  console.log(p.n);
};
const seed: Part[] = [{ n: 3 }];
seed[2] = { n: 8 };
try { [...seed].forEach(callback); } catch { console.log("undefined caught"); }
`;

function compare(stem: string, src: string) {
  const input = put(stem + ".ts", src);
  const output = join(dir, stem + ".go");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect([r.error, r.status, r.stderr]).toEqual([undefined, 0, ""]);
  return runGo(output, input, stem);
}

test("split forEach loads state-1 payload before callback effects, skips holes but visits own undefined", () => {
  expect(compare("foreach-state-mutation", mutation)).toBe(
    "spread 0 1\nspread 1 2\nbefore write 2\nspread 2 -1\nspread 4 44\nend 5 true false\n" +
      "slice 0 1\nslice 1 2\nbefore write 2\nslice 4 44\nend 5 false false\n",
  );
});

test("checked void forEach stops on either arm's throw and runs finally in order", () => {
  expect(compare("foreach-state-abrupt", abrupt)).toBe(
    "visit 0 3\nvisit 1 -1\ncaught true\nfinally\n" +
      "visit 0 3\nvisit 2 88\nvisit 3 9\nunexpected\nfinally\n" +
      "visit 0 3\nvisit 1 7\ncaught true\nfinally\n",
  );
});

test("a checked split forEach can call a non-throwing fast arm without changing its result", () => {
  expect(compare("foreach-state-slow-arm", slowArmThrow)).toBe(
    "safe 0 3\nundefined caught\nsafe 0 3\nsafe 2 8\ndone\n",
  );
});

test("the state proof does not cross a presence-only test, a prior effect, a modified index or an effectful argument", () => {
  const fixture = put("foreach-state-negative.ts", abrupt);
  const ir = join(dir, "foreach-state-negative.ir.json");
  const loaded = cli("build", fixture, "--emit=ir", "-o", ir);
  expect([loaded.error, loaded.status, loaded.stderr]).toEqual([undefined, 0, ""]);
  const original: IrModule = JSON.parse(readFileSync(ir, "utf8"));
  const locate = (mod: IrModule) => {
    const helper = mod.functions.find((fn) => fn.name.startsWith("%arr.forEach."));
    const loop = helper?.body[1];
    const has = loop?.kind === "for" ? loop.body[0] : undefined;
    const state = has?.kind === "if" ? has.then[0] : undefined;
    const call =
      state?.kind === "if" && state.then[0]?.kind === "exprStmt" ? state.then[0].expr : undefined;
    const get = call?.kind === "callValue" ? call.args[0] : undefined;
    if (
      !helper ||
      has?.kind !== "if" ||
      has.cond.kind !== "arrayHas" ||
      state?.kind !== "if" ||
      call?.kind !== "callValue" ||
      get?.kind !== "arrayGet" ||
      get.index.kind !== "varRef"
    )
      throw new Error("pinned split forEach shape changed");
    return {
      helper,
      has,
      state,
      call,
      get,
      index: get.index,
      stateValue:
        state.cond.kind === "bin" && state.cond.right.kind === "numLit"
          ? state.cond.right
          : undefined,
    };
  };
  const valid = locate(original);
  expect(proveImmediateArrayStateReads(original).has(valid.get)).toBe(true);
  expect(proveClosedArrayCallbacks(original).has(valid.helper.name)).toBe(true);
  expect(emitGoModule(original)).toContain(".GetPresent(");
  const nocheck = structuredClone(original);
  const presence = locate(nocheck);
  presence.state.cond = structuredClone(presence.has.cond);
  const state2 = structuredClone(original);
  const stateValue = locate(state2).stateValue;
  if (!stateValue) throw new Error("fixture lost the array state literal");
  stateValue.value = 2;
  const later = structuredClone(original);
  const delayed = locate(later);
  delayed.state.then.unshift({
    kind: "assign",
    localId: delayed.index.localId,
    value: { kind: "numLit", value: 1, type: delayed.index.type, loc: delayed.index.loc },
    loc: delayed.index.loc,
  });
  const rebound = structuredClone(original);
  const different = locate(rebound);
  different.get.index = {
    kind: "numLit",
    value: 1,
    type: different.index.type,
    loc: different.index.loc,
  };
  const evaluated = structuredClone(original);
  const arg = locate(evaluated);
  arg.call.args[1] = {
    kind: "assignExpr",
    localId: arg.index.localId,
    value: { kind: "numLit", value: 1, type: arg.index.type, loc: arg.index.loc },
    type: arg.index.type,
    loc: arg.index.loc,
  };
  for (const [bad, get] of [
    [nocheck, presence.get],
    [state2, locate(state2).get],
    [later, delayed.get],
    [rebound, different.get],
    [evaluated, arg.get],
  ] as const)
    expect(proveImmediateArrayStateReads(bad).has(get)).toBe(false);
});

test("an escaping throwing forEach callback is diagnosed and does not overwrite a previous output", () => {
  const input = put("foreach-state-indirect.ts", escaped);
  const output = put("foreach-state-indirect.go", "existing output\n");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect(r.status).toBe(1);
  expect(r.stderr).toMatch(/SC3002.*(?:throwing (?:function|closure)|indirect call)/);
  expect(readFileSync(output, "utf8")).toBe("existing output\n");
});
