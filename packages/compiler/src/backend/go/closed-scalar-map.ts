import { optionalPlainReferenceTag } from "./optional-record-proof.js";
import { boundedTextUnits } from "./bounded-json-scalar.js";
import { arrayObservers } from "./array-observation.js";
import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { maxNumberTextUnits } from "./bounded-live-text-join.js";
import { straightInitializer } from "./set-array-seed.js";

const ref = (e: IrExpr | null | undefined, id: string) => e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null | undefined, n: number) => e?.kind === "numLit" && e.value === n;
function scalarArray(t: IrExpr["type"]) {
  return (
    t.kind === "array" &&
    !t.optionalElements &&
    ["f64", "string", "bool", "record"].includes(t.elem.kind)
  );
}
function sourceArray(t: IrExpr["type"], depth = 0): boolean {
  return (
    depth <= 4 &&
    t.kind === "array" &&
    !t.optionalElements &&
    (["f64", "string", "bool", "record"].includes(t.elem.kind) || sourceArray(t.elem, depth + 1))
  );
}
function immutableValue(v: IrExpr, depth: number): boolean {
  if (depth > 4) return false;
  return (
    v.kind === "numLit" ||
    v.kind === "boolLit" ||
    v.kind === "strLit" ||
    (v.kind === "recordLit" &&
      !v.nullProto &&
      v.fields.every((f) => immutableValue(f.value, depth + 1))) ||
    immutableDense(v, depth + 1)
  );
}
function immutableDense(e: IrExpr, depth = 0): boolean {
  if (
    depth > 4 ||
    e.kind !== "arrayLit" ||
    e.type.kind !== "array" ||
    !sourceArray(e.type) ||
    e.spreads?.length
  )
    return false;
  const elem = e.type.elem;
  return e.elems.every((v) => typeEquals(v.type, elem) && immutableValue(v, depth));
}

/** Prove the exact cached-length dense map/filter loops produced by the frontend.
 * Their source is dense and unaliased at every callsite, and the pure
 * callback cannot mutate it. A map writes each result index exactly once;
 * a filter appends at most one value per original index. */
export type DenseArrayLengthView = {
  source: IrExpr;
  resultLength: (size: number) => number;
  fresh: boolean;
};

