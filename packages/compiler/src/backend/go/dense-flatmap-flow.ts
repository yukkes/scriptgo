import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

const eqRef = (e: IrExpr | undefined | null, id: string) =>
  e?.kind === "varRef" && e.localId === id;
const num = (e: IrExpr | undefined | null, n: number) => e?.kind === "numLit" && e.value === n;
const array = (t: IrType): t is Extract<IrType, { kind: "array" }> =>
  t.kind === "array" &&
  !t.optionalElements &&
  ["f64", "bool", "string", "record", "array"].includes(t.elem.kind);

function freshDense(e: IrExpr, t: IrType, depth = 0): boolean {
  if (!array(t) || depth > 6 || !typeEquals(e.type, t)) return false;
  if (e.kind === "arrayLit")
    return (
      !e.spreads?.length && e.elems.every((x) => x.kind !== "unitLit" && typeEquals(x.type, t.elem))
    );
  return (
    e.kind === "ternary" && freshDense(e.then, t, depth + 1) && freshDense(e.else_, t, depth + 1)
  );
}
function lengthOf(e: IrExpr | undefined | null, id: string): boolean {
  return (
    e?.kind === "arrIntrinsic" &&
    e.method === "length" &&
    !e.args.length &&
    e.type.kind === "f64" &&
    eqRef(e.receiver, id)
  );
}

type Loop = Extract<IrStmt, { kind: "for" }>;
type Decl = Extract<IrStmt, { kind: "varDecl" }>;
function forward(s: IrStmt | undefined, limit: string): { id: string; loop: Loop } | undefined {
  if (
    s?.kind !== "for" ||
    s.labels?.length ||
    s.init?.kind !== "varDecl" ||
    !num(s.init.init, 0) ||
    s.cond?.kind !== "bin" ||
    s.cond.op !== "<" ||
    !eqRef(s.cond.left, s.init.localId) ||
    !eqRef(s.cond.right, limit) ||
    s.update?.kind !== "assign" ||
    s.update.localId !== s.init.localId ||
    s.update.initializes ||
    s.update.value.kind !== "bin" ||
    s.update.value.op !== "+" ||
    !eqRef(s.update.value.left, s.init.localId) ||
    !num(s.update.value.right, 1)
  )
    return;
  return { id: s.init.localId, loop: s };
}

/** Fresh-dense callback-result proof for the pinned flatMap lowering. The
 * source is still visited with live HasProperty and cached start length.
 * Only the callback's private returned array is proven dense. If it was
 * supplied by an unknown call or could contain own undefined, leave its
 * original state branch untouched. */
