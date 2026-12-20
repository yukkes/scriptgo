import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrStmt,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { canonicalArrayHelper } from "./native-array-sort.js";
import { staticNodeThrow } from "./value-completion.js";

type ArrayType = Extract<IrType, { kind: "array" }>;
type Callback = Extract<IrType, { kind: "func" }>;
type Union = Extract<IrType, { kind: "union" }>;
type Tags = { payload: number; missing: number; type: Union };
type Shape = { kind: string; [name: string]: unknown };
const F64 = { kind: "f64" } as const;
const BOOL = { kind: "bool" } as const;
const UNDEFINED = { kind: "undefinedT" } as const;
const arms = (yes: Shape | Shape[], no: Shape | Shape[] | null) => ({
  // oxlint-disable-next-line unicorn/no-thenable -- pinned IR key with noncallable data
  then: yes,
  else_: no,
});

const ref = (localId: string, type: IrType) => ({ kind: "varRef", localId, type });
const num = (value: number) => ({ kind: "numLit", value, type: F64 });
const bin = (op: string, left: Shape, right: Shape, type: IrType) => ({
  kind: "bin",
  op,
  left,
  right,
  type,
});
const bind = (localId: string, init: Shape) => ({ kind: "varDecl", localId, init });
const wrap = (tags: Tags, tag: number, value: Shape) => ({
  kind: "unionWrap",
  unionId: tags.type.unionId,
  tag,
  value,
  type: tags.type,
});
const optional = (
  arms: ReadonlyMap<string, readonly IrType[]>,
  type: IrType,
  elem: IrType,
): Tags | undefined => {
  if (type.kind !== "union") return undefined;
  const options = arms.get(type.unionId);
  if (options?.length !== 2) return undefined;
  const payload = options.findIndex((t) => typeEquals(t, elem));
  const missing = options.findIndex((t) => t.kind === "undefinedT");
  if (payload < 0 || missing < 0 || missing === payload) return undefined;
  return { payload, missing, type };
};
const plain = (t: IrType): t is ArrayType =>
  t.kind === "array" &&
  !t.optionalElements &&
  ["f64", "bool", "string", "record", "array", "union"].includes(t.elem.kind);
const callbackType = (t: IrType, input: ArrayType): t is Callback =>
  t.kind === "func" &&
  !t.rest &&
  !t.restAbi &&
  !t.argumentsAll &&
  !t.argumentsPresence &&
  t.params.length > 0 &&
  t.params.length <= 3 &&
  (t.params.length < 2 || typeEquals(t.params[1]!, F64)) &&
  (t.params.length < 3 || typeEquals(t.params[2]!, input)) &&
  !["dyn", "caught", "void"].includes(t.ret.kind);

/** Exact ordinary map helper in pinned Typed IR. Its fresh output is never
 * a callback operand. Live Has gates one store at the original cursor;
 * for 0 <= i < snapshotLength the cursor is canonical and the final
 * length restores trailing holes, even if a callback shrinks the input. */
