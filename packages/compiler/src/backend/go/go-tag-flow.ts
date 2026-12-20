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
import { onceEnteredInitializer, optionalPlainReferenceTag } from "./optional-record-proof.js";

export type Discriminator = { readonly field: string; readonly tags: readonly [string, string] };
type Layout = { readonly arms: readonly IrType[]; readonly discriminator?: Discriminator };
type Binding = { union: string; initializer?: IrStmt };
type Guard = { id: string; whenTrue: number; whenFalse: number };

const primitive = (t: IrType): boolean => ["bool", "f64", "string"].includes(t.kind);

function optionalScalarTag(arms: readonly IrType[]): number | undefined {
  if (arms.length !== 2) return;
  const tag = arms.findIndex(primitive);
  if (tag >= 0 && arms[1 - tag]?.kind === "undefinedT") return tag;
}

function collectGlobals(
  mod: IrModule,
  init: IrFunction | undefined,
  layouts: ReadonlyMap<string, Layout>,
) {
  const result = new Map<string, Binding>();
  if (!init) return result;
  const globals = new Map(
    (mod.globals ?? [])
      .filter(
        (g) =>
          g.type.kind === "union" &&
          layouts.has(g.type.unionId) &&
          !g.mutable &&
          !g.tdz &&
          !g.initFlag &&
          g.source,
      )
      .map((g) => [g.id, g.type]),
  );
  for (const top of init.body) {
    const s = unwrapStraightStatement(top);
    if (s.kind !== "assign" || s.value.type.kind !== "union") continue;
    const type = globals.get(s.localId);
    if (type && typeEquals(type, s.value.type))
      result.set(s.localId, { union: s.value.type.unionId, initializer: s });
  }
  const seen = new Set<string>();
  const invalidate = (id: string) => result.delete(id);
  for (const f of mod.functions) {
    [...f.locals, ...f.params, ...(f.captures ?? []), ...(f.classCaptures ?? [])].forEach((l) =>
      invalidate("localId" in l ? l.localId : l.id),
    );
    function visitExpr(e: IrExpr): boolean {
      if (e.kind === "assignExpr" || e.kind === "incDec") invalidate(e.localId);
      if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(invalidate);
      return everyExprChild(e, visitExpr, visitStmt);
    }
    function visitStmt(s: IrStmt): boolean {
      if ("localId" in s) {
        if (f !== init || result.get(s.localId)?.initializer !== s || seen.has(s.localId))
          invalidate(s.localId);
        else seen.add(s.localId);
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) invalidate(s.catchLocalId);
      return everyStmtChild(s, visitExpr, visitStmt);
    }
    f.body.every(visitStmt);
  }
  return result;
}

/** A single Go lowering contract for binary-shape unions. Effect
 * projection and value emission use the same concrete tag facts. The
 * upstream Typed IR and LLVM continue to own their original semantics. */
