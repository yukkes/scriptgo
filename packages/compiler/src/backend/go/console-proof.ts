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
export function makeConsoleProof(
  mod: IrModule,
  isClosedMap: (callee: string) => boolean,
  isClosedLabel: (e: IrExpr) => boolean = () => false,
) {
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

  // A pinned indexed read either returns a plain text member or
  // undefined. Match its actual guard and typed projector before using
  // it to certify the console formatter's unformatted branch.
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const optionalText = (e: IrExpr) => {
    if (e.type.kind !== "union") return;
    const u = unions.get(e.type.unionId);
    if (u?.discriminant || u?.arms.length !== 2) return;
    const text = u.arms.findIndex((a) => a.kind === "string");
    if (text >= 0 && u.arms[1 - text]?.kind === "undefinedT") return { u, text };
  };
  function readsOptionalText(e: IrExpr): e is Extract<IrExpr, { kind: "call" }> {
    if (e.kind !== "call" || e.args.length !== 2 || !e.callee.startsWith("%arr.idxOr."))
      return false;
    const tags = optionalText(e);
    const f = definitions.get(e.callee);
    const a = f?.params[0];
    const i = f?.params[1];
    const b = f?.body[0];
    if (
      !tags ||
      !f ||
      !a ||
      !i ||
      f.params.length !== 2 ||
      f.body.length !== 1 ||
      f.async ||
      f.generator ||
      f.captures?.length ||
      f.classCaptures?.length ||
      b?.kind !== "return" ||
      b.awaited ||
      a.type.kind !== "array" ||
      a.type.elem.kind !== "string" ||
      i.type.kind !== "f64" ||
      b.value?.kind !== "ternary" ||
      b.value.cond.kind !== "bin" ||
      b.value.cond.op !== "===" ||
      b.value.cond.left.kind !== "arrayState" ||
      !ref(b.value.cond.left.arr, a.localId) ||
      !ref(b.value.cond.left.index, i.localId) ||
      b.value.cond.right.kind !== "numLit" ||
      b.value.cond.right.value !== 1 ||
      b.value.then.kind !== "unionWrap" ||
      b.value.then.unionId !== tags.u.id ||
      b.value.then.tag !== tags.text ||
      b.value.then.value.kind !== "arrayGet" ||
      !ref(b.value.then.value.arr, a.localId) ||
      !ref(b.value.then.value.index, i.localId) ||
      b.value.else_.kind !== "unionWrap" ||
      b.value.else_.unionId !== tags.u.id ||
      b.value.else_.tag !== 1 - tags.text ||
      b.value.else_.value.kind !== "unitLit" ||
      b.value.else_.value.unit !== "undefined"
    )
      return false;
    return true;
  }

  function plainFormatter(e: IrExpr, source: string): boolean {
    if (
      e.kind !== "call" ||
      !e.callee.startsWith("%util.fmtv.") ||
      e.type.kind !== "string" ||
      e.args.length !== 1 ||
      !ref(e.args[0], source)
    )
      return false;
    const inner = e.args[0]!;
    if (inner.type.kind !== "union") return false;
    const u = unions.get(inner.type.unionId);
    if (
      !u ||
      u.discriminant ||
      !u.arms.every((x) => ["f64", "string", "bool", "nullT", "undefinedT"].includes(x.kind))
    )
      return false;
    const f = definitions.get(e.callee);
    const param = f?.params[0];
    if (
      !f ||
      !param ||
      param.type.kind !== "union" ||
      param.type.unionId !== u.id ||
      f.body.length !== u.arms.length + 1 ||
      f.params.length !== 1 ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.returnType.kind !== "string"
    )
      return false;
    const seen = new Set<number>();
    for (const s of f.body.slice(0, -1)) {
      if (
        s.kind !== "if" ||
        s.cond.kind !== "unionIsTag" ||
        s.cond.unionId !== u.id ||
        s.cond.negated ||
        !ref(s.cond.value, param.localId) ||
        s.then.length !== 1 ||
        s.else_ !== null ||
        seen.has(s.cond.tag)
      )
        return false;
      const result = s.then[0],
        arm = u.arms[s.cond.tag];
      if (!arm || result?.kind !== "return" || result.awaited || !result.value) return false;
      const v = result.value;
      if (arm.kind === "nullT" || arm.kind === "undefinedT") {
        if (v.kind !== "strLit" || v.value !== (arm.kind === "nullT" ? "null" : "undefined"))
          return false;
      } else {
        const payload =
          arm.kind === "string"
            ? v
            : v.kind === "libCall" &&
                v.fn === (arm.kind === "f64" ? "insp.f64" : "insp.bool") &&
                v.args.length === 1
              ? v.args[0]
              : v.kind === "toString" && arm.kind === "bool"
                ? v.operand
                : undefined;
        if (
          payload?.kind !== "unionNarrow" ||
          payload.unionId !== u.id ||
          payload.tag !== s.cond.tag ||
          !ref(payload.value, param.localId) ||
          payload.type.kind !== arm.kind
        )
          return false;
      }
      seen.add(s.cond.tag);
    }
    const fallback = f.body.at(-1);
    return (
      seen.size === u.arms.length &&
      fallback?.kind === "return" &&
      !fallback.awaited &&
      fallback.value?.kind === "strLit" &&
      fallback.value.value === ""
    );
  }

  function boundedTextMapReturns(e: Extract<IrExpr, { kind: "call" }>): boolean {
    if (!isClosedMap(e.callee)) return false;
    const target = definitions.get(e.callee);
    const param = target?.params[0];
    const last = target?.body.at(-1);
    if (
      !e.callee.startsWith("%arr.loop.") ||
      !target ||
      !param ||
      target.params.length !== 1 ||
      target.async ||
      target.generator ||
      target.captures?.length ||
      target.classCaptures?.length ||
      param.type.kind !== "array" ||
      !["f64", "bool"].includes(param.type.elem.kind) ||
      target.returnType.kind !== "array" ||
      target.returnType.elem.kind !== "string" ||
      last?.kind !== "return" ||
      last.value?.kind !== "varRef"
    )
      return false;
    const id = last.value.localId;
    const init = target.body.find((s) => s.kind === "varDecl" && s.localId === id);
    if (
      init?.kind !== "varDecl" ||
      init.init?.kind !== "arrayLit" ||
      init.init.elems.length !== 0 ||
      init.init.spreads?.length ||
      init.init.type.kind !== "array" ||
      init.init.type.elem.kind !== "string"
    )
      return false;
    function stmt(node: IrStmt): boolean {
      if (node.kind === "return") return node === last;
      if ("localId" in node && node.localId === id && node !== init) return false;
      if (node.kind === "arraySet" && ref(node.arr, id))
        return expr(node.index) && expr(node.value) && noPercent(node.value, target!, new Set());
      if (node.kind === "arraySetLength" && ref(node.arr, id)) return expr(node.length);
      if (node.kind === "arraySetUndefined" && ref(node.arr, id)) return expr(node.index);
      return everyStmtChild(node, expr, stmt);
    }
    function expr(node: IrExpr): boolean {
      if (
        (node.kind === "varRef" || node.kind === "assignExpr" || node.kind === "incDec") &&
        node.localId === id
      )
        return false;
      if ((node.kind === "closure" || node.kind === "classRef") && node.captures?.includes(id))
        return false;
      return everyExprChild(node, expr, stmt);
    }
    return target.body.every(stmt);
  }
  const safeArrayMemo = new Map<string, boolean>();
  function textArrayNoPercent(e: IrExpr, owner: IrFunction, use: IrExpr): boolean {
    if (mod.prototypeOverrideArrayKinds?.length) return false;
    if (e.kind === "arrayLit")
      return (
        !e.spreads?.length &&
        e.type.kind === "array" &&
        e.type.elem.kind === "string" &&
        e.elems.every((v) => v.kind === "strLit" && !v.value.includes("%"))
      );
    if (e.kind === "call") return boundedTextMapReturns(e);
    if (e.kind !== "varRef") return false;
    const id = e.localId,
      global = globals.get(id),
      init = globalUse.get(id);
    if (
      !global ||
      global.mutable ||
      global.tdz ||
      global.initFlag !== undefined ||
      init?.first === undefined ||
      init.later.length !== 0 ||
      init.fn !== owner
    )
      return false;
    const initAt = owner.body.findIndex((s) => {
      const t = s.kind === "block" && s.body.length === 1 && !s.labels?.length ? s.body[0] : s;
      return t?.kind === "assign" && t.localId === id && t.value === init.first;
    });
    const useAt = owner.body.findIndex((s) => s.kind === "exprStmt" && s.expr === use);
    if (initAt < 0 || useAt <= initAt) return false;
    const existing = safeArrayMemo.get(id);
    if (existing !== undefined) return existing;
    if (!textArrayNoPercent(init.first, owner, use)) return false;
    function walk(v: IrExpr): boolean {
      if (readsOptionalText(v) && ref(v.args[0], id)) return v.args.slice(1).every(walk);
      if (
        v.kind === "arrIntrinsic" &&
        v.method === "length" &&
        ref(v.receiver, id) &&
        v.args.length === 0
      )
        return true;
      if (
        (v.kind === "varRef" || v.kind === "assignExpr" || v.kind === "incDec") &&
        v.localId === id
      )
        return false;
      if ((v.kind === "closure" || v.kind === "classRef") && v.captures?.includes(id)) return false;
      return everyExprChild(v, walk, stmt);
    }
    function stmt(t: IrStmt): boolean {
      return everyStmtChild(t, walk, stmt);
    }
    const safe = mod.functions.every((f) => f.body.every(stmt));
    safeArrayMemo.set(id, safe);
    return safe;
  }
  const safeOptionalText = (e: IrExpr, owner: IrFunction, use: IrExpr): boolean =>
    readsOptionalText(e) && textArrayNoPercent(e.args[0]!, owner, use);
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
      case "fieldGet":
        return isClosedLabel(e);
      case "strConcat":
      case "logical":
        return child(e.left) && child(e.right);
      case "ternary":
        return child(e.then) && child(e.else_);
      case "toString":
        return e.operand.type.kind === "f64" || e.operand.type.kind === "bool";
      case "jsonStringify":
        return ["bool", "f64", "nullT"].includes(e.value.type.kind) || child(e.value);
      case "arrIntrinsic":
        return (
          isClosedLabel(e) ||
          (!mod.prototypeOverrideArrayKinds?.length &&
            e.method === "join" &&
            e.args.length === 1 &&
            child(e.args[0]!) &&
            e.receiver.kind === "arrayLit" &&
            !e.receiver.spreads?.length &&
            e.receiver.elems.every(
              (v) => v.type.kind === "f64" || v.type.kind === "bool" || child(v),
            ))
        );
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
  return (
    e: IrExpr,
    fn: IrFunction,
  ):
    | {
        args: IrExpr[];
        percentFree: boolean;
        rawFormat?: boolean;
        typedSnapshots?: IrExpr[];
        snapshots?: IrStmt[];
      }
    | undefined => {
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
      (branch.cond.fn !== "insp.formatSpecifies" && branch.cond.fn !== "insp.formatSpecifiesDyn") ||
      branch.cond.args.length !== 1 ||
      !(branch.cond.fn === "insp.formatSpecifies"
        ? ref(branch.cond.args[0], first.localId)
        : branch.cond.args[0]?.kind === "dynFrom" &&
          ref(branch.cond.args[0].value, first.localId)) ||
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
      !plain.expr.args.every((arg, i) =>
        branch.cond.kind === "libCall" && branch.cond.fn === "insp.formatSpecifies"
          ? ref(arg, initializers[i]!.localId) || plainFormatter(arg, initializers[i]!.localId)
          : (["f64", "bool", "string"].includes(initializers[i]!.init!.type.kind) &&
              ref(arg, initializers[i]!.localId)) ||
            plainFormatter(arg, initializers[i]!.localId),
      )
    )
      return;
    const packet = formatted.expr.args[0].args;
    const exactPacket =
      packet.length === 1 &&
      packet[0]?.kind === "arrayLit" &&
      !packet[0].spreads?.length &&
      packet[0].elems.length === initializers.length &&
      packet[0].elems.every(
        (v, i) => v.kind === "dynFrom" && ref(v.value, initializers[i]!.localId),
      );
    if (branch.cond.fn === "insp.formatSpecifiesDyn") {
      if (!exactPacket) return;
      remaining = 512;
      return {
        args: plain.expr.args,
        percentFree: safeOptionalText(first.init!, fn, e),
        typedSnapshots: initializers.map((s) => ({
          kind: "varRef",
          localId: s.localId,
          type: s.init!.type,
          loc: s.init!.loc,
        })),
        snapshots: initializers,
      };
    }
    if (!plain.expr.args.every((v, i) => ref(v, initializers[i]!.localId))) {
      if (!exactPacket) return;
      return {
        args: plain.expr.args,
        percentFree: false,
        snapshots: initializers,
        typedSnapshots: initializers.map((s) => ({
          kind: "varRef",
          localId: s.localId,
          type: s.init!.type,
          loc: s.init!.loc,
        })),
      };
    }
    const args = initializers.map((s) => s.init!);
    // Conservatively refuse if an unusually large expression exhausts the
    // proof budget; this can change only what is accepted, not stdout.
    remaining = 512;
    return { args, percentFree: noPercent(args[0]!, fn, new Set()), rawFormat: exactPacket };
  };
}