export function denseFlatMapFlow(mod: IrModule) {
  const reads = new Set<IrExpr>(),
    projected = new Map<IrExpr, IrExpr>();
  const branches = new Map<IrStmt, readonly IrStmt[]>(),
    deadUndefined = new Set<IrStmt>();
  const appends = new Set<IrStmt>(),
    returns = new Set<string>(),
    literals = new Set<IrExpr>();
  const result = { reads, projected, branches, deadUndefined, appends, returns, literals };
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const unions = new Map(
    (mod.unions ?? []).filter((u) => !u.discriminant).map((u) => [u.id, u.arms]),
  );
  const occurrences = new Map<IrExpr | IrStmt, number>();
  const tallyE = (e: IrExpr): boolean => {
    occurrences.set(e, (occurrences.get(e) ?? 0) + 1);
    return everyExprChild(e, tallyE, tallyS);
  };
  const tallyS = (s: IrStmt): boolean => {
    occurrences.set(s, (occurrences.get(s) ?? 0) + 1);
    return everyStmtChild(s, tallyE, tallyS);
  };
  for (const f of mod.functions) f.body.every(tallyS);

  for (const f of mod.functions) {
    if (
      !f.name.startsWith("%arr.loop.") ||
      !array(f.returnType) ||
      f.body.length !== 4 ||
      f.async ||
      f.generator ||
      f.tier ||
      f.jsEntry ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((l) => l.boxed || l.tdz)
    )
      continue;
    const [length, output, each, returned] = f.body;
    const formal = f.params[0];
    if (
      !formal ||
      length?.kind !== "varDecl" ||
      !lengthOf(length.init, formal.localId) ||
      output?.kind !== "varDecl" ||
      output.init?.kind !== "arrayLit" ||
      output.init.elems.length ||
      !freshDense(output.init, f.returnType) ||
      returned?.kind !== "return" ||
      returned.awaited ||
      !eqRef(returned.value, output.localId)
    )
      continue;
    const outer = forward(each, length.localId);
    const guard = outer?.loop.body[0];
    if (
      outer?.loop.body.length !== 1 ||
      guard?.kind !== "if" ||
      guard.else_ !== null ||
      guard.cond.kind !== "arrayHas" ||
      !eqRef(guard.cond.arr, formal.localId) ||
      !eqRef(guard.cond.index, outer.id)
    )
      continue;
    const out = output.localId;
    // The scalar-returning flatMap lowering has the same private
    // append-only output, without an intermediate flattened array.
    const last = guard.then.at(-1);
    if (
      last?.kind === "arraySet" &&
      eqRef(last.arr, out) &&
      lengthOf(last.index, out) &&
      typeEquals(last.value.type, f.returnType.elem) &&
      occurrences.get(last) === 1
    ) {
      const hidesOutputExpr = (e: IrExpr): boolean =>
        (!(e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") ||
          e.localId !== out) &&
        (!(e.kind === "closure" || e.kind === "classRef") || !e.captures?.includes(out)) &&
        everyExprChild(e, hidesOutputExpr, hidesOutputStmt);
      const hidesOutputStmt = (s: IrStmt): boolean =>
        s.kind !== "return" &&
        (!("localId" in s) || s.localId !== out) &&
        (s.kind !== "tryCatch" || s.catchLocalId !== out) &&
        everyStmtChild(s, hidesOutputExpr, hidesOutputStmt);
      if (guard.then.slice(0, -1).every(hidesOutputStmt) && hidesOutputExpr(last.value)) {
        appends.add(last);
        returns.add(f.name);
        continue;
      }
    }
    const element = f.returnType.elem;
    const visit = guard.then.length === 1 ? guard.then[0] : undefined;
    const split =
      visit?.kind === "if" &&
      visit.else_ !== null &&
      visit.cond.kind === "bin" &&
      visit.cond.op === "===" &&
      visit.cond.type.kind === "bool" &&
      visit.cond.left.kind === "arrayState" &&
      visit.cond.left.type.kind === "f64" &&
      typeEquals(visit.cond.left.arr.type, formal.type) &&
      eqRef(visit.cond.left.arr, formal.localId) &&
      visit.cond.left.index.type.kind === "f64" &&
      eqRef(visit.cond.left.index, outer.id) &&
      num(visit.cond.right, 1) &&
      visit.cond.right.type.kind === "f64" &&
      formal.type.kind === "array"
        ? visit
        : undefined;
    if (split && (mod.foreignElementKeys?.length || mod.workers || mod.workerThreads)) continue;
    const lanes = split?.else_ ? [split.then, split.else_] : [guard.then];
    const denseLane = (lane: readonly IrStmt[]) => {
      if (lane.length < 4) return;
      const [source, size, innerFor] = lane.slice(-3);
      if (
        source?.kind !== "varDecl" ||
        !source.init ||
        !array(source.init.type) ||
        !typeEquals(source.init.type.elem, element) ||
        size?.kind !== "varDecl" ||
        !lengthOf(size.init, source.localId)
      )
        return;
      const inner = forward(innerFor, size.localId);
      const opted = inner?.loop.body[0];
      if (
        inner?.loop.body.length !== 1 ||
        opted?.kind !== "if" ||
        opted.else_ !== null ||
        opted.cond.kind !== "arrayHas" ||
        !eqRef(opted.cond.arr, source.localId) ||
        !eqRef(opted.cond.index, inner.id) ||
        opted.then.length !== 2
      )
        return;
      const [item, choose] = opted.then;
      const v = item?.kind === "varDecl" ? item.init : null;
      if (
        item?.kind !== "varDecl" ||
        v?.kind !== "ternary" ||
        v.cond.kind !== "bin" ||
        v.cond.op !== "===" ||
        !num(v.cond.right, 1) ||
        v.cond.left.kind !== "arrayState" ||
        !eqRef(v.cond.left.arr, source.localId) ||
        !eqRef(v.cond.left.index, inner.id) ||
        v.then.kind !== "unionWrap" ||
        v.then.value.kind !== "arrayGet" ||
        !eqRef(v.then.value.arr, source.localId) ||
        !eqRef(v.then.value.index, inner.id) ||
        v.else_.kind !== "unionWrap" ||
        v.else_.value.kind !== "unitLit" ||
        v.else_.value.unit !== "undefined" ||
        v.else_.unionId !== v.then.unionId ||
        v.type.kind !== "union" ||
        v.type.unionId !== v.then.unionId
      )
        return;
      const u = unions.get(v.type.unionId);
      if (
        !u ||
        u.length !== 2 ||
        !u[v.then.tag] ||
        !typeEquals(u[v.then.tag]!, element) ||
        !typeEquals(v.then.value.type, element) ||
        u[v.else_.tag]?.kind !== "undefinedT" ||
        choose?.kind !== "if" ||
        choose.cond.kind !== "unionIsTag" ||
        choose.cond.negated ||
        choose.cond.unionId !== v.type.unionId ||
        choose.cond.tag !== v.else_.tag ||
        !eqRef(choose.cond.value, item.localId) ||
        choose.then.length !== 1 ||
        choose.else_?.length !== 1
      )
        return;
      const missing = choose.then[0],
        write = choose.else_[0];
      if (
        missing?.kind !== "arraySetUndefined" ||
        !eqRef(missing.arr, out) ||
        !lengthOf(missing.index, out) ||
        write?.kind !== "arraySet" ||
        !eqRef(write.arr, out) ||
        !lengthOf(write.index, out)
      )
        return;
      const narrow = write.value;
      if (
        narrow.kind !== "ternary" ||
        narrow.cond.kind !== "unionIsTag" ||
        narrow.cond.negated ||
        narrow.cond.unionId !== v.type.unionId ||
        narrow.cond.tag !== v.then.tag ||
        !eqRef(narrow.cond.value, item.localId) ||
        narrow.then.kind !== "unionNarrow" ||
        narrow.then.tag !== v.then.tag ||
        narrow.then.unionId !== v.type.unionId ||
        !eqRef(narrow.then.value, item.localId) ||
        narrow.else_.kind !== "libCall" ||
        narrow.else_.fn !== "error.nodeThrow" ||
        !typeEquals(narrow.type, narrow.then.type) ||
        !typeEquals(narrow.type, element) ||
        ![v, v.then.value, choose, missing, write, narrow].every((e) => occurrences.get(e) === 1)
      )
        return;

      // Prefix statements still execute normally. They cannot expose
      // or modify the outer output or the coordinator's loop locals.
      const prefix = lane.slice(0, -3);
      let produced = source.init;
      let selected: { whole: IrExpr; branch: IrExpr } | undefined;
      const unit = prefix.length === 1 ? prefix[0] : undefined;
      // The slow outer lane can keep a redundant conditional around
      // what is already its stabilized undefined parameter. A returned
      // [p,p] in the unreachable arm must not refute the actual dense
      // initializer, or make us admit it at other callsites.
      if (
        split &&
        lane === split.else_ &&
        unit?.kind === "varDecl" &&
        unit.init?.kind === "unionWrap" &&
        unit.init.type.kind === "union" &&
        unit.init.type.unionId === unit.init.unionId &&
        unit.init.value.kind === "unitLit" &&
        unit.init.value.unit === "undefined" &&
        unit.init.value.type.kind === "undefinedT" &&
        unions.get(unit.init.unionId)?.[unit.init.tag]?.kind === "undefinedT" &&
        produced.kind === "ternary" &&
        occurrences.get(produced) === 1 &&
        produced.cond.kind === "unionIsTag" &&
        !produced.cond.negated &&
        produced.cond.tag === unit.init.tag &&
        produced.cond.unionId === unit.init.unionId &&
        eqRef(produced.cond.value, unit.localId) &&
        typeEquals(produced.cond.value.type, unit.init.type)
      ) {
        selected = { whole: produced, branch: produced.then };
        produced = produced.then;
      }
      const forbidden = new Set([out, source.localId, size.localId, inner.id]);
      const controls = new Set([outer.id, length.localId, ...(split ? [formal.localId] : [])]);
      const invalidWrite = (id: string) => forbidden.has(id) || controls.has(id);
      let owned: Decl | undefined;
      let constructor: Loop | undefined;
      if (source.init.kind === "varRef") {
        const id = source.init.localId;
        const earlier = prefix.at(-2),
          builder = prefix.at(-1);
        if (
          earlier?.kind === "varDecl" &&
          earlier.localId === id &&
          earlier.init &&
          freshDense(earlier.init, source.init.type) &&
          builder?.kind === "for" &&
          !builder.labels?.length &&
          builder.body.length === 1 &&
          builder.body[0]?.kind === "exprStmt" &&
          builder.body[0].expr.kind === "arrIntrinsic" &&
          builder.body[0].expr.method === "push" &&
          eqRef(builder.body[0].expr.receiver, id) &&
          builder.body[0].expr.args.every(
            (e) =>
              e.kind !== "unitLit" &&
              typeEquals(e.type, (source.init!.type as Extract<IrType, { kind: "array" }>).elem),
          )
        ) {
          owned = earlier;
          constructor = builder;
          forbidden.add(id);
        }
        if (!owned || !constructor) return;
      } else if (!freshDense(produced, source.init.type)) return;
      const cleanE = (e: IrExpr): boolean =>
        (e.kind !== "varRef" || !forbidden.has(e.localId)) &&
        (!(e.kind === "assignExpr" || e.kind === "incDec") || !invalidWrite(e.localId)) &&
        (!(e.kind === "closure" || e.kind === "classRef") || !e.captures?.some(invalidWrite)) &&
        everyExprChild(e, cleanE, cleanS);
      const cleanS = (s: IrStmt): boolean =>
        s.kind !== "return" &&
        (!("localId" in s) || !invalidWrite(s.localId)) &&
        (s.kind !== "tryCatch" || s.catchLocalId === null || !invalidWrite(s.catchLocalId)) &&
        everyStmtChild(s, cleanE, cleanS);
      if (!(owned ? prefix.slice(0, -2) : prefix).every(cleanS)) return;
      if (owned && constructor) {
        const append = constructor.body[0] as Extract<IrStmt, { kind: "exprStmt" }>;
        const arguments_ = (append.expr as Extract<IrExpr, { kind: "arrIntrinsic" }>).args;
        if (
          !owned.init ||
          !cleanE(owned.init) ||
          ![constructor.init, constructor.update].every((s) => !s || cleanS(s)) ||
          (constructor.cond !== null && !cleanE(constructor.cond)) ||
          !arguments_.every(cleanE)
        )
          return;
      } else if (!cleanE(source.init)) return;

      const uniqueLiterals: IrExpr[] = [];
      const collectLiteral = (e: IrExpr): void => {
        if (e.kind === "arrayLit" && occurrences.get(e) === 1) uniqueLiterals.push(e);
        if (e.kind === "ternary") {
          collectLiteral(e.then);
          collectLiteral(e.else_);
        }
      };
      collectLiteral(owned?.init ?? produced);
      return {
        literals: uniqueLiterals,
        selected,
        value: v,
        union: v.then,
        narrow,
        payload: narrow.then,
        branch: choose,
        live: choose.else_,
        missing,
        write,
      };
    };
    // An own-undefined outer slot can still return dense inner values.
    // Prove both lanes before granting any read, projection or builder
    // privilege. Never remove the outer state or presence branch.
    const proved = lanes.map(denseLane);
    if (proved.some((p) => p === undefined)) continue;
    for (const plan of proved) {
      if (!plan) continue;
      reads.add(plan.union.value);
      projected.set(plan.value, plan.union);
      projected.set(plan.narrow, plan.payload);
      if (plan.selected) projected.set(plan.selected.whole, plan.selected.branch);
      branches.set(plan.branch, plan.live);
      deadUndefined.add(plan.missing);
      appends.add(plan.write);
      for (const literal of plan.literals) literals.add(literal);
    }
    returns.add(f.name);
  }
  return result;
}
