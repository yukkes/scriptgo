import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { maxNumberTextUnits } from "./bounded-live-text-join.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

type Scalar = "f64" | "string";
export type ArrayExtent = { count: number; units: number; kind: Scalar; percentFree: boolean };
type Join = {
  receiver: IrExpr;
  separator: Extract<IrExpr, { kind: "strLit" }>;
  helper: "JoinBoundedNumberArray" | "JoinBoundedTextArray";
  percentFree: boolean;
};
type Owner = { extent: ArrayExtent; unsafe: boolean; joins: Map<IrExpr, Join> };
type Binding = { owner: Owner; index: number; stmt: IrStmt; writes: number };

const CountLimit = 256,
  TextLimit = 16 * 1024 * 1024;
const element = (t: IrType): Scalar | undefined =>
  t.kind === "array" && !t.optionalElements && (t.elem.kind === "f64" || t.elem.kind === "string")
    ? t.elem.kind
    : undefined;

function seed(e: IrExpr, known: (e: IrExpr) => ArrayExtent | undefined): ArrayExtent | undefined {
  const kind = element(e.type);
  if (!kind) return;
  const evidence = known(e);
  if (
    evidence?.kind === kind &&
    Number.isInteger(evidence.count) &&
    evidence.count >= 0 &&
    evidence.count <= CountLimit &&
    Number.isInteger(evidence.units) &&
    evidence.units >= 0 &&
    evidence.units <= TextLimit
  )
    return evidence;
  if (e.kind !== "arrayLit" || e.spreads?.length || e.elems.length > CountLimit) return;
  if (kind === "f64" && e.elems.every((x) => x.type.kind === "f64"))
    return { count: e.elems.length, units: maxNumberTextUnits, kind, percentFree: true };
  let units = 0,
    percentFree = true;
  for (const x of e.elems) {
    if (x.kind !== "strLit") return;
    units = Math.max(units, x.value.length);
    if (x.value.includes("%")) percentFree = false;
  }
  return { count: e.elems.length, units, kind, percentFree };
}

/** Propagate typed array extents through immutable local/module bindings
 * and direct aliases of one owned allocation. Consumer modes are explicit:
 * observation preserves a fact, an unknown operation escapes the allocation
 * for every alias, and only the original initialization sets a binding.
 * Complex ownership/mutation remains fail-closed. */
export function goArrayFlow(mod: IrModule, known: (e: IrExpr) => ArrayExtent | undefined) {
  const result = new Map<IrExpr, Join>();
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const initializer = onceEnteredInitializer(mod);
  const globals = new Map(
    (mod.globals ?? [])
      .filter(
        (g) => element(g.type) !== undefined && !g.mutable && !g.tdz && !g.initFlag && g.source,
      )
      .map((g) => [g.id, g.type]),
  );
  const globalAliases = new Map<string, Binding>();
  const localAliases = new Map<IrFunction, Map<string, Binding>>();
  for (const fn of mod.functions) {
    if (fn.async || fn.generator || fn.tier) continue;
    const candidates = new Map(
      fn.locals
        .filter(
          (l) => element(l.type) !== undefined && !l.boxed && !l.tdz && !l.mutable && l.source,
        )
        .map((l) => [l.id, l.type]),
    );
    const set = new Map<string, Binding>();
    for (const [index, top] of fn.body.entries()) {
      const s = unwrapStraightStatement(top);
      if (s.kind !== "assign" && s.kind !== "varDecl") continue;
      const ownerSet = s.kind === "assign" ? globalAliases : set;
      const type =
        s.kind === "assign"
          ? fn === initializer
            ? globals.get(s.localId)
            : undefined
          : candidates.get(s.localId);
      const v = s.kind === "assign" ? s.value : s.init;
      if (!type || !v || !typeEquals(type, v.type)) continue;
      const prior = ownerSet.get(s.localId);
      if (prior) {
        prior.owner.unsafe = true;
        continue;
      }
      if (v.kind === "varRef") {
        const source =
          set.get(v.localId) ?? (fn === initializer ? globalAliases.get(v.localId) : undefined);
        if (source && source.index < index)
          ownerSet.set(s.localId, { owner: source.owner, index, stmt: s, writes: 0 });
      } else {
        const extent = seed(v, known);
        if (extent)
          ownerSet.set(s.localId, {
            owner: { extent, unsafe: false, joins: new Map() },
            index,
            stmt: s,
            writes: 0,
          });
      }
    }
    if (set.size) localAliases.set(fn, set);
  }
  if (!globalAliases.size && !localAliases.size) return result;
  for (const fn of mod.functions) {
    const local = localAliases.get(fn);
    const binding = (id: string) => local?.get(id) ?? globalAliases.get(id);
    function escaped(id: string) {
      const b = binding(id);
      if (b) b.owner.unsafe = true;
    }
    for (const x of [
      ...fn.locals,
      ...fn.params,
      ...(fn.captures ?? []),
      ...(fn.classCaptures ?? []),
    ]) {
      const id = "localId" in x ? x.localId : x.id;
      if (globalAliases.has(id)) escaped(id);
    }
    for (const [index, top] of fn.body.entries()) {
      function e(x: IrExpr): boolean {
        if (x.kind === "arrIntrinsic" && x.receiver.kind === "varRef") {
          const b = binding(x.receiver.localId);
          if (
            b &&
            (local?.has(x.receiver.localId) || fn === initializer) &&
            index > b.index &&
            element(x.receiver.type) === b.owner.extent.kind
          ) {
            if (x.method === "length" && x.args.length === 0 && x.type.kind === "f64") return true;
            const sep = x.args[0],
              { count, kind, units, percentFree } = b.owner.extent;
            if (
              x.method === "join" &&
              x.type.kind === "string" &&
              x.args.length === 1 &&
              sep?.kind === "strLit" &&
              count * units + Math.max(0, count - 1) * sep.value.length <= TextLimit
            ) {
              b.owner.joins.set(x, {
                receiver: x.receiver,
                separator: sep,
                helper: kind === "f64" ? "JoinBoundedNumberArray" : "JoinBoundedTextArray",
                percentFree: percentFree && !sep.value.includes("%"),
              });
              return true;
            }
          }
        }
        if (x.kind === "varRef" || x.kind === "assignExpr" || x.kind === "incDec")
          escaped(x.localId);
        if (x.kind === "closure" || x.kind === "classRef") x.captures?.forEach(escaped);
        return everyExprChild(x, e, s);
      }
      function s(x: IrStmt): boolean {
        if ("localId" in x) {
          const b = binding(x.localId);
          if (b?.stmt === x && b.index === index && (local?.has(x.localId) || fn === initializer)) {
            b.writes++;
            if (
              (x.kind === "assign" && x.value.kind === "varRef") ||
              (x.kind === "varDecl" && x.init?.kind === "varRef")
            )
              return true;
          } else escaped(x.localId);
        }
        if (x.kind === "tryCatch" && x.catchLocalId !== null) escaped(x.catchLocalId);
        return everyStmtChild(x, e, s);
      }
      s(top);
    }
  }
  const all = [
    ...globalAliases.values(),
    ...[...localAliases.values()].flatMap((x) => [...x.values()]),
  ];
  for (const b of all) if (b.writes !== 1) b.owner.unsafe = true;
  for (const b of all)
    if (!b.owner.unsafe) for (const [site, join] of b.owner.joins) result.set(site, join);
  return result;
}
