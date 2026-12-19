import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { straightInitializer } from "./set-array-seed.js";

const ref = (e: IrExpr | null | undefined, id: string) => e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null | undefined, n: number) => e?.kind === "numLit" && e.value === n;
function scalarArray(t: IrExpr["type"]) {
  return (
    t.kind === "array" && !t.optionalElements && ["f64", "string", "bool"].includes(t.elem.kind)
  );
}
function immutableDense(e: IrExpr) {
  return (
    e.kind === "arrayLit" &&
    e.type.kind === "array" &&
    scalarArray(e.type) &&
    !e.spreads?.length &&
    e.elems.every(
      (v) =>
        (v.kind === "numLit" || v.kind === "boolLit" || v.kind === "strLit") &&
        typeEquals(v.type, e.type.kind === "array" ? e.type.elem : e.type),
    )
  );
}

/** Prove the exact cached-length scalar map produced by the frontend.
 * Its source is dense and unaliased at every callsite and its pure
 * scalar callback cannot touch the array. Reserving and resizing the
 * fresh result are unnecessary because every index receives one value. */
export function proveClosedScalarMaps(mod: IrModule) {
  const reads = new Set<IrExpr>();
  const writes = new Set<IrStmt>();
  const skipResizes = new Set<IrStmt>();
  const maps = new Set<string>();
  if (mod.prototypeOverrideArrayKinds?.length) return { reads, writes, skipResizes, maps };
  type Plan = {
    read: IrExpr;
    write: IrStmt;
    reserve: IrStmt;
    final: IrStmt;
    formal: IrExpr["type"];
    result: IrExpr["type"];
    calls: number;
    valid: boolean;
  };
  const plans = new Map<string, Plan>();
  const match = (f: IrFunction): Plan | undefined => {
    if (
      !f.name.startsWith("%arr.loop.") ||
      f.async ||
      f.generator ||
      f.tier === "dynamic" ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.params.length !== 1 ||
      f.body.length !== 6 ||
      f.returnType.kind !== "array" ||
      !scalarArray(f.returnType)
    )
      return;
    const p = f.params[0]!;
    if (p.type.kind !== "array" || !scalarArray(p.type)) return;
    const [length, out, reserve, loop, finish, result] = f.body;
    if (
      length?.kind !== "varDecl" ||
      length.init?.kind !== "arrIntrinsic" ||
      length.init.method !== "length" ||
      length.init.args.length !== 0 ||
      length.init.type.kind !== "f64" ||
      !ref(length.init.receiver, p.localId) ||
      out?.kind !== "varDecl" ||
      out.init?.kind !== "arrayLit" ||
      out.init.elems.length !== 0 ||
      out.init.spreads?.length ||
      !typeEquals(out.init.type, f.returnType) ||
      loop?.kind !== "for" ||
      loop.labels?.length ||
      loop.body.length !== 1 ||
      result?.kind !== "return" ||
      result.awaited ||
      !ref(result.value, out.localId)
    )
      return;
    const end = length.localId;
    const array = out.localId;
    function resize(
      s: IrStmt | undefined,
      reservation: boolean,
    ): s is Extract<IrStmt, { kind: "arraySetLength" }> {
      if (
        s?.kind !== "arraySetLength" ||
        s.pop ||
        Boolean(s.reserve) !== reservation ||
        !ref(s.arr, array)
      )
        return false;
      const n = s.length;
      return (
        n.kind === "ternary" &&
        n.cond.kind === "bin" &&
        n.cond.op === "<" &&
        number(n.cond.left, 0) &&
        ref(n.cond.right, end) &&
        n.then.kind === "bin" &&
        n.then.op === "-" &&
        ref(n.then.left, end) &&
        number(n.then.right, 0) &&
        number(n.else_, 0)
      );
    }
    if (!resize(reserve, true) || !resize(finish, false)) return;
    const { init, cond, update, body } = loop;
    if (
      init?.kind !== "varDecl" ||
      !number(init.init, 0) ||
      cond?.kind !== "bin" ||
      cond.op !== "<" ||
      !ref(cond.left, init.localId) ||
      !ref(cond.right, end) ||
      update?.kind !== "assign" ||
      update.localId !== init.localId ||
      update.initializes ||
      update.value.kind !== "bin" ||
      update.value.op !== "+" ||
      !ref(update.value.left, init.localId) ||
      !number(update.value.right, 1)
    )
      return;
    const guard = body[0];
    if (
      guard?.kind !== "if" ||
      guard.else_ !== null ||
      guard.cond.kind !== "arrayHas" ||
      !ref(guard.cond.arr, p.localId) ||
      !ref(guard.cond.index, init.localId) ||
      guard.then.length !== 3
    )
      return;
    const [loaded, mapped, write] = guard.then;
    if (
      loaded?.kind !== "varDecl" ||
      loaded.init?.kind !== "arrayGet" ||
      !typeEquals(loaded.init.type, p.type.elem) ||
      !ref(loaded.init.arr, p.localId) ||
      !ref(loaded.init.index, init.localId) ||
      mapped?.kind !== "varDecl" ||
      mapped.init === null ||
      !typeEquals(mapped.init.type, f.returnType.elem) ||
      write?.kind !== "arraySet" ||
      !ref(write.arr, array) ||
      !ref(write.index, init.localId) ||
      !ref(write.value, mapped.localId) ||
      !typeEquals(write.value.type, f.returnType.elem)
    )
      return;
    const scalar = loaded.localId;
    const index = init.localId;
    let fuel = 256;
    function expr(v: IrExpr): boolean {
      if (--fuel < 0) return false;
      if (v.kind === "numLit" || v.kind === "boolLit" || v.kind === "strLit") return true;
      if (v.kind === "varRef") return v.localId === scalar || v.localId === index;
      if (v.kind === "bin")
        return (
          ["+", "-", "*", "/", "%", "<", "<=", ">", ">=", "===", "!=="].includes(v.op) &&
          expr(v.left) &&
          expr(v.right)
        );
      if (v.kind === "strConcat") return expr(v.left) && expr(v.right);
      if (v.kind === "toString" || v.kind === "toBool") return expr(v.operand);
      if (v.kind === "strIntrinsic" && v.method === "length" && !v.args.length)
        return expr(v.receiver);
      return false;
    }
    if (!expr(mapped.init)) return;
    return {
      read: loaded.init,
      write,
      reserve,
      final: finish,
      formal: p.type,
      result: f.returnType,
      calls: 0,
      valid: true,
    };
  };
  for (const f of mod.functions) {
    const plan = match(f);
    if (plan) plans.set(f.name, plan);
  }

  if (plans.size === 0) return { reads, writes, skipResizes, maps };
  type Fact = {
    write: number;
    initializer?: { owner: IrFunction; pos: number; value: IrExpr };
    uses: { owner: IrFunction; pos: number }[];
    escapes: boolean;
  };
  const facts = new Map<string, Fact>();
  const calls: { plan: Plan; source: IrExpr }[] = [];
  for (const g of mod.globals ?? [])
    if (!g.mutable && !g.tdz && g.initFlag === undefined && scalarArray(g.type))
      facts.set(g.id, { write: 0, uses: [], escapes: false });
  function walk(owner: IrFunction, pos: number, top: IrStmt) {
    const lose = (id: string) => {
      const fact = facts.get(id);
      if (fact) fact.escapes = true;
    };
    const expr = (e: IrExpr): boolean => {
      if (e.kind === "closure" || e.kind === "classRef") {
        e.captures?.forEach(lose);
        if (e.kind === "closure") {
          const p = plans.get(e.fnName);
          if (p) p.valid = false;
        }
      }
      if (e.kind === "call") {
        const plan = plans.get(e.callee);
        if (plan !== undefined) {
          if (
            e.args.length !== 1 ||
            !typeEquals(e.type, plan.result) ||
            !typeEquals(e.args[0]!.type, plan.formal)
          ) {
            plan.valid = false;
            return true;
          }
          const source = e.args[0]!;
          calls.push({ plan, source });
          if (source.kind === "varRef") {
            const fact = facts.get(source.localId);
            if (fact !== undefined) {
              fact.uses.push({ owner, pos });
              return true;
            }
          }
        }
      }
      if (e.kind === "varRef" || e.kind === "incDec" || e.kind === "assignExpr") lose(e.localId);
      return everyExprChild(e, expr, stmt);
    };
    const stmt = (s: IrStmt): boolean => {
      if ("localId" in s && facts.has(s.localId)) {
        const fact = facts.get(s.localId)!;
        const init = straightInitializer(top);
        if (s.kind === "assign" && init?.localId === s.localId && init.value === s.value) {
          fact.write++;
          fact.initializer = { owner, pos, value: s.value };
        } else lose(s.localId);
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) lose(s.catchLocalId);
      return everyStmtChild(s, expr, stmt);
    };
    stmt(top);
  }
  for (const f of mod.functions) f.body.forEach((s, i) => walk(f, i, s));
  const closed = new Set<string>();
  for (const [id, fact] of facts) {
    const init = fact.initializer;
    if (
      !fact.escapes &&
      fact.write === 1 &&
      init &&
      immutableDense(init.value) &&
      fact.uses.every((use) => use.owner === init.owner && use.pos > init.pos)
    )
      closed.add(id);
  }
  for (const { plan, source } of calls) {
    plan.calls++;
    if (!immutableDense(source) && !(source.kind === "varRef" && closed.has(source.localId)))
      plan.valid = false;
  }
  for (const [name, p] of plans)
    if (p.valid && p.calls > 0) {
      maps.add(name);
      reads.add(p.read);
      writes.add(p.write);
      skipResizes.add(p.reserve);
      skipResizes.add(p.final);
    }
  return { reads, writes, skipResizes, maps };
}
