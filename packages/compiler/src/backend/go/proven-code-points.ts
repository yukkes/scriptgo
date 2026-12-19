import type { IrExpr, IrModule, IrStmt } from "../../ir/ir.js";
import { analyzeIntegerRanges } from "../../ir/integer-ranges.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

export function isValidLiteralCodePoint(n: number): boolean {
  return Number.isInteger(n) && n >= 0 && n <= 0x10ffff;
}

/** Use the shared optimizer's integer interval at the actual operand read,
 * not a later value of a mutable local. Do not retain unrelated range facts. */
export function proveNonliteralCodePoints(mod: IrModule): ReadonlySet<IrExpr> {
  const result = new Set<IrExpr>();
  for (const fn of mod.functions) {
    const operands = new Set<IrExpr>();
    function expr(e: IrExpr): boolean {
      if (e.kind === "libCall" && e.fn === "string.fromCodePoint") {
        const pack = e.args[0];
        if (pack?.kind === "arrayLit" && !pack.spreads?.length && pack.elems.length <= 256) {
          for (const el of pack.elems)
            if (el.kind !== "numLit" && el.type.kind === "f64") operands.add(el);
        }
      }
      return everyExprChild(e, expr, stmt);
    }
    const stmt = (s: IrStmt): boolean => everyStmtChild(s, expr, stmt);
    fn.body.every(stmt);
    if (operands.size === 0) continue;
    const facts = analyzeIntegerRanges(fn);
    for (const operand of operands) {
      const range = facts.get(operand);
      if (range && range.min >= 0 && range.max <= 0x10ffff) result.add(operand);
    }
  }
  return result;
}
