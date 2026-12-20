import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Store = Extract<IrStmt, { kind: "arraySet" | "arraySetUndefined" }>;
type Resize = Extract<IrStmt, { kind: "arraySetLength" }>;
const F64 = { kind: "f64" } as const;
const ref = (e: IrExpr | null | undefined, id: string, type: IrType): boolean =>
  e?.kind === "varRef" && e.localId === id && typeEquals(e.type, type);
const num = (e: IrExpr | null | undefined, value: number): boolean =>
  e?.kind === "numLit" && e.type.kind === "f64" && Object.is(e.value, value);

function inlineWrites(fn: IrFunction): { writes: Store[]; finish?: Resize } | undefined {
  if (
    !/^%arr\.(?:loop|fused)\.[a-f0-9]+$/.test(fn.name) ||
    fn.async ||
    fn.generator ||
    fn.tier ||
    fn.jsEntry ||
    fn.boxesSource ||
    fn.ownsPrototype ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 1 ||
    ![4, 6].includes(fn.body.length)
  )
    return;
  const input = fn.params[0]!;
  const source = input.type;
  const output = fn.returnType;
  const indexed = fn.body.length === 6;
  const [snapshot, fresh] = fn.body;
  const loop = fn.body[indexed ? 3 : 2];
  const returned = fn.body.at(-1);
  if (
    source.kind !== "array" ||
    source.optionalElements ||
    output.kind !== "array" ||
    output.optionalElements ||
    !["f64", "bool", "string", "record", "array", "union"].includes(output.elem.kind) ||
    snapshot?.kind !== "varDecl" ||
    snapshot.init?.kind !== "arrIntrinsic" ||
    snapshot.init.method !== "length" ||
    snapshot.init.args.length !== 0 ||
    snapshot.init.type.kind !== "f64" ||
    !ref(snapshot.init.receiver, input.localId, source) ||
    fresh?.kind !== "varDecl" ||
    fresh.init?.kind !== "arrayLit" ||
    fresh.init.elems.length !== 0 ||
    fresh.init.spreads?.length ||
    !typeEquals(fresh.init.type, output) ||
    loop?.kind !== "for" ||
    loop.labels?.length ||
    loop.init?.kind !== "varDecl" ||
    !num(loop.init.init, 0) ||
    loop.cond?.kind !== "bin" ||
    loop.cond.op !== "<" ||
    loop.cond.type.kind !== "bool" ||
    !ref(loop.cond.left, loop.init.localId, F64) ||
    !ref(loop.cond.right, snapshot.localId, F64) ||
    loop.update?.kind !== "assign" ||
    loop.update.initializes ||
    loop.update.localId !== loop.init.localId ||
    loop.update.value.kind !== "bin" ||
    loop.update.value.op !== "+" ||
    loop.update.value.type.kind !== "f64" ||
    !ref(loop.update.value.left, loop.init.localId, F64) ||
    !num(loop.update.value.right, 1) ||
    loop.body.length !== 1 ||
    returned?.kind !== "return" ||
    returned.awaited ||
    !ref(returned.value, fresh.localId, output)
  )
    return;
  const element = output.elem;
  const n = snapshot.localId;
  const i = loop.init.localId;
  const out = fresh.localId;
  const watched = new Set([input.localId, n, i, out]);
  const locals = new Map(fn.locals.map((x) => [x.id, x]));
  const bindings: readonly [string, IrType][] = [
    [input.localId, source],
    [n, F64],
    [i, F64],
    [out, output],
  ];
  if (
    watched.size !== 4 ||
    locals.size !== fn.locals.length ||
    bindings.some(([id, type]) => {
      const slot = locals.get(id);
      return !slot || slot.boxed || slot.tdz || !typeEquals(slot.type, type);
    })
  )
    return;
  // The pipeline lowerer spells the full [0,n) extent as
  // 0 < n ? n - 0 : 0. No other endpoint/offset is proved here.
  const span = (length: IrExpr): boolean =>
    ref(length, n, F64) ||
    (length.kind === "ternary" &&
      length.type.kind === "f64" &&
      length.cond.kind === "bin" &&
      length.cond.op === "<" &&
      length.cond.type.kind === "bool" &&
      num(length.cond.left, 0) &&
      ref(length.cond.right, n, F64) &&
      length.then.kind === "bin" &&
      length.then.op === "-" &&
      length.then.type.kind === "f64" &&
      ref(length.then.left, n, F64) &&
      num(length.then.right, 0) &&
      num(length.else_, 0));
  const resize = (s: IrStmt | undefined, hint: boolean): s is Resize =>
    s?.kind === "arraySetLength" &&
    !s.pop &&
    Boolean(s.reserve) === hint &&
    ref(s.arr, out, output) &&
    span(s.length);
  let finish: Resize | undefined;
  if (indexed) {
    const tail = fn.body[4];
    if (!resize(fn.body[2], true) || !resize(tail, false)) return;
    finish = tail;
  }
  const atWriteIndex = (e: IrExpr) =>
    indexed
      ? ref(e, i, F64)
      : e.kind === "arrIntrinsic" &&
        e.method === "length" &&
        e.type.kind === "f64" &&
        e.args.length === 0 &&
        ref(e.receiver, out, output);
  const has = loop.body[0];
  if (
    has?.kind !== "if" ||
    has.else_ !== null ||
    has.cond.kind !== "arrayHas" ||
    has.cond.type.kind !== "bool" ||
    !ref(has.cond.arr, input.localId, source) ||
    !ref(has.cond.index, i, F64)
  )
    return;

  // Shared output proof for either an indexed map or a compacting
  // pipeline. In the second case at most one store can occur per
  // iteration, so its pre-append output length is strictly below the
  // original UInt32 input length. The rejected path of a
  // filter appends nothing. No nested loops get an output privilege.
  function terminal(body: readonly IrStmt[], depth: number): Store[] | undefined {
    if (depth > 3) return;
    const tail = body.at(-1);
    if (tail?.kind === "arraySet" || tail?.kind === "arraySetUndefined") {
      if (
        ref(tail.arr, out, output) &&
        atWriteIndex(tail.index) &&
        (tail.kind === "arraySetUndefined" || typeEquals(tail.value.type, element))
      )
        return [tail];
      return;
    }
    if (tail?.kind === "block") return terminal(tail.body, depth + 1);
    if (tail?.kind === "if" && tail.cond.type.kind === "bool") {
      const yes = terminal(tail.then, depth + 1);
      const no = tail.else_ === null ? (indexed ? undefined : []) : terminal(tail.else_, depth + 1);
      if (yes && no) return [...yes, ...no];
    }
  }
  const writes = terminal(has.then, 0);
  if (!writes || new Set(writes).size !== writes.length) return;
  const allowed = new Set<IrStmt>(writes);
  // Subtree traversal explicitly allows only these receivers, not any
  // arbitrary second output use that happens to share a varRef object.
  const used = new Set<IrStmt>();
  const e = (expr: IrExpr): boolean => {
    if (expr.kind === "varRef" && expr.localId === out) return false;
    if ((expr.kind === "assignExpr" || expr.kind === "incDec") && watched.has(expr.localId))
      return false;
    if (
      (expr.kind === "closure" || expr.kind === "classRef") &&
      expr.captures?.some((id) => watched.has(id))
    )
      return false;
    return everyExprChild(expr, e, s);
  };
  const s = (stmt: IrStmt): boolean => {
    if ("localId" in stmt && watched.has(stmt.localId)) return false;
    if (stmt.kind === "tryCatch" && stmt.catchLocalId !== null && watched.has(stmt.catchLocalId))
      return false;
    if ((stmt.kind === "arraySet" || stmt.kind === "arraySetUndefined") && allowed.has(stmt)) {
      if (used.has(stmt)) return false;
      used.add(stmt);
      return stmt.kind === "arraySetUndefined" || e(stmt.value);
    }
    return everyStmtChild(stmt, e, s);
  };
  if (!has.then.every(s) || used.size !== allowed.size) return;
  return finish ? { writes, finish } : { writes };
}

