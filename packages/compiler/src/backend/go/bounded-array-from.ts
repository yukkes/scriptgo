import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { maxNumberTextUnits } from "./bounded-live-text-join.js";
import { straightInitializer } from "./set-array-seed.js";

const ref = (e: IrExpr | null | undefined, id: string) => e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null | undefined, n: number) => e?.kind === "numLit" && e.value === n;
type Call = Extract<IrExpr, { kind: "call" }>;
type Plan = {
  fn: IrFunction;
  push: IrExpr;
  sites: { call: Call; limit: number }[];
  valid: boolean;
};

function match(fn: IrFunction): Plan | undefined {
  if (
    !fn.name.startsWith("%arr.fromLen.") ||
    fn.tier ||
    fn.async ||
    fn.generator ||
    fn.jsEntry ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 2 ||
    fn.body.length !== 3 ||
    fn.returnType.kind !== "array" ||
    fn.returnType.optionalElements ||
    !["f64", "bool", "string"].includes(fn.returnType.elem.kind)
  )
    return;
  const [n, f] = fn.params;
  if (
    n?.type.kind !== "f64" ||
    f?.type.kind !== "func" ||
    !typeEquals(f.type.ret, fn.returnType.elem) ||
    f.type.params.length > 2 ||
    (f.type.params.length > 0 && f.type.params[0]?.kind !== "dyn") ||
    (f.type.params.length > 1 && f.type.params[1]?.kind !== "f64")
  )
    return;
  const [out, loop, ret] = fn.body;
  if (
    out?.kind !== "varDecl" ||
    out.init?.kind !== "arrayLit" ||
    out.init.elems.length ||
    out.init.spreads?.length ||
    !typeEquals(out.init.type, fn.returnType) ||
    loop?.kind !== "for" ||
    loop.labels?.length ||
    loop.body.length !== 1 ||
    loop.init?.kind !== "varDecl" ||
    !number(loop.init.init, 0) ||
    ret?.kind !== "return" ||
    ret.awaited ||
    !ref(ret.value, out.localId)
  )
    return;
  const i = loop.init.localId;
  const { cond, update } = loop;
  if (
    cond?.kind !== "bin" ||
    cond.op !== "<" ||
    !ref(cond.left, i) ||
    cond.right.kind !== "libCall" ||
    cond.right.fn !== "math.floor" ||
    cond.right.args.length !== 1 ||
    !ref(cond.right.args[0], n.localId) ||
    update?.kind !== "assign" ||
    update.initializes ||
    update.localId !== i ||
    update.value.kind !== "bin" ||
    update.value.op !== "+" ||
    !ref(update.value.left, i) ||
    !number(update.value.right, 1)
  )
    return;
  const step = loop.body[0];
  const push = step?.kind === "exprStmt" ? step.expr : undefined;
  if (
    push?.kind !== "arrIntrinsic" ||
    push.method !== "push" ||
    push.args.length !== 1 ||
    push.type.kind !== "f64" ||
    !ref(push.receiver, out.localId)
  )
    return;
  const invoke = push.args[0];
  if (
    invoke?.kind !== "callValue" ||
    invoke.receiver ||
    invoke.untyped ||
    !ref(invoke.callee, f.localId) ||
    !typeEquals(invoke.type, fn.returnType.elem) ||
    invoke.args.length !== f.type.params.length
  )
    return;
  const first = invoke.args[0];
  if (
    first !== undefined &&
    (first.kind !== "dynFrom" || first.value.kind !== "unitLit" || first.value.unit !== "undefined")
  )
    return;
  if (invoke.args.length === 2 && !ref(invoke.args[1], i)) return;
  return { fn, push, sites: [], valid: true };
}

/** Source emission keeps the constructor's original callback evaluation.
 * Prove only the array allocation, cached bounded loop, and original
 * undefined/index arguments of the pinned typed helper. */
