import type { IrExpr, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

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

/** A rethrow carries the same non-nil Thrown only while its exact
 * typed catch slot is lexically active. Never infer it from the name or
 * claim support for a detached/malformed rethrow. */
export function proveBoundRethrows(mod: IrModule): WeakSet<IrStmt> {
  const proven = new WeakSet<IrStmt>();
  const seen = new WeakSet<IrStmt>();
  for (const fn of mod.functions) {
    const bindings = new Set(
      fn.locals.filter((l) => l.type.kind === "caught" && !l.boxed).map((l) => l.id),
    );
    const active = new Set<string>();
    function e(expr: IrExpr): boolean {
      return everyExprChild(expr, e, s);
    }
    function s(stmt: IrStmt): boolean {
      if (stmt.kind === "rethrow") {
        if (seen.has(stmt)) proven.delete(stmt);
        else if (active.has(stmt.localId)) proven.add(stmt);
        seen.add(stmt);
        return true;
      }
      if (stmt.kind === "tryCatch") {
        stmt.tryBody.every(s);
        const id = stmt.catchLocalId;
        if (id !== null && bindings.has(id) && !active.has(id)) {
          active.add(id);
          stmt.catchBody?.every(s);
          active.delete(id);
        } else stmt.catchBody?.every(s);
        stmt.finallyBody?.every(s);
        return true;
      }
      return everyStmtChild(stmt, e, s);
    }
    fn.body.every(s);
  }
  return proven;
}

export function catchHasBoundRethrow(body: readonly IrStmt[], id: string, bound: WeakSet<IrStmt>) {
  function e(expr: IrExpr): boolean {
    return everyExprChild(expr, e, s);
  }
  function s(stmt: IrStmt): boolean {
    if (stmt.kind === "rethrow" && stmt.localId === id && bound.has(stmt)) return false;
    return everyStmtChild(stmt, e, s);
  }
  return !body.every(s);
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
    case "dynScalarEq":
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
    case "dynFrom":
    case "dynTest":
    case "caughtToDyn":
    case "caughtTest":
    case "caughtNarrow":
    case "upcast":
    case "unionWrap":
    case "unionRetype":
    case "unionNarrow":
      return [e.value];
    case "call":
      return e.args;
    case "libCall":
      return e.fn === "dyn.typeof" ? e.args : undefined;
    case "strIntrinsic":
      return e.method === "length" && e.args.length === 0 ? [e.receiver] : undefined;
    case "arrIntrinsic":
      if (e.method === "length" && e.args.length === 0 && e.receiver.type.kind === "array")
        return [e.receiver];
      return;
  }
}
