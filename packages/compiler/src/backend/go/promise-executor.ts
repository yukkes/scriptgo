import type { IrExpr, IrModule, IrStmt, IrType } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { isPromiseScalar } from "./promise-then.js";

type Payload = "f64" | "bool" | "string" | "void";

function isResolver(type: IrType, payload: Payload): boolean {
  return (
    type.kind === "func" &&
    type.ret.kind === "void" &&
    (payload === "void"
      ? type.params.length === 0
      : type.params.length === 1 && type.params[0]?.kind === payload)
  );
}

export function nativeExecutor(e: Extract<IrExpr, { kind: "newPromise" }>) {
  if (
    e.type.kind !== "promise" ||
    (e.type.inner.kind !== "void" && !isPromiseScalar(e.type.inner)) ||
    e.resolves ||
    e.executor.kind !== "closure" ||
    e.executor.adapts ||
    e.executor.type.kind !== "func" ||
    e.executor.type.params.length !== 1 ||
    e.executor.type.ret.kind !== "void"
  )
    return undefined;
  const payload = e.type.inner.kind as Payload;
  const resolve = e.executor.type.params[0];
  return resolve !== undefined && isResolver(resolve, payload)
    ? { closure: e.executor, payload }
    : undefined;
}

// Only the actual resolve parameters from admitted constructor IR enable
// boxed function storage. Follow each closure's positional capture edges,
// not local IDs across unrelated functions and not a param spelling.
export function resolverCaptureProof(mod: IrModule) {
  const declarations = new Map(mod.functions.map((f) => [f.name, f]));
  const edges: {
    caller: string;
    target: string;
    sourceId: string;
    capture: { localId: string; type: IrType };
  }[] = [];
  const cells = new Map<string, Map<string, Payload>>();
  function mark(name: string, id: string, payload: Payload): boolean {
    const bindings = cells.get(name) ?? new Map<string, Payload>();
    if (bindings.has(id)) return false;
    bindings.set(id, payload);
    cells.set(name, bindings);
    return true;
  }
  for (const f of mod.functions) {
    function expr(e: IrExpr): boolean {
      if (e.kind === "newPromise") {
        const native = nativeExecutor(e);
        if (native !== undefined) {
          const param = declarations.get(native.closure.fnName)?.params[0];
          if (param !== undefined && isResolver(param.type, native.payload))
            mark(native.closure.fnName, param.localId, native.payload);
        }
      } else if (e.kind === "closure") {
        const target = declarations.get(e.fnName);
        if (target?.captures?.length === e.captures.length) {
          for (const [i, sourceId] of e.captures.entries()) {
            const capture = target.captures[i];
            if (capture !== undefined)
              edges.push({ caller: f.name, target: e.fnName, sourceId, capture });
          }
        }
      }
      return everyExprChild(e, expr, stmt);
    }
    function stmt(s: IrStmt): boolean {
      return everyStmtChild(s, expr, stmt);
    }
    f.body.every(stmt);
  }
  let changed: boolean;
  do {
    changed = false;
    for (const { caller, target, sourceId, capture } of edges) {
      const payload = cells.get(caller)?.get(sourceId);
      if (payload !== undefined && isResolver(capture.type, payload))
        changed = mark(target, capture.localId, payload) || changed;
    }
  } while (changed);
  return cells;
}
