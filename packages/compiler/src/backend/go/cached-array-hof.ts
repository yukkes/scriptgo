import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

const ref = (e: IrExpr | undefined | null, id: string) => e?.kind === "varRef" && e.localId === id;
const num = (e: IrExpr | undefined | null, n: number) => e?.kind === "numLit" && e.value === n;
type Statement = Extract<IrStmt, { kind: "for" | "varDecl" | "arraySet" }>;
type Declaration = Extract<Statement, { kind: "varDecl" }>;

/** The ordinary array callback lowerer snapshots array.length, and each
 * iteration checks HasProperty before loading its element. Validate the
 * cache/step independently of the callback. The new read fact is for the
 * *first* expression in the guard only, never across effects. */
export function cachedArrayHofProofs(mod: IrModule, noOwnUndefined: (t: IrType) => boolean) {
  const reads = new Set<IrExpr>(),
    writes = new Set<IrStmt>();
  if (mod.prototypeOverrideArrayKinds?.length) return { reads, writes };
  const allReads = new Map<IrExpr, number>();
  const allWrites = new Map<IrStmt, number>();
  const tallyExpr = (e: IrExpr): boolean => {
    if (e.kind === "arrayGet") allReads.set(e, (allReads.get(e) ?? 0) + 1);
    return everyExprChild(e, tallyExpr, tallyStmt);
  };
  const tallyStmt = (s: IrStmt): boolean => {
    if (s.kind === "arraySet") allWrites.set(s, (allWrites.get(s) ?? 0) + 1);
    return everyStmtChild(s, tallyExpr, tallyStmt);
  };
  for (const f of mod.functions) f.body.every(tallyStmt);
  for (const f of mod.functions) {
    const param = f.params[0];
    const first = f.body[0];
    const init = first?.kind === "varDecl" ? first.init : undefined;
    if (
      (!f.name.startsWith("%arr.loop.") && !f.name.startsWith("%arr.fused.")) ||
      !param ||
      !noOwnUndefined(param.type) ||
      f.async ||
      f.generator ||
      f.tier ||
      first?.kind !== "varDecl" ||
      init?.kind !== "arrIntrinsic" ||
      init.method !== "length" ||
      init.type.kind !== "f64" ||
      init.args.length !== 0 ||
      !ref(init.receiver, param.localId)
    )
      continue;
    const n = first.localId;
    const definitions = new Map<string, Declaration>();
    let redefined = false;
    for (const s of f.body) {
      if (s.kind === "for") break;
      if (s.kind === "varDecl") {
        if (definitions.has(s.localId) || f.params.some((p) => p.localId === s.localId))
          redefined = true;
        definitions.set(s.localId, s);
      }
    }
    if (redefined) continue;
    const valueOf = (e: IrExpr | null) =>
      e?.kind === "varRef" ? (definitions.get(e.localId)?.init ?? undefined) : undefined;
    // Accept the exact clamp of Math.trunc(relativeIndex) into [0,n].
    // The lowered NaN branch turns NaN into zero; infinities clamp.
    const upper = (e: IrExpr | null): boolean => {
      if (num(e, 0) || ref(e, n)) return true;
      const v = valueOf(e);
      if (
        v?.kind !== "ternary" ||
        v.cond.kind !== "bin" ||
        v.cond.op !== "<" ||
        v.cond.left.kind !== "varRef" ||
        !num(v.cond.right, 0)
      )
        return false;
      const integer = v.cond.left.localId;
      const i = valueOf(v.cond.left);
      const raw =
        i?.kind === "ternary" && i.cond.kind === "bin" && i.cond.left.kind === "varRef"
          ? i.cond.left.localId
          : undefined;
      if (
        i?.kind !== "ternary" ||
        i.cond.kind !== "bin" ||
        i.cond.op !== "!==" ||
        i.cond.left.kind !== "varRef" ||
        !ref(i.cond.right, i.cond.left.localId) ||
        !num(i.then, 0) ||
        i.else_.kind !== "libCall" ||
        i.else_.fn !== "math.trunc" ||
        i.else_.args.length !== 1 ||
        !ref(i.else_.args[0], i.cond.left.localId) ||
        !f.params.some((p) => p.localId === raw && p.type.kind === "f64")
      )
        return false;
      const sum = (x: IrExpr) =>
        x.kind === "bin" && x.op === "+" && ref(x.left, n) && ref(x.right, integer);
      return (
        v.then.kind === "ternary" &&
        v.then.cond.kind === "bin" &&
        v.then.cond.op === "<" &&
        sum(v.then.cond.left) &&
        num(v.then.cond.right, 0) &&
        num(v.then.then, 0) &&
        sum(v.then.else_) &&
        v.else_.kind === "ternary" &&
        v.else_.cond.kind === "bin" &&
        v.else_.cond.op === "<" &&
        ref(v.else_.cond.left, n) &&
        ref(v.else_.cond.right, integer) &&
        ref(v.else_.then, n) &&
        ref(v.else_.else_, integer)
      );
    };
    for (const [position, loop] of f.body.entries()) {
      if (
        loop.kind !== "for" ||
        loop.labels?.length ||
        loop.init?.kind !== "varDecl" ||
        !upper(loop.init.init) ||
        loop.cond?.kind !== "bin" ||
        loop.cond.op !== "<" ||
        !ref(loop.cond.left, loop.init.localId) ||
        !upper(loop.cond.right) ||
        loop.update?.kind !== "assign" ||
        loop.update.initializes ||
        loop.update.localId !== loop.init.localId ||
        loop.update.value.kind !== "bin" ||
        loop.update.value.op !== "+" ||
        !ref(loop.update.value.left, loop.init.localId) ||
        !num(loop.update.value.right, 1) ||
        loop.body.length !== 1
      )
        continue;
      const cursor = loop.init.localId;
      const watched = new Set([param.localId, n, cursor, ...definitions.keys()]);
      if (f.locals.some((l) => l.boxed && watched.has(l.id))) continue;
      const guard = loop.body[0];
      if (
        guard?.kind !== "if" ||
        guard.else_ !== null ||
        guard.cond.kind !== "arrayHas" ||
        !ref(guard.cond.arr, param.localId) ||
        !ref(guard.cond.index, cursor)
      )
        continue;
      const first = guard.then[0],
        get = first?.kind === "varDecl" ? first.init : null;
      if (
        get?.kind !== "arrayGet" ||
        !ref(get.arr, param.localId) ||
        !ref(get.index, cursor) ||
        get.arr.type.kind !== "array" ||
        !typeEquals(get.arr.type, param.type) ||
        !typeEquals(get.type, get.arr.type.elem) ||
        allReads.get(get) !== 1
      )
        continue;
      let loads = 0;
      const stableExpr = (e: IrExpr): boolean => {
        if (e === get) loads++;
        if ((e.kind === "assignExpr" || e.kind === "incDec") && watched.has(e.localId))
          return false;
        if (
          (e.kind === "closure" || e.kind === "classRef") &&
          e.captures?.some((id) => watched.has(id))
        )
          return false;
        return everyExprChild(e, stableExpr, stableStmt);
      };
      const stableStmt = (s: IrStmt): boolean =>
        (!("localId" in s) || !watched.has(s.localId)) &&
        (s.kind !== "tryCatch" || s.catchLocalId === null || !watched.has(s.catchLocalId)) &&
        everyStmtChild(s, stableExpr, stableStmt);
      // No rebind of a cache/clamp local before its use, or cursor inside
      // the body. An earlier top-level statement can only *declare* one
      // definition for a watched id; the shadow-free IR has unique IDs.
      if (
        !f.body
          .slice(1, position)
          .every((s) =>
            s.kind === "varDecl" ? s.init === null || stableExpr(s.init) : stableStmt(s),
          ) ||
        !guard.then.every(stableStmt) ||
        loads !== 1
      )
        continue;
      reads.add(get);
      const store = guard.then.at(-1);
      if (
        store?.kind !== "arraySet" ||
        allWrites.get(store) !== 1 ||
        store.arr.kind !== "varRef" ||
        definitions.get(store.arr.localId)?.init?.kind !== "arrayLit" ||
        store.arr.type.kind !== "array" ||
        !typeEquals(store.value.type, store.arr.type.elem)
      )
        continue;
      const idx = store.index;
      const start = loop.init.init;
      if (
        ref(idx, cursor) ||
        (idx.kind === "bin" &&
          idx.op === "-" &&
          ref(idx.left, cursor) &&
          start?.kind === "varRef" &&
          ref(idx.right, start.localId))
      )
        writes.add(store);
    }
  }
  return { reads, writes };
}

