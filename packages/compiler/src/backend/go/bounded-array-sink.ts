import { type IrExpr, type IrModule, type IrStmt, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";
import { unwrapStraightStatement } from "./set-array-seed.js";
import { maxNumberTextUnits } from "./bounded-live-text-join.js";
type Call = Extract<IrExpr, { kind: "call" }>;
type Push = Extract<IrExpr, { kind: "arrIntrinsic" }>;
const ref = (e: IrExpr | undefined, v: string) => e?.kind === "varRef" && e.localId === v;
const num = (e: IrExpr | undefined, v: number) => e?.kind === "numLit" && e.value === v;

/** Prove the count of a fused cursor's appends into an independently
 * owned numeric sink. Its only call must be a one-shot module statement.
 * There is no proof for captured sinks or user-supplied unknown callbacks. */
export function boundedArraySinks(
  mod: IrModule,
  denseCalls: ReadonlyMap<Call, ReadonlyMap<number, number>>,
) {
  const pushes = new Set<IrExpr>();
  const joins = new Set<IrExpr>();
  const result = { pushes, joins };
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const init = onceEnteredInitializer(mod);
  if (!init) return result;
  const fnByName = new Map(mod.functions.map((f) => [f.name, f]));
  const eligible = new Map<string, { push: Push; receiver: IrExpr; length: number }>();
  const globals = new Map(
    (mod.globals ?? [])
      .filter((g) => !g.tdz && !g.initFlag && !g.mutable && g.source)
      .map((g) => [g.id, g.type]),
  );
  for (const [call, args] of denseCalls) {
    const n = args.get(0),
      fn = fnByName.get(call.callee);
    if (
      n === undefined ||
      n > 16_384 ||
      !fn?.name.startsWith("%arr.loop.") ||
      fn.async ||
      fn.generator ||
      fn.tier ||
      fn.captures?.length ||
      fn.classCaptures?.length ||
      fn.params.length !== 1 ||
      fn.returnType.kind !== "void" ||
      fn.body.length !== 2
    )
      continue;
    const f = fn.params[0]!;
    const [length, loop] = fn.body;
    if (
      length?.kind !== "varDecl" ||
      length.init?.kind !== "arrIntrinsic" ||
      length.init.method !== "length" ||
      length.init.args.length ||
      !ref(length.init.receiver, f.localId) ||
      loop?.kind !== "for" ||
      loop.init?.kind !== "varDecl" ||
      !num(loop.init.init ?? undefined, 0) ||
      loop.body.length !== 1
    )
      continue;
    const i = loop.init.localId,
      l = length.localId;
    if (
      i === l ||
      i === f.localId ||
      l === f.localId ||
      loop.cond?.kind !== "bin" ||
      loop.cond.op !== "<" ||
      !ref(loop.cond.left, i) ||
      !ref(loop.cond.right, l) ||
      loop.update?.kind !== "assign" ||
      loop.update.localId !== i ||
      loop.update.initializes ||
      loop.update.value.kind !== "bin" ||
      loop.update.value.op !== "+" ||
      !ref(loop.update.value.left, i) ||
      !num(loop.update.value.right, 1)
    )
      continue;
    const gate = loop.body[0];
    if (
      gate?.kind !== "if" ||
      gate.cond.kind !== "arrayHas" ||
      !ref(gate.cond.arr, f.localId) ||
      !ref(gate.cond.index, i) ||
      gate.else_ !== null ||
      gate.then.length !== 2
    )
      continue;
    const [slot, inner] = gate.then;
    if (
      slot?.kind !== "varDecl" ||
      slot.init?.kind !== "arrayGet" ||
      !ref(slot.init.arr, f.localId) ||
      !ref(slot.init.index, i) ||
      inner?.kind !== "block" ||
      inner.body.length !== 1 ||
      inner.body[0]?.kind !== "exprStmt"
    )
      continue;
    const push = inner.body[0].expr;
    if (
      push.kind !== "arrIntrinsic" ||
      push.method !== "push" ||
      push.type.kind !== "f64" ||
      push.receiver.kind !== "varRef" ||
      push.receiver.type.kind !== "array" ||
      push.receiver.type.elem.kind !== "f64" ||
      push.receiver.type.optionalElements ||
      push.args.length !== 1 ||
      !globals.has(push.receiver.localId) ||
      f.localId === push.receiver.localId
    )
      continue;
    const candidate = push.args[0]!;
    const slotId = slot.localId;
    function numeric(e: IrExpr): boolean {
      if (e.type.kind !== "f64") return false;
      if (e.kind === "numLit" || ref(e, i) || ref(e, slotId)) return true;
      if (e.kind === "bin")
        return ["+", "-", "*", "/", "%"].includes(e.op) && numeric(e.left) && numeric(e.right);
      if (e.kind === "recordGet") return e.obj.type.kind === "record" && ref(e.obj, slotId);
      return (
        e.kind === "arrIntrinsic" &&
        e.method === "length" &&
        e.args.length === 0 &&
        ref(e.receiver, f.localId)
      );
    }
    if (!numeric(candidate)) continue;
    eligible.set(fn.name, { push, receiver: push.receiver, length: n });
  }
  if (!eligible.size) return result;
  for (const [fnName, plan] of eligible) {
    if (plan.receiver.kind !== "varRef") continue;
    const id = plan.receiver.localId;
    const notes = (mod.globals ?? []).find((g) => g.id === id);
    if (!notes || !typeEquals(notes.type, plan.receiver.type)) continue;
    const owner = denseCalls.keys();
    const matching = [...owner].filter((call) => call.callee === fnName);
    if (
      matching.length !== 1 ||
      (matching[0]?.args[0]?.kind === "varRef" && matching[0].args[0].localId === id)
    )
      continue;
    let initAt = -1,
      callAt = -1,
      calls = 0,
      initialized = 0,
      uses = 0,
      invalid = false;
    const possible: IrExpr[] = [];
    for (const [pos, outer] of init.body.entries()) {
      const s = unwrapStraightStatement(outer);
      if (
        s.kind === "assign" &&
        s.localId === id &&
        s.value.kind === "arrayLit" &&
        !s.value.elems.length &&
        !s.value.spreads?.length
      )
        initAt = pos;
      if (s.kind === "exprStmt" && s.expr === matching[0]) callAt = pos;
    }
    if (initAt < 0 || callAt <= initAt) continue;
    for (const f of mod.functions) {
      for (const d of [...f.locals, ...f.params, ...(f.captures ?? []), ...(f.classCaptures ?? [])])
        if (("localId" in d ? d.localId : d.id) === id) invalid = true;
      for (const [pos, outer] of f.body.entries()) {
        function expr(e: IrExpr): boolean {
          if (e.kind === "closure" && (e.fnName === fnName || e.captures.includes(id)))
            invalid = true;
          if (e.kind === "call" && e.callee === fnName) {
            calls++;
            if (f !== init || pos !== callAt || e !== matching[0]) invalid = true;
          }
          if (e === plan.push && f.name === fnName) {
            uses++;
            return e.args.every(expr);
          }
          if (e.kind === "arrIntrinsic" && ref(e.receiver, id) && f === init && pos > callAt) {
            const sep = e.args[0];
            if (
              e.method === "join" &&
              e.type.kind === "string" &&
              e.args.length === 1 &&
              sep?.kind === "strLit" &&
              plan.length * maxNumberTextUnits + Math.max(0, plan.length - 1) * sep.value.length <=
                16 * 1024 * 1024
            ) {
              possible.push(e);
              return true;
            }
            if (e.method === "length" && !e.args.length) return true;
          }
          if (
            (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") &&
            e.localId === id
          )
            invalid = true;
          return everyExprChild(e, expr, stmt);
        }
        function stmt(s: IrStmt): boolean {
          if ("localId" in s && s.localId === id) {
            if (f === init && pos === initAt && s === unwrapStraightStatement(outer)) initialized++;
            else invalid = true;
          }
          if (s.kind === "tryCatch" && s.catchLocalId === id) invalid = true;
          return everyStmtChild(s, expr, stmt);
        }
        stmt(outer);
      }
    }
    if (!invalid && initialized === 1 && uses === 1 && calls === 1) {
      pushes.add(plan.push);
      for (const e of possible) joins.add(e);
    }
  }
  return result;
}
