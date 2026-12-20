import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { staticNodeThrow } from "./value-completion.js";

type Call = Extract<IrExpr, { kind: "call" }>;
type Fn = Extract<IrType, { kind: "func" }>;
type Adapter = {
  constructor: string;
  implementation: string;
  input: Fn;
  view: Fn;
  missing: string;
};
type Site = {
  expression: Call;
  array: IrExpr;
  callback: IrExpr;
  targets: readonly string[];
  adapter: Adapter;
};
const unary = (t: IrType): t is Fn =>
  t.kind === "func" &&
  t.params.length === 1 &&
  !t.rest &&
  !t.restAbi &&
  !t.argumentsAll &&
  !t.argumentsPresence &&
  !["dyn", "void", "caught"].includes(t.ret.kind);
const localRef = (e: IrExpr | undefined | null, id: string, type: IrType): boolean =>
  e?.kind === "varRef" && e.localId === id && typeEquals(e.type, type);
const plain = (f: IrFunction) =>
  !f.async &&
  !f.generator &&
  !f.jsEntry &&
  !f.boxesSource &&
  !f.classCaptures?.length &&
  !f.speculativeDispatch;

function exactAdapter(
  f: IrFunction,
  functions: ReadonlyMap<string, IrFunction>,
  arms: ReadonlyMap<string, readonly IrType[]>,
): Adapter | undefined {
  if (
    !/^%fn\.adapt\.[a-f0-9]+$/.test(f.name) ||
    !plain(f) ||
    f.tier ||
    f.ownsPrototype ||
    f.captures?.length ||
    f.body.length !== 1 ||
    f.params.length !== 1
  )
    return;
  const original = f.params[0]!;
  const sig = original.type;
  const view = f.returnType;
  const ret = f.body[0];
  const adapter = ret?.kind === "return" && !ret.awaited ? ret.value : undefined;
  if (
    !unary(sig) ||
    !unary(view) ||
    !typeEquals(sig.ret, view.ret) ||
    !["record", "f64", "string", "bool"].includes(sig.params[0]!.kind) ||
    adapter?.kind !== "closure" ||
    !adapter.adapts ||
    adapter.fnName !== f.name + ".impl" ||
    adapter.captures.length !== 1 ||
    adapter.captures[0] !== original.localId ||
    !typeEquals(adapter.type, view)
  )
    return;
  const lifted = functions.get(adapter.fnName);
  const supplied = view.params[0]!;
  if (
    !lifted ||
    !plain(lifted) ||
    lifted.ownsPrototype ||
    lifted.params.length !== 1 ||
    lifted.captures?.length !== 1 ||
    lifted.body.length !== 1 ||
    !typeEquals(lifted.returnType, view.ret) ||
    !typeEquals(lifted.params[0]!.type, supplied) ||
    !typeEquals(lifted.captures[0]!.type, sig) ||
    supplied.kind !== "union"
  )
    return;
  const union = arms.get(supplied.unionId);
  if (union?.length !== 2) return;
  const live = union.findIndex((t) => typeEquals(t, sig.params[0]!));
  if (live < 0 || union[1 - live]?.kind !== "undefinedT") return;
  const call =
    lifted.body[0]?.kind === "return" && !lifted.body[0].awaited ? lifted.body[0].value : undefined;
  if (
    call?.kind !== "callValue" ||
    call.untyped ||
    call.args.length !== 1 ||
    !localRef(call.callee, lifted.captures[0]!.localId, sig) ||
    !typeEquals(call.type, sig.ret) ||
    call.receiver?.kind !== "libCall" ||
    call.receiver.fn !== "dyn.this" ||
    call.receiver.args.length !== 0 ||
    call.receiver.type.kind !== "dyn"
  )
    return;
  const arg = call.args[0];
  const id = lifted.params[0]!.localId;
  if (
    arg?.kind !== "ternary" ||
    !typeEquals(arg.type, sig.params[0]!) ||
    arg.cond.kind !== "unionIsTag" ||
    arg.cond.negated ||
    arg.cond.type.kind !== "bool" ||
    arg.cond.unionId !== supplied.unionId ||
    arg.cond.tag !== live ||
    !localRef(arg.cond.value, id, supplied) ||
    arg.then.kind !== "unionNarrow" ||
    arg.then.unionId !== supplied.unionId ||
    arg.then.tag !== live ||
    !typeEquals(arg.then.type, sig.params[0]!) ||
    !localRef(arg.then.value, id, supplied) ||
    !typeEquals(arg.else_.type, sig.params[0]!)
  )
    return;
  const error = staticNodeThrow(arg.else_);
  if (error?.name !== "TypeError") return;
  return {
    constructor: f.name,
    implementation: lifted.name,
    input: sig,
    view,
    missing: error.message,
  };
}

