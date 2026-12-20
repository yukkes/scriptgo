import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Tagged = { field: string; shapes: [string, string]; tags: [string, string] };

export function proveTaggedRecordUnions(mod: IrModule) {
  const unions = new Map<string, Tagged>();
  const reads = new Set<IrExpr>();
  const denied = new Set<IrExpr>();
  const shapeDefs = new Map((mod.records ?? []).map((r) => [r.id, r]));
  for (const u of mod.unions ?? []) {
    const d = u.discriminant;
    const a = u.arms[0],
      b = u.arms[1];
    if (
      !d ||
      u.arms.length !== 2 ||
      d.cases.length !== 2 ||
      a?.kind !== "record" ||
      b?.kind !== "record" ||
      a.shapeId === b.shapeId
    )
      continue;
    const tags = [0, 1].map((tag) => d.cases.find((c) => c.tag === tag)?.values);
    const t0 = tags[0],
      t1 = tags[1];
    if (
      t0?.length !== 1 ||
      t1?.length !== 1 ||
      typeof t0[0] !== "string" ||
      typeof t1[0] !== "string" ||
      t0[0] === t1[0]
    )
      continue;
    const check = (shapeId: string) =>
      shapeDefs
        .get(shapeId)
        ?.fields.some((f) => f.name === d.field && !f.optional && f.type.kind === "string");
    if (check(a.shapeId) && check(b.shapeId))
      unions.set(u.id, { field: d.field, shapes: [a.shapeId, b.shapeId], tags: [t0[0], t1[0]] });
  }
  if (!unions.size) return { unions, reads };

  const written = new Map<string, Set<string>>();
  function scanExpr(e: IrExpr): boolean {
    return everyExprChild(e, scanExpr, scanStmt);
  }
  function scanStmt(s: IrStmt): boolean {
    if (s.kind === "recordSet") {
      let f = written.get(s.shapeId);
      if (f === undefined) written.set(s.shapeId, (f = new Set()));
      f.add(s.field);
    }
    return everyStmtChild(s, scanExpr, scanStmt);
  }
  for (const f of mod.functions) f.body.every(scanStmt);
  for (const [id, info] of unions)
    if (info.shapes.some((shapeId) => written.get(shapeId)?.has(info.field))) unions.delete(id);
  if (!unions.size) return { unions, reads };

  for (const fn of mod.functions) {
    const stable = new Map<string, string>();
    const eligible = !fn.async && !fn.generator && !fn.tier;
    for (const p of eligible ? fn.params : [])
      if (
        p.type.kind === "union" &&
        unions.has(p.type.unionId) &&
        !fn.locals.find((l) => l.id === p.localId)?.boxed
      )
        stable.set(p.localId, p.type.unionId);
    function writesExpr(e: IrExpr): boolean {
      if (e.kind === "assignExpr" || e.kind === "incDec") stable.delete(e.localId);
      if (e.kind === "closure" || e.kind === "classRef")
        e.captures?.forEach((i) => stable.delete(i));
      return everyExprChild(e, writesExpr, writesStmt);
    }
    function writesStmt(s: IrStmt): boolean {
      if ("localId" in s) stable.delete(s.localId);
      if (s.kind === "tryCatch" && s.catchLocalId !== null) stable.delete(s.catchLocalId);
      return everyStmtChild(s, writesExpr, writesStmt);
    }
    fn.body.every(writesStmt);
    const guard = (e: IrExpr): { id: string; yes: number } | undefined => {
      if (e.kind !== "strEq" || e.type.kind !== "bool") return;
      const disc = e.left.kind === "unionDisc" ? e.left : e.right;
      const text = disc === e.left ? e.right : e.left;
      if (
        disc.kind !== "unionDisc" ||
        disc.type.kind !== "string" ||
        text.kind !== "strLit" ||
        disc.value.kind !== "varRef" ||
        disc.value.type.kind !== "union" ||
        disc.value.type.unionId !== disc.unionId ||
        stable.get(disc.value.localId) !== disc.unionId
      )
        return;
      const info = unions.get(disc.unionId);
      if (!info || disc.field !== info.field) return;
      const tag = info.tags.indexOf(text.value);
      if (tag >= 0) return { id: disc.value.localId, yes: e.negated ? 1 - tag : tag };
    };
    function expression(e: IrExpr, known: ReadonlyMap<string, number>): boolean {
      if (e.kind === "unionNarrow" && unions.has(e.unionId)) {
        const tagged = unions.get(e.unionId)!;
        if (
          e.value.kind === "varRef" &&
          e.value.type.kind === "union" &&
          e.value.type.unionId === e.unionId &&
          stable.get(e.value.localId) === e.unionId &&
          known.get(e.value.localId) === e.tag &&
          e.type.kind === "record" &&
          e.type.shapeId === tagged.shapes[e.tag]
        )
          reads.add(e);
        else denied.add(e);
      }
      if (e.kind === "ternary") {
        const fact = guard(e.cond);
        if (fact) {
          expression(e.cond, known);
          expression(e.then, new Map(known).set(fact.id, fact.yes));
          expression(e.else_, new Map(known).set(fact.id, 1 - fact.yes));
          return true;
        }
      }
      return everyExprChild(
        e,
        (child) => expression(child, known),
        (child) => statement(child, known),
      );
    }
    function statement(s: IrStmt, known: ReadonlyMap<string, number>): boolean {
      if (s.kind === "if") {
        const fact = guard(s.cond);
        if (fact) {
          expression(s.cond, known);
          s.then.every((child) => statement(child, new Map(known).set(fact.id, fact.yes)));
          s.else_?.every((child) => statement(child, new Map(known).set(fact.id, 1 - fact.yes)));
          return true;
        }
      }
      return everyStmtChild(
        s,
        (child) => expression(child, known),
        (child) => statement(child, known),
      );
    }
    fn.body.every((s) => statement(s, new Map()));
  }
  for (const e of denied) reads.delete(e);
  return { unions, reads };
}

export function taggedRecordPayload(
  info: Tagged,
  tag: number,
  value: IrExpr,
  arm: IrType,
): boolean {
  if (tag !== 0 && tag !== 1) return false;
  if (value.kind !== "recordLit" || value.nullProto || !typeEquals(value.type, arm)) return false;
  const keys = value.fields.filter((field) => field.name === info.field);
  return (
    keys.length === 1 && keys[0]!.value.kind === "strLit" && keys[0]!.value.value === info.tags[tag]
  );
}
