import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type MapType = Extract<IrType, { kind: "map" }>;
type ArrayType = Extract<IrType, { kind: "array" }>;
type Drain = { readonly map: MapType; readonly out: ArrayType };
type Call = Extract<IrExpr, { kind: "call" }>;
type Literal = Extract<IrExpr, { kind: "arrayLit" }>;
type Part = { readonly scalar: IrExpr } | { readonly drain: Call };

const ref = (e: IrExpr | null | undefined, id: string, type: IrType): boolean =>
  e?.kind === "varRef" && e.localId === id && typeEquals(e.type, type);
const num = (e: IrExpr | null | undefined, n: number): boolean =>
  e?.kind === "numLit" && e.type.kind === "f64" && e.value === n;
const tNumber: IrType = { kind: "f64" };
const tBoolean: IrType = { kind: "bool" };

export function mapDrainProofs(mod: IrModule): {
  calls: Map<Call, Drain>;
  spreads: Map<Literal, readonly Part[]>;
} {
  const calls = new Map<Call, Drain>();
  const spreads = new Map<Literal, readonly Part[]>();
  if (mod.prototypeOverrideArrayKinds?.length) return { calls, spreads };
  const records = new Map(mod.records?.map((r) => [r.id, r]) ?? []);
  function helper(f: IrFunction): Drain | undefined {
    if (
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((l) => l.boxed || l.tdz) ||
      f.params.length !== 1 ||
      f.returnType.kind !== "array" ||
      f.returnType.optionalElements ||
      f.body.length !== 3
    )
      return;
    const [receiver] = f.params;
    const [out, loop, result] = f.body;
    if (
      !receiver ||
      receiver.type.kind !== "map" ||
      !["f64", "string"].includes(receiver.type.key.kind) ||
      out?.kind !== "varDecl" ||
      out.init?.kind !== "arrayLit" ||
      out.init.elems.length ||
      out.init.spreads?.length ||
      !typeEquals(out.init.type, f.returnType) ||
      loop?.kind !== "for" ||
      loop.labels?.length ||
      loop.body.length !== 1 ||
      result?.kind !== "return" ||
      result.awaited ||
      !ref(result.value, out.localId, f.returnType)
    )
      return;
    const [branch] = loop.body;
    const { init, cond, update } = loop;
    if (
      init?.kind !== "varDecl" ||
      !num(init.init, 0) ||
      init.localId === out.localId ||
      init.localId === receiver.localId ||
      out.localId === receiver.localId ||
      cond?.kind !== "bin" ||
      cond.op !== "<" ||
      cond.type.kind !== "bool" ||
      !ref(cond.left, init.localId, tNumber) ||
      update?.kind !== "assign" ||
      update.initializes ||
      update.localId !== init.localId ||
      update.value.kind !== "bin" ||
      update.value.op !== "+" ||
      update.value.type.kind !== "f64" ||
      !ref(update.value.left, init.localId, tNumber) ||
      !num(update.value.right, 1) ||
      branch?.kind !== "if" ||
      branch.else_ !== null ||
      branch.then.length !== 1
    )
      return;
    const isIntrinsic = (e: IrExpr, method: string, out: IrType, cursor: boolean) =>
      e.kind === "mapIntrinsic" &&
      e.method === method &&
      ref(e.receiver, receiver.localId, receiver.type) &&
      typeEquals(e.type, out) &&
      (cursor ? e.args.length === 1 && ref(e.args[0], init.localId, tNumber) : e.args.length === 0);
    if (
      !isIntrinsic(cond.right, "iterCount", tNumber, false) ||
      !isIntrinsic(branch.cond, "iterLive", tBoolean, true)
    )
      return;
    const collect = branch.then[0];
    if (
      collect?.kind !== "exprStmt" ||
      collect.expr.kind !== "arrIntrinsic" ||
      collect.expr.method !== "push" ||
      !ref(collect.expr.receiver, out.localId, f.returnType) ||
      collect.expr.args.length !== 1
    )
      return;
    const [item] = collect.expr.args;
    if (!item || !typeEquals(item.type, f.returnType.elem)) return;
    const m = receiver.type;
    if (isIntrinsic(item, "iterKey", m.key, true) || isIntrinsic(item, "iterValue", m.value, true))
      return { map: m, out: f.returnType };
    if (
      item.kind !== "recordLit" ||
      item.type.kind !== "record" ||
      item.nullProto ||
      item.fields.length !== 2
    )
      return;
    const shape = records.get(item.type.shapeId);
    const [k, v] = item.fields;
    if (
      shape?.tuple !== true ||
      shape.fields.length !== 2 ||
      !k ||
      k.name !== "0" ||
      k.overflow ||
      !isIntrinsic(k.value, "iterKey", m.key, true) ||
      !v ||
      v.name !== "1" ||
      v.overflow ||
      !isIntrinsic(v.value, "iterValue", m.value, true)
    )
      return;
    return { map: m, out: f.returnType };
  }
  const drains = new Map<string, Drain>();
  for (const f of mod.functions) {
    const proven = helper(f);
    if (proven) drains.set(f.name, proven);
  }

  const visit = (e: IrExpr): boolean => {
    everyExprChild(e, visit, stmt); // Children first: a spread's input has to be proven already.
    if (e.kind === "call") {
      const summary = drains.get(e.callee);
      if (
        summary &&
        e.args.length === 1 &&
        typeEquals(e.args[0]!.type, summary.map) &&
        typeEquals(e.type, summary.out)
      )
        calls.set(e, summary);
    }
    if (
      e.kind === "arrayLit" &&
      e.type.kind === "array" &&
      !e.type.optionalElements &&
      e.spreads?.length
    ) {
      const result: Part[] = [];
      const indexes = new Set(e.spreads);
      if (
        indexes.size !== e.spreads.length ||
        e.spreads.some((i) => !Number.isInteger(i) || i < 0 || i >= e.elems.length)
      )
        return true;
      for (const [i, item] of e.elems.entries()) {
        if (indexes.has(i)) {
          if (item.kind !== "call" || !calls.has(item) || !typeEquals(item.type, e.type))
            return true;
          result.push({ drain: item });
        } else {
          if (!typeEquals(item.type, e.type.elem)) return true;
          result.push({ scalar: item });
        }
      }
      spreads.set(e, result);
    }
    return true;
  };
  const stmt = (s: IrStmt) => everyStmtChild(s, visit, stmt);
  for (const f of mod.functions) f.body.forEach(stmt);
  return { calls, spreads };
}
