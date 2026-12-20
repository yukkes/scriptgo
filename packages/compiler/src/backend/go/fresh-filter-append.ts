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
type Read = Extract<IrExpr, { kind: "arrayGet" }>;
type Ref = Extract<IrExpr, { kind: "varRef" }>;
const ref = (e: IrExpr | null | undefined, id: string): e is Ref =>
  e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null | undefined, value: number) =>
  e?.kind === "numLit" && e.type.kind === "f64" && Object.is(e.value, value);

function length(
  e: IrExpr | null | undefined,
  id: string,
  type: IrType,
): e is Extract<IrExpr, { kind: "arrIntrinsic" }> & { receiver: Ref } {
  return (
    e?.kind === "arrIntrinsic" &&
    e.method === "length" &&
    e.type.kind === "f64" &&
    e.args.length === 0 &&
    ref(e.receiver, id) &&
    typeEquals(e.receiver.type, type)
  );
}

// The output starts empty, does not escape, and grows by at most one slot
// for each index less than the original uint32 input length. Thus each
// pre-append output length is a canonical array index. Source presence is
// deliberately tested on every iteration (callbacks may mutate it).
function filterWrites(
  f: IrFunction,
  unions: ReadonlyMap<string, readonly IrType[]>,
  noOwnUndefined: (type: IrType) => boolean,
): { writes: Store[]; read: Read } | undefined {
  if (
    !/^%arr\.filter\.[a-f0-9]+$/.test(f.name) ||
    f.async ||
    f.generator ||
    f.tier ||
    f.jsEntry ||
    f.ownsPrototype ||
    f.boxesSource ||
    f.captures?.length ||
    f.classCaptures?.length ||
    f.params.length !== 2 ||
    f.body.length !== 4 ||
    f.locals.some((l) => l.boxed || l.tdz)
  )
    return undefined;
  const [input, callback] = f.params;
  const [out, snapshot, loop, finish] = f.body;
  const source = input!.type;
  const predicate = callback!.type;
  const result = f.returnType;
  if (
    source.kind !== "array" ||
    source.optionalElements ||
    result.kind !== "array" ||
    !typeEquals(result, source) ||
    predicate.kind !== "func" ||
    predicate.ret.kind !== "bool" ||
    predicate.rest ||
    predicate.restAbi ||
    predicate.argumentsAll ||
    predicate.argumentsPresence ||
    predicate.params.length < 1 ||
    predicate.params.length > 3 ||
    out?.kind !== "varDecl" ||
    out.init?.kind !== "arrayLit" ||
    !typeEquals(out.init.type, result) ||
    out.init.elems.length !== 0 ||
    out.init.spreads?.length ||
    snapshot?.kind !== "varDecl" ||
    !length(snapshot.init, input!.localId, source) ||
    loop?.kind !== "for" ||
    loop.labels?.length ||
    loop.init?.kind !== "varDecl" ||
    !number(loop.init.init, 0) ||
    loop.cond?.kind !== "bin" ||
    loop.cond.op !== "<" ||
    loop.cond.type.kind !== "bool" ||
    !ref(loop.cond.left, loop.init.localId) ||
    loop.cond.left.type.kind !== "f64" ||
    !ref(loop.cond.right, snapshot.localId) ||
    loop.cond.right.type.kind !== "f64" ||
    loop.update?.kind !== "assign" ||
    loop.update.initializes ||
    loop.update.localId !== loop.init.localId ||
    loop.update.value.kind !== "bin" ||
    loop.update.value.op !== "+" ||
    loop.update.value.type.kind !== "f64" ||
    !ref(loop.update.value.left, loop.init.localId) ||
    loop.update.value.left.type.kind !== "f64" ||
    !number(loop.update.value.right, 1) ||
    loop.body.length !== 1 ||
    finish?.kind !== "return" ||
    finish.awaited ||
    !ref(finish.value, out.localId) ||
    !typeEquals(finish.value.type, result)
  )
    return undefined;

  const guard = loop.body[0];
  const cursor = loop.init.localId;
  if (
    guard?.kind !== "if" ||
    guard.else_ !== null ||
    guard.cond.kind !== "arrayHas" ||
    guard.cond.type.kind !== "bool" ||
    !ref(guard.cond.arr, input!.localId) ||
    !typeEquals(guard.cond.arr.type, source) ||
    !ref(guard.cond.index, cursor) ||
    guard.cond.index.type.kind !== "f64" ||
    guard.then.length !== 2
  )
    return undefined;

  const [saved, filter] = guard.then;
  const watched = new Set([
    input!.localId,
    callback!.localId,
    out.localId,
    snapshot.localId,
    cursor,
    saved?.kind === "varDecl" ? saved.localId : "",
  ]);
  const want = predicate.params;
  const test = filter?.kind === "if" ? filter.cond : undefined;
  if (
    watched.size !== 6 ||
    saved?.kind !== "varDecl" ||
    !saved.init ||
    !typeEquals(saved.init.type, want[0]!) ||
    filter?.kind !== "if" ||
    filter.else_ !== null ||
    test?.kind !== "callValue" ||
    test.receiver !== undefined ||
    test.untyped ||
    test.type.kind !== "bool" ||
    !ref(test.callee, callback!.localId) ||
    !typeEquals(test.callee.type, predicate) ||
    test.args.length !== want.length ||
    !test.args.every((e, i) => typeEquals(e.type, want[i]!)) ||
    !ref(test.args[0], saved.localId) ||
    (want.length >= 2 && !ref(test.args[1], cursor)) ||
    (want.length === 3 && !ref(test.args[2], input!.localId)) ||
    filter.then.length !== 1
  )
    return undefined;

  const indexed = (e: IrExpr): e is Read =>
    e.kind === "arrayGet" &&
    ref(e.arr, input!.localId) &&
    typeEquals(e.arr.type, source) &&
    ref(e.index, cursor) &&
    e.index.type.kind === "f64" &&
    typeEquals(e.type, result.elem);
  const selected = filter.then[0];
  let writes: Store[], read: Read;
  if (selected?.kind === "arraySet") {
    // The front end can choose a narrower scalar callback ABI. Has is
    // a payload proof only after the independent no-state-2 analysis.
    if (
      !noOwnUndefined(source) ||
      !indexed(saved.init) ||
      !ref(selected.value, saved.localId) ||
      !typeEquals(selected.value.type, result.elem)
    )
      return undefined;
    writes = [selected];
    read = saved.init;
  } else {
    if (selected?.kind !== "if" || selected.then.length !== 1 || selected.else_?.length !== 1)
      return undefined;
    const [unit] = selected.then;
    const [payload] = selected.else_;
    const slot = saved.init;
    if (
      selected.cond.kind !== "unionIsTag" ||
      selected.cond.negated ||
      !ref(selected.cond.value, saved.localId) ||
      !typeEquals(selected.cond.value.type, slot.type) ||
      slot.type.kind !== "union" ||
      selected.cond.unionId !== slot.type.unionId ||
      unit?.kind !== "arraySetUndefined" ||
      payload?.kind !== "arraySet" ||
      !typeEquals(payload.value.type, result.elem) ||
      slot.kind !== "ternary" ||
      slot.cond.kind !== "bin" ||
      slot.cond.op !== "===" ||
      slot.cond.type.kind !== "bool" ||
      slot.cond.left.kind !== "arrayState" ||
      slot.cond.left.type.kind !== "f64" ||
      !ref(slot.cond.left.arr, input!.localId) ||
      !typeEquals(slot.cond.left.arr.type, source) ||
      !ref(slot.cond.left.index, cursor) ||
      slot.cond.left.index.type.kind !== "f64" ||
      !number(slot.cond.right, 1) ||
      slot.then.kind !== "unionWrap" ||
      slot.else_.kind !== "unionWrap" ||
      slot.then.unionId !== slot.type.unionId ||
      slot.else_.unionId !== slot.type.unionId ||
      !typeEquals(slot.then.type, slot.type) ||
      !typeEquals(slot.else_.type, slot.type) ||
      selected.cond.tag !== slot.else_.tag ||
      !indexed(slot.then.value) ||
      slot.else_.value.kind !== "unitLit" ||
      slot.else_.value.unit !== "undefined" ||
      slot.else_.value.type.kind !== "undefinedT"
    )
      return undefined;
    const arms = unions.get(selected.cond.unionId);
    if (
      !arms ||
      arms.length !== 2 ||
      arms[slot.else_.tag]?.kind !== "undefinedT" ||
      !arms[slot.then.tag] ||
      !typeEquals(arms[slot.then.tag]!, result.elem)
    )
      return undefined;
    writes = [unit, payload];
    read = slot.then.value;
  }
  const directRefs = new Set<IrExpr>([finish.value]);
  for (const write of writes) {
    if (
      !ref(write.arr, out.localId) ||
      !typeEquals(write.arr.type, result) ||
      !length(write.index, out.localId, result)
    )
      return undefined;
    directRefs.add(write.arr);
    directRefs.add(write.index.receiver);
  }
  // The lowerer may share identical varRef nodes. Count their syntactic
  // appearances below, not their object identities.
  // Read the expressions as authored; never infer a native payload from
  // HasProperty. The only additional privilege is the proved output index.
  // The source/cursor/finish locals cannot be rebound indirectly by a
  // closure; the destination is seen only by these writes and final return.
  let refCount = 0;
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "varRef" && e.localId === out.localId) {
      if (!directRefs.has(e)) return false;
      refCount++;
    }
    if (
      ((e.kind === "assignExpr" || e.kind === "incDec") && watched.has(e.localId)) ||
      ((e.kind === "closure" || e.kind === "classRef") && e.captures?.some((id) => watched.has(id)))
    )
      return false;
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => {
    if (
      ((s.kind === "assign" || s.kind === "varDecl") && watched.has(s.localId) && s !== saved) ||
      (s.kind === "tryCatch" && s.catchLocalId !== null && watched.has(s.catchLocalId))
    )
      return false;
    return everyStmtChild(s, expr, stmt);
  };
  const countRefs = () => refCount;
  if (
    !loop.body.every(stmt) ||
    countRefs() !== 2 * writes.length ||
    !expr(finish.value) ||
    countRefs() !== 2 * writes.length + 1
  )
    return undefined;
  return { writes, read };
}

