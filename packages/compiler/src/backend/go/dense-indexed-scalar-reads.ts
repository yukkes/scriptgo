import type { IrExpr, IrFunction, IrModule, IrStmt, IrType } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Call = Extract<IrExpr, { kind: "call" }>;
type Read = Extract<IrExpr, { kind: "arrayGet" }>;
type Scalar = "f64" | "bool" | "string";
interface Helper {
  scalar: Scalar;
  union: string;
  value: number;
  missing: number;
}
interface ProvenRead extends Helper {
  call: Call;
}

const scalar = (kind: string): kind is Scalar =>
  kind === "f64" || kind === "bool" || kind === "string";
const ref = (e: IrExpr | null | undefined, id: string): boolean =>
  e?.kind === "varRef" && e.localId === id;
const numeric = (e: IrExpr | null | undefined, value: number): boolean =>
  e?.kind === "numLit" && e.value === value;

function ordinaryReadHelper(
  fn: IrFunction,
  unions: ReadonlyMap<string, readonly IrType[]>,
): Helper | undefined {
  const [array, index] = fn.params;
  const [result] = fn.body;
  if (
    !fn.name.startsWith("%arr.idxOr.") ||
    fn.params.length !== 2 ||
    fn.tier === "dynamic" ||
    fn.async ||
    fn.generator ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.locals.some((l) => l.boxed || l.tdz) ||
    array?.type.kind !== "array" ||
    !scalar(array.type.elem.kind) ||
    index?.type.kind !== "f64" ||
    fn.returnType.kind !== "union" ||
    fn.body.length !== 1 ||
    result?.kind !== "return" ||
    result.awaited ||
    result.value?.kind !== "ternary"
  )
    return;
  const el = array.type.elem.kind;
  const union = fn.returnType.unionId;
  const arms = unions.get(union);
  const { cond, then, else_ } = result.value;
  if (
    arms?.length !== 2 ||
    cond.kind !== "bin" ||
    cond.op !== "===" ||
    cond.left.kind !== "arrayState" ||
    !ref(cond.left.arr, array.localId) ||
    !ref(cond.left.index, index.localId) ||
    !numeric(cond.right, 1) ||
    then.kind !== "unionWrap" ||
    then.unionId !== union ||
    arms[then.tag]?.kind !== el ||
    then.value.kind !== "arrayGet" ||
    then.value.type.kind !== el ||
    !ref(then.value.arr, array.localId) ||
    !ref(then.value.index, index.localId) ||
    else_.kind !== "unionWrap" ||
    else_.unionId !== union ||
    arms[else_.tag]?.kind !== "undefinedT" ||
    else_.value.kind !== "unitLit" ||
    else_.value.unit !== "undefined"
  )
    return;
  return { scalar: el, union, value: then.tag, missing: else_.tag };
}

function knownLength(e: IrExpr): string | undefined {
  if (
    e.kind === "arrIntrinsic" &&
    e.method === "length" &&
    e.args.length === 0 &&
    e.receiver.kind === "varRef" &&
    e.receiver.type.kind === "array"
  )
    return e.receiver.localId;
  return;
}

function getSequence(stmt: IrStmt): readonly IrStmt[] {
  return stmt.kind === "block" && !stmt.labels?.length && stmt.body.length === 1
    ? stmt.body
    : [stmt];
}

/** A fixed-index read may use the scalar slot only when both arrays
 * dominate the loop, have fixed dense lengths, and are never mutated
 * or aliased anywhere. Restrict the cursor to zero-based unit increments. */