/** The native reservation hint is only removable on a known live fresh
 * local. Do not erase a read or introduce a success path for an unknown
 * receiver merely because the IR has reserve=true. */
export function freshArrayReservations(mod: IrModule): ReadonlySet<IrStmt> {
  const proved = new Set<IrStmt>();
  for (const f of mod.functions) {
    const owned = new Set<string>();
    const unboxed = new Set(f.locals.filter((l) => !l.boxed && !l.tdz).map((l) => l.id));
    for (const s of f.body) {
      if (
        s.kind === "arraySetLength" &&
        s.reserve &&
        !s.pop &&
        s.length.type.kind === "f64" &&
        s.arr.kind === "varRef" &&
        s.arr.type.kind === "array" &&
        owned.has(s.arr.localId)
      ) {
        proved.add(s);
        continue;
      }
      if (
        s.kind === "varDecl" &&
        s.init?.kind === "arrayLit" &&
        s.init.elems.length === 0 &&
        !s.init.spreads?.length &&
        unboxed.has(s.localId)
      ) {
        owned.add(s.localId);
      } else if (
        s.kind !== "varDecl" ||
        (s.init !== null &&
          !(
            s.init.kind === "arrIntrinsic" &&
            s.init.method === "length" &&
            !s.init.args.length &&
            s.init.receiver.kind === "varRef"
          ) &&
          !["boolLit", "numLit", "strLit"].includes(s.init.kind))
      )
        owned.clear();
    }
  }
  return proved;
}
