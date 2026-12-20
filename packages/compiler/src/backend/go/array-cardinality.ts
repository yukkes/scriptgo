import { arrayObservers } from "./array-observation.js";
import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

type Get = Extract<IrExpr, { kind: "arrayGet" }>;
type Call = Extract<IrExpr, { kind: "call" }>;
type Arr = Extract<IrType, { kind: "array" }>;
type Slot = { array: IrExpr; index: IrExpr };
export type IndexedArrayHelper = { source: Arr; union: string; present: number; missing: number };
type Extent = {
  owner: IrFunction;
  root: IrExpr;
  at: number;
  init: IrStmt;
  length: number;
  type: Arr;
  writes: number;
  invalid: boolean;
  candidates: [IrExpr, Get][];
  growth: number;
  approvedAppends: IrExpr[];
  readerCalls: [Call, number, number][];
};

const num = (e: IrExpr | undefined, v: number) => e?.kind === "numLit" && e.value === v;
const same = (a: IrExpr, b: IrExpr) =>
  typeEquals(a.type, b.type) &&
  ((a.kind === "varRef" && b.kind === "varRef" && a.localId === b.localId) ||
    (a.kind === "numLit" && b.kind === "numLit" && a.value === b.value));
const ref = (e: IrExpr | undefined, id: string) => e?.kind === "varRef" && e.localId === id;
function validArray(t: IrType): t is Arr {
  return (
    t.kind === "array" &&
    !t.optionalElements &&
    ["f64", "bool", "string", "record", "array", "union"].includes(t.elem.kind)
  );
}
function getterMatches(e: IrExpr, slot: Slot): e is Get {
  return (
    e.kind === "arrayGet" &&
    validArray(slot.array.type) &&
    typeEquals(e.type, slot.array.type.elem) &&
    same(e.arr, slot.array) &&
    same(e.index, slot.index)
  );
}
function stateOne(e: IrExpr): Slot | undefined {
  if (e.kind !== "bin" || e.op !== "===" || e.left.kind !== "arrayState" || !num(e.right, 1))
    return;
  if (e.left.arr.kind === "varRef" && e.left.index.type.kind === "f64")
    return { array: e.left.arr, index: e.left.index };
}

/** The typed frontend can project an ordinary optional index through a small
 * helper. Require its whole effect-free body and exact tag mapping before
 * replacing a call, not its name alone. */
export function indexedArrayHelper(
  f: IrFunction,
  unions: ReadonlyMap<string, readonly IrType[]>,
): IndexedArrayHelper | undefined {
  if (
    f.async ||
    f.generator ||
    f.tier ||
    f.captures?.length ||
    f.classCaptures?.length ||
    f.locals.some((l) => l.boxed || l.tdz) ||
    f.params.length !== 2 ||
    f.body.length !== 1 ||
    f.returnType.kind !== "union"
  )
    return;
  const [a, i] = f.params,
    [ret] = f.body;
  if (
    !a ||
    !i ||
    !validArray(a.type) ||
    ret?.kind !== "return" ||
    ret.awaited ||
    ret.value?.kind !== "ternary"
  )
    return;
  const { cond, then, else_ } = ret.value,
    slot = stateOne(cond);
  if (
    !slot ||
    !ref(slot.array, a.localId) ||
    !ref(slot.index, i.localId) ||
    !typeEquals(slot.array.type, a.type) ||
    then.kind !== "unionWrap" ||
    else_.kind !== "unionWrap" ||
    then.unionId !== f.returnType.unionId ||
    else_.unionId !== then.unionId ||
    !getterMatches(then.value, slot) ||
    else_.value.kind !== "unitLit" ||
    else_.value.unit !== "undefined"
  )
    return;
  const tags = unions.get(then.unionId);
  const present = tags?.[then.tag];
  if (
    tags?.length !== 2 ||
    !present ||
    !typeEquals(present, a.type.elem) ||
    tags[else_.tag]?.kind !== "undefinedT"
  )
    return;
  return { source: a.type, union: then.unionId, present: then.tag, missing: else_.tag };
}