export function proveClosedScalarMaps(
  mod: IrModule,
  owned?: ReadonlyMap<IrExpr, number>,
  viewOf: (e: IrExpr) => DenseArrayLengthView | undefined = () => undefined,
) {
  const unions = new Map(
    (mod.unions ?? []).filter((u) => !u.discriminant).map((u) => [u.id, u.arms]),
  );
  const optionalArray = (t: IrExpr["type"]) =>
    t.kind === "array" &&
    !t.optionalElements &&
    t.elem.kind === "union" &&
    optionalPlainReferenceTag(unions.get(t.elem.unionId) ?? []) !== undefined;
  const recordShapes = new Map((mod.records ?? []).map((r) => [r.id, r]));

  const reads = new Set<IrExpr>();
  const writes = new Set<IrStmt>();
  const skipResizes = new Set<IrStmt>();
  const maps = new Set<string>();
  const resultLimits = new Map<IrExpr, number>();
  const exactResults = new Map<IrExpr, number>();
  const resultTextLimits = new Map<IrExpr, number>();
  const growthPushes = new Set<IrExpr>();
  const sharedScalarCursorCalls = new Set<IrExpr>();
  if (mod.prototypeOverrideArrayKinds?.length)
    return {
      reads,
      writes,
      skipResizes,
      maps,
      resultLimits,
      exactResults,
      resultTextLimits,
      growthPushes,
      sharedScalarCursorCalls,
    };
  type Plan = {
    read: IrExpr;
    write: IrStmt;
    reserve?: IrStmt;
    final?: IrStmt;
    formal: IrExpr["type"];
    result: IrExpr["type"];
    calls: number;
    valid: boolean;
    growth?: { id: string; push: IrExpr; owner: IrFunction } | undefined;
    maxTextUnits?: number | undefined;
    stringField?: string | undefined;
    preservesRecords?: boolean | undefined;
  };
  const observations = arrayObservers(mod);
  const callParameters = new Map(mod.functions.map((f) => [f.name, f.params]));
  const plans = new Map<string, Plan>();
  const match = (f: IrFunction): Plan | undefined => {
    if (
      (!f.name.startsWith("%arr.loop.") && !f.name.startsWith("%arr.fused.")) ||
      f.async ||
      f.generator ||
      f.tier === "dynamic" ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.params.length !== 1 ||
      (f.body.length !== 6 && f.body.length !== 4) ||
      f.returnType.kind !== "array" ||
      (!sourceArray(f.returnType) && !optionalArray(f.returnType))
    )
      return;
    const p = f.params[0]!;
    if (p.type.kind !== "array" || (!sourceArray(p.type) && !optionalArray(p.type))) return;
    const filtering = f.body.length === 4;
    const [length, out] = f.body;
    const reserve = filtering ? undefined : f.body[2];
    const loop = f.body[filtering ? 2 : 3];
    const finish = filtering ? undefined : f.body[4];
    const result = f.body[filtering ? 3 : 5];
    if (
      length?.kind !== "varDecl" ||
      length.init?.kind !== "arrIntrinsic" ||
      length.init.method !== "length" ||
      length.init.args.length !== 0 ||
      length.init.type.kind !== "f64" ||
      !ref(length.init.receiver, p.localId) ||
      out?.kind !== "varDecl" ||
      out.init?.kind !== "arrayLit" ||
      out.init.elems.length !== 0 ||
      out.init.spreads?.length ||
      !typeEquals(out.init.type, f.returnType) ||
      loop?.kind !== "for" ||
      loop.labels?.length ||
      loop.body.length !== 1 ||
      result?.kind !== "return" ||
      result.awaited ||
      !ref(result.value, out.localId)
    )
      return;
    const end = length.localId;
    const array = out.localId;
    function resize(
      s: IrStmt | undefined,
      reservation: boolean,
    ): s is Extract<IrStmt, { kind: "arraySetLength" }> {
      if (
        s?.kind !== "arraySetLength" ||
        s.pop ||
        Boolean(s.reserve) !== reservation ||
        !ref(s.arr, array)
      )
        return false;
      const n = s.length;
      return (
        n.kind === "ternary" &&
        n.cond.kind === "bin" &&
        n.cond.op === "<" &&
        number(n.cond.left, 0) &&
        ref(n.cond.right, end) &&
        n.then.kind === "bin" &&
        n.then.op === "-" &&
        ref(n.then.left, end) &&
        number(n.then.right, 0) &&
        number(n.else_, 0)
      );
    }
    if (!filtering && (!resize(reserve, true) || !resize(finish, false))) return;
    const { init, cond, update, body } = loop;
    if (
      init?.kind !== "varDecl" ||
      !number(init.init, 0) ||
      cond?.kind !== "bin" ||
      cond.op !== "<" ||
      !ref(cond.left, init.localId) ||
      !ref(cond.right, end) ||
      update?.kind !== "assign" ||
      update.localId !== init.localId ||
      update.initializes ||
      update.value.kind !== "bin" ||
      update.value.op !== "+" ||
      !ref(update.value.left, init.localId) ||
      !number(update.value.right, 1)
    )
      return;
    const guard = body[0];
    if (
      guard?.kind !== "if" ||
      guard.else_ !== null ||
      guard.cond.kind !== "arrayHas" ||
      !ref(guard.cond.arr, p.localId) ||
      !ref(guard.cond.index, init.localId) ||
      (filtering
        ? guard.then.length < 2 || guard.then.length > 34
        : guard.then.length < 3 || guard.then.length > 34)
    )
      return;
    const [loaded] = guard.then;
    const write = guard.then.at(-1);
    const slot = loaded?.kind === "varDecl" ? loaded.init : undefined;
    let read = slot;
    if (
      optionalArray(p.type) &&
      slot?.kind === "ternary" &&
      slot.cond.kind === "bin" &&
      slot.cond.op === "===" &&
      slot.cond.left.kind === "arrayState" &&
      ref(slot.cond.left.arr, p.localId) &&
      ref(slot.cond.left.index, init.localId) &&
      number(slot.cond.right, 1) &&
      slot.type.kind === "union" &&
      slot.else_.kind === "unionWrap" &&
      slot.else_.unionId === slot.type.unionId &&
      unions.get(slot.type.unionId)?.[slot.else_.tag]?.kind === "undefinedT" &&
      slot.else_.value.kind === "unitLit" &&
      slot.else_.value.unit === "undefined"
    )
      read = slot.then;
    if (
      loaded?.kind !== "varDecl" ||
      read?.kind !== "arrayGet" ||
      !typeEquals(read.type, p.type.elem) ||
      !ref(read.arr, p.localId) ||
      !ref(read.index, init.localId)
    )
      return;
    const scalar = loaded.localId;
    const index = init.localId;
    const ready = new Set([scalar, index]);
    let fuel = 256;
    function expr(v: IrExpr): boolean {
      if (--fuel < 0) return false;
      if (v.kind === "numLit" || v.kind === "boolLit" || v.kind === "strLit") return true;
      if (v.kind === "varRef") return v.type.kind !== "array" && ready.has(v.localId);
      if (v.kind === "bin")
        return (
          ["+", "-", "*", "/", "%", "<", "<=", ">", ">=", "===", "!=="].includes(v.op) &&
          expr(v.left) &&
          expr(v.right)
        );
      if (v.kind === "recordLit")
        return !v.nullProto && v.fields.every((member) => expr(member.value));
      if (v.kind === "recordGet") {
        const shape = recordShapes.get(v.shapeId);
        return (
          v.obj.type.kind === "record" &&
          v.obj.type.shapeId === v.shapeId &&
          !shape?.accessorOrder?.length &&
          expr(v.obj)
        );
      }
      if (optionalArray(p.type)) {
        if (v.kind === "unionIsTag" || v.kind === "unionNarrow") return expr(v.value);
        if (v.kind === "ternary") return expr(v.cond) && expr(v.then) && expr(v.else_);
      }
      if (v.kind === "arrayLit") return !v.spreads?.length && v.elems.every(expr);
      if (v.kind === "strConcat") return expr(v.left) && expr(v.right);
      if (v.kind === "toString" || v.kind === "toBool") return expr(v.operand);
      if (v.kind === "arrIntrinsic" && v.method === "length" && !v.args.length)
        return (
          v.receiver.kind === "varRef" &&
          (v.receiver.localId === scalar || v.receiver.localId === p.localId) &&
          v.receiver.type.kind === "array"
        );
      if (v.kind === "strIntrinsic" && v.method === "length" && !v.args.length)
        return expr(v.receiver);
      return false;
    }
    let last: string | undefined;
    let growth: Plan["growth"];
    const candidate = guard.then[1];
    if (candidate?.kind === "exprStmt") {
      const push = candidate.expr;
      if (
        !f.name.startsWith("%arr.loop.") ||
        guard.then.length < 4 ||
        p.type.elem.kind !== "f64" ||
        push.kind !== "arrIntrinsic" ||
        push.method !== "push" ||
        push.type.kind !== "f64" ||
        push.receiver.kind !== "varRef" ||
        !typeEquals(push.receiver.type, p.type) ||
        push.args.length !== 1 ||
        push.args[0]?.type.kind !== "f64" ||
        !expr(push.args[0])
      )
        return;
      growth = { id: push.receiver.localId, push, owner: f };
    }
    // Infer bounds only for the pure scalar projections whose text
    // spellings cannot depend on object coercion or aliases.
    const units = new Map<string, number>();
    const projections = new Map<string, string>();
    function textBound(e: IrExpr, depth = 0): number | undefined {
      if (depth > 16) return;
      if (e.kind === "strLit") return e.value.length;
      if (e.kind === "varRef") return units.get(e.localId);
      if (e.kind === "toString" && e.operand.type.kind === "f64") return maxNumberTextUnits;
      if (e.kind === "toString" && e.operand.type.kind === "bool") return 5;
      if (e.kind === "strConcat") {
        const left = textBound(e.left, depth + 1);
        const right = textBound(e.right, depth + 1);
        if (left !== undefined && right !== undefined) return left + right;
      }
    }
    function acceptPhase(phase: IrStmt): boolean {
      if (
        phase.kind !== "varDecl" ||
        phase.init === null ||
        ready.has(phase.localId) ||
        !["f64", "bool", "string", "record", "array"].includes(phase.init.type.kind) ||
        !expr(phase.init)
      )
        return false;
      ready.add(phase.localId);
      if (phase.init.type.kind === "string") {
        const bound = textBound(phase.init);
        if (bound !== undefined) units.set(phase.localId, bound);
        if (phase.init.kind === "recordGet" && ref(phase.init.obj, scalar))
          projections.set(phase.localId, phase.init.field);
        if (phase.init.kind === "varRef") {
          const known = projections.get(phase.init.localId);
          if (known !== undefined) projections.set(phase.localId, known);
        }
      }
      last = phase.localId;
      return true;
    }
    if (!guard.then.slice(growth === undefined ? 1 : 2, -1).every(acceptPhase)) return;
    if (filtering) {
      if (
        (!scalarArray(p.type) && !optionalArray(p.type)) ||
        growth !== undefined ||
        write?.kind !== "if" ||
        write.cond.type.kind !== "bool" ||
        write.else_ !== null ||
        !write.then.length ||
        write.then.length > 34 ||
        !expr(write.cond)
      )
        return;
      const append = write.then.at(-1);
      if (!write.then.slice(0, -1).every(acceptPhase)) return;
      const lastValue = last ?? scalar;
      if (
        append?.kind !== "arraySet" ||
        !ref(append.arr, array) ||
        !ref(append.value, lastValue) ||
        !typeEquals(append.value.type, f.returnType.elem) ||
        append.index.kind !== "arrIntrinsic" ||
        append.index.method !== "length" ||
        append.index.args.length !== 0 ||
        !ref(append.index.receiver, array)
      )
        return;
      return {
        read,
        write: append,
        formal: p.type,
        result: f.returnType,
        maxTextUnits: units.get(lastValue),
        stringField: projections.get(lastValue),
        preservesRecords: lastValue === scalar && p.type.elem.kind === "record",
        calls: 0,
        valid: true,
      };
    }
    if (
      last === undefined ||
      write?.kind !== "arraySet" ||
      !ref(write.arr, array) ||
      !ref(write.index, index) ||
      !ref(write.value, last) ||
      !typeEquals(write.value.type, f.returnType.elem) ||
      reserve === undefined ||
      finish === undefined
    )
      return;
    return {
      read,
      write,
      reserve,
      final: finish,
      growth,
      maxTextUnits: units.get(last),
      stringField: projections.get(last),
      formal: p.type,
      result: f.returnType,
      calls: 0,
      valid: true,
    };
  };
  for (const f of mod.functions) {
    const plan = match(f);
    if (plan) plans.set(f.name, plan);
  }

  const growthGroups = new Map<string, Plan | null>();
  const growthOperations = new Map<IrExpr, IrFunction>();
  for (const p of plans.values()) {
    if (p.growth === undefined) continue;
    growthOperations.set(p.growth.push, p.growth.owner);
    growthGroups.set(p.growth.id, growthGroups.has(p.growth.id) ? null : p);
  }
  // Another lowered array helper may observe the source without
  // escaping or mutating it. Inspect its parameter usage, not its name alone.
  const readers = new Map<string, { type: IrExpr["type"]; arity: number; scalarCursor: boolean }>();
  for (const f of mod.functions) {
    const separate = f.name.startsWith("%arr.forEach.");
    if (
      (!separate && !f.name.startsWith("%arr.loop.") && !f.name.startsWith("%arr.fused.")) ||
      f.async ||
      f.generator ||
      f.tier === "dynamic" ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.params.length !== (separate ? 2 : 1)
    )
      continue;
    const p = f.params[0]!;
    if (!scalarArray(p.type)) continue;
    let used = false;
    function expr(e: IrExpr): boolean {
      if (
        e.kind === "arrIntrinsic" &&
        e.method === "length" &&
        !e.args.length &&
        ref(e.receiver, p.localId)
      ) {
        used = true;
        return true;
      }
      if (
        (e.kind === "arrayGet" || e.kind === "arrayHas" || e.kind === "arrayState") &&
        ref(e.arr, p.localId)
      ) {
        used = true;
        return expr(e.index);
      }
      if (
        (e.kind === "varRef" || e.kind === "assignExpr" || e.kind === "incDec") &&
        e.localId === p.localId
      )
        return false;
      if ((e.kind === "closure" || e.kind === "classRef") && e.captures?.includes(p.localId))
        return false;
      return everyExprChild(e, expr, stmt);
    }
    function stmt(s: IrStmt): boolean {
      if ("localId" in s && s.localId === p.localId) return false;
      if (s.kind === "tryCatch" && s.catchLocalId === p.localId) return false;
      return everyStmtChild(s, expr, stmt);
    }
    if (f.body.every(stmt) && used)
      readers.set(f.name, {
        type: p.type,
        arity: f.params.length,
        scalarCursor:
          f.returnType.kind === "void" ||
          (f.name.startsWith("%arr.fused.") && f.returnType.kind === "f64"),
      });
  }
  if (!plans.size && !readers.size)
    return {
      reads,
      writes,
      skipResizes,
      maps,
      resultLimits,
      exactResults,
      resultTextLimits,
      growthPushes,
      sharedScalarCursorCalls,
    };
  type Fact = {
    type: IrExpr["type"];
    write: number;
    initializer?: { owner: IrFunction; pos: number; value: IrExpr };
    uses: { owner: IrFunction; pos: number }[];
    escapes: boolean;
  };
  const facts = new Map<string, Fact>();
  const calls: { plan: Plan; source: IrExpr; call: IrExpr; straight: boolean }[] = [];
  const scalarCursorCalls: { id: string; call: IrExpr }[] = [];
  for (const g of mod.globals ?? [])
    if (!g.mutable && !g.tdz && g.initFlag === undefined && sourceArray(g.type))
      facts.set(g.id, { type: g.type, write: 0, uses: [], escapes: false });
  function walk(owner: IrFunction, pos: number, top: IrStmt) {
    const lose = (id: string) => {
      const fact = facts.get(id);
      if (fact) fact.escapes = true;
    };
    const expr = (e: IrExpr): boolean => {
      if (e.kind === "closure" || e.kind === "classRef") {
        e.captures?.forEach(lose);
        if (e.kind === "closure") {
          const p = plans.get(e.fnName);
          if (p) p.valid = false;
        }
      }
      const view = viewOf(e);
      if (view?.source.kind === "varRef") {
        const fact = facts.get(view.source.localId);
        if (fact && typeEquals(fact.type, view.source.type)) {
          // A checked slice or an exact noninterfering sort changes no
          // slot-presence or length fact of its source. Extra operands
          // are still walked and cannot secretly escape that binding.
          fact.uses.push({ owner, pos });
          if (e.kind === "call") return e.args.slice(1).every(expr);
          if (e.kind === "arrIntrinsic") return e.args.every(expr);
        }
      }
      // Only the receiver occurrence of this exact append is permitted.
      // The same expression object used elsewhere does not exempt aliases.
      if (e.kind === "arrIntrinsic" && growthOperations.get(e) === owner) return e.args.every(expr);
      if (e.kind === "call") {
        const plan = plans.get(e.callee);
        if (plan !== undefined) {
          if (
            e.args.length !== 1 ||
            !typeEquals(e.type, plan.result) ||
            !typeEquals(e.args[0]!.type, plan.formal)
          ) {
            plan.valid = false;
            return everyExprChild(e, expr, stmt);
          }
          const source = e.args[0]!;
          calls.push({ plan, source, call: e, straight: straightInitializer(top)?.value === e });
          if (source.kind === "varRef") {
            const fact = facts.get(source.localId);
            if (fact !== undefined && typeEquals(source.type, fact.type)) {
              fact.uses.push({ owner, pos });
              return true;
            }
          }
        }
      }
      if (e.kind === "call" && e.args[0]?.kind === "varRef") {
        const def = readers.get(e.callee);
        const id = e.args[0].localId;
        const fact = facts.get(id);
        if (
          def &&
          fact &&
          e.args.length === def.arity &&
          typeEquals(e.args[0].type, def.type) &&
          typeEquals(e.args[0].type, fact.type)
        ) {
          fact.uses.push({ owner, pos });
          if (def.scalarCursor) scalarCursorCalls.push({ id, call: e });
          return e.args.slice(1).every(expr);
        }
      }
      if (e.kind === "call") {
        const modes = observations.get(e.callee);
        const params = callParameters.get(e.callee);
        if (modes?.size && params?.length === e.args.length) {
          return e.args.every((arg, i) => {
            const fact = arg.kind === "varRef" ? facts.get(arg.localId) : undefined;
            if (
              fact &&
              modes.has(i) &&
              typeEquals(arg.type, fact.type) &&
              typeEquals(arg.type, params[i]!.type)
            ) {
              fact.uses.push({ owner, pos });
              return true;
            }
            return expr(arg);
          });
        }
      }
      if (e.kind === "arrayGet" || e.kind === "arrayHas" || e.kind === "arrayState") {
        const fact = e.arr.kind === "varRef" ? facts.get(e.arr.localId) : undefined;
        if (
          fact &&
          typeEquals(fact.type, e.arr.type) &&
          e.arr.type.kind === "array" &&
          e.arr.type.elem.kind !== "array"
        ) {
          fact.uses.push({ owner, pos });
          return expr(e.index);
        }
      }
      if (
        e.kind === "arrIntrinsic" &&
        e.method === "length" &&
        !e.args.length &&
        e.receiver.kind === "varRef"
      ) {
        const fact = facts.get(e.receiver.localId);
        if (fact) {
          fact.uses.push({ owner, pos });
          return true;
        }
      }
      if (e.kind === "varRef" || e.kind === "incDec" || e.kind === "assignExpr") lose(e.localId);
      return everyExprChild(e, expr, stmt);
    };
    const stmt = (s: IrStmt): boolean => {
      if ("localId" in s && facts.has(s.localId)) {
        const fact = facts.get(s.localId)!;
        const init = straightInitializer(top);
        if (s.kind === "assign" && init?.localId === s.localId && init.value === s.value) {
          fact.write++;
          fact.initializer = { owner, pos, value: s.value };
        } else lose(s.localId);
      }
      if (s.kind === "tryCatch" && s.catchLocalId !== null) lose(s.catchLocalId);
      return everyStmtChild(s, expr, stmt);
    };
    stmt(top);
  }
  for (const f of mod.functions) {
    for (const c of [...(f.captures ?? []), ...(f.classCaptures ?? [])]) {
      const fact = facts.get(c.localId);
      if (fact) fact.escapes = true;
    }
    f.body.forEach((s, i) => walk(f, i, s));
  }
  const closed = new Map<string, number>();
  for (const [id, fact] of facts) {
    const init = fact.initializer;
    if (
      !fact.escapes &&
      fact.write === 1 &&
      init &&
      init.value.kind === "arrayLit" &&
      typeEquals(init.value.type, fact.type) &&
      immutableDense(init.value) &&
      fact.uses.every((use) => use.owner === init.owner && use.pos > init.pos)
    )
      closed.set(id, init.value.elems.length);
  }
  // A closed alias-free slice or toSorted copy can inherit a measured
  // extent from an existing closed value. Never use this for sort's
  // returned receiver, which aliases the original array.
  let grew = true;
  for (let pass = 0; grew && pass < 16; pass++) {
    grew = false;
    for (const [id, fact] of facts) {
      const init = fact.initializer;
      if (closed.has(id) || fact.escapes || fact.write !== 1 || !init ||
          !typeEquals(init.value.type, fact.type) ||
          !fact.uses.every((use) => use.owner === init.owner && use.pos > init.pos)) continue;
      const view = viewOf(init.value);
      if (!view?.fresh) continue;
      const size = lengthLimit(view.source, true, 0, true);
      if (size !== undefined) {
        closed.set(id, view.resultLength(size));
        grew = true;
      }
    }
  }
  for (const { id, call } of scalarCursorCalls)
    if (closed.has(id) && !growthGroups.has(id)) sharedScalarCursorCalls.add(call);
  // Each filter appends at most once per original element; only direct
  // call results are fresh, not a variable holding an arbitrary prior result.
  function lengthLimit(
    e: IrExpr,
    requireValid: boolean,
    depth = 0,
    exact = false,
  ): number | undefined {
    if (depth > 16) return;
    if (e.kind === "arrayLit" && immutableDense(e)) return e.elems.length;
    if (e.kind === "varRef" && !growthGroups.has(e.localId)) return closed.get(e.localId);
    const view = viewOf(e);
    if (view !== undefined) {
      const size = lengthLimit(view.source, requireValid, depth + 1, exact);
      return size === undefined ? undefined : view.resultLength(size);
    }
    if (e.kind !== "call" || e.args.length !== 1) return;
    const p = plans.get(e.callee);
    if (
      p !== undefined &&
      (!requireValid || p.valid) &&
      (!exact || (p.reserve !== undefined && p.growth === undefined)) &&
      typeEquals(e.type, p.result) &&
      typeEquals(e.args[0]!.type, p.formal)
    )
      return lengthLimit(e.args[0]!, requireValid, depth + 1, exact);
  }
  for (const { plan, source, straight, call } of calls) {
    plan.calls++;
    if (plan.growth === undefined) {
      if ((owned?.get(call) ?? lengthLimit(source, false)) === undefined) plan.valid = false;
      continue;
    }
    const id = plan.growth.id;
    const n = closed.get(id);
    // The one straight invocation starts at n. It can append at most n
    // times, because it tests its cached length and never reruns a step.
    if (
      !straight ||
      source.kind !== "varRef" ||
      source.localId !== id ||
      growthGroups.get(id) !== plan ||
      n === undefined ||
      n > 500_000
    )
      plan.valid = false;
  }
  // Phi-insensitive field-write envelope: names can be shared by
  // differently typed views of the same object, so meet all writes to
  // the named property, not only writes under a particular shape id.
  const fieldUpper = new Map<string, number>(),
    unknownField = new Set<string>();
  let unknownPropertyWrite = false;
  function fieldEffects(e: IrExpr): boolean {
    if (e.kind === "dynFrom" && (e.value.type.kind === "record" || e.value.type.kind === "array"))
      unknownPropertyWrite = true;
    return everyExprChild(e, fieldEffects, fieldStmt);
  }
  function fieldStmt(s: IrStmt): boolean {
    if (s.kind === "recordSet") {
      const width = s.value.type.kind === "string" ? boundedTextUnits(s.value) : undefined;
      if (width === undefined) unknownField.add(s.field);
      else fieldUpper.set(s.field, Math.max(fieldUpper.get(s.field) ?? 0, width));
    }
    return everyStmtChild(s, fieldEffects, fieldStmt);
  }
  if ([...plans.values()].some((x) => x.stringField !== undefined))
    for (const f of mod.functions) f.body.every(fieldStmt);
  function boundPropertyOfEveryItem(e: IrExpr, field: string, depth = 0): number | undefined {
    if (depth > 12 || unknownPropertyWrite || unknownField.has(field)) return;
    if (e.kind === "varRef") {
      if (!closed.has(e.localId) || growthGroups.has(e.localId)) return;
      const init = facts.get(e.localId)?.initializer;
      if (!init) return;
      return boundPropertyOfEveryItem(init.value, field, depth + 1);
    }
    if (e.kind === "call" && e.args.length === 1) {
      const step = plans.get(e.callee);
      // A filter shape returns its original loaded objects, never a
      // freshly computed object or an unproven cast.
      if (
        step?.valid &&
        step.reserve === undefined &&
        step.growth === undefined &&
        step.preservesRecords &&
        step.read.kind === "arrayGet" &&
        step.write.kind === "arraySet" &&
        typeEquals(step.read.type, step.write.value.type) &&
        step.read.type.kind === "record"
      )
        return boundPropertyOfEveryItem(e.args[0]!, field, depth + 1);
      return;
    }
    if (e.kind !== "arrayLit" || !immutableDense(e)) return;
    let upper = fieldUpper.get(field) ?? 0;
    for (const value of e.elems) {
      if (value.kind !== "recordLit") return;
      const member = value.fields.find((x) => x.name === field);
      const width =
        member && member.value.type.kind === "string" ? boundedTextUnits(member.value) : undefined;
      if (width === undefined) return;
      upper = Math.max(upper, width);
    }
    return upper;
  }
  for (const { plan, source, call } of calls) {
    if (!plan.valid || (plan.growth !== undefined && plan.calls !== 1)) continue;
    const limit =
      plan.growth === undefined
        ? (owned?.get(call) ?? lengthLimit(source, true))
        : closed.get(plan.growth.id);
    if (limit !== undefined) {
      resultLimits.set(call, limit);
      if (plan.reserve !== undefined && plan.growth === undefined) {
        const exact = owned?.get(call) ?? lengthLimit(source, true, 0, true);
        if (exact !== undefined) exactResults.set(call, exact);
      }
      const width =
        plan.maxTextUnits ??
        (plan.stringField === undefined
          ? undefined
          : boundPropertyOfEveryItem(source, plan.stringField));
      if (width !== undefined) resultTextLimits.set(call, width);
    }
  }
  for (const [name, p] of plans)
    if (p.valid && p.calls > 0 && (p.growth === undefined || p.calls === 1)) {
      if (p.growth !== undefined) growthPushes.add(p.growth.push);
      else if (p.reserve !== undefined) maps.add(name);
      reads.add(p.read);
      writes.add(p.write);
      if (p.reserve !== undefined) skipResizes.add(p.reserve);
      if (p.final !== undefined) skipResizes.add(p.final);
    }
  return {
    reads,
    writes,
    skipResizes,
    maps,
    resultLimits,
    exactResults,
    resultTextLimits,
    growthPushes,
    sharedScalarCursorCalls,
  };
}
