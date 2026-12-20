import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Callback = Extract<IrType, { kind: "func" }>;
type Call = Extract<IrExpr, { kind: "call" }>;
type Apply = Extract<IrExpr, { kind: "callValue" }>;
type Closure = Extract<IrExpr, { kind: "closure" }>;
type Slot = { id: string; index: number; signature: Callback };
export type CheckedArrayCallbackPlan = {
  helper: IrFunction;
  slots: readonly Slot[];
  uses: ReadonlyMap<Apply, Slot>;
  callers: ReadonlyMap<Call, readonly Closure[]>;
};

const eligible = (f: IrFunction) =>
  !f.async && !f.generator && !f.tier && !f.jsEntry && !f.boxesSource && !f.classCaptures?.length;

function typedCallback(t: IrType): t is Callback {
  return (
    t.kind === "func" &&
    !t.rest &&
    !t.restAbi &&
    !t.argumentsAll &&
    !t.argumentsPresence &&
    t.params.length >= 1 &&
    t.params.length <= 4 &&
    t.ret.kind !== "dyn"
  );
}

function inspectHelper(helper: IrFunction, programEntry: string, filter: boolean, map: boolean) {
  const reduce = /^%arr\.reduce(?:Right)?\.[a-f0-9]+$/.test(helper.name);
  const find = /^%arr\.find(?:Index|Last(?:Index)?)?\.[a-f0-9]+$/.test(helper.name);
  const forEach = /^%arr\.forEach\.[a-f0-9]+$/.test(helper.name);
  // Check only the closed callback transport. The stock lowered loop
  // remains authoritative: find visits absent slots while reduce skips
  // them and has a separate accumulator/seed protocol.
  if (
    (!reduce && !find && !filter && !forEach && !map) ||
    helper.name === programEntry ||
    !eligible(helper) ||
    helper.ownsPrototype ||
    helper.captures?.length ||
    helper.params[0]?.type.kind !== "array" ||
    helper.body[0]?.kind !== "varDecl" ||
    (forEach
      ? helper.returnType.kind !== "void" ||
        helper.body.length !== 2 ||
        helper.body[1]?.kind !== "for"
      : map
        ? helper.returnType.kind !== "array" ||
          helper.body.length !== 6 ||
          helper.body[3]?.kind !== "for" ||
          helper.body[4]?.kind !== "arraySetLength" ||
          helper.body[5]?.kind !== "return"
        : (reduce
            ? ![5, 8].includes(helper.body.length)
            : helper.body.length !== (filter ? 4 : 3)) ||
          helper.body[helper.body.length - 2]?.kind !== "for" ||
          helper.body.at(-1)?.kind !== "return")
  )
    return;
  const slots: Slot[] = [];
  for (const [index, p] of helper.params.entries()) {
    if (p.type.kind !== "func") continue;
    const declaration = helper.locals.find((x) => x.id === p.localId);
    if (
      !typedCallback(p.type) ||
      (forEach
        ? p.type.ret.kind !== "void" || p.type.params.length > 3
        : p.type.ret.kind === "void") ||
      (map && p.type.params.length > 3) ||
      ((find || filter) && (p.type.ret.kind !== "bool" || p.type.params.length > 3)) ||
      !declaration ||
      declaration.boxed ||
      declaration.tdz ||
      !typeEquals(p.type, declaration.type)
    )
      return;
    slots.push({ id: p.localId, index, signature: p.type });
  }
  if (
    slots.length < 1 ||
    slots.length > 2 ||
    slots[0]?.index !== 1 ||
    (forEach && helper.params.length !== slots.length + 1)
  )
    return;
  const byId = new Map(slots.map((s) => [s.id, s]));
  const uses = new Map<Apply, Slot>();
  const voidStatements = new Set<IrExpr>();
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "callValue" && e.callee.kind === "varRef") {
      const slot = byId.get(e.callee.localId);
      if (slot) {
        if (
          (forEach && !voidStatements.has(e)) ||
          e.receiver !== undefined ||
          e.untyped ||
          !typeEquals(e.callee.type, slot.signature) ||
          !typeEquals(e.type, slot.signature.ret) ||
          e.args.length !== slot.signature.params.length ||
          !e.args.every((arg, i) => typeEquals(arg.type, slot.signature.params[i]!))
        )
          return false;
        if (uses.has(e)) return false;
        uses.set(e, slot);
        return e.args.every(expr); // the only permitted use of this parameter as a value
      }
    }
    if (
      ((e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") &&
        byId.has(e.localId)) ||
      (e.kind === "closure" && e.captures.some((name) => byId.has(name)))
    )
      return false;
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => {
    if ((s.kind === "assign" || s.kind === "varDecl") && byId.has(s.localId)) return false;
    if (forEach && s.kind === "exprStmt") voidStatements.add(s.expr);
    return everyStmtChild(s, expr, stmt);
  };
  if (
    !helper.body.every(stmt) ||
    new Set([...uses.values()].map((x) => x.id)).size !== slots.length
  )
    return;
  return { helper, slots, uses, callers: new Map<Call, readonly Closure[]>() };
}

