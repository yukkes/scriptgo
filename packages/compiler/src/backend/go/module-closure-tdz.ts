import { type IrExpr, type IrModule, type IrStmt, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

/** Remove the TDZ check only for direct, once-initialized const function
 * bindings where every value use (including closure escapes) is accounted
 * for by a dominated read of the exact typed binding. */
export function initializedModuleClosures(mod: IrModule): ReadonlySet<string> {
  const proven = new Set<string>();
  const globals = new Map(
    (mod.globals ?? [])
      .filter((g) => g.tdz && !g.mutable && !g.initFlag && g.source && g.type.kind === "func")
      .map((g) => [g.id, g.type]),
  );
  if (globals.size === 0) return proven;
  const initializer = onceEnteredInitializer(mod);
  if (!initializer) return proven;
  const assigned = new Map<string, { node: IrStmt; index: number; count: number }>();
  const refused = new Set<string>();
  initializer.body.forEach((root, index) => {
    const s = unwrapStraightStatement(root);
    if (s.kind !== "assign" || !s.initializes || s.value.kind !== "closure") return;
    const t = globals.get(s.localId);
    if (!t || !typeEquals(t, s.value.type)) return;
    if (assigned.has(s.localId)) refused.add(s.localId);
    else assigned.set(s.localId, { node: s, index, count: 0 });
  });
  const escape = (id: string) => {
    if (assigned.has(id)) refused.add(id);
  };
  for (const owner of mod.functions) {
    [
      ...owner.params,
      ...owner.locals,
      ...(owner.captures ?? []),
      ...(owner.classCaptures ?? []),
    ].forEach((x) => escape("localId" in x ? x.localId : x.id));
    owner.body.forEach((top, index) => {
      function expr(e: IrExpr): boolean {
        if (e.kind === "varRef") {
          const init = assigned.get(e.localId);
          if (
            init &&
            (owner !== initializer ||
              index <= init.index ||
              !typeEquals(e.type, globals.get(e.localId)!))
          )
            refused.add(e.localId);
        }
        if (e.kind === "assignExpr" || e.kind === "incDec") escape(e.localId);
        if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(escape);
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if ("localId" in s) {
          const init = assigned.get(s.localId);
          if (init && init.node === s && owner === initializer && index === init.index)
            init.count++;
          else escape(s.localId);
        }
        if (s.kind === "tryCatch" && s.catchLocalId !== null) escape(s.catchLocalId);
        return everyStmtChild(s, expr, stmt);
      }
      stmt(top);
    });
  }
  for (const [id, fact] of assigned) if (!refused.has(id) && fact.count === 1) proven.add(id);
  return proven;
}
