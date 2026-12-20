import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

function scalarMap(t: IrType): boolean {
  return (
    t.kind === "map" &&
    (t.key.kind === "f64" || t.key.kind === "string") &&
    ["f64", "bool", "string"].includes(t.value.kind)
  );
}

export function immutableMapCaptures(mod: IrModule) {
  type Binding = { type: IrType; node: IrStmt; index: number; invalid: boolean };
  type Edge = { outer: IrFunction; outerId: string; inner: IrFunction; innerId: string };
  const fns = new Map(mod.functions.map((f) => [f.name, f]));
  const candidates = new Map<IrFunction, Map<string, Binding>>();
  const disallowed = new Map<IrFunction, Set<string>>();
  const edges: Edge[] = [];
  const result = new Map<string, Set<string>>();
  if (!mod.functions.some((fn) => fn.captures?.some((c) => scalarMap(c.type)))) return result;
  function reject(fn: IrFunction, id: string) {
    let set = disallowed.get(fn);
    const pos = candidates.get(fn)?.get(id);
    if (!pos && !fn.captures?.some((c) => c.localId === id && scalarMap(c.type))) return;
    if (pos) pos.invalid = true;
    if (!set) disallowed.set(fn, (set = new Set()));
    set.add(id);
  }
  for (const fn of mod.functions) {
    if (fn.async || fn.generator || fn.tier || fn.classCaptures?.length) continue;
    const map = new Map<string, Binding>();
    const local = new Map(fn.locals.map((l) => [l.id, l]));
    fn.body.forEach((root, index) => {
      const s = unwrapStraightStatement(root);
      if (s.kind !== "varDecl" || s.init?.kind !== "mapNew" || s.init.seed?.length) return;
      const l = local.get(s.localId);
      if (
        !l ||
        l.mutable ||
        l.tdz ||
        !l.boxed ||
        !scalarMap(l.type) ||
        !typeEquals(l.type, s.init.type) ||
        fn.params.some((p) => p.localId === l.id) ||
        fn.captures?.some((c) => c.localId === l.id)
      )
        return;
      if (map.has(l.id)) map.get(l.id)!.invalid = true;
      else map.set(l.id, { type: l.type, node: s, index, invalid: false });
    });
    if (map.size) candidates.set(fn, map);
  }
  if (!candidates.size) return result;
  for (const fn of mod.functions) {
    fn.body.forEach((root, index) => {
      function expr(e: IrExpr): boolean {
        if (e.kind === "varRef") {
          const v = candidates.get(fn)?.get(e.localId);
          if (v && (index <= v.index || !typeEquals(v.type, e.type))) reject(fn, e.localId);
        }
        if (e.kind === "assignExpr" || e.kind === "incDec") reject(fn, e.localId);
        if (e.kind === "classRef") e.captures?.forEach((id) => reject(fn, id));
        if (e.kind === "closure") {
          const inner = fns.get(e.fnName);
          if (inner) {
            const caps = inner.captures ?? [];
            caps.forEach((cap, i) => {
              if (!scalarMap(cap.type)) return;
              const got = e.captures[i];
              const v = got === undefined ? undefined : candidates.get(fn)?.get(got);
              const child = inner.locals.find((l) => l.id === cap.localId);
              if (
                !v ||
                v.index >= index ||
                !typeEquals(v.type, cap.type) ||
                caps.length !== e.captures.length ||
                !child?.boxed ||
                child.tdz ||
                child.mutable ||
                !typeEquals(child.type, cap.type)
              ) {
                reject(inner, cap.localId);
                if (got !== undefined) reject(fn, got);
              } else edges.push({ outer: fn, outerId: got!, inner, innerId: cap.localId });
            });
          }
        }
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if ("localId" in s) {
          const v = candidates.get(fn)?.get(s.localId);
          if (v?.node !== s || v.index !== index) reject(fn, s.localId);
        }
        if (s.kind === "tryCatch" && s.catchLocalId !== null) reject(fn, s.catchLocalId);
        return everyStmtChild(s, expr, stmt);
      }
      stmt(root);
    });
  }
  const allowed = (fn: IrFunction, id: string) => {
    let set = result.get(fn.name);
    if (!set) result.set(fn.name, (set = new Set()));
    set.add(id);
  };
  // A single invalid source edge defeats every construction of that child cell.
  for (const e of edges)
    if (candidates.get(e.outer)?.get(e.outerId)?.invalid) reject(e.inner, e.innerId);
  for (const e of edges) {
    if (!disallowed.get(e.inner)?.has(e.innerId) && !disallowed.get(e.outer)?.has(e.outerId)) {
      allowed(e.outer, e.outerId);
      allowed(e.inner, e.innerId);
    }
  }
  return result;
}
