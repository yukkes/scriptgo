import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { maxNumberTextUnits } from "./bounded-live-text-join.js";
import {
  onceEnteredInitializer,
  type proveOptionalPlainReferenceReads,
} from "./optional-record-proof.js";
import { straightInitializer, unwrapStraightStatement } from "./set-array-seed.js";

type Proof = ReturnType<typeof proveOptionalPlainReferenceReads>;
type NumericMap = Extract<IrType, { kind: "map" }>;
type Intrinsic = Extract<IrExpr, { kind: "arrIntrinsic" }>;
type Join = { receiver: IrExpr; separator: Extract<IrExpr, { kind: "strLit" }> };
type Fact = {
  map: NumericMap;
  position: number;
  init: IrStmt;
  unsafe: boolean;
  writes: number;
  seeds: number;
  grows: number;
  pushes: Set<IrExpr>;
  joins: Map<IrExpr, Join>;
};
type Alias = { fact: Fact; position: number; init: IrStmt; writes: number };

const isNumericArray = (type: IrType): boolean =>
  type.kind === "array" && !type.optionalElements && type.elem.kind === "f64";
function denseCount(value: IrExpr) {
  if (
    value.kind === "arrayLit" &&
    isNumericArray(value.type) &&
    !value.spreads?.length &&
    value.elems.every((item) => item.type.kind === "f64")
  )
    return value.elems.length;
}

/** A closed immutable global collection holds only fresh, small number arrays.
 * Guarded Get aliases cannot escape. Overestimate every reachable length by
 * the largest initial length plus all appends on acyclic initializer paths. */
