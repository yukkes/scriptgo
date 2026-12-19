import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

export function immediateRejectionReason(e: IrExpr | undefined): IrExpr | undefined {
  if (
    e?.kind === "intrinsic" &&
    e.name === "promise.reject" &&
    e.type.kind === "promise" &&
    e.type.inner.kind === "void" &&
    e.args.length === 1 &&
    e.args[0]?.kind === "dynFrom" &&
    (e.args[0].value.kind === "unitLit" ||
      ["f64", "bool", "string"].includes(e.args[0].value.type.kind))
  )
    return e.args[0];
  return undefined;
}

/** Pinned IR can call the synthetic adapter directly or use a fresh,
 * captureless closure as its callee. No aliases or receiver dispatch. */
export function immediateCatchCallee(e: IrExpr): string | undefined {
  if (e.kind === "call") return e.callee;
  if (
    e.kind === "callValue" &&
    !e.untyped &&
    !e.receiver &&
    e.callee.kind === "closure" &&
    !e.callee.captures.length
  )
    return e.callee.fnName;
  return undefined;
}

interface RecoveryPlan {
  body: IrStmt[];
  reasonInspections: ReadonlySet<IrExpr>;
}

function exactReasonProjector(f: IrFunction | undefined): boolean {
  const param = f?.params[0];
  if (
    f === undefined ||
    f.name !== "%caught.dynamicValue" ||
    f.async ||
    f.generator ||
    f.tier === "dynamic" ||
    f.jsEntry ||
    f.captures?.length ||
    f.classCaptures?.length ||
    f.params.length !== 1 ||
    param?.type.kind !== "caught" ||
    f.returnType.kind !== "dyn" ||
    f.body.length !== 1
  )
    return false;
  const ret = f.body[0];
  return (
    ret?.kind === "return" &&
    !ret.awaited &&
    ret.value?.kind === "caughtToDyn" &&
    ret.value.type.kind === "dyn" &&
    ret.value.value.kind === "varRef" &&
    ret.value.value.type.kind === "caught" &&
    ret.value.value.localId === param.localId
  );
}

function handlerBody(fn: IrFunction, canProjectReason: boolean): RecoveryPlan | undefined {
  const [guard] = fn.body;
  const [source] = fn.params;
  if (
    !fn.async ||
    !fn.name.startsWith("%fn.") ||
    !fn.name.endsWith("_catch") ||
    fn.tier === "dynamic" ||
    fn.generator !== undefined ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 1 ||
    fn.returnType.kind !== "void" ||
    source?.type.kind !== "promise" ||
    source.type.inner.kind !== "void" ||
    fn.locals.find((local) => local.id === source.localId)?.boxed ||
    fn.body.length !== 1 ||
    guard?.kind !== "tryCatch" ||
    guard.finallyBody !== null ||
    guard.catchBody === null ||
    guard.tryBody.length !== 2 ||
    guard.dropFinallyErrors ||
    guard.suppressFinallyErrors
  )
    return;
  const [wait, done] = guard.tryBody;
  if (
    wait?.kind !== "exprStmt" ||
    wait.expr.kind !== "awaitExpr" ||
    wait.expr.type.kind !== "void" ||
    wait.expr.value.kind !== "varRef" ||
    wait.expr.value.localId !== source.localId ||
    done?.kind !== "return" ||
    done.value !== null ||
    done.awaited
  )
    return;
  const binder = guard.catchLocalId;
  if (binder !== null) {
    const local = fn.locals.find((l) => l.id === binder);
    if (!canProjectReason || local?.type.kind !== "caught" || local.mutable || local.boxed) return;
  }
  const inspections = new Set<IrExpr>();
  function isReasonInspection(e: IrExpr): boolean {
    if (
      binder === null ||
      e.kind !== "libCall" ||
      e.fn !== "insp.dynS" ||
      e.args.length !== 2 ||
      e.args[1]?.kind !== "numLit" ||
      e.type.kind !== "string"
    )
      return false;
    const projection = e.args[0];
    return (
      projection?.kind === "call" &&
      projection.callee === "%caught.dynamicValue" &&
      projection.args.length === 1 &&
      projection.type.kind === "dyn" &&
      projection.args[0]?.kind === "varRef" &&
      projection.args[0].type.kind === "caught" &&
      projection.args[0].localId === binder
    );
  }
  const protectedId = (id: string | null | undefined) =>
    id === source.localId || (binder !== null && id === binder);
  const noSource = (e: IrExpr): boolean => {
    if (isReasonInspection(e)) {
      inspections.add(e);
      return true;
    }
    return (
      !(e.kind === "varRef" && protectedId(e.localId)) &&
      !(e.kind === "assignExpr" && protectedId(e.localId)) &&
      !(e.kind === "incDec" && protectedId(e.localId)) &&
      !((e.kind === "closure" || e.kind === "classRef") && e.captures?.some(protectedId)) &&
      e.kind !== "awaitExpr" &&
      everyExprChild(e, noSource, noMalformedReturn)
    );
  };
  const noMalformedReturn = (s: IrStmt): boolean =>
    !(s.kind === "return" && (s.value !== null || s.awaited)) &&
    !(s.kind === "tryCatch" && s.catchLocalId !== null && protectedId(s.catchLocalId)) &&
    !(s.kind === "rethrow" && protectedId(s.localId)) &&
    !(
      (s.kind === "assign" || s.kind === "varDecl" || s.kind === "forOf") &&
      protectedId(s.localId)
    ) &&
    everyStmtChild(s, noSource, noMalformedReturn);
  return guard.catchBody.every(noMalformedReturn)
    ? { body: guard.catchBody, reasonInspections: inspections }
    : undefined;
}

/** An immediate, nonescaping rejection has no observable rejected object.
 * A bound primitive reason may only be read through the pinned inspection
 * projection. Leave other uses and reusable catch adapters to a general
 * rejection state. */
export function immediatelyHandledRejections(mod: IrModule): ReadonlyMap<string, RecoveryPlan> {
  const candidates = new Map<string, RecoveryPlan>();
  const projectors = mod.functions.filter((f) => f.name === "%caught.dynamicValue");
  const canProjectReason = projectors.length === 1 && exactReasonProjector(projectors[0]);
  for (const fn of mod.functions) {
    const plan = handlerBody(fn, canProjectReason);
    if (plan !== undefined) candidates.set(fn.name, plan);
  }
  if (candidates.size === 0) return candidates;
  const used = new Set<string>();
  const escaped = new Set<string>();
  const visitExpr = (e: IrExpr): boolean => {
    const callee = immediateCatchCallee(e);
    if (
      callee !== undefined &&
      candidates.has(callee) &&
      (e.kind === "call" || e.kind === "callValue")
    ) {
      used.add(callee);
      if (
        e.type.kind !== "promise" ||
        e.type.inner.kind !== "void" ||
        e.args.length !== 1 ||
        immediateRejectionReason(e.args[0]) === undefined
      )
        escaped.add(callee);
      // If this is an inline closure, its only evaluation constructs the
      // callee here; it is not also an escape. Its arguments still may be.
      return e.args.every(visitExpr);
    }
    if (e.kind === "closure" && candidates.has(e.fnName)) escaped.add(e.fnName);
    return everyExprChild(e, visitExpr, visitStmt);
  };
  const visitStmt = (s: IrStmt): boolean => everyStmtChild(s, visitExpr, visitStmt);
  for (const fn of mod.functions) fn.body.every(visitStmt);
  for (const name of candidates.keys())
    if (!used.has(name) || escaped.has(name)) candidates.delete(name);
  return candidates;
}
