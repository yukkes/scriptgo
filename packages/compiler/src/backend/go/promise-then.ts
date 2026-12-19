import type { IrExpr, IrFunction, IrType } from "../../ir/ir.js";

export function isPromiseScalar(t: IrType): boolean {
  return t.kind === "f64" || t.kind === "bool" || t.kind === "string";
}

export function isPromiseArrayPayload(t: IrType): t is Extract<IrType, { kind: "array" }> {
  return t.kind === "array" && !t.optionalElements && isPromiseScalar(t.elem);
}

function sameSourcePayload(a: IrType, b: IrType | undefined): boolean {
  if (b === undefined || a.kind !== b.kind) return false;
  return (
    isPromiseScalar(a) ||
    (isPromiseArrayPayload(a) && isPromiseArrayPayload(b) && a.elem.kind === b.elem.kind)
  );
}

const ref = (e: IrExpr, localId: string): boolean => e.kind === "varRef" && e.localId === localId;

/** Recognize only the pinned frontend's scalar fulfillment adapter for
 * Promise.then. All ordinary async functions and richer adapters still
 * require real suspension/rejection, and must not enter this lowering. */
type Adapter =
  | "Then"
  | "ThenVoid"
  | "ThenIgnoring"
  | "ThenIgnoringVoid"
  | "ThenUndefined"
  | "ThenUndefinedVoid";
export function pureThenAdapter(fn: IrFunction): Adapter | undefined {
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
  const ignored = callback?.type.kind === "func" && callback.type.params.length === 0;
  const passesUndefined =
    source?.type.kind === "promise" &&
    source.type.inner.kind === "void" &&
    callback?.type.kind === "func" &&
    callback.type.params.length === 1 &&
    callback.type.params[0]?.kind === "dyn";
  const ignoresPayload = ignored || passesUndefined;
  if (
    source?.type.kind !== "promise" ||
    (source.type.inner.kind !== "void" &&
      !isPromiseScalar(source.type.inner) &&
      !isPromiseArrayPayload(source.type.inner)) ||
    callback?.type.kind !== "func" ||
    callback.type.rest ||
    callback.type.restAbi ||
    callback.type.argumentsAll ||
    callback.type.argumentsPresence ||
    (!ignoresPayload &&
      (source.type.inner.kind === "void" ||
        callback.type.params.length !== 1 ||
        !sameSourcePayload(source.type.inner, callback.type.params[0]))) ||
    callback.type.ret.kind !== fn.returnType.kind ||
    (fn.returnType.kind !== "void" && !isPromiseScalar(fn.returnType))
  )
    return;

  const [awaited, next, tail] = fn.body;
  const suspension =
    ignoresPayload && awaited?.kind === "exprStmt"
      ? awaited.expr
      : !ignoresPayload && awaited?.kind === "varDecl"
        ? awaited.init
        : undefined;
  if (
    suspension?.kind !== "awaitExpr" ||
    suspension.type.kind !== source.type.inner.kind ||
    !ref(suspension.value, source.localId)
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
    call.receiver ||
    call.untyped ||
    !ref(call.callee, callback.localId)
  )
    return;

  if (passesUndefined) {
    const [arg] = call.args;
    if (
      call.args.length !== 1 ||
      arg?.kind !== "dynFrom" ||
      arg.value.kind !== "unitLit" ||
      arg.value.unit !== "undefined"
    )
      return;
    return fn.returnType.kind === "void" ? "ThenUndefinedVoid" : "ThenUndefined";
  }
  if (
    ignored
      ? call.args.length !== 0
      : call.args.length !== 1 ||
        awaited?.kind !== "varDecl" ||
        !ref(call.args[0]!, awaited.localId)
  )
    return;
  if (ignored) return fn.returnType.kind === "void" ? "ThenIgnoringVoid" : "ThenIgnoring";
  return fn.returnType.kind === "void" ? "ThenVoid" : "Then";
}
