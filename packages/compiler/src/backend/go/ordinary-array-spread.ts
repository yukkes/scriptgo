import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { freshArraySpread } from "./fresh-array-spread.js";

type Part =
  | { kind: "value"; source: IrExpr }
  | { kind: "spread"; source: IrExpr; notIterable: string };

export type OrdinaryArraySpread = { element: IrType; parts: Part[] };

// The ordinary Go array representation has only native values, holes and
// own undefined. Admit named native operands, not opaque iterables,
// overridden prototypes, foreign elements or a reinterpreted element type.
// Prefer existing verified dense lanes before opting into state-2 writes.
export function ordinaryArraySpreads(mod: IrModule, dense: ReadonlyMap<IrExpr, unknown>) {
  const plans = new Map<IrExpr, OrdinaryArraySpread>();
  if (mod.prototypeOverrideArrayKinds?.length || mod.foreignElementKeys?.length) return plans;
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  for (const f of mod.functions) {
    const names = new Map(f.locals.map((l) => [l.id, l]));
    function collect(e: IrExpr): boolean {
      if (
        e.kind === "arrayLit" &&
        e.type.kind === "array" &&
        !e.type.optionalElements &&
        e.spreads?.length &&
        ["f64", "bool", "string", "record", "array"].includes(e.type.elem.kind) &&
        !dense.has(e) &&
        freshArraySpread(e, f) === undefined
      ) {
        const positions = new Set(e.spreads);
        const elem = e.type.elem;
        if (
          positions.size === e.spreads.length &&
          e.spreads.every((i) => Number.isInteger(i) && i >= 0 && i < e.elems.length)
        ) {
          const parts: Part[] = [];
          for (const [i, source] of e.elems.entries()) {
            if (!positions.has(i)) {
              if (!typeEquals(source.type, elem)) break;
              parts.push({ kind: "value", source });
              continue;
            }
            if (
              source.kind !== "varRef" ||
              source.type.kind !== "array" ||
              source.type.optionalElements ||
              !typeEquals(source.type.elem, elem)
            )
              break;
            const binding = names.get(source.localId) ?? globals.get(source.localId);
            if (
              !binding?.source ||
              binding.source.loc.file !== source.loc.file ||
              binding.tdz ||
              !typeEquals(binding.type, source.type) ||
              !/^[$A-Z_a-z][$A-Z_a-z0-9]*$/.test(binding.name)
            )
              break;
            parts.push({ kind: "spread", source, notIterable: binding.name + " is not iterable" });
          }
          if (parts.length === e.elems.length) plans.set(e, { element: elem, parts });
        }
      }
      return everyExprChild(e, collect, stmt);
    }
    function stmt(s: IrStmt): boolean {
      return everyStmtChild(s, collect, stmt);
    }
    f.body.every(stmt);
  }
  return plans;
}
