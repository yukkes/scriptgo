import { type IrExpr, type IrType, typeEquals } from "../../ir/ir.js";

type Append =
  | { kind: "value"; expression: IrExpr }
  | { kind: "choice"; cond: IrExpr; yes: Append[]; no: Append[] };

/** Prove every spread operand is a non-escaping fresh dense literal
 * or a typed choice between them. Its temporary Array identity cannot
 * be observed, so the caller may append selected elements directly. */
export function freshArraySpread(e: IrExpr): Append[] | undefined {
  if (e.kind !== "arrayLit" || !e.spreads?.length || e.type.kind !== "array") return;
  const element: IrType = e.type.elem;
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
