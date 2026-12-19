import type { IrExpr, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

interface LiteralJoin {
  separator: IrExpr & { kind: "strLit" };
  parts: readonly (IrExpr | null)[];
}

function freshParts(receiver: IrExpr): (IrExpr | null)[] | undefined {
  if (receiver.kind === "arrayLit" && !receiver.spreads?.length) return receiver.elems;
  if (receiver.kind !== "seqExpr" || receiver.diverges || receiver.generatorDelegate) return;
  const [start, ...appends] = receiver.stmts;
  if (
    start?.kind !== "varDecl" ||
    !start.localId.startsWith("%arrayLit.") ||
    start.init?.kind !== "arrayLit" ||
    start.init.elems.length !== 0 ||
    start.init.spreads?.length ||
    !ref(receiver.result)
  )
    return;
  function ref(e: IrExpr): boolean {
    return start?.kind === "varDecl" && e.kind === "varRef" && e.localId === start.localId;
  }
  const length = (e: IrExpr): boolean =>
    e.kind === "arrIntrinsic" &&
    e.method === "length" &&
    e.type.kind === "f64" &&
    e.args.length === 0 &&
    ref(e.receiver);
  const noReference = (e: IrExpr): boolean =>
    !ref(e) &&
    !((e.kind === "incDec" || e.kind === "assignExpr") && e.localId === start.localId) &&
    !((e.kind === "closure" || e.kind === "classRef") && e.captures?.includes(start.localId)) &&
    everyExprChild(e, noReference, noLocalStatement);
  const noLocalStatement = (s: IrStmt): boolean =>
    !("localId" in s && s.localId === start.localId) &&
    !(s.kind === "tryCatch" && s.catchLocalId === start.localId) &&
    everyStmtChild(s, noReference, noLocalStatement);
  const parts: (IrExpr | null)[] = [];
  for (const append of appends) {
    if (
      (append.kind === "arraySet" || append.kind === "arraySetUndefined") &&
      ref(append.arr) &&
      length(append.index)
    ) {
      if (append.kind === "arraySet" && !noReference(append.value)) return;
      parts.push(append.kind === "arraySet" ? append.value : null);
    } else if (
      append.kind === "arraySetLength" &&
      ref(append.arr) &&
      !append.pop &&
      !append.reserve &&
      append.length.kind === "bin" &&
      append.length.op === "+" &&
      length(append.length.left) &&
      append.length.right.kind === "numLit" &&
      append.length.right.value === 1
    ) {
      parts.push(null);
    } else return;
  }
  return parts;
}

/** Bound both the fresh array's length and the output's UTF-16 size. No
 * elements can execute conversion hooks, no user code can see the array
 * being built, and the separator is already a primitive string literal. */
export function boundedScalarJoin(e: IrExpr): LiteralJoin | undefined {
  if (
    e.kind !== "arrIntrinsic" ||
    e.method !== "join" ||
    e.type.kind !== "string" ||
    e.receiver.type.kind !== "array" ||
    !["f64", "bool", "string"].includes(e.receiver.type.elem.kind) ||
    e.args.length !== 1 ||
    e.args[0]?.kind !== "strLit"
  )
    return;
  const parts = freshParts(e.receiver);
  if (parts === undefined) return;
  const limit = 16 * 1024 * 1024; // below the fixed Node targets' text-size limit
  const separator = e.args[0];
  let bound = Math.max(parts.length - 1, 0) * separator.value.length;
  for (const item of parts) {
    if (item === null) continue;
    if (item.type.kind !== e.receiver.type.elem.kind) return;
    if (item.kind === "strLit") bound += item.value.length;
    else if (item.type.kind === "f64") bound += 32; // surrounds all finite and special spellings
    else if (item.type.kind === "bool") bound += 5;
    else return;
    if (bound > limit) return;
  }
  return bound <= limit ? { separator, parts } : undefined;
}