function guardedMember(
  e: IrExpr,
  indexed: ReadonlyMap<string, IndexedArrayHelper>,
): { synthetic: Get; original: Call } | undefined {
  if (
    e.kind !== "seqExpr" ||
    e.diverges ||
    e.generatorDelegate ||
    e.stmts.length !== 1 ||
    e.stmts[0]?.kind !== "varDecl"
  )
    return;
  const decl = e.stmts[0],
    call = decl.init,
    v = e.result;
  if (
    call?.kind !== "call" ||
    call.args.length !== 2 ||
    v.kind !== "ternary" ||
    v.cond.kind !== "unionIsTag" ||
    v.cond.negated ||
    !ref(v.cond.value, decl.localId) ||
    v.then.kind !== "libCall" ||
    v.then.fn !== "error.nodeThrow" ||
    v.else_.kind !== "unionNarrow" ||
    !ref(v.else_.value, decl.localId)
  )
    return;
  const plan = indexed.get(call.callee);
  if (
    !plan ||
    call.type.kind !== "union" ||
    call.type.unionId !== plan.union ||
    v.cond.unionId !== plan.union ||
    v.cond.tag !== plan.missing ||
    v.else_.unionId !== plan.union ||
    v.else_.tag !== plan.present ||
    !typeEquals(e.type, plan.source.elem) ||
    !typeEquals(v.type, e.type) ||
    !typeEquals(v.else_.type, e.type) ||
    !typeEquals(call.args[0]!.type, plan.source)
  )
    return;
  return {
    synthetic: {
      kind: "arrayGet",
      arr: call.args[0]!,
      index: call.args[1]!,
      type: e.type,
      loc: e.loc,
    },
    original: call,
  };
}

/** One conservative owner/extent analysis for definite-present record,
 * nested array and scalar indices. Do not substitute an upper bound for
 * exact cardinality, or a slot-presence test for a compatible payload. */