function mapBody(
  input: ArrayType,
  output: ArrayType,
  fn: Callback,
  fast: Callback | undefined,
  inTags: Tags | undefined,
  outTags: Tags | undefined,
  knownDeadThrow: IrExpr | undefined,
) {
  const a = ref("input", input);
  const i = ref("cursor", F64);
  const n = ref("savedLength", F64);
  const out = ref("output", output);
  const mapped = ref("mapped", fn.ret);
  const read = { kind: "arrayGet", arr: a, index: i, type: input.elem };
  const isPayload = bin("===", { kind: "arrayState", arr: a, index: i, type: F64 }, num(1), BOOL);
  const missing =
    inTags && wrap(inTags, inTags.missing, { kind: "unitLit", unit: "undefined", type: UNDEFINED });
  const choose = (yes: Shape, no: Shape, type: IrType) => ({
    kind: "ternary",
    cond: isPayload,
    ...arms(yes, no),
    type,
  });
  const apply = (id: string, sig: Callback, value: Shape) => ({
    kind: "callValue",
    callee: ref(id, sig),
    args: [value, i, a].slice(0, sig.params.length),
    type: sig.ret,
  });
  const value =
    fast && missing
      ? choose(apply("fast", fast, read), apply("callback", fn, missing), fn.ret)
      : apply(
          "callback",
          fn,
          inTags && missing
            ? choose(wrap(inTags, inTags.payload, read), missing, inTags.type)
            : read,
        );
  const write = (v: Shape) => ({ kind: "arraySet", arr: out, index: i, value: v });
  const tag = (tags: Tags, index: number) => ({
    kind: "unionIsTag",
    unionId: tags.type.unionId,
    tag: index,
    negated: false,
    value: mapped,
    type: BOOL,
  });
  const kept = outTags && {
    kind: "unionNarrow",
    unionId: outTags.type.unionId,
    tag: outTags.payload,
    value: mapped,
    type: output.elem,
  };
  const store =
    outTags && kept
      ? {
          kind: "if",
          cond: tag(outTags, outTags.missing),
          ...arms(
            [{ kind: "arraySetUndefined", arr: out, index: i }],
            [
              write(
                knownDeadThrow
                  ? {
                      kind: "ternary",
                      cond: tag(outTags, outTags.payload),
                      ...arms(kept, knownDeadThrow),
                      type: output.elem,
                    }
                  : kept,
              ),
            ],
          ),
        }
      : write(mapped);
  const resize = { kind: "arraySetLength", arr: out, length: n };
  return [
    bind("savedLength", {
      kind: "arrIntrinsic",
      method: "length",
      receiver: a,
      args: [],
      type: F64,
    }),
    bind("output", { kind: "arrayLit", elems: [], type: output }),
    { ...resize, reserve: true },
    {
      kind: "for",
      init: bind("cursor", num(0)),
      cond: bin("<", i, n, BOOL),
      update: { kind: "assign", localId: "cursor", value: bin("+", i, num(1), F64) },
      body: [
        {
          kind: "if",
          cond: { kind: "arrayHas", arr: a, index: i, type: BOOL },
          ...arms([bind("mapped", value), store], null),
        },
      ],
    },
    resize,
    { kind: "return", value: out },
  ];
}

function matchMap(
  f: IrFunction,
  arms: ReadonlyMap<string, readonly IrType[]>,
  noOwnUndefined: (t: IrType) => boolean,
) {
  if (
    !/^%arr\.map\.[a-f0-9]+$/.test(f.name) ||
    f.async ||
    f.generator ||
    f.tier ||
    f.jsEntry ||
    f.boxesSource ||
    f.ownsPrototype ||
    f.captures?.length ||
    f.classCaptures?.length ||
    ![2, 3].includes(f.params.length) ||
    f.locals.some((l) => l.boxed || l.tdz) ||
    f.body.length !== 6
  )
    return;
  const [input, cb, split] = f.params;
  const source = input!.type,
    callback = cb!.type,
    output = f.returnType;
  if (!plain(source) || !plain(output) || !callbackType(callback, source)) return;
  const inTags = optional(arms, callback.params[0]!, source.elem);
  const raw = typeEquals(callback.params[0]!, source.elem) && noOwnUndefined(source);
  const outTags = optional(arms, callback.ret, output.elem);
  if ((!inTags && !raw) || (!outTags && !typeEquals(callback.ret, output.elem))) return;
  const fast = split?.type;
  if (
    fast &&
    (!inTags ||
      !callbackType(fast, source) ||
      fast.params.length !== callback.params.length ||
      !typeEquals(fast.params[0]!, source.elem) ||
      !typeEquals(fast.ret, callback.ret))
  )
    return;
  const [snapshot, result, _, loop, finish] = f.body;
  const branch = loop?.kind === "for" ? loop.body[0] : undefined;
  const save = branch?.kind === "if" ? branch.then[0] : undefined;
  if (
    snapshot?.kind !== "varDecl" ||
    result?.kind !== "varDecl" ||
    loop?.kind !== "for" ||
    loop.init?.kind !== "varDecl" ||
    save?.kind !== "varDecl" ||
    !save.init ||
    finish?.kind !== "arraySetLength"
  )
    return;
  const declared = new Map(f.locals.map((l) => [l.id, l.type]));
  const bindings = [
    ...f.params.map((p) => [p.localId, p.type] as const),
    [snapshot.localId, F64],
    [result.localId, output],
    [loop.init.localId, F64],
    [save.localId, callback.ret],
  ] as const;
  if (
    declared.size !== f.locals.length ||
    new Set(bindings.map(([id]) => id)).size !== bindings.length ||
    bindings.some(([id, type]) => !declared.has(id) || !typeEquals(declared.get(id)!, type))
  )
    return;
  const writes = branch?.kind === "if" ? branch.then[1] : undefined;
  const payload = writes?.kind === "if" ? writes.else_?.[0] : undefined;
  const retag =
    payload?.kind === "arraySet" && payload.value.kind === "ternary" ? payload.value : undefined;
  const dead = retag?.else_;
  if (dead && (staticNodeThrow(dead)?.name !== "TypeError" || !typeEquals(dead.type, output.elem)))
    return;
  if (
    canonicalArrayHelper(
      f.body,
      f.params.map((p) => p.localId),
      true,
    ) !==
    canonicalArrayHelper(
      mapBody(source, output, callback, fast, inTags, outTags, dead),
      ["input", "callback", ...(fast ? ["fast"] : [])],
      true,
    )
  )
    return;
  return { finish, branch: branch!, value: save.init, retag };
}