export function proveBoundedArrayFrom(mod: IrModule) {
  const pushes = new Set<IrExpr>();
  const counts = new Map<IrExpr, number>();
  const text = new Map<IrExpr, number>();
  const empty = { pushes, counts, text };
  if (mod.prototypeOverrideArrayKinds?.length) return empty;
  const plans = new Map<string, Plan>();
  for (const f of mod.functions) {
    const plan = match(f);
    if (plan) plans.set(f.name, plan);
  }
  if (!plans.size) return empty;
  type Binding = { writes: number; source?: { f: IrFunction; position: number; value: number } };
  const bindings = new Map<string, Binding>();
  for (const g of mod.globals ?? [])
    if (g.type.kind === "f64" && !g.mutable && !g.tdz && g.initFlag === undefined)
      bindings.set(g.id, { writes: 0 });
  const candidates: { call: Call; f: IrFunction; position: number; plan: Plan }[] = [];
  function visits(f: IrFunction, position: number, root: IrStmt) {
    const initializer = straightInitializer(root);
    function e(expr: IrExpr): boolean {
      if (expr.kind === "assignExpr" || expr.kind === "incDec") {
        const b = bindings.get(expr.localId);
        if (b) b.writes++;
      }
      if (expr.kind === "closure") {
        const plan = plans.get(expr.fnName);
        if (plan) plan.valid = false;
      }
      if (expr.kind === "call") {
        const plan = plans.get(expr.callee);
        if (plan) candidates.push({ call: expr, f, position, plan });
      }
      return everyExprChild(expr, e, s);
    }
    function s(stmt: IrStmt): boolean {
      if ("localId" in stmt) {
        const b = bindings.get(stmt.localId);
        if (b) {
          b.writes++;
          if (
            stmt.kind === "assign" &&
            stmt.value.kind === "numLit" &&
            initializer?.localId === stmt.localId &&
            initializer.value === stmt.value
          )
            b.source = { f, position, value: stmt.value.value };
        }
      }
      return everyStmtChild(stmt, e, s);
    }
    s(root);
  }
  for (const f of mod.functions) f.body.forEach((s, i) => visits(f, i, s));
  for (const { call, f, position, plan } of candidates) {
    const n = call.args[0],
      cb = call.args[1];
    if (
      call.args.length !== 2 ||
      n?.type.kind !== "f64" ||
      cb?.kind !== "closure" ||
      cb.adapts ||
      !typeEquals(call.type, plan.fn.returnType) ||
      !typeEquals(cb.type, plan.fn.params[1]!.type)
    ) {
      plan.valid = false;
      continue;
    }
    let raw: number | undefined;
    if (n.kind === "numLit") raw = n.value;
    else if (n.kind === "varRef") {
      const b = bindings.get(n.localId);
      if (b?.writes === 1 && b.source?.f === f && b.source.position < position)
        raw = b.source.value;
    }
    if (raw === undefined || !Number.isFinite(raw)) {
      plan.valid = false;
      continue;
    }
    const limit = Math.max(0, Math.floor(raw));
    if (limit > 256) {
      plan.valid = false;
      continue;
    }
    plan.sites.push({ call, limit });
  }
  const methods = new Map(mod.functions.map((f) => [f.name, f]));
  function units(e: IrExpr, depth = 0): number | undefined {
    if (depth > 16) return;
    if (e.kind === "strLit") return e.value.length;
    if (e.kind === "toString" && e.operand.type.kind === "f64") return maxNumberTextUnits;
    if (e.kind === "toString" && e.operand.type.kind === "bool") return 5;
    if (e.kind === "strConcat") {
      const a = units(e.left, depth + 1),
        b = units(e.right, depth + 1);
      if (a !== undefined && b !== undefined) return a + b;
    }
  }
  for (const plan of plans.values())
    if (plan.valid && plan.sites.length) {
      pushes.add(plan.push);
      for (const { call, limit } of plan.sites) {
        counts.set(call, limit);
        const callback = call.args[1];
        const fn = callback?.kind === "closure" ? methods.get(callback.fnName) : undefined;
        const ret = fn?.body[0];
        if (
          fn?.returnType.kind === "string" &&
          fn.body.length === 1 &&
          !fn.tier &&
          !fn.async &&
          !fn.generator &&
          ret?.kind === "return" &&
          ret.value !== null &&
          !ret.awaited
        ) {
          const bound = units(ret.value);
          if (bound !== undefined) text.set(call, bound);
        }
      }
    }
  return empty;
}
