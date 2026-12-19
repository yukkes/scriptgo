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

export function onceEnteredInitializer(mod: IrModule): IrFunction | undefined {
  // A candidate module initializer is the sole direct call of the entry
  // thunk, and neither can be called through another IR occurrence.
  const entry = mod.functions.find((fn) => fn.name === mod.entry);
  const entryStmt = entry?.body[0];
  const call =
    entryStmt?.kind === "exprStmt" && entryStmt.expr.kind === "call" ? entryStmt.expr : undefined;
  let initializer: IrFunction | undefined;
  if (
    entry?.body.length === 1 &&
    !entry.async &&
    !entry.generator &&
    !entry.tier &&
    entry.params.length === 0 &&
    !entry.captures?.length &&
    entry.returnType.kind === "void" &&
    call?.callee.startsWith("%init.") &&
    call.args.length === 0 &&
    call.type.kind === "void"
  ) {
    let entryReferences = 0;
    let initReferences = 0;
    function count(value: unknown) {
      if (value === entry!.name) entryReferences++;
      if (value === call!.callee) initReferences++;
      if (value !== null && typeof value === "object") Object.values(value).forEach(count);
    }
    count(mod);
    if (entryReferences === 2 && initReferences === 2) {
      const candidate = mod.functions.find((fn) => fn.name === call.callee);
      if (
        candidate?.params.length === 0 &&
        !candidate.captures?.length &&
        !candidate.async &&
        !candidate.generator &&
        !candidate.tier &&
        candidate.returnType.kind === "void"
      )
        initializer = candidate;
    }
  }
  return initializer;
}

/** The nil sentinel can never be projected as a reference. Only an immutable
 * unboxed binding tested along every path reaching this read is admitted.
 * Calls can alter the referenced data, but cannot rebind this noncaptured binding. */
export function proveOptionalPlainReferenceReads(mod: IrModule): {
  reads: ReadonlySet<IrExpr>;
  selected: ReadonlyMap<IrExpr, IrExpr>;
} {
  const accepted = new Set<IrExpr>();
  const denied = new Set<IrExpr>();
  const unions = new Map<string, { tag: number; reference: IrType }>();
  for (const u of mod.unions ?? []) {
    if (u.discriminant) continue;
    const tag = optionalPlainReferenceTag(u.arms);
    if (tag !== undefined) unions.set(u.id, { tag, reference: u.arms[tag]! });
  }
  const selected = new Map<IrExpr, IrExpr>();
  const unselected = new Set<IrExpr>();
  if (unions.size === 0) return { reads: accepted, selected };

  const initializer = onceEnteredInitializer(mod);
  const globalIds = new Set<string>();
  const globalWrites = new Map<string, number>();
  if (initializer) {
    for (const global of mod.globals ?? [])
      if (
        global.mutable === false &&
        !global.tdz &&
        !global.initFlag &&
        global.source &&
        global.type.kind === "union" &&
        unions.has(global.type.unionId)
      )
        globalIds.add(global.id);
    function written(id: string) {
      if (globalIds.has(id)) globalWrites.set(id, (globalWrites.get(id) ?? 0) + 1);
    }
    function scanExpr(x: IrExpr): boolean {
      if (x.kind === "assignExpr" || x.kind === "incDec") written(x.localId);
      if (x.kind === "closure" || x.kind === "classRef") x.captures?.forEach(written);
      return everyExprChild(x, scanExpr, scanStmt);
    }
    function scanStmt(x: IrStmt): boolean {
      if ("localId" in x && typeof x.localId === "string") written(x.localId);
      if (x.kind === "tryCatch" && x.catchLocalId !== null) written(x.catchLocalId);
      return everyStmtChild(x, scanExpr, scanStmt);
    }
    for (const fn of mod.functions) {
      fn.params.forEach((p) => written(p.localId));
      fn.locals.forEach((l) => written(l.id));
      fn.captures?.forEach((p) => written(p.localId));
      fn.body.every(scanStmt);
    }
  }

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
        if (f === initializer && init.kind === "assign" && globalWrites.get(init.localId) === 1) {
          const global = mod.globals?.find((g) => g.id === init.localId);
          if (global?.type.kind === "union" && typeEquals(global.type, init.value.type)) {
            stable.set(global.id, global.type.unionId);
            locals.set(global.id, init);
          }
        }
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
    const seenInitializer = new Set<string>();
    const scanWrites = (s: IrStmt): boolean => {
      if ("localId" in s) {
        if (locals.get(s.localId) !== s || seenInitializer.has(s.localId)) stable.delete(s.localId);
        else seenInitializer.add(s.localId);
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) stable.delete(s.catchLocalId);
      return everyStmtChild(s, checkWrites, scanWrites);
    };
    if (stable.size) f.body.every(scanWrites);
    function guard(e: IrExpr) {
      if (
        e.kind !== "unionIsTag" ||
        e.type.kind !== "bool" ||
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
      if (x.kind === "ternary") {
        const g = guard(x.cond);
        if (g && present.has(g.id)) {
          const live = g.onTrue ? x.then : x.else_;
          if (
            live.kind === "unionNarrow" &&
            live.value.kind === "varRef" &&
            live.value.localId === g.id &&
            live.value.type.kind === "union" &&
            live.value.type.unionId === live.unionId &&
            stable.get(g.id) === live.unionId &&
            unions.get(live.unionId)?.tag === live.tag &&
            typeEquals(live.type, x.type) &&
            typeEquals(live.type, unions.get(live.unionId)!.reference)
          ) {
            selected.set(x, live);
            e(live, present);
            e(g.onTrue ? x.else_ : x.then, new Set());
            return true;
          }
        }
        unselected.add(x);
      }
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
            (init.kind === "varDecl" || init.kind === "assign") &&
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
  for (const x of unselected) selected.delete(x);
  return { reads: accepted, selected };
}
