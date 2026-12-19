import type { IrExpr, IrFunction, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import type { ClosedAwaitRejection } from "./direct-rejected-await.js";
import { isPromiseScalar } from "./promise-then.js";

export type LinearAwait = {
  binding?: string;
  settles?: true;
  nested?: { id: string; resumed: IrStmt };
  expression: Extract<IrExpr, { kind: "awaitExpr" | "awaitUnionExpr" }>;
};
type AsyncCountedLoop = {
  init: Extract<IrStmt, { kind: "varDecl" }>;
  cond: IrExpr;
  update: Extract<IrStmt, { kind: "assign" }>;
  before: IrStmt[];
  awaited: Extract<IrExpr, { kind: "awaitExpr" }>;
  after: IrStmt[];
};
export type LinearSegment = {
  prefix: IrStmt[];
  suspend?: LinearAwait;
  loop?: AsyncCountedLoop;
  rejection?: ClosedAwaitRejection;
};

/** The scoped Promise runtime can suspend sequential scalar code without
 * real Go goroutines. Only the explicitly planned branches and counted
 * loops join this continuation lane; rejection and nested suspension do not. */
export function linearAsyncSegments(
  fn: IrFunction,
  rejection?: ClosedAwaitRejection,
): LinearSegment[] | undefined {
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
  const plainReturn = (s: Extract<IrStmt, { kind: "return" }>): boolean =>
    !s.awaited &&
    (s.value === null
      ? fn.returnType.kind === "void"
      : fn.returnType.kind !== "void" &&
        s.value.type.kind === fn.returnType.kind &&
        synchronous(s.value));
  const provenBranch = (s: IrStmt): boolean =>
    s.kind === "if"
      ? s.cond.type.kind === "bool" &&
        synchronous(s.cond) &&
        s.then.every(provenBranch) &&
        (s.else_ === null || s.else_.every(provenBranch))
      : s.kind === "return"
        ? plainReturn(s)
        : ordinary(s);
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
  function countedLoop(s: Extract<IrStmt, { kind: "for" }>): AsyncCountedLoop | undefined {
    const { init, cond, update } = s;
    if (
      s.labels?.length ||
      init?.kind !== "varDecl" ||
      init.init?.type.kind !== "f64" ||
      cond?.type.kind !== "bool" ||
      update?.kind !== "assign" ||
      update.localId !== init.localId ||
      update.initializes ||
      update.value.type.kind !== "f64" ||
      !ordinary(init) ||
      !synchronous(cond) ||
      !ordinary(update)
    )
      return;
    const index = fn.locals.find((local) => local.id === init.localId);
    if (
      index?.type.kind !== "f64" ||
      index.boxed ||
      index.tdz ||
      fn.params.some((param) => param.localId === init.localId)
    )
      return;
    const before: IrStmt[] = [],
      after: IrStmt[] = [];
    let awaited: AsyncCountedLoop["awaited"] | undefined;
    for (const step of s.body) {
      if (step.kind === "exprStmt" && step.expr.kind === "awaitExpr") {
        if (
          awaited !== undefined ||
          step.expr.adopt ||
          step.expr.unobserved ||
          step.expr.type.kind !== "void" ||
          step.expr.value.type.kind !== "promise" ||
          step.expr.value.type.inner.kind !== "void" ||
          !synchronous(step.expr.value)
        )
          return;
        awaited = step.expr;
      } else {
        // No branch may jump around the one mandatory suspension.
        if (!ordinary(step)) return;
        (awaited === undefined ? before : after).push(step);
      }
    }
    if (awaited === undefined) return;
    return { init, cond, update, before, awaited, after };
  }
  type NestedScalarAwait = {
    expression: Extract<IrExpr, { kind: "awaitExpr" }>;
    resumed: IrExpr;
  };
  function nestedScalarAwait(e: IrExpr, id: string): NestedScalarAwait | undefined {
    if (e.kind === "awaitExpr") {
      if (
        e.adopt ||
        e.unobserved ||
        !isPromiseScalar(e.type) ||
        e.value.type.kind !== "promise" ||
        e.value.type.inner.kind !== e.type.kind ||
        !synchronous(e.value)
      )
        return;
      return { expression: e, resumed: { kind: "varRef", localId: id, type: e.type, loc: e.loc } };
    }
    if (e.kind === "unionWrap" && e.type.kind === "union") {
      const single = nestedScalarAwait(e.value, id);
      return single === undefined
        ? undefined
        : { expression: single.expression, resumed: { ...e, value: single.resumed } };
    }
    if (
      e.kind === "strConcat" &&
      e.type.kind === "string" &&
      e.left.type.kind === "string" &&
      e.right.type.kind === "string"
    ) {
      const left = nestedScalarAwait(e.left, id);
      if (left !== undefined && synchronous(e.right))
        return { expression: left.expression, resumed: { ...e, left: left.resumed } };
      // An evaluated nonliteral left operand could change while suspended.
      if (e.left.kind !== "strLit") return;
      const right = nestedScalarAwait(e.right, id);
      if (right !== undefined)
        return { expression: right.expression, resumed: { ...e, right: right.resumed } };
    }
    if (
      e.kind === "intrinsic" &&
      e.name === "console.log" &&
      e.type.kind === "void" &&
      e.args.length === 1 &&
      e.args[0]?.type.kind === "string"
    ) {
      const arg = nestedScalarAwait(e.args[0], id);
      if (arg !== undefined)
        return { expression: arg.expression, resumed: { ...e, args: [arg.resumed] } };
    }
  }
  const out: LinearSegment[] = [];
  let prefix: IrStmt[] = [];
  for (const [position, stmt] of fn.body.entries()) {
    if (rejection !== undefined && position === rejection.start) {
      if (!rejection.handler.every(ordinary)) return;
      out.push({ prefix, rejection });
      return out;
    }
    if (stmt.kind === "for") {
      const loop = countedLoop(stmt);
      if (loop === undefined) return;
      out.push({ prefix, loop });
      prefix = [];
      continue;
    }
    const candidate =
      stmt.kind === "varDecl" ? stmt.init : stmt.kind === "exprStmt" ? stmt.expr : null;
    if (candidate?.kind === "awaitUnionExpr") {
      const binding = stmt.kind === "varDecl" ? stmt.localId : undefined;
      if (
        (binding === undefined
          ? candidate.type.kind !== "void"
          : candidate.type.kind !== "union") ||
        candidate.value.type.kind !== "union" ||
        !synchronous(candidate.value)
      )
        return;
      out.push({
        prefix,
        suspend: { ...(binding === undefined ? {} : { binding }), expression: candidate },
      });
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
    if (
      candidate !== null &&
      candidate !== undefined &&
      (stmt.kind === "varDecl" || stmt.kind === "exprStmt")
    ) {
      const id = `%go.await.nested.${position}`;
      const plan = fn.locals.some((l) => l.id === id)
        ? undefined
        : nestedScalarAwait(candidate, id);
      if (plan !== undefined) {
        const resumed =
          stmt.kind === "varDecl"
            ? { ...stmt, init: plan.resumed }
            : { ...stmt, expr: plan.resumed };
        out.push({ prefix, suspend: { expression: plan.expression, nested: { id, resumed } } });
        prefix = [];
        continue;
      }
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
    } else if (provenBranch(stmt)) prefix.push(stmt);
    else return;
  }
  if (fn.returnType.kind !== "void" && prefix.at(-1)?.kind !== "return") return;
  out.push({ prefix });
  return out;
}