export function proveBoundedMapNumberArrays(mod: IrModule, presence: Proof) {
  const joins = new Map<IrExpr, Join>();
  const pushes = new Set<IrExpr>();
  if (mod.prototypeOverrideArrayKinds?.length) return { joins, pushes };
  const initializer = onceEnteredInitializer(mod);
  if (!initializer) return { joins, pushes };
  const declared = new Map(
    (mod.globals ?? [])
      .filter((g) => g.mutable === false && !g.tdz && !g.initFlag && g.source)
      .map((g) => [g.id, g.type]),
  );
  const facts = new Map<string, Fact>();
  const aliases = new Map<string, Alias>();
  initializer.body.forEach((root, index) => {
    const init = straightInitializer(root);
    const type = init === undefined ? undefined : declared.get(init.localId);
    if (!init || !type || !typeEquals(type, init.value.type)) return;
    const expr = init.value;
    if (
      type.kind === "map" &&
      isNumericArray(type.value) &&
      ["f64", "string"].includes(type.key.kind) &&
      expr.kind === "mapNew" &&
      !expr.seed?.length
    ) {
      if (facts.has(init.localId)) facts.get(init.localId)!.unsafe = true;
      else
        facts.set(init.localId, {
          map: type,
          position: index,
          init: unwrapStraightStatement(root),
          writes: 0,
          unsafe: false,
          seeds: 0,
          grows: 0,
          pushes: new Set(),
          joins: new Map(),
        });
    }
    if (
      type.kind === "union" &&
      expr.kind === "mapIntrinsic" &&
      expr.method === "get" &&
      expr.receiver.kind === "varRef" &&
      expr.args.length === 1
    ) {
      const fact = facts.get(expr.receiver.localId);
      if (
        !fact ||
        fact.position >= index ||
        !typeEquals(expr.receiver.type, fact.map) ||
        !typeEquals(expr.args[0]!.type, fact.map.key)
      )
        return;
      const old = aliases.get(init.localId);
      if (old) {
        old.fact.unsafe = true;
        fact.unsafe = true;
      } else
        aliases.set(init.localId, {
          fact,
          position: index,
          init: unwrapStraightStatement(root),
          writes: 0,
        });
    }
  });
  if (aliases.size === 0) return { joins, pushes };

  function escapes(id: string) {
    const fact = facts.get(id) ?? aliases.get(id)?.fact;
    if (fact) fact.unsafe = true;
  }
  for (const owner of mod.functions) {
    [
      ...owner.params,
      ...owner.locals,
      ...(owner.captures ?? []),
      ...(owner.classCaptures ?? []),
    ].forEach((x) => escapes("localId" in x ? x.localId : x.id));
    owner.body.forEach((root, index) => {
      const top = unwrapStraightStatement(root);
      function fromReceiver(receiver: IrExpr): Alias | undefined {
        const live = presence.selected.get(receiver) ?? receiver;
        if (
          owner !== initializer ||
          live.kind !== "unionNarrow" ||
          !presence.reads.has(live) ||
          live.value.kind !== "varRef" ||
          !isNumericArray(receiver.type)
        )
          return;
        const alias = aliases.get(live.value.localId);
        if (alias && index > alias.position) return alias;
      }
      function examineArray(op: Intrinsic, alias: Alias, acyclic: boolean): boolean {
        if (op.method === "length" && op.args.length === 0 && op.type.kind === "f64") return true;
        if (
          op.method === "push" &&
          acyclic &&
          op.type.kind === "f64" &&
          op.args.every((arg) => arg.type.kind === "f64")
        ) {
          alias.fact.grows += op.args.length;
          alias.fact.pushes.add(op);
          return op.args.every((arg) => expression(arg, false));
        }
        if (
          op.method === "join" &&
          op.type.kind === "string" &&
          op.args.length === 1 &&
          op.args[0]?.kind === "strLit"
        ) {
          alias.fact.joins.set(op, { receiver: op.receiver, separator: op.args[0] });
          return true;
        }
        return false;
      }
      function expression(e: IrExpr, acyclic: boolean): boolean {
        if (e.kind === "arrIntrinsic") {
          const alias = fromReceiver(e.receiver);
          if (alias && examineArray(e, alias, acyclic)) return true;
        }
        if (
          e.kind === "unionIsTag" &&
          e.value.kind === "varRef" &&
          owner === initializer &&
          e.type.kind === "bool" &&
          e.value.type.kind === "union" &&
          e.value.type.unionId === e.unionId
        ) {
          const alias = aliases.get(e.value.localId);
          if (alias && index > alias.position) return true;
        }
        if (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec")
          escapes(e.localId);
        if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(escapes);
        return everyExprChild(
          e,
          (child) => expression(child, acyclic),
          (child) => statement(child, false),
        );
      }
      function statement(s: IrStmt, acyclic: boolean): boolean {
        if ("localId" in s) {
          const fact = facts.get(s.localId);
          const alias = aliases.get(s.localId);
          if (owner === initializer && top === s && s.kind === "assign") {
            if (fact?.init === s) {
              fact.writes++;
              return true;
            }
            if (alias?.init === s && s.value.kind === "mapIntrinsic") {
              alias.writes++;
              return s.value.args.every((arg) => expression(arg, false));
            }
          }
          escapes(s.localId);
        }
        if (s.kind === "tryCatch" && s.catchLocalId !== null) escapes(s.catchLocalId);
        if (s.kind === "exprStmt" && s === top && owner === initializer) {
          const e = s.expr;
          if (e.kind === "mapIntrinsic" && e.method === "set" && e.receiver.kind === "varRef") {
            const fact = facts.get(e.receiver.localId);
            if (
              fact &&
              index > fact.position &&
              e.args.length === 2 &&
              typeEquals(e.receiver.type, fact.map) &&
              typeEquals(e.args[0]!.type, fact.map.key) &&
              typeEquals(e.args[1]!.type, fact.map.value)
            ) {
              const count = denseCount(e.args[1]!);
              if (count !== undefined) {
                fact.seeds = Math.max(fact.seeds, count);
                return e.args.every((arg) => expression(arg, false));
              }
            }
          }
        }
        const simple =
          acyclic &&
          (s.kind === "if" || s.kind === "exprStmt" || (s.kind === "block" && !s.labels?.length));
        return everyStmtChild(
          s,
          (child) => expression(child, simple),
          (child) => statement(child, simple),
        );
      }
      statement(root, owner === initializer);
    });
  }
  for (const alias of aliases.values()) if (alias.writes !== 1) alias.fact.unsafe = true;
  for (const {
    unsafe,
    writes,
    seeds,
    grows,
    joins: localJoins,
    pushes: localPushes,
  } of facts.values()) {
    const limit = seeds + grows;
    if (unsafe || writes !== 1 || limit > 256) continue;
    for (const push of localPushes) pushes.add(push);
    for (const [key, join] of localJoins) {
      if (
        limit * maxNumberTextUnits + Math.max(0, limit - 1) * join.separator.value.length <=
        16 * 1024 * 1024
      )
        joins.set(key, join);
    }
  }
  return { joins, pushes };
}