export function proveFreshFilterAppends(
  mod: IrModule,
  noOwnUndefined: (type: IrType) => boolean = () => false,
) {
  const writes = new Set<IrStmt>();
  const reads = new Set<IrExpr>();
  const helpers = new Set<string>();
  if (mod.prototypeOverrideArrayKinds?.length || mod.foreignElementKeys?.length) {
    return { writes, reads, helpers };
  }
  const possible = mod.functions.filter((f) => f.name.startsWith("%arr.filter."));
  if (!possible.length) return { writes, reads, helpers };
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u.arms]));
  const counts = new Map<IrStmt, number>();
  const tally = (s: IrStmt): boolean => {
    if (s.kind === "arraySet" || s.kind === "arraySetUndefined")
      counts.set(s, (counts.get(s) ?? 0) + 1);
    return everyStmtChild(s, expr, tally);
  };
  const readCounts = new Map<IrExpr, number>();
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "arrayGet") readCounts.set(e, (readCounts.get(e) ?? 0) + 1);
    return everyExprChild(e, expr, tally);
  };
  for (const f of mod.functions) f.body.every(tally);
  for (const f of possible) {
    const proved = filterWrites(f, unions, noOwnUndefined);
    if (
      !proved ||
      proved.writes.some((s) => counts.get(s) !== 1) ||
      readCounts.get(proved.read) !== 1
    )
      continue;
    for (const s of proved.writes) writes.add(s);
    reads.add(proved.read);
    helpers.add(f.name);
  }
  return { writes, reads, helpers };
}
