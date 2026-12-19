import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  typeEquals,
} from "../../ir/ir.js";
import { isPromiseScalar } from "./promise-then.js";

/** An always-rejecting private producer consumed by one local terminal await.
 * No promise identity or state escapes across this typed proof boundary. */
export type ClosedAwaitRejection = {
  start: number;
  producer: string;
  awaitBeforeThrow: Extract<IrExpr, { kind: "awaitExpr" }>;
  reason: IrExpr;
  binding: string;
  handler: IrStmt[];
};

// Ownership check over JSON-safe IR. Count every identifier occurrence conservatively;
// even an indistinguishable metadata/string occurrence is enough to decline.
function identifierCount(value: unknown, identifier: string): number {
  if (typeof value === "string") return value === identifier ? 1 : 0;
  if (value === null || typeof value !== "object") return 0;
  let count = 0;
  for (const child of Object.values(value)) {
    count += identifierCount(child, identifier);
    if (count > 3) break;
  }
  return count;
}

export function closedAwaitRejections(mod: IrModule): Map<string, ClosedAwaitRejection> {
  const matching = new Map<string, ClosedAwaitRejection>();
  const functions = new Map(mod.functions.map((fn) => [fn.name, fn]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const guard = (owner: IrFunction): ClosedAwaitRejection | undefined => {
    if (!owner.async || owner.returnType.kind !== "void" || owner.body.length < 3) return;
    const start = owner.body.length - 3;
    const [bind, store, handled] = owner.body.slice(start);
    if (
      bind?.kind !== "varDecl" ||
      bind.init?.kind !== "closure" ||
      bind.init.captures?.length ||
      store?.kind !== "varDecl" ||
      !store.init ||
      handled?.kind !== "tryCatch" ||
      handled.catchBody === null ||
      !handled.catchLocalId ||
      handled.finallyBody !== null ||
      handled.dropFinallyErrors ||
      handled.suppressFinallyErrors ||
      handled.tryBody.length !== 1
    )
      return;
    const producer = functions.get(bind.init.fnName);
    if (
      !producer?.async ||
      producer.generator ||
      producer.tier === "dynamic" ||
      producer.jsEntry ||
      producer.captures?.length ||
      producer.classCaptures?.length ||
      producer.params.length !== 0 ||
      producer.locals.length !== 0 ||
      producer.body.length !== 2 ||
      producer.asyncCacheGlobal ||
      producer.asyncCycleCacheGlobal ||
      !isPromiseScalar(producer.returnType)
    )
      return;
    const [hopStmt, throwStmt] = producer.body;
    if (
      hopStmt?.kind !== "exprStmt" ||
      hopStmt.expr.kind !== "awaitExpr" ||
      hopStmt.expr.value.kind !== "call" ||
      hopStmt.expr.value.args.length !== 0 ||
      hopStmt.expr.adopt ||
      hopStmt.expr.unobserved ||
      hopStmt.expr.type.kind !== "void" ||
      hopStmt.expr.value.type.kind !== "promise" ||
      hopStmt.expr.value.type.inner.kind !== "void" ||
      throwStmt?.kind !== "throw" ||
      throwStmt.value.kind !== "libCall" ||
      throwStmt.value.fn !== "error.new" ||
      throwStmt.value.args.length !== 1 ||
      throwStmt.value.args[0]?.kind !== "strLit" ||
      throwStmt.value.args[0].type.kind !== "string" ||
      throwStmt.value.type.kind !== "object" ||
      throwStmt.value.type.className !== "%Error"
    )
      return;
    const callbackLocal = owner.locals.find((l) => l.id === bind.localId);
    const promiseLocal = owner.locals.find((l) => l.id === store.localId);
    const caughtLocal = owner.locals.find((l) => l.id === handled.catchLocalId);
    if (
      !callbackLocal ||
      !promiseLocal ||
      callbackLocal.boxed ||
      promiseLocal.boxed ||
      callbackLocal.mutable ||
      promiseLocal.mutable ||
      callbackLocal.tdz ||
      promiseLocal.tdz ||
      caughtLocal?.type.kind !== "caught" ||
      caughtLocal.boxed ||
      caughtLocal.tdz ||
      identifierCount(owner, bind.localId) !== 3 ||
      identifierCount(owner, store.localId) !== 3 ||
      identifierCount(mod, producer.name) !== 2
    )
      return;
    const declared = { kind: "promise", inner: producer.returnType } as const;
    if (
      bind.init.type.kind !== "func" ||
      bind.init.type.params.length !== 0 ||
      bind.init.type.rest ||
      bind.init.type.restAbi ||
      bind.init.type.argumentsAll ||
      bind.init.type.argumentsPresence ||
      !typeEquals(bind.init.type.ret, declared)
    )
      return;
    const wrap = store.init.kind === "unionWrap" ? store.init : undefined;
    const call = wrap?.value ?? store.init;
    if (
      call.kind !== "callValue" ||
      call.callee.kind !== "varRef" ||
      call.callee.localId !== bind.localId ||
      call.args.length !== 0 ||
      call.receiver ||
      call.untyped ||
      !typeEquals(call.type, declared) ||
      !typeEquals(call.callee.type, bind.init.type) ||
      !typeEquals(callbackLocal.type, bind.init.type) ||
      !typeEquals(promiseLocal.type, store.init.type)
    )
      return;
    if (wrap !== undefined) {
      const u = unions.get(wrap.unionId);
      if (
        u?.discriminant ||
        u?.arms.length !== 2 ||
        wrap.tag < 0 ||
        wrap.tag > 1 ||
        !typeEquals(u.arms[wrap.tag]!, declared) ||
        u.arms[1 - wrap.tag]?.kind !== "undefinedT" ||
        wrap.type.kind !== "union" ||
        wrap.type.unionId !== wrap.unionId
      )
        return;
    }
    const body = handled.tryBody[0];
    if (
      body?.kind !== "exprStmt" ||
      body.expr.kind !== "intrinsic" ||
      body.expr.name !== "console.log" ||
      body.expr.args.length !== 1 ||
      body.expr.type.kind !== "void"
    )
      return;
    const message = body.expr.args[0];
    if (
      message?.kind !== "strConcat" ||
      message.type.kind !== "string" ||
      message.left.kind !== "strLit" ||
      message.left.type.kind !== "string" ||
      message.right.kind !== "awaitExpr" ||
      message.right.type.kind !== "string"
    )
      return;
    const observed = message.right;
    if (
      observed.adopt ||
      observed.unobserved ||
      !typeEquals(observed.type, producer.returnType) ||
      !typeEquals(observed.value.type, declared)
    )
      return;
    if (
      wrap !== undefined &&
      (observed.value.kind !== "unionNarrow" ||
        observed.value.unionId !== wrap.unionId ||
        observed.value.tag !== wrap.tag ||
        !typeEquals(observed.value.value.type, wrap.type))
    )
      return;
    const ref = observed.value.kind === "unionNarrow" ? observed.value.value : observed.value;
    if (
      ref.kind !== "varRef" ||
      ref.localId !== store.localId ||
      !typeEquals(ref.type, promiseLocal.type)
    )
      return;
    return {
      start,
      producer: producer.name,
      awaitBeforeThrow: hopStmt.expr,
      reason: throwStmt.value,
      binding: handled.catchLocalId,
      handler: handled.catchBody,
    };
  };
  for (const owner of mod.functions) {
    const plan = guard(owner);
    if (plan !== undefined) matching.set(owner.name, plan);
  }
  return matching;
}
