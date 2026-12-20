import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";

export type NativeSort = { elem: IrType; arity: number; copy: boolean };
type Shape = Record<string, unknown>;

const ref = (localId: string) => ({ kind: "varRef", localId });
const num = (value: number) => ({ kind: "numLit", value });
const lit = (value: boolean) => ({ kind: "boolLit", value });
const bin = (op: string, left: Shape, right: Shape) => ({ kind: "bin", op, left, right });
const declare = (localId: string, init: Shape) => ({ kind: "varDecl", localId, init });
const set = (localId: string, value: Shape) => ({ kind: "assign", localId, value });
const ret = (value: Shape) => ({ kind: "return", value });
const block = (body: Shape[]) => ({ kind: "block", body });
const branch = (cond: Shape, then: Shape[], else_: Shape[] | null = null) => ({
  kind: "if",
  cond,
  then,
  else_,
});
const intr = (method: string, receiver: Shape, args: Shape[] = []) => ({
  kind: "arrIntrinsic",
  method,
  receiver,
  args,
});
const plus = (a: Shape, b: Shape) => bin("+", a, b);
const less = (a: Shape, b: Shape) => bin("<", a, b);
const eq = (a: Shape, b: Shape) => bin("===", a, b);
const at = (arr: Shape, index: Shape) => ({ kind: "arrayGet", arr, index });
const put = (arr: Shape, index: Shape, value: Shape) => ({ kind: "arraySet", arr, index, value });
const step = (v: string) => set(v, plus(ref(v), num(1)));
const loop = (start: Shape, end: Shape, body: Shape[]) => ({
  kind: "for",
  init: declare("i", start),
  cond: less(ref("i"), end),
  update: step("i"),
  body,
});
const a = ref("a"),
  cb = ref("callback"),
  src = ref("src"),
  i = ref("i");
const count = ref("count"),
  undef = ref("undef"),
  undefUnion = ref("undefUnion"),
  n = ref("n");

/** Exact ordinary Array.sort snapshot/writeback template of the pinned v17
 * frontend. Only the unobservable local names and metadata are normalized.
 * Optional comparison-key hints do not change callback semantics. */
function body(hint: [number] | [number, "key"] | [], copy: boolean) {
  const hints = hint.map((v) => (typeof v === "number" ? num(v) : ref(v)));
  const state = ref("state");
  const undefinedStart = plus(count, undefUnion);
  const holesStart = plus(undefinedStart, undef);
  const result = copy ? src : a;
  const dense = branch(intr("sortDense", result, [cb, lit(copy), ...hints]), [ret(result)]);
  return [
    ...(!copy ? [dense] : []),
    declare("n", intr("length", a)),
    declare("src", intr("slice", a)),
    ...(copy ? [dense] : []),
    declare("count", num(0)),
    declare("undef", num(0)),
    declare("undefUnion", num(0)),
    loop(num(0), n, [
      declare("state", { kind: "arrayState", arr: src, index: i }),
      branch(
        eq(state, num(1)),
        [block([branch(less(count, i), [put(src, count, at(src, i))]), step("count")])],
        [branch(eq(state, num(2)), [step("undef")])],
      ),
    ]),
    { kind: "exprStmt", expr: intr("sortValues", src, [count, cb, ...hints]) },
    ...(!copy ? [loop(num(0), count, [put(a, i, at(src, i))])] : []),
    loop(undefinedStart, copy ? n : holesStart, [
      { kind: "arraySetUndefined", arr: result, index: i },
    ]),
    ...(!copy ? [loop(holesStart, n, [{ kind: "arrayDelete", arr: a, index: i }])] : []),
    ret(result),
  ];
}

export function canonicalArrayHelper(
  body: readonly unknown[],
  params: readonly string[],
  preserveTypes = false,
): string {
  const bindings = new Map(params.map((id, i) => [id, i]));
  function rename(v: string) {
    let id = bindings.get(v);
    if (id === undefined) {
      id = bindings.size;
      bindings.set(v, id);
    }
    return id;
  }
  function walk(v: unknown): unknown {
    if (Array.isArray(v)) return v.map(walk);
    if (typeof v !== "object" || v === null) return v;
    const o = v as Shape;
    return Object.fromEntries(
      Object.keys(o)
        .sort()
        .filter((k) => (preserveTypes || k !== "type") && k !== "loc")
        .map((k) => [k, k === "localId" && typeof o[k] === "string" ? rename(o[k]) : walk(o[k])]),
    );
  }
  return JSON.stringify(walk(body));
}