export function arrayCardinality(
  mod: IrModule,
  exactResults: ReadonlyMap<IrExpr, number>,
  observerCalls: ReadonlySet<IrExpr>,
  eagerDenseSource: (value: IrExpr) => boolean = () => false,
) {
  const proven = new Map<IrExpr, Get>();
  const cursorReads = new Set<IrExpr>();
  const denseCalls = new Map<Call, Map<number, number>>();
  const boundedAppends = new Set<IrExpr>();
  const result = { proven, cursorReads, denseCalls, boundedAppends };
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const rootInit = onceEnteredInitializer(mod);
  const observes = arrayObservers(mod);
  const globals = new Map(
    (mod.globals ?? [])
      .filter((g) => !g.mutable && !g.tdz && !g.initFlag && g.source)
      .map((g) => [g.id, g.type]),
  );
  const globalFacts = new Map<string, Extent>();
  const localFacts = new Map<IrFunction, Map<string, Extent>>();
  const shapeTags = new Map(
    (mod.unions ?? []).filter((u) => !u.discriminant).map((u) => [u.id, u.arms]),
  );
  const helpers = new Map<string, IndexedArrayHelper>();
  for (const f of mod.functions) {
    const h = indexedArrayHelper(f, shapeTags);
    if (h) helpers.set(f.name, h);
  }
  for (const f of mod.functions) {
    if (f.async || f.generator || f.tier) continue;
    const locals = new Map(
      f.locals
        .filter((l) => !l.mutable && !l.tdz && !l.boxed && l.source)
        .map((l) => [l.id, l.type]),
    );
    const facts = new Map<string, Extent>();
    localFacts.set(f, facts);
    for (const [at, root] of f.body.entries()) {
      const s = unwrapStraightStatement(root);
      if (s.kind !== "assign" && s.kind !== "varDecl") continue;
      const type =
        s.kind === "assign"
          ? f === rootInit
            ? globals.get(s.localId)
            : undefined
          : locals.get(s.localId);
      const init = s.kind === "assign" ? s.value : s.init;
      if (!init || !type || !validArray(type) || !typeEquals(type, init.type)) continue;
      const n =
        init.kind === "arrayLit" &&
        !init.spreads?.length &&
        init.elems.every((x) => x.kind !== "unitLit" && typeEquals(x.type, type.elem))
          ? init.elems.length
          : exactResults.get(init);
      if (n === undefined || !Number.isInteger(n) || n < 0 || n >= 0xffffffff) continue;
      const map = s.kind === "assign" ? globalFacts : facts;
      const old = map.get(s.localId);
      if (old) old.invalid = true;
      else
        map.set(s.localId, {
          owner: f,
          root: init,
          at,
          init: s,
          length: n,
          type,
          writes: 0,
          invalid: false,
          candidates: [],
          growth: 0,
          approvedAppends: [],
          readerCalls: [],
        });
    }
  }
  const tupleShapes = new Set((mod.records ?? []).filter((r) => r.tuple).map((r) => r.id));
  function pureAppend(e: IrExpr, depth = 0): boolean {
    if (depth > 8) return false;
    if (["numLit", "strLit", "boolLit", "varRef"].includes(e.kind)) return true;
    if (e.kind === "recordLit" && e.type.kind === "record")
      return !e.nullProto && e.fields.every((f) => pureAppend(f.value, depth + 1));
    if (e.kind === "arrayLit")
      return !e.spreads?.length && e.elems.every((x) => pureAppend(x, depth + 1));
    return false;
  }
  const counts = new Map<IrExpr, number>();
  for (const f of mod.functions) {
    const local = localFacts.get(f);
    for (const decl of [
      ...f.locals,
      ...f.params,
      ...(f.captures ?? []),
      ...(f.classCaptures ?? []),
    ]) {
      const id = "localId" in decl ? decl.localId : decl.id;
      const shadow = globalFacts.get(id);
      if (shadow) shadow.invalid = true;
    }
    const temporaryUses = new Map<string, number>();
    const tempDecls = new Map(
      f.locals
        .filter((l) => !l.boxed && !l.tdz && l.id.startsWith("%propertyRecv."))
        .map((l) => [l.id, l.type]),
    );
    const bump = (id: string) => {
      if (tempDecls.has(id)) temporaryUses.set(id, (temporaryUses.get(id) ?? 0) + 1);
    };
    function tempExpr(e: IrExpr): boolean {
      if (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") bump(e.localId);
      if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(bump);
      return everyExprChild(e, tempExpr, tempStmt);
    }
    function tempStmt(s: IrStmt): boolean {
      if ("localId" in s) bump(s.localId);
      if (s.kind === "tryCatch" && s.catchLocalId !== null) bump(s.catchLocalId);
      return everyStmtChild(s, tempExpr, tempStmt);
    }
    for (const x of [...(f.captures ?? []), ...(f.classCaptures ?? []), ...f.params])
      bump(x.localId);
    if (tempDecls.size) f.body.every(tempStmt);
    const get = (id: string) => local?.get(id) ?? globalFacts.get(id);
    const escape = (id: string) => {
      const v = get(id);
      if (v) v.invalid = true;
    };
    for (const x of [...(f.captures ?? []), ...(f.classCaptures ?? [])]) escape(x.localId);
    for (const [at, top] of f.body.entries()) {
      const binding = (x: IrExpr): Extent | undefined =>
        x.kind === "varRef" ? get(x.localId) : undefined;
      const observe = (x: IrExpr): Extent | undefined => {
        const v = binding(x);
        if (!v) return;
        if (v.owner !== f || at <= v.at || !typeEquals(x.type, v.type)) {
          v.invalid = true;
          return;
        }
        return v;
      };
      const getSlot = (x: Get, when: IrExpr) => {
        const v = observe(x.arr),
          i = x.index;
        if (
          v &&
          i.kind === "numLit" &&
          Number.isInteger(i.value) &&
          i.value >= 0 &&
          i.value < v.length &&
          typeEquals(x.type, v.type.elem)
        )
          v.candidates.push([when, x]);
      };
      function expr(e: IrExpr): boolean {
        counts.set(e, (counts.get(e) ?? 0) + 1);
        const member = guardedMember(e, helpers);
        if (member && e.kind === "seqExpr" && e.stmts[0]?.kind === "varDecl") {
          const id = e.stmts[0].localId,
            ty = tempDecls.get(id);
          if (temporaryUses.get(id) === 3 && ty && typeEquals(ty, member.original.type))
            getSlot(member.synthetic, e);
        }
        if (e.kind === "ternary") {
          const slot = stateOne(e.cond);
          if (
            slot &&
            getterMatches(e.then, slot) &&
            e.else_.kind === "libCall" &&
            e.else_.fn === "error.nodeThrow" &&
            typeEquals(e.type, e.then.type)
          )
            getSlot(e.then, e);
        }
        if (e.kind === "arrayGet" || e.kind === "arrayState" || e.kind === "arrayHas") {
          if (binding(e.arr)) {
            observe(e.arr);
            return expr(e.index);
          }
        }
        if (
          e.kind === "arrIntrinsic" &&
          e.method === "push" &&
          e.type.kind === "f64" &&
          binding(e.receiver)
        ) {
          const f = observe(e.receiver);
          const direct = unwrapStraightStatement(top);
          if (
            f &&
            direct.kind === "exprStmt" &&
            direct.expr === e &&
            f.type.elem.kind === "record" &&
            tupleShapes.has(f.type.elem.shapeId) &&
            e.args.length >= 1 &&
            f.length + f.growth + e.args.length <= 0xffffffff &&
            e.args.every((x) => typeEquals(x.type, f.type.elem) && pureAppend(x))
          ) {
            f.growth += e.args.length;
            f.approvedAppends.push(e);
            return e.args.every(expr);
          }
          if (f) f.invalid = true;
        }
        if (
          e.kind === "arrIntrinsic" &&
          binding(e.receiver) &&
          ((e.method === "length" && !e.args.length) ||
            (e.method === "join" &&
              e.args.every((x) => x.type.kind === "string") &&
              e.receiver.type.kind === "array" &&
              ["f64", "bool", "string"].includes(e.receiver.type.elem.kind)))
        ) {
          observe(e.receiver);
          return e.args.every(expr);
        }
        if (e.kind === "call") {
          const known = observes.get(e.callee);
          return e.args.every((arg, i) => {
            if (
              binding(arg) &&
              (known?.has(i) || (i === 0 && (helpers.has(e.callee) || observerCalls.has(e))))
            ) {
              const fact = observe(arg);
              if (fact && known?.has(i)) fact.readerCalls.push([e, i, fact.length + fact.growth]);
              return true;
            }
            return expr(arg);
          });
        }
        if (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec")
          escape(e.localId);
        if (e.kind === "closure" || e.kind === "classRef") e.captures?.forEach(escape);
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if ("localId" in s) {
          const v = get(s.localId);
          if (v?.init === s && v.owner === f && v.at === at) v.writes++;
          else if (v) v.invalid = true;
        }
        if (s.kind === "tryCatch" && s.catchLocalId !== null) escape(s.catchLocalId);
        return everyStmtChild(s, expr, stmt);
      }
      stmt(top);
    }
  }
  const all = [
    ...globalFacts.values(),
    ...[...localFacts.values()].flatMap((x) => [...x.values()]),
  ];
  const denseUses = new Map<Call, Set<number>>();
  for (const fact of all) {
    if (fact.invalid || fact.writes !== 1) continue;
    for (const [site, read] of fact.candidates) if (counts.get(site) === 1) proven.set(site, read);
    for (const a of fact.approvedAppends) if (counts.get(a) === 1) boundedAppends.add(a);
    for (const [call, slot, length] of fact.readerCalls) {
      if (counts.get(call) !== 1) continue;
      const known = denseUses.get(call);
      if (known) known.add(slot);
      else denseUses.set(call, new Set([slot]));
      const lengths = denseCalls.get(call);
      if (lengths) lengths.set(slot, length);
      else denseCalls.set(call, new Map([[slot, length]]));
    }
  }
  function fresh(arg: IrExpr): boolean {
    if (!validArray(arg.type)) return false;
    const elem = arg.type.elem;
    return (
      (arg.kind === "arrayLit" &&
        !arg.spreads?.length &&
        arg.elems.every((x) => x.kind !== "unitLit" && typeEquals(x.type, elem))) ||
      exactResults.has(arg) ||
      eagerDenseSource(arg)
    );
  }
  const callers = new Map<string, Call[]>(),
    escaped = new Set<string>();
  function collectExpr(e: IrExpr): boolean {
    if (e.kind === "closure") escaped.add(e.fnName);
    if (e.kind === "call") {
      const calls = callers.get(e.callee);
      if (calls) calls.push(e);
      else callers.set(e.callee, [e]);
    }
    return everyExprChild(e, collectExpr, collectStmt);
  }
  function collectStmt(s: IrStmt): boolean {
    return everyStmtChild(s, collectExpr, collectStmt);
  }
  for (const f of mod.functions) f.body.every(collectStmt);
  for (const f of mod.functions) {
    const sites = callers.get(f.name);
    if (
      (!f.name.startsWith("%arr.") && !f.name.startsWith("%map.seed.")) ||
      f.name === mod.entry ||
      !sites?.length ||
      escaped.has(f.name)
    )
      continue;
    const [initial, loop] = f.body;
    if (
      !initial ||
      loop?.kind !== "for" ||
      loop.init?.kind !== "varDecl" ||
      !num(loop.init.init ?? undefined, 0) ||
      loop.cond?.kind !== "bin" ||
      loop.cond.op !== "<"
    )
      continue;
    const i = loop.init.localId;
    const right = loop.cond.right;
    const saved =
      initial.kind === "varDecl" &&
      initial.init?.kind === "arrIntrinsic" &&
      initial.init.method === "length" &&
      ref(right, initial.localId)
        ? initial
        : undefined;
    const len = saved?.init ?? right;
    if (
      len.kind !== "arrIntrinsic" ||
      len.method !== "length" ||
      len.args.length ||
      len.receiver.kind !== "varRef"
    )
      continue;
    const a = len.receiver.localId,
      n = saved?.localId;
    const p = f.params.findIndex((x) => x.localId === a),
      param = f.params[p];
    if (
      !param ||
      !observes.get(f.name)?.has(p) ||
      !validArray(param.type) ||
      a === i ||
      a === n ||
      i === n ||
      !sites.every(
        (site) =>
          site.args[p] &&
          typeEquals(site.args[p]!.type, param.type) &&
          (denseUses.get(site)?.has(p) || fresh(site.args[p]!)),
      )
    )
      continue;
    if (
      loop.cond?.kind !== "bin" ||
      loop.cond.op !== "<" ||
      !ref(loop.cond.left, i) ||
      loop.update?.kind !== "assign" ||
      loop.update.localId !== i ||
      loop.update.initializes ||
      loop.update.value.kind !== "bin" ||
      loop.update.value.op !== "+" ||
      !ref(loop.update.value.left, i) ||
      !num(loop.update.value.right, 1)
    )
      continue;
    if (f.locals.some((l) => l.boxed && [a, i, n].includes(l.id))) continue;
    const leading = loop.body[0];
    const inner =
      leading?.kind === "if" &&
      leading.cond.kind === "arrayHas" &&
      ref(leading.cond.arr, a) &&
      ref(leading.cond.index, i)
        ? leading.then[0]
        : leading;
    // A direct typed callback reads its callee first, then its original
    // first argument. No other argument runs before this load.
    const invoke = inner?.kind === "exprStmt" ? inner.expr : undefined;
    const first =
      inner?.kind === "varDecl"
        ? inner.init
        : invoke?.kind === "callValue" &&
            !invoke.receiver &&
            !invoke.untyped &&
            invoke.callee.kind === "varRef"
          ? invoke.args[0]
          : undefined;
    if (
      first?.kind !== "arrayGet" ||
      !ref(first.arr, a) ||
      !ref(first.index, i) ||
      !typeEquals(first.type, param.type.elem) ||
      !typeEquals(first.arr.type, param.type) ||
      counts.get(first) !== 1
    )
      continue;
    const cursorInit = loop.init,
      cursorUpdate = loop.update;
    function stable(e: IrExpr): boolean {
      if ((e.kind === "assignExpr" || e.kind === "incDec") && (e.localId === i || e.localId === n))
        return false;
      if (
        (e.kind === "closure" || e.kind === "classRef") &&
        e.captures?.some((x) => x === i || x === n)
      )
        return false;
      return everyExprChild(e, stable, stableStmt);
    }
    function stableStmt(s: IrStmt): boolean {
      if (
        "localId" in s &&
        (s.localId === i || s.localId === n) &&
        s !== saved &&
        s !== cursorInit &&
        s !== cursorUpdate
      )
        return false;
      if (s.kind === "tryCatch" && (s.catchLocalId === i || s.catchLocalId === n)) return false;
      return everyStmtChild(s, stable, stableStmt);
    }
    if (f.body.every(stableStmt)) cursorReads.add(first);
  }
  return result;
}
