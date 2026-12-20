import { type IrExpr, type IrStmt, type IrModule, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

/** Project a scalar retag only under its matching immediate guard. A
 * pure truthiness guard can also remove an unobserved narrowing helper;
 * an internal tag branch keeps all other arms and the helper itself. */
export function guardedUnionRetags(mod: IrModule) {
  const proven = new Map<IrExpr, IrExpr>();
  const fns = new Map(mod.functions.map((f) => [f.name, f]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const counts = new Map<string, number>();
  function direct(e: IrExpr): void {
    if (
      e.kind !== "ternary" ||
      e.cond.kind !== "toBool" ||
      e.cond.operand.kind !== "varRef" ||
      e.cond.operand.type.kind !== "union" ||
      e.then.kind !== "arrayLit" ||
      e.then.spreads?.length ||
      e.then.elems.length !== 1
    )
      return;
    const source = e.cond.operand;
    const srcType = source.type;
    if (srcType.kind !== "union") return;
    const src = unions.get(srcType.unionId);
    const call = e.then.elems[0];
    if (
      src?.discriminant ||
      src?.arms.length !== 2 ||
      call?.kind !== "call" ||
      !call.callee.startsWith("%union.retag.") ||
      call.args.length !== 1 ||
      call.args[0]?.kind !== "varRef" ||
      call.args[0].localId !== source.localId ||
      !typeEquals(call.args[0].type, srcType) ||
      call.type.kind !== "union"
    )
      return;
    const live = src.arms.findIndex(
      (a) => a.kind === "string" || a.kind === "f64" || a.kind === "bool",
    );
    if (live < 0 || src.arms[1 - live]?.kind !== "undefinedT") return;
    const dst = unions.get(call.type.unionId);
    const fn = fns.get(call.callee);
    if (
      !fn ||
      fn.async ||
      fn.generator ||
      fn.captures?.length ||
      fn.classCaptures?.length ||
      dst === undefined ||
      dst.discriminant ||
      fn.params.length !== 1 ||
      fn.body.length !== 3 ||
      !typeEquals(fn.params[0]!.type, srcType) ||
      !typeEquals(fn.returnType, call.type)
    )
      return;
    const [selected, absent, invalid] = fn.body;
    const param = fn.params[0]!.localId;
    function guard(q: IrStmt | undefined, tag: number) {
      if (
        q?.kind !== "if" ||
        q.else_ !== null ||
        q.then.length !== 1 ||
        q.cond.kind !== "unionIsTag" ||
        q.cond.unionId !== src!.id ||
        q.cond.tag !== tag ||
        q.cond.negated ||
        q.cond.value.kind !== "varRef" ||
        q.cond.value.localId !== param
      )
        return;
      return q.then[0];
    }
    const kept = guard(selected, live);
    const rejected = guard(absent, 1 - live);
    if (
      kept?.kind !== "return" ||
      kept.awaited ||
      kept.value?.kind !== "unionWrap" ||
      kept.value.unionId !== dst.id ||
      !typeEquals(kept.value.type, call.type) ||
      kept.value.value.kind !== "unionNarrow" ||
      kept.value.value.unionId !== src.id ||
      kept.value.value.tag !== live ||
      kept.value.value.value.kind !== "varRef" ||
      kept.value.value.value.localId !== param ||
      rejected?.kind !== "throw" ||
      invalid?.kind !== "throw"
    )
      return;
    const chosen = src.arms[live]!;
    if (
      dst.arms[kept.value.tag] === undefined ||
      !typeEquals(dst.arms[kept.value.tag]!, chosen) ||
      !typeEquals(kept.value.value.type, chosen)
    )
      return;
    const narrow = { ...kept.value.value, value: call.args[0], loc: call.loc };
    proven.set(call, { ...kept.value, value: narrow, loc: call.loc });
    counts.set(call.callee, (counts.get(call.callee) ?? 0) + 1);
  }
  // Preserve the helper and all of its rejecting arms. Inside an
  // immediate, positive scalar tag branch, a one-entry partial retag
  // only represents the already selected source tag.
  let directLocals: ReadonlySet<string> = new Set();
  function partial(node: IrStmt): void {
    if (
      node.kind !== "if" ||
      node.cond.kind !== "unionIsTag" ||
      node.cond.negated ||
      node.cond.value.kind !== "varRef" ||
      !directLocals.has(node.cond.value.localId) ||
      node.then.length !== 1
    )
      return;
    const guard = node.cond;
    const source = guard.value;
    const exit = node.then[0];
    const retag = exit?.kind === "return" && !exit.awaited ? exit.value : undefined;
    if (
      retag?.kind !== "unionRetype" ||
      retag.tags.length !== 1 ||
      retag.fromId !== guard.unionId ||
      source.type.kind !== "union" ||
      source.type.unionId !== retag.fromId ||
      retag.value.kind !== "varRef" ||
      source.kind !== "varRef" ||
      source.localId !== retag.value.localId ||
      !typeEquals(source.type, retag.value.type) ||
      retag.type.kind !== "union" ||
      retag.type.unionId !== retag.unionId
    )
      return;
    const from = unions.get(retag.fromId);
    const to = unions.get(retag.unionId);
    const tag = retag.tags[0]!;
    const arm = from?.arms[guard.tag];
    const into = to?.arms[tag];
    const scalar = new Set(["f64", "string", "bool", "undefinedT", "nullT"]);
    if (
      !from ||
      !to ||
      from.discriminant ||
      to.discriminant ||
      !arm ||
      !into ||
      !typeEquals(arm, into) ||
      !from.arms.every((t) => scalar.has(t.kind)) ||
      !to.arms.every((t) => scalar.has(t.kind)) ||
      !["f64", "string", "bool"].includes(arm.kind)
    )
      return;
    proven.set(retag, {
      kind: "unionWrap",
      unionId: retag.unionId,
      tag,
      type: retag.type,
      loc: retag.loc,
      value: {
        kind: "unionNarrow",
        unionId: retag.fromId,
        tag: guard.tag,
        value: retag.value,
        type: arm,
        loc: retag.loc,
      },
    });
  }
  function e(node: IrExpr): boolean {
    direct(node);
    return everyExprChild(node, e, s);
  }
  function s(node: IrStmt): boolean {
    partial(node);
    return everyStmtChild(node, e, s);
  }
  for (const fn of mod.functions) {
    directLocals = new Set(fn.locals.filter((l) => !l.boxed && !l.tdz).map((l) => l.id));
    fn.body.every(s);
  }
  const skipped = new Set<string>();
  if (counts.size > 0) {
    // A synthetic helper remains required if anything else references
    // it, including an unknown JSON-safe IR node or metadata slot.
    const occurrences = new Map<string, number>();
    function count(node: unknown): void {
      if (typeof node === "string") {
        if (counts.has(node)) occurrences.set(node, (occurrences.get(node) ?? 0) + 1);
      } else if (node !== null && typeof node === "object") {
        for (const child of Object.values(node)) count(child);
      }
    }
    count(mod);
    for (const [name, n] of counts) {
      if (occurrences.get(name) === n + 1) skipped.add(name);
    }
  }
  for (const c of proven.keys()) {
    if (c.kind !== "unionRetype" && (c.kind !== "call" || !skipped.has(c.callee))) proven.delete(c);
  }
  return { proven, skipped };
}
