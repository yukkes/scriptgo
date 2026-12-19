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

function handlerBody(fn: IrFunction): IrStmt[] | undefined {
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
    guard.catchLocalId !== null ||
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
  const noSource = (e: IrExpr): boolean =>
    !(e.kind === "varRef" && e.localId === source.localId) &&
    !(e.kind === "assignExpr" && e.localId === source.localId) &&
    !(e.kind === "incDec" && e.localId === source.localId) &&
    !((e.kind === "closure" || e.kind === "classRef") && e.captures?.includes(source.localId)) &&
    e.kind !== "awaitExpr" &&
    everyExprChild(e, noSource, noMalformedReturn);
  const noMalformedReturn = (s: IrStmt): boolean =>
    !(s.kind === "return" && (s.value !== null || s.awaited)) &&
    !(s.kind === "tryCatch" && s.catchLocalId === source.localId) &&
    !(s.kind === "rethrow" && s.localId === source.localId) &&
    !(
      (s.kind === "assign" || s.kind === "varDecl" || s.kind === "forOf") &&
      s.localId === source.localId
    ) &&
    everyStmtChild(s, noSource, noMalformedReturn);
  return guard.catchBody.every(noMalformedReturn) ? guard.catchBody : undefined;
}

/** A discard-only rejection immediately sent into its only catcher has
 * no observable rejected object. Leave all captures, escaped promises,
 * and reusable catch adapters to a future general rejection state. */
export function immediatelyHandledRejections(mod: IrModule): ReadonlyMap<string, IrStmt[]> {
  const candidates = new Map<string, IrStmt[]>();
  for (const fn of mod.functions) {
    const body = handlerBody(fn);
    if (body !== undefined) candidates.set(fn.name, body);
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