export function proveDenseIndexedScalarReads(mod: IrModule): ReadonlyMap<IrExpr, ProvenRead> {
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u.arms]));
  const helpers = new Map<string, Helper>();
  for (const fn of mod.functions) {
    const helper = ordinaryReadHelper(fn, unions);
    if (helper !== undefined) helpers.set(fn.name, helper);
  }
  const proven = new Map<IrExpr, ProvenRead>();
  if (helpers.size === 0) return proven;
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  type Usage = { refs: number; reads: number; writes: number };
  const globalUse = new Map<string, Usage>();
  const localUses = new Map<IrFunction, Map<string, Usage>>();
  const occurrences = new Map<IrExpr, number>();
  for (const fn of mod.functions) {
    const local = new Map<string, Usage>();
    localUses.set(fn, local);
    const touch = (id: string, field: keyof Usage) => {
      const map = globals.has(id) ? globalUse : local;
      const use = map.get(id) ?? { refs: 0, reads: 0, writes: 0 };
      use[field]++;
      map.set(id, use);
    };
    const expression = (e: IrExpr): boolean => {
      const length = knownLength(e);
      if (length !== undefined) touch(length, "reads");
      if (
        e.kind === "call" &&
        helpers.has(e.callee) &&
        e.args.length === 2 &&
        e.args[0]?.kind === "varRef" &&
        e.args[1]?.type.kind === "f64"
      ) {
        touch(e.args[0].localId, "reads");
        occurrences.set(e, (occurrences.get(e) ?? 0) + 1);
      }
      if (e.kind === "varRef") touch(e.localId, "refs");
      if (e.kind === "incDec" || e.kind === "assignExpr") touch(e.localId, "writes");
      if (e.kind === "closure" || e.kind === "classRef")
        for (const id of e.captures ?? []) touch(id, "refs");
      return everyExprChild(e, expression, statement);
    };
    const statement = (s: IrStmt): boolean => {
      if (s.kind === "assign" || s.kind === "varDecl" || s.kind === "forOf")
        touch(s.localId, "writes");
      if (s.kind === "tryCatch" && s.catchLocalId !== null) touch(s.catchLocalId, "writes");
      return everyStmtChild(s, expression, statement);
    };
    for (const param of [...(fn.captures ?? []), ...(fn.classCaptures ?? [])])
      touch(param.localId, "refs");
    fn.body.every(statement);
  }
  for (const fn of mod.functions) {
    const local = localUses.get(fn)!;
    const live = new Map<string, { length: number; element: Scalar }>();
    for (const source of fn.body) {
      const [s] = getSequence(source);
      if (s?.kind === "varDecl" || s?.kind === "assign") {
        const e = s.kind === "varDecl" ? s.init : s.value;
        const global = globals.get(s.localId);
        const usage = (global === undefined ? local : globalUse).get(s.localId);
        const slot = fn.locals.find((l) => l.id === s.localId);
        const element = e?.type.kind === "array" ? e.type.elem.kind : undefined;
        if (
          e?.kind === "arrayLit" &&
          !e.spreads?.length &&
          element !== undefined &&
          scalar(element) &&
          e.elems.every((item) => item.type.kind === element) &&
          usage?.writes === 1 &&
          usage.refs === usage.reads &&
          (global === undefined
            ? slot !== undefined &&
              !slot.boxed &&
              !slot.tdz &&
              !fn.params.some((p) => p.localId === slot.id)
            : !global.mutable && !global.tdz && !global.initFlag)
        )
          live.set(s.localId, { length: e.elems.length, element });
      }
      if (
        s?.kind !== "for" ||
        s.init?.kind !== "varDecl" ||
        !numeric(s.init.init, 0) ||
        s.update?.kind !== "assign" ||
        s.update.localId !== s.init.localId ||
        s.update.value.kind !== "bin" ||
        s.update.value.op !== "+" ||
        !ref(s.update.value.left, s.init.localId) ||
        !numeric(s.update.value.right, 1) ||
        s.cond?.kind !== "bin" ||
        s.cond.op !== "<" ||
        !ref(s.cond.left, s.init.localId)
      )
        continue;
      const cursor = s.init.localId;
      const cursorDecl = fn.locals.find((l) => l.id === cursor);
      const pivotName = knownLength(s.cond.right);
      const pivot = pivotName === undefined ? undefined : live.get(pivotName);
      if (
        cursorDecl?.type.kind !== "f64" ||
        cursorDecl.boxed ||
        cursorDecl.tdz ||
        local.get(cursor)?.writes !== 2 ||
        pivot === undefined
      )
        continue;
      const expression = (e: IrExpr): boolean => {
        if (
          e.kind === "call" &&
          occurrences.get(e) === 1 &&
          e.args[0]?.kind === "varRef" &&
          ref(e.args[1], cursor)
        ) {
          const target = live.get(e.args[0].localId);
          const helper = helpers.get(e.callee);
          if (
            target !== undefined &&
            helper !== undefined &&
            target.length >= pivot.length &&
            helper.scalar === target.element &&
            e.type.kind === "union" &&
            e.type.unionId === helper.union
          )
            proven.set(e, { ...helper, call: e });
        }
        return everyExprChild(e, expression, statement);
      };
      const statement = (child: IrStmt): boolean => everyStmtChild(child, expression, statement);
      s.body.every(statement);
    }
  }
  return proven;
}

export function requiredDenseRead(
  e: IrExpr,
  proofs: ReadonlyMap<IrExpr, ProvenRead>,
): Read | undefined {
  let proof: ProvenRead | undefined;
  if (e.kind === "toString") proof = proofs.get(e.operand);
  if (e.kind === "seqExpr" && !e.diverges && !e.generatorDelegate && e.stmts.length === 1) {
    const [decl] = e.stmts;
    const v = e.result;
    if (
      decl?.kind !== "varDecl" ||
      !decl.localId.startsWith("%propertyRecv.") ||
      decl.init === null ||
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
    proof = proofs.get(decl.init);
    if (
      proof === undefined ||
      v.cond.unionId !== proof.union ||
      v.cond.tag !== proof.missing ||
      v.else_.unionId !== proof.union ||
      v.else_.tag !== proof.value ||
      e.type.kind !== proof.scalar
    )
      return;
  }
  if (proof === undefined) return;
  return {
    kind: "arrayGet",
    arr: proof.call.args[0]!,
    index: proof.call.args[1]!,
    type: { kind: proof.scalar },
    loc: e.loc,
  };
}