export function proveFreshArrayMaps(
  mod: IrModule,
  noOwnUndefined: (t: IrType) => boolean = () => false,
) {
  const writes = new Set<IrStmt>(),
    finishes = new Set<IrStmt>(),
    reads = new Set<IrExpr>(),
    helpers = new Set<string>(),
    projected = new Map<IrExpr, IrExpr>();
  if (
    mod.prototypeOverrideArrayKinds?.length ||
    mod.foreignElementKeys?.length ||
    mod.workers ||
    mod.workerThreads
  )
    return { writes, finishes, reads, helpers, projected };
  const arms = new Map(
    (mod.unions ?? []).filter((u) => !u.discriminant).map((u) => [u.id, u.arms]),
  );
  const plans = mod.functions.flatMap((f) => {
    const plan = matchMap(f, arms, noOwnUndefined);
    return plan ? [{ f, plan }] : [];
  });
  if (!plans.length) return { writes, finishes, reads, helpers, projected };
  const counts = new Map<IrExpr | IrStmt, number>();
  const count = (node: IrExpr | IrStmt) => counts.set(node, (counts.get(node) ?? 0) + 1);
  const exp = (e: IrExpr): boolean => {
    if (e.kind === "arrayGet" || e.kind === "ternary") count(e);
    return everyExprChild(e, exp, st);
  };
  const st = (s: IrStmt): boolean => {
    if (s.kind === "arraySet" || s.kind === "arraySetUndefined" || s.kind === "arraySetLength")
      count(s);
    return everyStmtChild(s, exp, st);
  };
  for (const f of mod.functions) f.body.every(st);
  for (const { f, plan } of plans) {
    const area = plan.branch;
    if (area.kind !== "if") continue;
    const store = area.then[1];
    const sites =
      store?.kind === "if" ? [...store.then, ...(store.else_ ?? [])] : store ? [store] : [];
    const loads: IrExpr[] = [];
    const collect = (e: IrExpr): boolean => {
      if (e.kind === "arrayGet") loads.push(e);
      return everyExprChild(e, collect, () => false);
    };
    collect(plan.value);
    if (
      !sites.length ||
      loads.length !== 1 ||
      [...sites, plan.finish, ...loads, ...(plan.retag ? [plan.retag] : [])].some(
        (x) => counts.get(x) !== 1,
      )
    )
      continue;
    sites.forEach((s) => writes.add(s));
    loads.forEach((e) => reads.add(e));
    // A proved two-arm union can reach the payload store only after
    // rejecting undefined. The payload tag is then exhaustive and the
    // generated defensive throw must not affect the exception graph.
    if (plan.retag) projected.set(plan.retag, plan.retag.then);
    finishes.add(plan.finish);
    helpers.add(f.name);
  }
  return { writes, finishes, reads, helpers, projected };
}