function matchHelper(fn: IrFunction): NativeSort | undefined {
  const copy = fn.name.startsWith("%arr.toSorted.");
  if (
    (!copy && !fn.name.startsWith("%arr.sort.")) ||
    fn.tier ||
    fn.jsEntry ||
    fn.async ||
    fn.generator ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.locals.some((local) => local.boxed || local.tdz) ||
    (fn.params.length !== 2 && fn.params.length !== 3) ||
    fn.body.length !== (copy ? 10 : 12)
  )
    return;
  const [a, cmp, key] = fn.params;
  const elem = a?.type.kind === "array" && !a.type.optionalElements ? a.type.elem : undefined;
  const type = cmp?.type;
  if (
    !elem ||
    !a ||
    !type ||
    !["f64", "bool", "string", "record", "array"].includes(elem.kind) ||
    !typeEquals(a.type, fn.returnType) ||
    type.kind !== "func" ||
    type.ret.kind !== "f64" ||
    type.rest ||
    type.restAbi ||
    type.argumentsAll ||
    type.argumentsPresence ||
    type.params.length > 2 ||
    type.params.some((p) => !typeEquals(p, elem))
  )
    return;
  if (
    key &&
    (key.type.kind !== "func" ||
      key.type.ret.kind !== "f64" ||
      key.type.params.length !== 1 ||
      !typeEquals(key.type.params[0]!, elem))
  )
    return;
  const first = fn.body[copy ? 2 : 0];
  if (
    first?.kind !== "if" ||
    first.cond.kind !== "arrIntrinsic" ||
    first.cond.method !== "sortDense"
  )
    return;
  const hint = first.cond.args[2];
  const expected = key ? ["a", "callback", "key"] : ["a", "callback"];
  const order =
    hint?.kind === "numLit" && (hint.value === 1 || hint.value === -1) ? hint.value : undefined;
  if ((hint && order === undefined) || (key && order === undefined)) return;
  const shape = body(order === undefined ? [] : key ? [order, "key"] : [order], copy);
  if (
    canonicalArrayHelper(
      fn.body,
      fn.params.map((p) => p.localId),
    ) !== canonicalArrayHelper(shape, expected)
  )
    return;
  return { elem, arity: type.params.length, copy };
}

export function nativeArraySorts(mod: IrModule): ReadonlyMap<string, NativeSort> {
  const result = new Map<string, NativeSort>();
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  for (const fn of mod.functions) {
    const plan = matchHelper(fn);
    if (plan) result.set(fn.name, plan);
  }
  return result;
}

/** Seed the same checked exception analysis as other Go array operations. */
export function sortMayThrowMarker(fn: IrFunction): IrExpr {
  const loc = fn.loc;
  return {
    kind: "libCall",
    fn: "error.nodeThrow",
    args: [
      { kind: "numLit", value: 1, type: { kind: "f64" }, loc },
      { kind: "strLit", value: "", type: { kind: "string" }, loc },
      {
        kind: "strLit",
        value: fn.name.startsWith("%arr.toSorted.")
          ? "Cannot read properties of undefined (reading 'toSorted')"
          : "Cannot read properties of undefined (reading 'sort')",
        type: { kind: "string" },
        loc,
      },
    ],
    type: fn.returnType,
    loc,
  };
}

/** Only comparators which cannot mutate or leak the receiver supply an
 * in-place density preservation proof. Ordinary comparator emission is
 * broader and still keeps JS callback effects and exceptions. */
export function densityPreservingSorts(
  mod: IrModule,
  plans: ReadonlyMap<string, NativeSort>,
): (e: IrExpr) => boolean {
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  const cache = new WeakMap<IrExpr, boolean>();
  function comparatorPure(c: IrExpr | undefined): boolean {
    if (c?.kind !== "closure" || c.adapts || c.captures.length) return false;
    const f = functions.get(c.fnName);
    const statement = f?.body[0];
    if (
      !f ||
      f.body.length !== 1 ||
      statement?.kind !== "return" ||
      !statement.value ||
      f.async ||
      f.generator ||
      f.captures?.length
    )
      return false;
    const params = new Set(f.params.map((param) => param.localId));
    function value(e: IrExpr): boolean {
      switch (e.kind) {
        case "numLit":
        case "boolLit":
        case "strLit":
          return true;
        case "varRef":
          return params.has(e.localId);
        case "recordGet":
          return e.obj.kind === "varRef" && params.has(e.obj.localId);
        case "bin":
          return value(e.left) && value(e.right);
        case "strCmp":
        case "strEq":
          return value(e.left) && value(e.right);
        case "ternary":
          return value(e.cond) && value(e.then) && value(e.else_);
        case "libCall":
          return (
            ["str.localeCompare", "math.floor", "math.trunc"].includes(e.fn) && e.args.every(value)
          );
      }
      return false;
    }
    return value(statement.value);
  }
  return (e) => {
    let answer = cache.get(e);
    if (answer === undefined) {
      answer =
        e.kind === "call" &&
        plans.has(e.callee) &&
        comparatorPure(e.args[1]) &&
        (e.args[2] === undefined ||
          (e.args[2].kind === "closure" && e.args[2].captures.length === 0 && !e.args[2].adapts));
      cache.set(e, answer);
    }
    return answer;
  };
}
