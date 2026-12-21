import type { IrExpr, IrModule, IrStmt, IrType } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

const scalarTags = new Map([
  ["undefinedT", "Undefined"], ["nullT", "Null"],
  ["bool", "Boolean"], ["f64", "Number"], ["string", "Text"],
  ["symbol", "Symbol"], ["bigint", "BigInt"],
]);

type Family = { record: string; recursive: string };
type GraphSite =
  | { kind: "stringify"; input: IrExpr; gap: string }
  | { kind: "parse"; input: IrExpr; target: string };

/** Identify a self-recursive, otherwise closed JSON graph. Neither the
 * tagged carrier nor stringify grants arbitrary dynamic-object access. */
export function jsonGraphPlans(mod: IrModule) {
  const shape = new Map((mod.records ?? []).map((r) => [r.id, r]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const byRecord = new Map<string, Family>();
  const byUnion = new Map<string, Family>();
  const aliases = new Set<string>();
  const sites = new WeakMap<IrExpr, GraphSite>();
  const constructs = new WeakMap<IrExpr, "symbol" | "bigint">();
  const exactRecords = new Set<string>();

  for (const r of shape.values()) {
    if (r.fields.length || r.tuple || r.accessorOrder || r.freezable || r.orderVariants ||
        r.indexValue?.kind !== "union" || mod.prototypeOverrideArrayKinds?.length) continue;
    const u = unions.get(r.indexValue.unionId);
    if (!u || u.discriminant || !u.arms.some((a) => a.kind === "record" && a.shapeId === r.id) ||
        !u.arms.some((a) => a.kind === "array" && a.elem.kind === "union" && a.elem.unionId === u.id))
      continue;
    if (u.arms.some((a) => {
      if (scalarTags.has(a.kind)) return false;
      if (a.kind === "record") return a.shapeId !== r.id;
      if (a.kind === "array") return !!a.optionalElements || a.elem.kind !== "union" || a.elem.unionId !== u.id;
      return true;
    })) continue;
    if (byUnion.has(u.id)) continue;
    const f = { record: r.id, recursive: u.id };
    byUnion.set(u.id, f);
    byRecord.set(r.id, f);
  }

  function family(type: IrType): Family | undefined {
    if (type.kind === "record") return byRecord.get(type.shapeId);
    if (type.kind === "array" && type.elem.kind === "union" && !type.optionalElements)
      return byUnion.get(type.elem.unionId);
    if (type.kind === "union") {
      const direct = byUnion.get(type.unionId);
      if (direct) return direct;
      const u = unions.get(type.unionId);
      if (!u || u.discriminant) return;
      let container: Family | undefined;
      for (const a of u.arms) {
        if (scalarTags.has(a.kind)) continue;
        if (a.kind !== "record" && a.kind !== "array") return;
        const next = family(a);
        if (!next || (container && container !== next)) return;
        container = next;
      }
      return container;
    }
  }

  function read(e: IrExpr): boolean {
    if (e.kind === "libCall" && e.fn === "json.stringifyReplacer" && e.args.length === 3) {
      const [a,b,c]=e.args;
      if (a?.kind === "dynFrom" && b?.kind === "dynFrom" && b.value.kind === "unitLit" &&
          (b.value.unit === "null" || b.value.unit === "undefined") &&
          c?.kind === "strLit" && c.value.length <= 10) {
        const f = family(a.value.type);
        if (f) {
          exactRecords.add(f.record);
          sites.set(e, {kind:"stringify",input:a.value,gap:c.value});
        }
      }
    } else if (e.kind === "dynCheck" && e.type.kind === "record" &&
               e.value.kind === "libCall" && e.value.fn === "json.parse" &&
               e.value.args.length === 1 && e.value.args[0]?.type.kind === "string") {
      const f = family(e.type);
      if (f) {
        exactRecords.add(f.record);
        sites.set(e,{kind:"parse",input:e.value.args[0],target:f.record});
      }
    }
    return everyExprChild(e,read,statement);
  }
  function statement(s: IrStmt): boolean {
    return everyStmtChild(s,read,statement);
  }
  for (const f of mod.functions) f.body.every(statement);
  for (const id of [...byRecord.keys()]) {
    if (exactRecords.has(id)) continue;
    byUnion.delete(byRecord.get(id)!.recursive);
    byRecord.delete(id);
  }
  for (const u of unions.values()) if (family({kind:"union",unionId:u.id})) aliases.add(u.id);

  function prepare(e: IrExpr): boolean {
    if (e.kind === "unionWrap" && aliases.has(e.unionId) && e.value.kind === "libCall") {
      const a=e.value.args[0];
      if (e.value.args.length === 1 && a?.kind === "strLit") {
        if (e.value.fn === "sym.new" && e.value.type.kind === "symbol")
          constructs.set(e.value, "symbol");
        if (e.value.fn === "bigint.parse" && e.value.type.kind === "bigint" &&
            /^-?(?:0|[1-9][0-9]*)$/.test(a.value))
          constructs.set(e.value, "bigint");
      }
    }
    return everyExprChild(e,prepare,prepareStmt);
  }
  function prepareStmt(s: IrStmt): boolean { return everyStmtChild(s,prepare,prepareStmt); }
  for (const f of mod.functions) f.body.every(prepareStmt);

  // For an index-only record, the frontend's own-key copy loop adds no
  // names or effects. Recognize the proven dense copy, preserving the
  // index enumeration while avoiding its second allocation and scan.
  const keyCopies=new Set<string>();
  const ref=(e: IrExpr | null, id: string) => e?.kind === "varRef" && e.localId===id;
  const number=(e: IrExpr | null, n: number) => e?.kind === "numLit" && e.value===n;
  for (const f of mod.functions) {
    if (f.params.length!==1 || f.captures?.length || f.classCaptures?.length ||
        f.generator || f.async || f.tier==="dynamic" || f.jsEntry || f.boxesSource ||
        f.body.length!==4 || f.returnType.kind!=="array" ||
        f.returnType.elem.kind!=="string" || f.returnType.optionalElements) continue;
    const r=f.params[0]!;
    if (r.type.kind!=="record" || !byRecord.has(r.type.shapeId)) continue;
    const [out, keys, loop, finish]=f.body;
    if (out?.kind!=="varDecl" || out.init?.kind!=="arrayLit" || out.init.elems.length || out.init.spreads?.length ||
        keys?.kind!=="varDecl" || keys.init?.kind!=="recordOvfKeys" ||
        keys.init.shapeId!==r.type.shapeId || !ref(keys.init.obj,r.localId) ||
        loop?.kind!=="for" || loop.init?.kind!=="varDecl" || !number(loop.init.init,0) ||
        loop.body.length!==2 || finish?.kind!=="return" || !ref(finish.value,out.localId)) continue;
    const i=loop.init.localId, cond=loop.cond, update=loop.update;
    if (cond?.kind!=="bin" || cond.op!=="<" || !ref(cond.left,i) ||
        cond.right.kind!=="arrIntrinsic" || cond.right.method!=="length" || cond.right.args.length ||
        !ref(cond.right.receiver,keys.localId) ||
        update?.kind!=="assign" || update.localId!==i || update.value.kind!=="bin" ||
        update.value.op!=="+" || !ref(update.value.left,i) || !number(update.value.right,1)) continue;
    const [item,append]=loop.body;
    if (item?.kind!=="varDecl" || item.init?.kind!=="arrayGet" || !ref(item.init.arr,keys.localId) ||
        !ref(item.init.index,i) || append?.kind!=="exprStmt" || append.expr.kind!=="arrIntrinsic" ||
        append.expr.method!=="push" || !ref(append.expr.receiver,out.localId) ||
        append.expr.args.length!==1 || !ref(append.expr.args[0]!,item.localId)) continue;
    if (new Set([r.localId,out.localId,keys.localId,i,item.localId]).size!==5) continue;
    if (out.init.type.kind!=="array" || out.init.type.elem.kind!=="string" ||
        keys.init.type.kind!=="array" || keys.init.type.elem.kind!=="string" ||
        item.init.type.kind!=="string") continue;
    keyCopies.add(f.name);
  }
  return {record: byRecord, union: aliases, family, sites, constructs, scalarTags, keyCopies};
}
