import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Tagged = { field: string; shapes: [string, string]; tags: [string, string] };

export function proveTaggedRecordUnions(mod: IrModule) {
  const unions = new Map<string, Tagged>();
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
  if (!unions.size) return { unions };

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
  if (!unions.size) return { unions };

  return { unions };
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
