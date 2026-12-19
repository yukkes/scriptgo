import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Assignment = {
  first: IrExpr | undefined;
  later: (IrExpr | undefined)[];
  fn: IrFunction;
  declared: boolean;
};
type Usage = Map<string, Assignment>;

function ref(e: IrExpr | undefined, localId: string) {
  return e?.kind === "varRef" && e.localId === localId;
}

/** Inspect only a bounded static language of strings that cannot produce
 * a percent code unit. No runtime guard can lose formatting semantics. */
export function makeConsoleProof(mod: IrModule) {
  const definitions = new Map(mod.functions.map((f) => [f.name, f]));
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  const globalUse: Usage = new Map();
  const localUse = new Map<IrFunction, Usage>();
  const returns = new Map<IrFunction, IrExpr[]>();
  for (const fn of mod.functions) {
    const local: Usage = new Map();
    localUse.set(fn, local);
    const returned: IrExpr[] = [];
    returns.set(fn, returned);

    const store = (id: string, value?: IrExpr, declared = false) => {
      const usages = globals.has(id) ? globalUse : local;
      const prior = usages.get(id);
      if (prior === undefined) usages.set(id, { first: value, later: [], fn, declared });
      else prior.later.push(value);
    };
    const visitExpression = (e: IrExpr): boolean => {
      if (e.kind === "assignExpr") store(e.localId, e.value);
      if (e.kind === "incDec") store(e.localId);
      return everyExprChild(e, visitExpression, visitStatement);
    };
    const visitStatement = (s: IrStmt): boolean => {
      if (s.kind === "assign") store(s.localId, s.value);
      if (s.kind === "varDecl") store(s.localId, s.init ?? undefined, true);
      if (s.kind === "forOf") store(s.localId);
      if (s.kind === "tryCatch" && s.catchLocalId !== null) store(s.catchLocalId);
      if (s.kind === "return" && s.value !== null) returned.push(s.value);
      return everyStmtChild(s, visitExpression, visitStatement);
    };
    fn.body.every(visitStatement);
  }

  const active = new Set<string>();
  const safeReturns = new Map<string, boolean>();
  let remaining = 0;
  const noPercent = (
    e: IrExpr,
    fn: IrFunction,
    safeParams: ReadonlySet<string>,
    self?: string,
  ): boolean => {
    if (--remaining < 0 || e.type.kind !== "string") return false;
    const child = (arg: IrExpr) => noPercent(arg, fn, safeParams, self);
    switch (e.kind) {
      case "strLit":
        return !e.value.includes("%");
      case "strConcat":
      case "logical":
        return child(e.left) && child(e.right);
      case "ternary":
        return child(e.then) && child(e.else_);
      case "toString":
        return e.operand.type.kind === "f64" || e.operand.type.kind === "bool";
      case "jsonStringify":
        return ["bool", "f64", "nullT"].includes(e.value.type.kind) || child(e.value);
      case "strIntrinsic":
        if (e.method === "padStart" || e.method === "padEnd")
          return e.args.length === 2 && child(e.receiver) && child(e.args[1]!);
        return (
          ["charAt", "slice", "substring", "trim", "trimStart", "trimEnd", "toWellFormed"].includes(
            e.method,
          ) && child(e.receiver)
        );
      case "varRef": {
        if (e.localId === self) return true;
        const global = globals.get(e.localId);
        const table = global === undefined ? localUse.get(fn) : globalUse;
        const store = table?.get(e.localId);
        const local = fn.locals.find((l) => l.id === e.localId);
        if (global === undefined && fn.params.some((p) => p.localId === e.localId)) {
          // The incoming argument supplies a value even when a conditional
          // write never runs. A sole observed assignment cannot prove it.
          return safeParams.has(e.localId) && store === undefined && !local?.boxed;
        }
        if (
          store?.first === undefined ||
          local?.boxed ||
          global?.tdz ||
          global?.mutable ||
          (global !== undefined && global.initFlag !== undefined) ||
          (store.later.length !== 0 && (global !== undefined || !store.declared))
        )
          return false;
        const key = JSON.stringify(["write", store.fn.name, e.localId]);
        if (active.has(key)) return false;
        active.add(key);
        try {
          const params = global === undefined ? safeParams : new Set<string>();
          // A local initialized without '%' stays safe only when every
          // later write preserves the invariant assuming the old value.
          // Never propagate this temporary assumption while tracing other
          // bindings, or while analyzing a callee's own body.
          return (
            noPercent(store.first, store.fn, params) &&
            store.later.every(
              (value) => value !== undefined && noPercent(value, store.fn, params, e.localId),
            )
          );
        } finally {
          active.delete(key);
        }
      }
      case "call": {
        const target = definitions.get(e.callee);
        if (
          target === undefined ||
          target.returnType.kind !== "string" ||
          target.async ||
          target.generator ||
          target.tier === "dynamic" ||
          target.captures?.length ||
          target.classCaptures?.length ||
          target.params.length !== e.args.length
        )
          return false;
        const selected = target.params
          .map((p, i) => (child(e.args[i]!) ? p.localId : ""))
          .filter(Boolean);
        const key = JSON.stringify(["return", target.name, selected]);
        const cached = safeReturns.get(key);
        if (cached !== undefined) return cached;
        if (active.has(key)) return false;
        active.add(key);
        try {
          const values = returns.get(target) ?? [];
          const result =
            values.length !== 0 &&
            values.every((value) => noPercent(value, target, new Set(selected)));
          safeReturns.set(key, result);
          return result;
        } finally {
          active.delete(key);
        }
      }
      default:
        return false;
    }
  };

  /** The pinned frontend snapshots all operands and then branches on
   * insp.formatSpecifies. Take only the exact plain arm, and only when the
   * first snapshot is proven percent-free. */
  return (e: IrExpr, fn: IrFunction): { args: IrExpr[]; percentFree: boolean } | undefined => {
    if (
      e.kind !== "seqExpr" ||
      e.type.kind !== "void" ||
      e.generatorDelegate ||
      e.diverges ||
      e.result.kind !== "libCall" ||
      e.result.fn !== "console.noop" ||
      e.result.args.length !== 0 ||
      e.stmts.length < 3
    )
      return;
    const initializers = e.stmts.slice(0, -1);
    if (
      !initializers.every(
        (s): s is Extract<IrStmt, { kind: "varDecl" }> =>
          s.kind === "varDecl" && s.localId.startsWith("%formatArg.") && s.init !== null,
      )
    )
      return;
    const branch = e.stmts.at(-1);
    const [first] = initializers;
    if (
      first === undefined ||
      new Set(initializers.map((s) => s.localId)).size !== initializers.length ||
      branch?.kind !== "if" ||
      branch.cond.kind !== "libCall" ||
      branch.cond.fn !== "insp.formatSpecifies" ||
      branch.cond.args.length !== 1 ||
      !ref(branch.cond.args[0], first.localId) ||
      branch.else_?.length !== 1 ||
      branch.then.length !== 1
    )
      return;
    const [formatted] = branch.then;
    const [plain] = branch.else_;
    if (
      formatted?.kind !== "exprStmt" ||
      formatted.expr.kind !== "intrinsic" ||
      formatted.expr.name !== "console.log" ||
      formatted.expr.args.length !== 1 ||
      formatted.expr.args[0]?.kind !== "libCall" ||
      formatted.expr.args[0].fn !== "insp.formatPrimitives" ||
      plain?.kind !== "exprStmt" ||
      plain.expr.kind !== "intrinsic" ||
      plain.expr.name !== "console.log" ||
      plain.expr.args.length !== initializers.length ||
      !plain.expr.args.every((arg, i) => ref(arg, initializers[i]!.localId))
    )
      return;
    const args = initializers.map((s) => s.init!);
    // Conservatively refuse if an unusually large expression exhausts the
    // proof budget; this can change only what is accepted, not stdout.
    remaining = 512;
    return { args, percentFree: noPercent(args[0]!, fn, new Set()) };
  };
}
