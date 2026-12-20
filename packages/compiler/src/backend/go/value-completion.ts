import type { IrExpr } from "../../ir/ir.js";

type ErrorName = "Error" | "TypeError" | "RangeError";

export function standardErrorType(className: string): ErrorName | undefined {
  switch (className) {
    case "%Error":
      return "Error";
    case "%TypeError":
      return "TypeError";
    case "%RangeError":
      return "RangeError";
  }
}

/** The pinned typed cast can use the Go Error family only when both the
 * caught snapshot and target class match the IR contract exactly. */
export function checkedCaughtError(e: IrExpr): ErrorName | undefined {
  return e.kind === "caughtCheck" &&
    e.value.type.kind === "caught" &&
    e.type.kind === "object" &&
    e.type.className === e.className
    ? standardErrorType(e.className)
    : undefined;
}

/** The fixed, compiler-synthesized JS failure. Do not assume coded Node
 * errors have this simple shape or strip any dynamic argument evaluation. */
export function staticNodeThrow(e: IrExpr): { name: ErrorName; message: string } | undefined {
  if (e.kind !== "libCall" || e.fn !== "error.nodeThrow" || e.args.length !== 3) return;
  const [kind, code, message] = e.args;
  if (
    kind?.kind !== "numLit" ||
    kind.type.kind !== "f64" ||
    code?.kind !== "strLit" ||
    code.type.kind !== "string" ||
    code.value !== "" ||
    message?.kind !== "strLit" ||
    message.type.kind !== "string"
  )
    return;
  // Shared IR's ErrorKind (not Go runtime enum discriminants).
  const name =
    kind.value === 0
      ? "Error"
      : kind.value === 1
        ? "TypeError"
        : kind.value === 2
          ? "RangeError"
          : undefined;
  if (name) return { name, message: message.value };
}

/** Strict operands, in JS evaluation order, for renderers that consume
 * each operand once. Lazy/control-flow forms must lower their own branches. */
export function strictValueOperands(e: IrExpr): readonly IrExpr[] | undefined {
  switch (e.kind) {
    case "strConcat": {
      const pending: IrExpr[] = [e.right, e.left];
      const operands: IrExpr[] = [];
      while (pending.length !== 0) {
        const part = pending.pop()!;
        if (part.kind === "strConcat" && part.type.kind === "string")
          pending.push(part.right, part.left);
        else operands.push(part);
      }
      return operands;
    }
    case "strEq":
    case "strCmp":
    case "bin":
    case "unionEq":
      return [e.left, e.right];
    case "recordGet":
    case "recordHas":
    case "fieldGet":
      return [e.obj];
    case "toString":
      return [e.operand];
    case "upcast":
    case "unionWrap":
    case "unionRetype":
    case "unionNarrow":
      return [e.value];
    case "call":
      return e.args;
    case "arrIntrinsic":
      if (e.method === "length" && e.args.length === 0 && e.receiver.type.kind === "array")
        return [e.receiver];
      return;
  }
}
