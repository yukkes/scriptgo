import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Method = "padStart" | "padEnd";

function ref(e: IrExpr | null | undefined, id: string): boolean {
  return e?.kind === "varRef" && e.localId === id;
}

/** Validate the pinned frontend's strict-shape typed wrapper; its
 * branch is length + 1 <= target, which is precisely whether a
 * nonnegative truncated target can produce any new UTF-16 units. */
function helper(fn: IrFunction): Method | undefined {
  const [copyText, copyWidth, result] = fn.body;
  const [text, width, fill] = fn.params;
  if (
    !fn.name.startsWith("%str.pad.") ||
    fn.tier === "dynamic" ||
    fn.async ||
    fn.generator ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.locals.some((local) => local.boxed || local.tdz) ||
    fn.params.length !== 3 ||
    fn.returnType.kind !== "string" ||
    text?.type.kind !== "string" ||
    width?.type.kind !== "f64" ||
    fill?.type.kind !== "string" ||
    fn.body.length !== 3 ||
    copyText?.kind !== "varDecl" ||
    copyWidth?.kind !== "varDecl" ||
    !ref(copyText.init, text.localId) ||
    !ref(copyWidth.init, width.localId) ||
    result?.kind !== "return" ||
    result.awaited ||
    result.value?.kind !== "ternary"
  )
    return;
  const { cond, then, else_ } = result.value;
  if (
    cond.kind !== "bin" ||
    cond.op !== ">=" ||
    !ref(cond.left, copyWidth.localId) ||
    cond.right.kind !== "bin" ||
    cond.right.op !== "+" ||
    cond.right.right.kind !== "numLit" ||
    cond.right.right.value !== 1 ||
    cond.right.left.kind !== "strIntrinsic" ||
    cond.right.left.method !== "length" ||
    cond.right.left.args.length !== 0 ||
    !ref(cond.right.left.receiver, copyText.localId) ||
    !ref(else_, copyText.localId) ||
    then.kind !== "strIntrinsic" ||
    (then.method !== "padStart" && then.method !== "padEnd") ||
    !ref(then.receiver, copyText.localId) ||
    then.args.length !== 2 ||
    !ref(then.args[0], copyWidth.localId) ||
    !ref(then.args[1], fill.localId)
  )
    return;
  return then.method;
}

export function paddingHelpers(mod: IrModule): ReadonlyMap<string, Method> {
  const out = new Map<string, Method>();
  for (const fn of mod.functions) {
    const method = helper(fn);
    if (method !== undefined) out.set(fn.name, method);
  }
  out.delete(mod.entry);
  for (const e of mod.lib?.exports ?? []) out.delete(e.fnName);
  for (const fn of mod.functions) if (fn.jsEntry !== undefined) out.delete(fn.jsEntry);
  if (out.size === 0) return out;
  // Do not change an adapter's ABI or throw effect if it is first-class
  // or if any use cannot be proven. References live in function bodies.
  const invalid = new Set<string>();
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "closure" && out.has(e.fnName)) invalid.add(e.fnName);
    if (e.kind === "call" && out.has(e.callee) && provenPad(e, out) === undefined)
      invalid.add(e.callee);
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => everyStmtChild(s, expr, stmt);
  for (const fn of mod.functions) fn.body.every(stmt);
  for (const name of invalid) out.delete(name);
  return out;
}

export function provenPad(e: IrExpr, helpers: ReadonlyMap<string, Method>) {
  const method =
    e.kind === "call"
      ? helpers.get(e.callee)
      : e.kind === "strIntrinsic" && (e.method === "padStart" || e.method === "padEnd")
        ? e.method
        : undefined;
  if (method === undefined || e.type.kind !== "string") return;
  const args =
    e.kind === "call" && e.args.length === 3
      ? e.args
      : e.kind === "strIntrinsic" && e.args.length === 2
        ? [e.receiver, ...e.args]
        : [];
  const [receiver, width, fill] = args;
  if (
    receiver?.type.kind !== "string" ||
    width?.kind !== "numLit" ||
    width.type.kind !== "f64" ||
    fill?.type.kind !== "string"
  )
    return;
  const raw = width.value;
  const target = Number.isNaN(raw) ? 0 : Math.max(Math.trunc(raw), 0);
  if (target <= 16 * 1024 * 1024) return { method, receiver, fill, target };
  return;
}
