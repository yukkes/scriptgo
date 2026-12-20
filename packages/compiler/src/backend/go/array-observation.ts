import { type IrExpr, type IrModule, type IrStmt, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

/** Parameter modes are inferred from uses, not from helper suffixes.
 * An observing function cannot alias, return, capture or mutate the
 * parameter. Passing the selected element to a callback is permitted;
 * passing the array is not. Calls may use independently proved consuming
 * parameter modes. A cycle stays unproved rather than assuming purity. */
export function arrayObservers(mod: IrModule): ReadonlyMap<string, ReadonlySet<number>> {
  const observations = new Map<string, Set<number>>();
  const definitions = new Map(mod.functions.map((f) => [f.name, f]));
  if (mod.prototypeOverrideArrayKinds?.length) return observations;
  type Call = Extract<IrExpr, { kind: "call" }>;
  const escaping = new Set<string>();
  const callers = new Map<string, Call[]>();
  function recordCall(e: IrExpr): boolean {
    if (e.kind === "closure") escaping.add(e.fnName);
    if (e.kind === "call") {
      const sites = callers.get(e.callee);
      if (sites) sites.push(e);
      else callers.set(e.callee, [e]);
    }
    return everyExprChild(e, recordCall, recordStmt);
  }
  function recordStmt(s: IrStmt): boolean {
    return everyStmtChild(s, recordCall, recordStmt);
  }
  for (const f of mod.functions) f.body.every(recordStmt);
  const unmoved = new Map<string, Set<string>>();
  for (const f of mod.functions) {
    const callbacks = new Set(
      f.params.flatMap((p) =>
        p.type.kind === "func" && !f.locals.find((l) => l.id === p.localId)?.boxed
          ? [p.localId]
          : [],
      ),
    );
    function changes(e: IrExpr): boolean {
      if (e.kind === "assignExpr" || e.kind === "incDec") callbacks.delete(e.localId);
      if (e.kind === "closure" || e.kind === "classRef")
        e.captures?.forEach((id) => callbacks.delete(id));
      return everyExprChild(e, changes, changesStmt);
    }
    function changesStmt(s: IrStmt): boolean {
      if ("localId" in s) callbacks.delete(s.localId);
      if (s.kind === "tryCatch" && s.catchLocalId !== null) callbacks.delete(s.catchLocalId);
      return everyStmtChild(s, changes, changesStmt);
    }
    f.body.every(changesStmt);
    if (callbacks.size) unmoved.set(f.name, callbacks);
  }
  let changed = true;
  const candidates = mod.functions.flatMap((f) => {
    if (f.async || f.generator || f.tier || f.classCaptures?.length) return [];
    return f.params.flatMap((p, i) =>
      p.type.kind === "array" && !p.type.optionalElements ? [{ f, p, i }] : [],
    );
  });
  for (let round = 0; changed && round < 8; round++) {
    changed = false;
    for (const { f, p, i } of candidates) {
      if (observations.get(f.name)?.has(i)) continue;
      const direct = (e: IrExpr) =>
        e.kind === "varRef" && e.localId === p.localId && typeEquals(e.type, p.type);
      function expr(e: IrExpr): boolean {
        if (
          (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") &&
          e.localId === p.localId
        )
          return false;
        if ((e.kind === "closure" || e.kind === "classRef") && e.captures?.includes(p.localId))
          return false;
        if (
          (e.kind === "arrayGet" || e.kind === "arrayHas" || e.kind === "arrayState") &&
          direct(e.arr)
        )
          return expr(e.index);
        if (
          e.kind === "arrIntrinsic" &&
          e.method === "length" &&
          !e.args.length &&
          direct(e.receiver)
        )
          return true;
        if (
          e.kind === "callValue" &&
          !e.receiver &&
          !e.untyped &&
          e.callee.kind === "varRef" &&
          f.name.startsWith("%arr.") &&
          f.name !== mod.entry &&
          !escaping.has(f.name) &&
          unmoved.get(f.name)?.has(e.callee.localId)
        ) {
          const id = e.callee.localId;
          const at = f.params.findIndex((x) => x.localId === id);
          const sites = callers.get(f.name);
          if (at >= 0 && sites?.length) {
            return e.args.every((arg, index) => {
              if (!direct(arg)) return expr(arg);
              return sites.every((site) => {
                const cb = site.args[at];
                if (cb?.kind !== "closure" || cb.adapts) return false;
                const target = definitions.get(cb.fnName);
                return (
                  !!target?.params[index] &&
                  typeEquals(target.params[index]!.type, p.type) &&
                  !!observations.get(cb.fnName)?.has(index)
                );
              });
            });
          }
        }
        if (e.kind === "call") {
          const open = definitions.get(e.callee),
            known = observations.get(e.callee);
          if (!open || !known || open.params.length !== e.args.length) return e.args.every(expr);
          return e.args.every((parameter, at) =>
            direct(parameter) && known.has(at) && typeEquals(open.params[at]!.type, p.type)
              ? true
              : expr(parameter),
          );
        }
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if ("localId" in s && s.localId === p.localId) return false;
        if (s.kind === "tryCatch" && s.catchLocalId === p.localId) return false;
        return everyStmtChild(s, expr, stmt);
      }
      if (!f.body.every(stmt)) continue;
      const found = observations.get(f.name);
      if (found) found.add(i);
      else observations.set(f.name, new Set([i]));
      changed = true;
    }
  }
  return observations;
}