export function goTagFlow(mod: IrModule, discriminants: ReadonlyMap<string, Discriminator>) {
  const layouts = new Map<string, Layout>();
  for (const u of mod.unions ?? []) {
    const discriminator = discriminants.get(u.id);
    if (discriminator && u.arms.length === 2) layouts.set(u.id, { arms: u.arms, discriminator });
    else if (
      !u.discriminant &&
      (optionalPlainReferenceTag(u.arms) !== undefined || optionalScalarTag(u.arms) !== undefined)
    )
      layouts.set(u.id, { arms: u.arms });
  }
  const reads = new Set<IrExpr>(),
    denied = new Set<IrExpr>();
  const selected = new Map<IrExpr, IrExpr>(),
    unselected = new Set<IrExpr>();
  if (!layouts.size) return { reads, selected };
  const init = onceEnteredInitializer(mod);
  const globals = collectGlobals(mod, init, layouts);

  for (const owner of mod.functions) {
    const eligible = !owner.async && !owner.generator && owner.tier !== "dynamic";
    const stable = new Map<string, Binding>();
    const initialized = new Set<string>();
    if (eligible) {
      if (owner === init) for (const [id, b] of globals) stable.set(id, b);
      const declarations = new Map(owner.locals.map((l) => [l.id, l]));
      for (const p of owner.params) {
        if (
          p.type.kind === "union" &&
          layouts.has(p.type.unionId) &&
          !declarations.get(p.localId)?.boxed &&
          !declarations.get(p.localId)?.tdz
        ) {
          stable.set(p.localId, { union: p.type.unionId });
          initialized.add(p.localId);
        }
      }
      function findStmt(s: IrStmt): boolean {
        if (s.kind === "varDecl" && s.init?.type.kind === "union") {
          const l = declarations.get(s.localId);
          if (
            l &&
            !l.boxed &&
            !l.tdz &&
            !initialized.has(l.id) &&
            !stable.has(l.id) &&
            layouts.has(s.init.type.unionId) &&
            typeEquals(l.type, s.init.type)
          )
            stable.set(l.id, { union: s.init.type.unionId, initializer: s });
        }
        return everyStmtChild(s, findExpr, findStmt);
      }
      function findExpr(e: IrExpr): boolean {
        return everyExprChild(e, findExpr, findStmt);
      }
      owner.body.every(findStmt);
    }
    const visitedInitializers = new Set<string>();
    function invalidateExpr(e: IrExpr): boolean {
      if (e.kind === "assignExpr" || e.kind === "incDec") stable.delete(e.localId);
      if (e.kind === "closure" || e.kind === "classRef")
        e.captures?.forEach((id) => stable.delete(id));
      return everyExprChild(e, invalidateExpr, invalidateStmt);
    }
    function invalidateStmt(s: IrStmt): boolean {
      if ("localId" in s) {
        if (stable.get(s.localId)?.initializer !== s || visitedInitializers.has(s.localId))
          stable.delete(s.localId);
        else visitedInitializers.add(s.localId);
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) stable.delete(s.catchLocalId);
      return everyStmtChild(s, invalidateExpr, invalidateStmt);
    }
    if (stable.size) owner.body.every(invalidateStmt);

    function stableRead(e: IrExpr, union: string): e is Extract<IrExpr, { kind: "varRef" }> {
      return (
        e.kind === "varRef" &&
        e.type.kind === "union" &&
        e.type.unionId === union &&
        stable.get(e.localId)?.union === union &&
        initialized.has(e.localId)
      );
    }
    function guard(e: IrExpr): Guard | undefined {
      if (e.type.kind !== "bool") return;
      if (
        e.kind === "unionIsTag" &&
        stableRead(e.value, e.unionId) &&
        layouts.has(e.unionId) &&
        (e.tag === 0 || e.tag === 1)
      ) {
        const tag = e.negated ? 1 - e.tag : e.tag;
        return { id: e.value.localId, whenTrue: tag, whenFalse: 1 - tag };
      }
      if (e.kind !== "strEq") return;
      const disc = e.left.kind === "unionDisc" ? e.left : e.right;
      const literal = disc === e.left ? e.right : e.left;
      if (
        disc.kind !== "unionDisc" ||
        disc.type.kind !== "string" ||
        literal.kind !== "strLit" ||
        !stableRead(disc.value, disc.unionId)
      )
        return;
      const spec = layouts.get(disc.unionId)?.discriminator;
      if (!spec || spec.field !== disc.field) return;
      const tag = spec.tags.indexOf(literal.value);
      if (tag < 0) return;
      const yes = e.negated ? 1 - tag : tag;
      return { id: disc.value.localId, whenTrue: yes, whenFalse: 1 - yes };
    }
    function isProvenNarrow(e: IrExpr, known: ReadonlyMap<string, number>) {
      if (e.kind !== "unionNarrow") return false;
      const arm = layouts.get(e.unionId)?.arms[e.tag];
      return (
        arm !== undefined &&
        stableRead(e.value, e.unionId) &&
        known.get(e.value.localId) === e.tag &&
        typeEquals(e.type, arm)
      );
    }
    function expression(e: IrExpr, facts: ReadonlyMap<string, number>): boolean {
      if (e.kind === "unionNarrow" && layouts.has(e.unionId)) {
        if (isProvenNarrow(e, facts)) reads.add(e);
        else denied.add(e);
      }
      if (e.kind === "logical" && e.type.kind === "bool" && e.left.kind === "unionIsTag") {
        const g = guard(e.left);
        if (g && (e.op === "&&" || e.op === "||")) {
          expression(e.left, facts);
          // Right is reachable only on true for && and false for ||.
          // guard() admits only type-checked, initialized stable bindings.
          expression(e.right, new Map(facts).set(g.id, e.op === "&&" ? g.whenTrue : g.whenFalse));
          return true;
        }
      }
      if (e.kind === "ternary") {
        const g = guard(e.cond);
        if (g) {
          const tag = facts.get(g.id);
          const chosen = tag === g.whenTrue ? e.then : tag === g.whenFalse ? e.else_ : undefined;
          if (chosen && isProvenNarrow(chosen, facts) && typeEquals(chosen.type, e.type)) {
            selected.set(e, chosen);
            expression(chosen, facts);
            // Occurrences shared with a dead subtree cannot confer trust.
            expression(chosen === e.then ? e.else_ : e.then, new Map());
            return true;
          }
          unselected.add(e);
          expression(e.cond, facts);
          expression(e.then, new Map(facts).set(g.id, g.whenTrue));
          expression(e.else_, new Map(facts).set(g.id, g.whenFalse));
          return true;
        }
        unselected.add(e);
      }
      return everyExprChild(
        e,
        (child) => expression(child, facts),
        (child) => statement(child, facts),
      );
    }
    function ends(body: readonly IrStmt[]): boolean {
      let tail = body.at(-1);
      while (tail?.kind === "block" && !tail.labels?.length && tail.body.length === 1)
        tail = tail.body[0];
      return tail?.kind === "return" || tail?.kind === "throw" || tail?.kind === "rethrow";
    }
    function statement(s: IrStmt, facts: ReadonlyMap<string, number>): boolean {
      if (s.kind === "block") {
        statements(s.body, facts);
        return true;
      }
      if (s.kind === "for") {
        const local = new Set(initialized);
        if (s.init !== null) {
          statement(s.init, facts);
          if (s.init.kind === "varDecl" && stable.get(s.init.localId)?.initializer === s.init)
            initialized.add(s.init.localId);
        }
        if (s.cond !== null) expression(s.cond, facts);
        statements(s.body, facts);
        if (s.update !== null) statement(s.update, facts);
        for (const id of initialized) if (!local.has(id)) initialized.delete(id);
        return true;
      }
      if (s.kind === "if") {
        expression(s.cond, facts);
        const g = guard(s.cond);
        statements(s.then, g ? new Map(facts).set(g.id, g.whenTrue) : facts);
        statements(s.else_ ?? [], g ? new Map(facts).set(g.id, g.whenFalse) : facts);
        return true;
      }
      return everyStmtChild(
        s,
        (e) => expression(e, facts),
        (child) => statement(child, facts),
      );
    }
    function statements(
      body: ReadonlyArray<IrStmt>,
      prior: ReadonlyMap<string, number>,
      outer = false,
    ) {
      const facts = new Map(prior);
      const previous = new Set(initialized);
      for (const s of body) {
        statement(s, facts);
        {
          const init = outer ? unwrapStraightStatement(s) : s;
          if (
            (init.kind === "varDecl" || init.kind === "assign") &&
            stable.get(init.localId)?.initializer === init
          )
            initialized.add(init.localId);
        }
        if (s.kind !== "if") continue;
        const g = guard(s.cond);
        if (!g) continue;
        if (ends(s.then)) facts.set(g.id, g.whenFalse);
        else if (ends(s.else_ ?? [])) facts.set(g.id, g.whenTrue);
      }
      for (const id of initialized) if (!previous.has(id)) initialized.delete(id);
    }
    statements(owner.body, new Map(), true);
  }
  for (const e of denied) reads.delete(e);
  for (const e of unselected) selected.delete(e);
  return { reads, selected };
}
