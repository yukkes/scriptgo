import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { optionalPlainReferenceTag } from "./optional-record-proof.js";
import { canonicalArrayHelper, type NativeSort } from "./native-array-sort.js";

export type MapPlan = { input: IrType; output: IrType; arity: number };
const ref = (localId: string) => ({ kind: "varRef", localId });
const num = (value: number) => ({ kind: "numLit", value });
const bind = (localId: string, init: unknown) => ({ kind: "varDecl", localId, init });
const store = (kind: string, reserve?: true) => ({
  kind,
  arr: ref("out"),
  length: ref("n"),
  ...(reserve ? { reserve } : {}),
});
const bin = (op: string, left: unknown, right: unknown) => ({ kind: "bin", op, left, right });
const a = ref("a"),
  index = ref("i");
const slot = { kind: "arrayGet", arr: a, index };
const callbackArgs = [slot, index, a];

function body(arity: number) {
  return [
    bind("n", { kind: "arrIntrinsic", method: "length", receiver: a, args: [] }),
    bind("out", { kind: "arrayLit", elems: [] }),
    store("arraySetLength", true),
    {
      kind: "for",
      init: bind("i", num(0)),
      cond: bin("<", index, ref("n")),
      update: { kind: "assign", localId: "i", value: bin("+", index, num(1)) },
      body: [
        {
          kind: "if",
          cond: { kind: "arrayHas", arr: a, index },
          then: [
            bind("mapped", {
              kind: "callValue",
              callee: ref("f"),
              args: callbackArgs.slice(0, arity),
            }),
            { kind: "arraySet", arr: ref("out"), index, value: ref("mapped") },
          ],
          else_: null,
        },
      ],
    },
    store("arraySetLength"),
    { kind: "return", value: ref("out") },
  ];
}
const ordinary = (t: IrType): t is Extract<IrType, { kind: "array" }> =>
  t.kind === "array" &&
  !t.optionalElements &&
  ["f64", "bool", "string", "array", "record"].includes(t.elem.kind);
function match(fn: IrFunction): MapPlan | undefined {
  if (
    !fn.name.startsWith("%arr.map.") ||
    fn.tier ||
    fn.jsEntry ||
    fn.async ||
    fn.generator ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.locals.some((l) => l.boxed || l.tdz) ||
    fn.params.length !== 2 ||
    fn.body.length !== 6
  )
    return;
  const [source, callback] = fn.params;
  const input = source!.type,
    output = fn.returnType,
    type = callback!.type;
  if (
    !ordinary(input) ||
    !ordinary(output) ||
    type.kind !== "func" ||
    type.rest ||
    type.restAbi ||
    type.argumentsAll ||
    type.argumentsPresence ||
    type.params.length < 1 ||
    type.params.length > 3 ||
    !typeEquals(type.ret, output.elem) ||
    !type.params.every((t, i) => typeEquals(t, [input.elem, { kind: "f64" } as const, input][i]!))
  )
    return;
  if (
    canonicalArrayHelper(
      fn.body,
      fn.params.map((p) => p.localId),
    ) !== canonicalArrayHelper(body(type.params.length), ["a", "f"])
  )
    return;
  return { input, output, arity: type.params.length };
}

/** Pointer-based native arrays preserve the state they receive. With
 * ordinary prototypes, state 2 can only be introduced by a setter or the
 * recognized toSorted/spread paths which materialize holes. Partition by element
 * kind, conservatively meeting all shapes/nested types of that kind.
 * Unknown operations still must be refused by their renderer. */
export function noOwnUndefinedArrays(
  mod: IrModule,
  nativeSorts: ReadonlyMap<string, NativeSort>,
  unreachableUndefined: ReadonlySet<IrStmt> = new Set(),
  spreadElements: readonly IrType[] = [],
): (type: IrType) => boolean {
  const may = new Set<IrType["kind"]>();
  let unknown = false;
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u.arms]));
  function canStoreUndefined(element: IrType) {
    may.add(element.kind);
    if (element.kind !== "union") return;
    const arms = unions.get(element.unionId);
    if (arms === undefined) {
      unknown = true;
      return;
    }
    // These unions are Go aliases for the live record/array pointer,
    // not new value types. The very same Array[T] can cross either
    // view, so a state-2 store in either representation refutes both.
    const alias = optionalPlainReferenceTag(arms);
    if (alias !== undefined) may.add(arms[alias]!.kind);
  }
  for (const elem of spreadElements) canStoreUndefined(elem);
  const expr = (e: IrExpr): boolean => everyExprChild(e, expr, stmt);
  const stmt = (s: IrStmt): boolean => {
    if (s.kind === "arraySetUndefined" && !unreachableUndefined.has(s)) {
      if (s.arr.type.kind === "array") canStoreUndefined(s.arr.type.elem);
      else unknown = true;
    }
    return everyStmtChild(s, expr, stmt);
  };
  if (mod.prototypeOverrideArrayKinds?.length) unknown = true;
  else
    for (const f of mod.functions) {
      const sort = nativeSorts.get(f.name);
      if (sort) {
        if (sort.copy) canStoreUndefined(sort.elem);
      } else f.body.every(stmt);
    }
  return (type) => !unknown && ordinary(type) && !may.has(type.elem.kind);
}

/** Native admission is module-closed and conservative: raw state-1 reads
 * need both a canonical loop index and proof that present undefined cannot
 * reach the input representation. A slice clones slot state; in-place sort
 * writes only existing undefined; toSorted can turn holes into undefined. */
export function nativeArrayMaps(mod: IrModule, hasOnlyHoles: (t: IrType) => boolean) {
  const plans = new Map<string, MapPlan>();
  if (mod.prototypeOverrideArrayKinds?.length || mod.workers || mod.workerThreads) return plans;
  const funcs = new Map(mod.functions.map((f) => [f.name, f]));
  for (const f of mod.functions) {
    const p = match(f);
    if (p) plans.set(f.name, p);
  }
  if (!plans.size) return plans;

  const refuted = new Set<string>(),
    used = new Set<string>();
  const expr = (e: IrExpr): boolean => {
    if (e.kind === "closure" && plans.has(e.fnName)) refuted.add(e.fnName);
    if (e.kind === "call") {
      const p = plans.get(e.callee);
      if (p) {
        const cb = e.args[1];
        const target = cb?.kind === "closure" ? funcs.get(cb.fnName) : undefined;
        const expected = funcs.get(e.callee)!.params[1]!.type;
        const cbType = cb?.type;
        if (
          e.args.length !== 2 ||
          !typeEquals(e.args[0]!.type, p.input) ||
          !typeEquals(e.type, p.output) ||
          cb?.kind !== "closure" ||
          cb.adapts ||
          !typeEquals(cb.type, expected) ||
          !target ||
          target.async ||
          target.generator ||
          target.classCaptures?.length ||
          target.params.length !== p.arity ||
          cb.captures.length !== (target.captures?.length ?? 0) ||
          cbType?.kind !== "func" ||
          !typeEquals(cbType.ret, target.returnType) ||
          !target.params.every((arg, i) => typeEquals(arg.type, cbType.params[i]!))
        )
          refuted.add(e.callee);
        else used.add(e.callee);
      }
    }
    return everyExprChild(e, expr, stmt);
  };
  const stmt = (s: IrStmt): boolean => everyStmtChild(s, expr, stmt);
  for (const f of mod.functions) f.body.every(stmt);
  for (const [name, p] of plans)
    if (!hasOnlyHoles(p.input) || !used.has(name) || refuted.has(name)) plans.delete(name);
  return plans;
}
