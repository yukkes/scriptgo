import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { straightInitializer, unwrapStraightStatement } from "./set-array-seed.js";

type Scalar = "f64" | "bool" | "string";
type Get = Extract<IrExpr, { kind: "arrayGet" }>;
type Call = Extract<IrExpr, { kind: "call" }>;
type Witness = { read: Get; element: Scalar; arity: 1 | 2 };
const scalar = (s: string): s is Scalar => s === "f64" || s === "bool" || s === "string";
const ref = (e: IrExpr | null, id: string) => e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null, n: number) => e?.kind === "numLit" && e.value === n;

function forEachShape(fn: IrFunction): Witness | undefined {
  const [arg, callback] = fn.params;
  const count = fn.name.startsWith("%arr.fused.") && fn.returnType.kind === "f64";
  const fused = count || fn.name.startsWith("%arr.loop.");
  const separate = fn.name.startsWith("%arr.forEach.");
  const [len] = fn.body;
  const counter = count ? fn.body[1] : undefined;
  const loop = fn.body[count ? 2 : 1];
  const returned = count ? fn.body[3] : undefined;
  if (
    (!fused && !separate) ||
    (!count && fn.returnType.kind !== "void") ||
    (count &&
      (counter?.kind !== "varDecl" ||
        !number(counter.init, 0) ||
        returned?.kind !== "return" ||
        returned.awaited ||
        !ref(returned.value, counter.localId))) ||
    fn.async ||
    fn.generator ||
    fn.jsEntry ||
    fn.tier ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== (fused ? 1 : 2) ||
    fn.body.length !== (count ? 4 : 2) ||
    arg?.type.kind !== "array" ||
    arg.type.optionalElements ||
    !scalar(arg.type.elem.kind) ||
    len?.kind !== "varDecl" ||
    len.init?.kind !== "arrIntrinsic" ||
    len.init.method !== "length" ||
    len.init.args.length ||
    !ref(len.init.receiver, arg.localId) ||
    loop?.kind !== "for" ||
    loop.body.length !== 1 ||
    loop.init?.kind !== "varDecl" ||
    !number(loop.init.init, 0)
  )
    return undefined;
  const i = loop.init.localId;
  const { cond, update } = loop;
  if (
    cond?.kind !== "bin" ||
    cond.op !== "<" ||
    !ref(cond.left, i) ||
    !ref(cond.right, len.localId) ||
    update?.kind !== "assign" ||
    update.localId !== i ||
    update.value.kind !== "bin" ||
    update.value.op !== "+" ||
    !ref(update.value.left, i) ||
    !number(update.value.right, 1)
  )
    return undefined;
  const guard = loop.body[0];
  const hole = guard?.kind === "if" ? guard.else_?.[0] : undefined;
  const countHole =
    count &&
    guard?.kind === "if" &&
    guard.else_?.length === 1 &&
    hole?.kind === "assign" &&
    counter?.kind === "varDecl" &&
    hole.localId === counter.localId &&
    !hole.initializes &&
    hole.value.kind === "bin" &&
    hole.value.op === "+" &&
    ref(hole.value.left, counter.localId) &&
    number(hole.value.right, 1);
  if (
    guard?.kind !== "if" ||
    (guard.else_ !== null && !countHole) ||
    guard.cond.kind !== "arrayHas" ||
    !ref(guard.cond.arr, arg.localId) ||
    !ref(guard.cond.index, i)
  )
    return undefined;
  const load = guard.then[0];
  let get: IrExpr | null;
  if (fused) {
    get = load?.kind === "varDecl" ? load.init : null;
  } else {
    const invoke = load?.kind === "exprStmt" ? load.expr : undefined;
    const type = callback?.type;
    if (
      type?.kind !== "func" ||
      type.ret.kind !== "void" ||
      type.params[0]?.kind !== arg.type.elem.kind ||
      (type.params.length !== 1 && (type.params.length !== 2 || type.params[1]?.kind !== "f64")) ||
      guard.then.length !== 1 ||
      invoke?.kind !== "callValue" ||
      invoke.type.kind !== "void" ||
      invoke.receiver ||
      invoke.untyped ||
      !ref(invoke.callee, callback!.localId) ||
      invoke.args.length !== type.params.length ||
      (invoke.args.length === 2 && !ref(invoke.args[1]!, i))
    )
      return undefined;
    get = invoke.args[0] ?? null;
  }
  if (
    get?.kind !== "arrayGet" ||
    get.type.kind !== arg.type.elem.kind ||
    !ref(get.arr, arg.localId) ||
    !ref(get.index, i)
  )
    return undefined;

  const lengthReceiver = len.init.receiver;
  const presenceReceiver = guard.cond.arr;
  let uses = 0;
  const ids = new Set([arg.localId, i, len.localId, ...(callback ? [callback.localId] : [])]);
  const expr = (e: IrExpr): boolean => {
    if (ref(e, arg.localId)) {
      uses++;
      if (e !== lengthReceiver && e !== presenceReceiver && e !== get.arr) return false;
    }
    if (e.kind === "assignExpr" && ids.has(e.localId)) return false;
    if (e.kind === "closure" && e.captures.some((id) => ids.has(id))) return false;
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => {
    if (
      (s.kind === "assign" || s.kind === "varDecl") &&
      ids.has(s.localId) &&
      s !== len &&
      s !== loop.init &&
      s !== update
    )
      return false;
    return everyStmtChild(s, expr, stmt);
  };
  if (!fn.body.every(stmt) || uses !== 3) return undefined;
  return { read: get, element: arg.type.elem.kind, arity: fused ? 1 : 2 };
}

function denseLiteral(e: IrExpr, element: Scalar): boolean {
  return (
    e.kind === "arrayLit" &&
    e.type.kind === "array" &&
    !e.type.optionalElements &&
    e.type.elem.kind === element &&
    !e.spreads?.length &&
    e.elems.every((v) => v.type.kind === element)
  );
}

function provenOrigin(
  mod: IrModule,
  caller: IrFunction,
  call: Call,
  witness: Witness,
  shared: boolean,
): boolean {
  const source = call.args[0];
  const { arity, element } = witness;
  const closure = call.args[1];
  if (
    call.args.length !== arity ||
    source === undefined ||
    (arity === 2 && (closure?.kind !== "closure" || closure.adapts))
  )
    return false;
  if (denseLiteral(source, element)) return true;
  if (
    source.kind !== "varRef" ||
    source.type.kind !== "array" ||
    source.type.optionalElements ||
    source.type.elem.kind !== element
  )
    return false;
  if (shared) return true;
  const id = source.localId;
  const global = (mod.globals ?? []).some((g) => g.id === id);
  const pos = caller.body.findIndex((s) => {
    const stmt = unwrapStraightStatement(s);
    return stmt.kind === "exprStmt" && stmt.expr === call;
  });
  if (pos < 1) return false;
  let init: IrStmt | undefined;
  for (let at = pos - 1; at >= 0; at--) {
    const s = caller.body[at]!;
    const value = straightInitializer(s);
    if (value === undefined) return false;
    if (value.localId === id) {
      if (!denseLiteral(value.value, element)) return false;
      init = unwrapStraightStatement(s);
      break;
    }
    if (
      value.value.kind !== "numLit" &&
      value.value.kind !== "boolLit" &&
      value.value.kind !== "strLit"
    )
      return false;
  }
  if (init === undefined) return false;

  let uses = 0;
  const expr = (e: IrExpr): boolean => {
    if (ref(e, id)) {
      uses++;
      if (e !== source) return false;
    }
    if (e.kind === "assignExpr" && e.localId === id) return false;
    if (e.kind === "closure" && e.captures.includes(id)) return false;
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => {
    if ((s.kind === "assign" || s.kind === "varDecl") && s.localId === id && s !== init)
      return false;
    return everyStmtChild(s, expr, stmt);
  };
  return (global ? mod.functions : [caller]).every((f) => f.body.every(stmt)) && uses === 1;
}

/** Treat has() as a present scalar guard only for these closed foreach
 * and fused count shapes. The emitted loop still performs each original
 * visit. On an arbitrary typed array a present undefined is not a hole. */
export function proveDenseForEach(
  mod: IrModule,
  shared: (call: Call) => boolean = () => false,
): ReadonlySet<IrExpr> {
  const recognized = new Map<string, Witness>();
  for (const f of mod.functions) {
    const shape = forEachShape(f);
    if (shape !== undefined) recognized.set(f.name, shape);
  }
  const proved = new Set<IrExpr>();
  if (recognized.size === 0 || mod.prototypeOverrideArrayKinds?.length) return proved;
  const calls = new Map<string, { fn: IrFunction; call: Call }[]>();
  const escapes = new Set<string>();
  for (const f of mod.functions) {
    function expr(e: IrExpr): boolean {
      if (e.kind === "call" && recognized.has(e.callee)) {
        const list = calls.get(e.callee) ?? [];
        list.push({ fn: f, call: e });
        calls.set(e.callee, list);
      } else if (e.kind === "closure" && recognized.has(e.fnName)) escapes.add(e.fnName);
      return everyExprChild(e, expr, stmt);
    }
    function stmt(s: IrStmt): boolean {
      return everyStmtChild(s, expr, stmt);
    }
    f.body.every(stmt);
  }
  for (const [name, witness] of recognized) {
    const sites = calls.get(name);
    if (
      sites?.length &&
      !escapes.has(name) &&
      sites.every(({ fn, call }) => provenOrigin(mod, fn, call, witness, shared(call)))
    )
      proved.add(witness.read);
  }
  return proved;
}
