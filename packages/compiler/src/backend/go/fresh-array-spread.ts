import { type IrExpr, type IrType, type IrFunction, typeEquals } from "../../ir/ir.js";

type Append =
  | { kind: "value"; expression: IrExpr }
  | { kind: "denseRead"; source: IrExpr; index: number }
  | { kind: "choice"; cond: IrExpr; yes: Append[]; no: Append[] };

/** Prove spread density before emitting direct append operations.
 * A fresh temporary literal or branch cannot expose its Array identity.
 * A closed local source keeps its original evaluation and stored values;
 * only the new array receives those already-evaluated elements. */
export function freshArraySpread(e: IrExpr, fn?: IrFunction): Append[] | undefined {
  if (e.kind !== "arrayLit" || !e.spreads?.length || e.type.kind !== "array") return;
  const element: IrType = e.type.elem;
  const current =
    fn?.body.findIndex((s) =>
      s.kind === "return" || s.kind === "assign"
        ? s.value === e
        : s.kind === "varDecl" && s.init === e,
    ) ?? -1;
  function refs(node: unknown, id: string): number {
    if (typeof node === "string") return node === id ? 1 : 0;
    if (node === null || typeof node !== "object") return 0;
    let count = 0;
    for (const child of Object.values(node)) {
      count += refs(child, id);
      if (count > 3) break;
    }
    return count;
  }

  let fuel = 256;
  function literal(value: IrExpr, level: number): Append[] | undefined {
    if (
      --fuel < 0 ||
      level > 16 ||
      value.type.kind !== "array" ||
      value.type.optionalElements ||
      !typeEquals(value.type.elem, element)
    )
      return;
    if (value.kind === "ternary" && value.cond.type.kind === "bool") {
      const yes = literal(value.then, level + 1);
      const no = literal(value.else_, level + 1);
      if (yes === undefined || no === undefined) return;
      return [{ kind: "choice", cond: value.cond, yes, no }];
    }
    if (value.kind === "varRef" && fn && current > 0) {
      const local = fn.locals.find((l) => l.id === value.localId);
      const before = fn.body
        .slice(0, current)
        .find((stmt) => stmt.kind === "varDecl" && stmt.localId === value.localId);
      if (
        !local ||
        local.mutable ||
        local.boxed ||
        local.tdz ||
        !typeEquals(local.type, value.type) ||
        before?.kind !== "varDecl" ||
        before.init?.kind !== "arrayLit" ||
        before.init.spreads?.length ||
        !typeEquals(before.init.type, value.type) ||
        before.init.elems.some((item) => !typeEquals(item.type, element)) ||
        refs(fn, value.localId) !== 3
      )
        return;
      fuel -= before.init.elems.length;
      if (fuel < 0) return;
      return before.init.elems.map((_, index) => ({ kind: "denseRead", source: value, index }));
    }
    if (value.kind !== "arrayLit") return;
    const indexes = new Set(value.spreads ?? []);
    if (
      [...indexes].some((i) => !Number.isInteger(i) || i < 0 || i >= value.elems.length) ||
      indexes.size !== (value.spreads?.length ?? 0)
    )
      return;
    const plan: Append[] = [];
    for (const [i, child] of value.elems.entries()) {
      if (--fuel < 0) return;
      if (indexes.has(i)) {
        const flatten = literal(child, level + 1);
        if (flatten === undefined) return;
        plan.push(...flatten);
      } else {
        if (!typeEquals(child.type, element)) return;
        plan.push({ kind: "value", expression: child });
      }
    }
    return plan;
  }
  return literal(e, 0);
}
