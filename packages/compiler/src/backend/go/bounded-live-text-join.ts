import { type IrExpr, type IrFunction, type IrModule, type IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { unwrapStraightStatement } from "./set-array-seed.js";
import { freshArraySpread } from "./fresh-array-spread.js";

type Bounds = { count: number; units: number };
type TextJoin = { receiver: IrExpr; separator: IrExpr };
const Limit = 16 * 1024 * 1024;
const CountLimit = 256;

// Includes scientific or fixed-point spellings of all IEEE-754 doubles.
export const maxNumberTextUnits = 400;

export function boundedFreshJoin(
  e: IrExpr,
  counts: ReadonlyMap<IrExpr, number>,
  maxText: ReadonlyMap<IrExpr, number>,
): (TextJoin & { helper: "JoinBoundedNumberArray" | "JoinBoundedTextArray" }) | undefined {
  if (
    e.kind !== "arrIntrinsic" ||
    e.method !== "join" ||
    e.type.kind !== "string" ||
    e.receiver.kind !== "call" ||
    e.receiver.type.kind !== "array" ||
    e.receiver.type.optionalElements ||
    e.args.length !== 1
  )
    return;
  const receiver = e.receiver;
  const separator = e.args[0];
  const count = counts.get(receiver);
  if (separator?.kind !== "strLit" || count === undefined || count > CountLimit) return;
  const numeric = e.receiver.type.elem.kind === "f64";
  const units = numeric
    ? maxNumberTextUnits
    : e.receiver.type.elem.kind === "string"
      ? maxText.get(receiver)
      : undefined;
  if (
    units === undefined ||
    units * count + Math.max(0, count - 1) * separator.value.length > Limit
  )
    return;
  return {
    receiver,
    separator,
    helper: numeric ? "JoinBoundedNumberArray" : "JoinBoundedTextArray",
  };
}

/** Proves the result bound and closed receiver of typed text joins.
 * Accepted arrays are fresh returns or immutable globals with one
 * dominating initializer and only length/join observations. */
export function boundedLiveTextJoin(mod: IrModule): Map<IrExpr, TextJoin> {
  const joins = new Map<IrExpr, TextJoin>();
  if (mod.prototypeOverrideArrayKinds?.length) return joins;
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  const globals = new Set(
    mod.globals
      ?.filter(
        (g) =>
          g.mutable === false &&
          !g.tdz &&
          g.initFlag === undefined &&
          g.type.kind === "array" &&
          !g.type.optionalElements &&
          g.type.elem.kind === "string",
      )
      .map((g) => g.id),
  );

  function text(e: IrExpr, params: ReadonlyMap<string, number>, depth: number): number | undefined {
    if (depth > 12) return;
    switch (e.kind) {
      case "strLit":
        return e.value.length;
      case "varRef":
        return params.get(e.localId);
      case "unionWrap":
        if (e.value.kind === "unitLit") return 0;
        return text(e.value, params, depth + 1);
      case "unionNarrow":
        return e.type.kind === "string" ? text(e.value, params, depth + 1) : undefined;
      case "strConcat": {
        const left = text(e.left, params, depth + 1);
        const right = text(e.right, params, depth + 1);
        return left !== undefined && right !== undefined && left + right <= Limit
          ? left + right
          : undefined;
      }
      default:
        return;
    }
  }

  // The proof cannot use argument-derived text bounds if evaluating a
  // condition may write new values into those bindings.
  function pureCondition(e: IrExpr, parameters: ReadonlyMap<string, number>): boolean {
    if (e.kind === "boolLit" || e.kind === "numLit" || e.kind === "strLit" || e.kind === "unitLit")
      return true;
    if (e.kind === "varRef") return parameters.has(e.localId);
    if (e.kind === "toBool") return pureCondition(e.operand, parameters);
    return false;
  }

  function array(
    e: IrExpr,
    params: ReadonlyMap<string, number>,
    depth: number,
  ): Bounds | undefined {
    if (
      depth > 12 ||
      e.type.kind !== "array" ||
      e.type.optionalElements ||
      e.type.elem.kind !== "string"
    )
      return;
    if (e.kind === "call") {
      const spec = functions.get(e.callee);
      if (
        !spec ||
        spec.async ||
        spec.generator ||
        spec.captures?.length ||
        spec.classCaptures?.length ||
        spec.body.length !== 1 ||
        spec.params.length !== e.args.length ||
        spec.body[0]?.kind !== "return" ||
        spec.body[0].awaited ||
        spec.body[0].value === null
      )
        return;
      const child = new Map<string, number>();
      for (const [i, param] of spec.params.entries()) {
        const bound = text(e.args[i]!, params, depth + 1);
        if (bound === undefined) return;
        child.set(param.localId, bound);
      }
      return array(spec.body[0].value, child, depth + 1);
    }
    if (e.kind === "ternary") {
      if (!pureCondition(e.cond, params)) return;
      const yes = array(e.then, params, depth + 1);
      const no = array(e.else_, params, depth + 1);
      if (yes === undefined || no === undefined) return;
      return { count: Math.max(yes.count, no.count), units: Math.max(yes.units, no.units) };
    }
    if (e.kind !== "arrayLit") return;
    if (!e.spreads?.length) {
      if (e.elems.length > CountLimit) return;
      let units = 0;
      for (const elem of e.elems) {
        if (elem.type.kind !== "string") return;
        const bound = text(elem, params, depth + 1);
        if (bound === undefined || (units += bound) > Limit) return;
      }
      return { count: e.elems.length, units };
    }
    const plan = freshArraySpread(e);
    if (plan === undefined) return;
    function parts(append: NonNullable<typeof plan>, level: number): Bounds | undefined {
      if (level > 24) return;
      let count = 0,
        units = 0;
      for (const part of append) {
        if (part.kind === "value") {
          const bound = text(part.expression, params, depth + 1);
          if (bound === undefined) return;
          units += bound;
          count += 1;
        } else if (part.kind === "choice") {
          if (!pureCondition(part.cond, params)) return;
          const left = parts(part.yes, level + 1),
            right = parts(part.no, level + 1);
          if (left === undefined || right === undefined) return;
          units += Math.max(left.units, right.units);
          count += Math.max(left.count, right.count);
        } else {
          return;
        }
        if (count > CountLimit || units > Limit) return;
      }
      return { count, units };
    }
    return parts(plan, 0);
  }

  function fits(limit: Bounds, separator: string): boolean {
    return limit.units + Math.max(limit.count - 1, 0) * separator.length <= Limit;
  }
  function join(e: IrExpr): TextJoin | undefined {
    if (
      e.kind !== "arrIntrinsic" ||
      e.method !== "join" ||
      e.type.kind !== "string" ||
      e.args.length !== 1 ||
      e.args[0]?.kind !== "strLit"
    )
      return;
    const receiver = e.receiver;
    if (
      receiver.type.kind !== "array" ||
      receiver.type.optionalElements ||
      receiver.type.elem.kind !== "string"
    )
      return;
    return { receiver, separator: e.args[0] };
  }

  type Use = { owner: IrFunction; position: number; key?: IrExpr; plan?: TextJoin };
  type Global = {
    unsafe: boolean;
    writes: number;
    init?: { owner: IrFunction; position: number; value: IrExpr };
    uses: Use[];
  };
  const facts = new Map<string, Global>(
    [...globals].map((id) => [id, { unsafe: false, writes: 0, uses: [] }]),
  );
  // Gather all candidate global reads/writes in one pass. Other operations
  // may publish or change an array and therefore invalidate the proof.
  function walk(owner: IrFunction, position: number, root: IrStmt) {
    const escape = (id: string) => {
      const fact = facts.get(id);
      if (fact !== undefined) fact.unsafe = true;
    };
    const expr = (e: IrExpr): boolean => {
      if (e.kind === "arrIntrinsic" && e.receiver.kind === "varRef") {
        const fact = facts.get(e.receiver.localId);
        if (fact !== undefined) {
          if (e.method === "length" && e.args.length === 0) {
            fact.uses.push({ owner, position });
            return true;
          }
          const plan = join(e);
          if (plan !== undefined) {
            fact.uses.push({ owner, position, key: e, plan });
            return true;
          }
        }
      }
      if (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") escape(e.localId);
      if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(escape);
      const plan = join(e);
      if (plan !== undefined && plan.receiver.kind === "call" && plan.separator.kind === "strLit") {
        const bound = array(plan.receiver, new Map(), 0);
        if (bound !== undefined && fits(bound, plan.separator.value)) joins.set(e, plan);
      }
      return everyExprChild(e, expr, stmt);
    };
    const stmt = (s: IrStmt): boolean => {
      if ("localId" in s) {
        const fact = facts.get(s.localId);
        if (fact !== undefined) {
          if (s === unwrapStraightStatement(root) && s.kind === "assign") {
            fact.writes++;
            fact.init = { owner, position, value: s.value };
          } else escape(s.localId);
        }
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) escape(s.catchLocalId);
      return everyStmtChild(s, expr, stmt);
    };
    stmt(root);
  }
  for (const owner of mod.functions) {
    for (const cap of [...(owner.captures ?? []), ...(owner.classCaptures ?? [])]) {
      const f = facts.get(cap.localId);
      if (f !== undefined) f.unsafe = true;
    }
    owner.body.forEach((root, position) => walk(owner, position, root));
  }
  for (const { unsafe, writes, init, uses } of facts.values()) {
    if (
      unsafe ||
      writes !== 1 ||
      init === undefined ||
      !uses.some((u) => u.plan !== undefined) ||
      uses.some((u) => u.owner !== init.owner || u.position <= init.position)
    )
      continue;
    const bound = array(init.value, new Map(), 0);
    if (bound === undefined) continue;
    for (const { key, plan } of uses) {
      if (
        key !== undefined &&
        plan?.separator.kind === "strLit" &&
        fits(bound, plan.separator.value)
      )
        joins.set(key, plan);
    }
  }
  return joins;
}
