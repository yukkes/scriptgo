import type { IrExpr, IrFunction, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { isPromiseScalar } from "./promise-then.js";

export type LinearAwait = {
  binding?: string;
  settles?: true;
  expression: Extract<IrExpr, { kind: "awaitExpr" | "awaitUnionExpr" }>;
};
export type LinearSegment = {
  prefix: IrStmt[];
  suspend?: LinearAwait;
};

/** The scoped Promise runtime can suspend sequential scalar code without
 * real Go goroutines. Branches, loops, rejection, and nested suspension
 * are not silently accepted by this straight-line planning pass. */
export function linearAsyncSegments(fn: IrFunction): LinearSegment[] | undefined {
  if (
    !fn.async ||
    fn.generator !== undefined ||
    fn.asyncCacheGlobal !== undefined ||
    fn.asyncCycleCacheGlobal !== undefined ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    (fn.returnType.kind !== "void" && !isPromiseScalar(fn.returnType))
  )
    return;
  const synchronous = (e: IrExpr): boolean =>
    e.kind !== "awaitExpr" &&
    e.kind !== "awaitUnionExpr" &&
    e.kind !== "yieldExpr" &&
    everyExprChild(e, synchronous, ordinary);
  const ordinary = (s: IrStmt): boolean =>
    (s.kind === "varDecl" || s.kind === "assign" || s.kind === "exprStmt" || s.kind === "if") &&
    everyStmtChild(s, synchronous, ordinary);
  // An ignored `await` of a non-Promise scalar is lowered by the
  // pinned frontend as evaluate/async.hop/read. Prove the hidden local
  // has no other observer before folding that sequence into one job.
  function discardedScalarHop(
    e: IrExpr | null | undefined,
  ): Extract<IrExpr, { kind: "awaitExpr" }> | undefined {
    if (
      e?.kind !== "seqExpr" ||
      e.diverges ||
      e.generatorDelegate ||
      e.stmts.length !== 2 ||
      !isPromiseScalar(e.type)
    )
      return;
    const [evaluate, hop] = e.stmts;
    if (
      evaluate?.kind !== "varDecl" ||
      evaluate.init?.type.kind !== e.type.kind ||
      !evaluate.localId.startsWith("%awaited.") ||
      hop?.kind !== "exprStmt" ||
      hop.expr.kind !== "libCall" ||
      hop.expr.fn !== "async.hop" ||
      hop.expr.type.kind !== "void" ||
      hop.expr.args.length !== 0 ||
      e.result.kind !== "varRef" ||
      e.result.type.kind !== e.type.kind ||
      e.result.localId !== evaluate.localId
    )
      return;
    const id = evaluate.localId;
    const local = fn.locals.find((item) => item.id === id);
    if (
      local?.type.kind !== e.type.kind ||
      local.boxed ||
      local.mutable ||
      local.tdz ||
      fn.params.some((item) => item.localId === id)
    )
      return;
    const hiddenExpr = (other: IrExpr): boolean =>
      other === e
        ? hiddenExpr(evaluate.init!)
        : !(other.kind === "varRef" && other.localId === id) &&
          !(other.kind === "assignExpr" && other.localId === id) &&
          !(other.kind === "incDec" && other.localId === id) &&
          !(
            (other.kind === "closure" || other.kind === "classRef") &&
            other.captures?.includes(id)
          ) &&
          everyExprChild(other, hiddenExpr, hiddenStmt);
    const hiddenStmt = (other: IrStmt): boolean =>
      !(
        (other.kind === "varDecl" ||
          other.kind === "assign" ||
          other.kind === "forOf" ||
          other.kind === "rethrow") &&
        other.localId === id
      ) &&
      !(other.kind === "tryCatch" && other.catchLocalId === id) &&
      everyStmtChild(other, hiddenExpr, hiddenStmt);
    if (!fn.body.every(hiddenStmt)) return;
    return { kind: "awaitExpr", value: evaluate.init, type: e.type, loc: e.loc };
  }
  const out: LinearSegment[] = [];
  let prefix: IrStmt[] = [];
  for (const [position, stmt] of fn.body.entries()) {
    const candidate =
      stmt.kind === "varDecl" ? stmt.init : stmt.kind === "exprStmt" ? stmt.expr : null;
    if (stmt.kind === "exprStmt" && candidate?.kind === "awaitUnionExpr") {
      if (
        candidate.type.kind !== "void" ||
        candidate.value.type.kind !== "union" ||
        !synchronous(candidate.value)
      )
        return;
      out.push({ prefix, suspend: { expression: candidate } });
      prefix = [];
      continue;
    }
    const awaited =
      candidate?.kind === "awaitExpr"
        ? candidate
        : stmt.kind === "exprStmt"
          ? discardedScalarHop(candidate)
          : undefined;
    if (awaited !== undefined) {
      const target = awaited.value.type;
      const inner = target.kind === "promise" ? target.inner : target;
      const binding = stmt.kind === "varDecl" ? stmt.localId : undefined;
      if (
        !(
          isPromiseScalar(inner) ||
          (binding === undefined && target.kind === "promise" && inner.kind === "void")
        ) ||
        awaited.adopt ||
        awaited.unobserved ||
        awaited.type.kind !== inner.kind ||
        !synchronous(awaited.value)
      )
        return;
      out.push({
        prefix,
        suspend: { ...(binding === undefined ? {} : { binding }), expression: awaited },
      });
      prefix = [];
      continue;
    }
    if (stmt.kind === "return") {
      const finalAwait = stmt.value;
      if (finalAwait?.kind === "awaitExpr") {
        const operand = finalAwait.value;
        if (
          position + 1 !== fn.body.length ||
          stmt.awaited ||
          finalAwait.adopt ||
          finalAwait.unobserved ||
          operand.type.kind !== "promise" ||
          operand.type.inner.kind !== fn.returnType.kind ||
          finalAwait.type.kind !== fn.returnType.kind ||
          !synchronous(operand)
        )
          return;
        out.push({ prefix, suspend: { expression: finalAwait, settles: true } });
        return out;
      }
      if (
        position + 1 !== fn.body.length ||
        stmt.awaited ||
        (stmt.value === null && fn.returnType.kind !== "void") ||
        (stmt.value !== null &&
          (stmt.value.type.kind !== fn.returnType.kind || !synchronous(stmt.value)))
      )
        return;
      prefix.push(stmt);
    } else if (ordinary(stmt)) prefix.push(stmt);
    else return;
  }
  if (fn.returnType.kind !== "void" && prefix.at(-1)?.kind !== "return") return;
  out.push({ prefix });
  return out;
}