/** Recognize one use of the captured ordinary function, not a general Go
 * representation of an identity-preserving JavaScript adapter. The only
 * consumer is a verified Array.map callback slot. The original closure's
 * arguments, side effects and projection failure are still observable. */
export function proveMapFunctionAdapters(mod: IrModule, freshMapHelpers: ReadonlySet<string>) {
  const sites = new Map<IrExpr, Site>();
  const skipped = new Set<string>();
  if (
    !freshMapHelpers.size ||
    mod.workers ||
    mod.workerThreads ||
    mod.prototypeOverrideArrayKinds?.length ||
    mod.foreignElementKeys?.length
  )
    return { sites, skipped };
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  if (functions.size !== mod.functions.length) return { sites, skipped };
  const unions = new Map(
    (mod.unions ?? []).filter((u) => !u.discriminant).map((u) => [u.id, u.arms]),
  );
  const adapters = new Map<string, Adapter>();
  for (const f of mod.functions) {
    const found = exactAdapter(f, functions, unions);
    if (found) adapters.set(f.name, found);
  }
  if (!adapters.size) return { sites, skipped };
  const incoming = new Map<string, Call[]>();
  const mapUses: Array<{ owner: IrFunction; map: Call }> = [];
  const uses = new Map<Call, number>();
  let owner: IrFunction;
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "call") {
      const calls = incoming.get(e.callee) ?? [];
      calls.push(e);
      incoming.set(e.callee, calls);
      if (freshMapHelpers.has(e.callee)) {
        mapUses.push({ owner, map: e });
        uses.set(e, (uses.get(e) ?? 0) + 1);
      }
    }
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => everyStmtChild(s, expr, stmt);
  for (const f of mod.functions) {
    owner = f;
    f.body.every(stmt);
  }

  const tokens = new Map<string, number>();
  const observed = new Set<string>(mapUses.map((use) => use.owner.name));
  for (const adapter of adapters.values()) {
    observed.add(adapter.constructor);
    observed.add(adapter.implementation);
  }
  // Include metadata and any non-call mention, not only executable IR.
  const tally = (v: unknown): void => {
    if (typeof v === "string") {
      if (observed.has(v)) tokens.set(v, (tokens.get(v) ?? 0) + 1);
    } else if (v && typeof v === "object") for (const child of Object.values(v)) tally(child);
  };
  tally(mod);

  const ordinaryTarget = (e: IrExpr | undefined, sig: Fn): string | undefined => {
    if (e?.kind !== "closure" || e.adapts || !typeEquals(e.type, sig)) return;
    const fn = functions.get(e.fnName);
    if (
      !fn ||
      !plain(fn) ||
      fn.tier ||
      fn.params.length !== 1 ||
      !typeEquals(fn.params[0]!.type, sig.params[0]!) ||
      !typeEquals(fn.returnType, sig.ret) ||
      (fn.captures?.length ?? 0) !== e.captures.length
    )
      return;
    // In typed Go a call receiver is erased only because this exact
    // target cannot observe that receiver. A captured lexical variable
    // is not the dynamic this passed by the synthetic adapter.
    const unobservedThis = (value: IrExpr): boolean =>
      value.kind !== "dynCall" &&
      !(value.kind === "callValue" && value.receiver !== undefined) &&
      !(value.kind === "libCall" && value.fn === "dyn.this") &&
      everyExprChild(value, unobservedThis, safe);
    const safe = (s: IrStmt): boolean => everyStmtChild(s, unobservedThis, safe);
    if (!fn.body.every(safe)) return;
    return fn.name;
  };
  const staged = new Map<string, Site[]>();
  for (const { owner, map: e } of mapUses) {
    const underlying = functions.get(e.callee)!;
    const [array, bridge] = e.args;
    if (
      uses.get(e) !== 1 ||
      e.args.length !== 2 ||
      underlying.params.length !== 2 ||
      array?.type.kind !== "array" ||
      bridge?.kind !== "call" ||
      bridge.args.length !== 1 ||
      e.type.kind !== "array" ||
      !typeEquals(array.type, underlying.params[0]!.type) ||
      !typeEquals(e.type, underlying.returnType) ||
      !typeEquals(bridge.type, underlying.params[1]!.type)
    )
      continue;
    const adapter = adapters.get(bridge.callee);
    const callback = bridge.args[0]!;
    if (
      !adapter ||
      !typeEquals(bridge.type, adapter.view) ||
      !typeEquals(callback.type, adapter.input) ||
      !typeEquals(array.type.elem, adapter.input.params[0]!) ||
      !typeEquals(e.type.elem, adapter.input.ret)
    )
      continue;
    let targets: string[] = [];
    const direct = ordinaryTarget(callback, adapter.input);
    if (direct) targets = [direct];
    else if (
      callback.kind === "varRef" &&
      owner.name !== mod.entry &&
      plain(owner) &&
      !owner.tier &&
      !owner.captures?.length &&
      owner.body.length === 1 &&
      owner.body[0]?.kind === "return" &&
      !owner.body[0].awaited &&
      owner.body[0].value === e
    ) {
      const index = owner.params.findIndex(
        (p) => p.localId === callback.localId && typeEquals(p.type, adapter.input),
      );
      const source = owner.params.find((p) => localRef(array, p.localId, p.type));
      const other = owner.params[index];
      const stable = (id: string, type: IrType) =>
        owner.locals.some(
          (slot) => slot.id === id && !slot.boxed && !slot.tdz && typeEquals(slot.type, type),
        );
      // Following the original callback through an input parameter is
      // sound only when reading the receiver cannot first rebind it.
      const callers = incoming.get(owner.name) ?? [];
      if (
        !source ||
        !other ||
        source === other ||
        !stable(source.localId, source.type) ||
        !stable(other.localId, other.type) ||
        !callers.length ||
        tokens.get(owner.name) !== callers.length + 1
      )
        continue;
      const found = callers.map((c) =>
        c.args.length === owner.params.length &&
        typeEquals(c.type, owner.returnType) &&
        c.args.every((arg, i) => typeEquals(arg.type, owner.params[i]!.type))
          ? ordinaryTarget(c.args[index], adapter.input)
          : undefined,
      );
      if (found.some((x) => x === undefined)) continue;
      targets = found as string[];
    }
    if (!targets.length) continue;
    const records = staged.get(adapter.constructor) ?? [];
    records.push({ expression: e, array, callback, targets: [...new Set(targets)], adapter });
    staged.set(adapter.constructor, records);
  }
  for (const [name, records] of staged) {
    const adapter = adapters.get(name)!;
    // A reference outside the exact calls above observes the adapter
    // object; that possibility refutes the entire factory specialization.
    if (tokens.get(name) !== records.length + 1 || tokens.get(adapter.implementation) !== 2)
      continue;
    for (const site of records) sites.set(site.expression, site);
    skipped.add(adapter.constructor);
    skipped.add(adapter.implementation);
  }
  return { sites, skipped };
}
