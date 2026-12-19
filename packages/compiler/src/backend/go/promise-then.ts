import type { IrExpr, IrFunction, IrType } from "../../ir/ir.js";

export function isPromiseScalar(t: IrType): boolean {
  return t.kind === "f64" || t.kind === "bool" || t.kind === "string";
}

const ref = (e: IrExpr, localId: string): boolean => e.kind === "varRef" && e.localId === localId;

/** Recognize only the pinned frontend's scalar fulfillment adapter for
 * Promise.then. All ordinary async functions and richer adapters still
 * require real suspension/rejection, and must not enter this lowering. */
export function pureThenAdapter(fn: IrFunction): "Then" | "ThenVoid" | undefined {
  if (
    !fn.async ||
    !fn.name.startsWith("%fn.") ||
    !fn.name.endsWith("_then") ||
    fn.generator !== undefined ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 2
  )
    return;
  const [source, callback] = fn.params;
  if (
    source?.type.kind !== "promise" ||
    !isPromiseScalar(source.type.inner) ||
    callback?.type.kind !== "func" ||
    callback.type.rest ||
    callback.type.restAbi ||
    callback.type.argumentsAll ||
    callback.type.argumentsPresence ||
    callback.type.params.length !== 1 ||
    callback.type.params[0]?.kind !== source.type.inner.kind ||
    callback.type.ret.kind !== fn.returnType.kind ||
    (fn.returnType.kind !== "void" && !isPromiseScalar(fn.returnType))
  )
    return;

  const [awaited, next, tail] = fn.body;
  if (
    awaited?.kind !== "varDecl" ||
    awaited.init?.kind !== "awaitExpr" ||
    awaited.init.type.kind !== source.type.inner.kind ||
    !ref(awaited.init.value, source.localId)
  )
    return;

  let call: IrExpr | null;
  if (
    fn.returnType.kind === "void" &&
    fn.body.length === 3 &&
    next?.kind === "exprStmt" &&
    tail?.kind === "return" &&
    tail.value === null &&
    !tail.awaited
  ) {
    call = next.expr;
  } else if (
    fn.returnType.kind !== "void" &&
    fn.body.length === 2 &&
    next?.kind === "return" &&
    !next.awaited
  ) {
    call = next.value;
  } else return;

  if (
    call?.kind !== "callValue" ||
    call.type.kind !== fn.returnType.kind ||
    !ref(call.callee, callback.localId) ||
    call.args.length !== 1 ||
    !ref(call.args[0]!, awaited.localId)
  )
    return;
  return fn.returnType.kind === "void" ? "ThenVoid" : "Then";
}