/** No representation changes on an exported/helper function value.
 * Require direct authored closures for every callback slot at every
 * callsite. A single lost/indirect/malformed use refutes the entire lane.
 * Checked activation and renderer must consume the same plan. */
export function proveClosedArrayCallbacks(
  mod: IrModule,
  filtersWithFreshResult: ReadonlySet<string> = new Set(),
  mapsWithFreshResult: ReadonlySet<string> = new Set(),
): ReadonlyMap<string, CheckedArrayCallbackPlan> {
  const plans = new Map<string, NonNullable<ReturnType<typeof inspectHelper>>>();
  if (
    mod.workers ||
    mod.workerThreads ||
    mod.prototypeOverrideArrayKinds?.length ||
    mod.foreignElementKeys?.length
  )
    return plans;
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  if (functions.size !== mod.functions.length) return plans;
  for (const fn of mod.functions) {
    const plan = inspectHelper(
      fn,
      mod.entry,
      filtersWithFreshResult.has(fn.name),
      mapsWithFreshResult.has(fn.name),
    );
    if (plan) plans.set(fn.name, plan);
  }
  if (plans.size === 0) return plans;
  const refuted = new Set<string>();
  const inspect = (e: IrExpr): boolean => {
    if (e.kind === "closure" && plans.has(e.fnName)) refuted.add(e.fnName);
    if (e.kind === "call") {
      const plan = plans.get(e.callee);
      if (plan) {
        const callbacks: Closure[] = [];
        let valid =
          e.args.length === plan.helper.params.length &&
          typeEquals(e.type, plan.helper.returnType) &&
          e.args.every((arg, i) => typeEquals(arg.type, plan.helper.params[i]!.type));
        for (const slot of plan.slots) {
          const callback = e.args[slot.index];
          const target = callback?.kind === "closure" ? functions.get(callback.fnName) : undefined;
          if (
            callback?.kind !== "closure" ||
            callback.adapts ||
            !target ||
            !eligible(target) ||
            target.params.length !== slot.signature.params.length ||
            (target.captures?.length ?? 0) !== callback.captures.length ||
            !typeEquals(target.returnType, slot.signature.ret) ||
            !target.params.every((p, i) => typeEquals(p.type, slot.signature.params[i]!))
          ) {
            valid = false;
          } else callbacks.push(callback);
        }
        if (!valid || plan.callers.has(e)) refuted.add(e.callee);
        else plan.callers.set(e, callbacks);
      }
    }
    return everyExprChild(e, inspect, stmt);
  };
  const stmt = (s: IrStmt): boolean => everyStmtChild(s, inspect, stmt);
  for (const f of mod.functions) {
    if (f.jsEntry && plans.has(f.jsEntry)) refuted.add(f.jsEntry);
    f.body.every(stmt);
  }
  for (const [name, plan] of plans)
    if (refuted.has(name) || plan.callers.size === 0) plans.delete(name);
  return plans;
}
