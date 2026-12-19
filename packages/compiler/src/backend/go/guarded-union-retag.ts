import { type IrExpr, type IrStmt, type IrModule, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

/** Remove a narrowing helper only where a pure truthiness guard proves
 * its scalar input arm and no other IR reference observes the helper. */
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
  function e(node: IrExpr): boolean {
    direct(node);
    return everyExprChild(node, e, s);
  }
  function s(node: IrStmt): boolean {
    return everyStmtChild(node, e, s);
  }
  for (const fn of mod.functions) fn.body.every(s);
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
    if (c.kind !== "call" || !skipped.has(c.callee)) proven.delete(c);
  }
  return { proven, skipped };
}
