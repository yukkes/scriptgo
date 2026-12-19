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

export function optionalRecordTag(arms: readonly IrType[]): number | undefined {
  if (arms.length !== 2) return;
  const tag = arms.findIndex((a) => a.kind === "record");
  if (tag >= 0 && arms[1 - tag]?.kind === "undefinedT") return tag;
}

export function nativeScalarArray(t: IrType): boolean {
  return (
    t.kind === "array" && !t.optionalElements && ["f64", "bool", "string"].includes(t.elem.kind)
  );
}

export function optionalArrayTag(arms: readonly IrType[]): number | undefined {
  if (arms.length !== 2) return;
  const tag = arms.findIndex(nativeScalarArray);
  if (tag >= 0 && arms[1 - tag]?.kind === "undefinedT") return tag;
}

export function optionalPlainReferenceTag(arms: readonly IrType[]): number | undefined {
  return optionalRecordTag(arms) ?? optionalArrayTag(arms);
}

/** The nil sentinel can never be projected as a reference. Only an immutable
 * unboxed binding tested along every path reaching this read is admitted.
 * Calls can alter the referenced data, but cannot rebind this noncaptured binding. */
export function proveOptionalPlainReferenceReads(mod: IrModule): ReadonlySet<IrExpr> {
  const accepted = new Set<IrExpr>();
  const denied = new Set<IrExpr>();
  const unions = new Map<string, { tag: number; reference: IrType }>();
  for (const u of mod.unions ?? []) {
    if (u.discriminant) continue;
    const tag = optionalPlainReferenceTag(u.arms);
    if (tag !== undefined) unions.set(u.id, { tag, reference: u.arms[tag]! });
  }
  if (unions.size === 0) return accepted;

  function prove(f: IrFunction) {
    const stable = new Map<string, string>();
    const eligible = !f.async && !f.generator && f.tier !== "dynamic";
    for (const p of eligible ? f.params : [])
      if (
        p.type.kind === "union" &&
        unions.has(p.type.unionId) &&
        !f.locals.find((l) => l.id === p.localId)?.boxed
      )
        stable.set(p.localId, p.type.unionId);
    const initialized = new Set(stable.keys());
    const locals = new Map<string, IrStmt>();
    if (eligible) {
      const declarations = new Map(f.locals.map((l) => [l.id, l]));
      for (const root of f.body) {
        const init = unwrapStraightStatement(root);
        if (init.kind !== "varDecl" || init.init?.type.kind !== "union") continue;
        const decl = declarations.get(init.localId);
        if (
          decl?.mutable === false &&
          !decl.boxed &&
          !initialized.has(init.localId) &&
          typeEquals(init.init.type, decl.type) &&
          unions.has(init.init.type.unionId)
        ) {
          stable.set(init.localId, init.init.type.unionId);
          locals.set(init.localId, init);
        }
      }
    }
    const checkWrites = (e: IrExpr): boolean => {
      if (e.kind === "assignExpr" || e.kind === "incDec") stable.delete(e.localId);
      if (e.kind === "closure" || e.kind === "classRef")
        e.captures?.forEach((id) => stable.delete(id));
      return everyExprChild(e, checkWrites, scanWrites);
    };
    const scanWrites = (s: IrStmt): boolean => {
      if ("localId" in s && locals.get(s.localId) !== s) stable.delete(s.localId);
      if (s.kind === "tryCatch" && s.catchLocalId !== null) stable.delete(s.catchLocalId);
      return everyStmtChild(s, checkWrites, scanWrites);
    };
    if (stable.size) f.body.every(scanWrites);
    function guard(e: IrExpr) {
      if (
        e.kind !== "unionIsTag" ||
        e.value.kind !== "varRef" ||
        e.value.type.kind !== "union" ||
        e.value.type.unionId !== e.unionId ||
        stable.get(e.value.localId) !== e.unionId ||
        !initialized.has(e.value.localId)
      )
        return;
      const u = unions.get(e.unionId);
      if (u === undefined || (e.tag !== u.tag && e.tag !== 1 - u.tag)) return;
      return { id: e.value.localId, onTrue: (e.tag === u.tag) !== Boolean(e.negated) };
    }
    function ends(body: readonly IrStmt[]) {
      let last = body.at(-1);
      // A labeled block can continue after a local break.
      while (last?.kind === "block" && !last.labels?.length && last.body.length === 1)
        last = last.body[0];
      return last?.kind === "return" || last?.kind === "throw" || last?.kind === "rethrow";
    }
    function e(x: IrExpr, present: ReadonlySet<string>): boolean {
      if (x.kind === "unionNarrow") {
        const u = unions.get(x.unionId);
        if (u !== undefined && x.tag === u.tag) {
          if (
            x.value.kind === "varRef" &&
            stable.get(x.value.localId) === x.unionId &&
            x.value.type.kind === "union" &&
            x.value.type.unionId === x.unionId &&
            present.has(x.value.localId) &&
            initialized.has(x.value.localId) &&
            typeEquals(x.type, u.reference)
          )
            accepted.add(x);
          else denied.add(x);
        }
      }
      if (x.kind === "ternary") {
        const g = guard(x.cond);
        if (g) {
          e(x.cond, present);
          const proven = new Set(present);
          proven.add(g.id);
          e(x.then, g.onTrue ? proven : present);
          e(x.else_, g.onTrue ? present : proven);
          return true;
        }
      }
      return everyExprChild(
        x,
        (child) => e(child, present),
        (child) => s(child, present),
      );
    }
    function s(x: IrStmt, present: ReadonlySet<string>): boolean {
      if (x.kind === "block") {
        statements(x.body, present);
        return true;
      }
      if (x.kind === "if") {
        e(x.cond, present);
        const g = guard(x.cond);
        if (g) {
          const proven = new Set(present);
          proven.add(g.id);
          statements(x.then, g.onTrue ? proven : present);
          statements(x.else_ ?? [], g.onTrue ? present : proven);
        } else {
          statements(x.then, present);
          statements(x.else_ ?? [], present);
        }
        return true;
      }
      return everyStmtChild(
        x,
        (child) => e(child, present),
        (child) => s(child, present),
      );
    }
    function statements(body: readonly IrStmt[], prior: ReadonlySet<string>, outer = false) {
      const present = new Set(prior);
      for (const x of body) {
        s(x, present);
        if (outer) {
          const init = unwrapStraightStatement(x);
          if (
            init.kind === "varDecl" &&
            locals.get(init.localId) === init &&
            stable.has(init.localId)
          )
            initialized.add(init.localId);
        }
        if (x.kind !== "if") continue;
        const g = guard(x.cond);
        if (g && (g.onTrue ? ends(x.else_ ?? []) : ends(x.then))) present.add(g.id);
      }
    }
    statements(f.body, new Set(), true);
  }
  for (const f of mod.functions) prove(f);
  // A shared IR read must be guarded at every occurrence.
  for (const e of denied) accepted.delete(e);
  return accepted;
}