/** Bound fresh inline pipeline output, not source reads. Earlier
 * inlined stages may mutate live source slots; that neither changes the
 * snapshot nor allows a payload read based only on HasProperty. */
export function proveInlineArrayMapWrites(mod: IrModule) {
  const writes = new Set<IrStmt>();
  const finishes = new Set<IrStmt>();
  const compacts = new Set<IrStmt>();
  if (
    mod.prototypeOverrideArrayKinds?.length ||
    mod.foreignElementKeys?.length ||
    mod.workers ||
    mod.workerThreads
  )
    return { writes, finishes, compacts };
  const plans = mod.functions.flatMap((fn) => {
    const found = inlineWrites(fn);
    return found ? [found] : [];
  });
  if (!plans.length) return { writes, finishes, compacts };
  const seen = new Map<IrStmt, number>();
  for (const p of plans) {
    for (const site of p.writes) seen.set(site, 0);
    if (p.finish) seen.set(p.finish, 0);
  }
  const e = (expr: IrExpr): boolean => everyExprChild(expr, e, s);
  const s = (stmt: IrStmt): boolean => {
    const found = seen.get(stmt);
    if (found !== undefined) seen.set(stmt, found + 1);
    return everyStmtChild(stmt, e, s);
  };
  for (const fn of mod.functions) fn.body.every(s);
  for (const plan of plans) {
    if (
      (plan.finish && seen.get(plan.finish) !== 1) ||
      plan.writes.some((ch) => seen.get(ch) !== 1)
    )
      continue;
    for (const site of plan.writes) {
      writes.add(site);
      if (!plan.finish) compacts.add(site);
    }
    if (plan.finish) finishes.add(plan.finish);
  }
  return { writes, finishes, compacts };
}
