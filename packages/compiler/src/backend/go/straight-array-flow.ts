import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { indexedArrayHelper, type IndexedArrayHelper } from "./array-cardinality.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";

type Arr = Extract<IrType, { kind: "array" }>;
type Value = number | boolean | Owner | Arm | undefined;
type Owner = { kind: "owner"; type: Arr; length: number; slots: Map<number, Slot> };
type Slot = { value: Value; undefined?: boolean };
type Arm = { kind: "arm"; union: string; tag: number; value: Value };

const isOwner = (v: Value): v is Owner => typeof v === "object" && v.kind === "owner";
const isArm = (v: Value): v is Arm => typeof v === "object" && v.kind === "arm";
const canonical = (n: Value): n is number =>
  typeof n === "number" && Number.isInteger(n) && n >= 0 && n < 4294967295;
const length = (n: Value): n is number => n === 4294967295 || canonical(n);
const plain = (type: IrType): boolean =>
  ["f64", "bool", "string", "nullT", "undefinedT"].includes(type.kind);
const ref = (e: IrExpr, id: string) => e.kind === "varRef" && e.localId === id;
const typeArray = (t: IrType): t is Arr => t.kind === "array" && !t.optionalElements;

/**
 * Track a straight-line typed array heap. Bindings and nested rows share
 * allocation identity; holes are absent entries and occupied undefined is
 * a separate slot with no typed payload. Unknown calls/control flow discard
 * all possibly reachable facts, including facts for aliases.
 */
export function straightArrayFlow(mod: IrModule) {
  const stores = new Set<IrStmt>();
  const pushes = new Set<IrExpr>();
  const resizes = new Set<IrStmt>();
  const directReads = new Set<IrExpr>();
  const projected = new Map<IrExpr, IrExpr>();
  const branches = new Map<IrStmt, readonly IrStmt[]>();
  const usedNarrow = new Map<string, Set<IrExpr>>();
  const skip = new Set<string>();
  const narrowReads = new Set<IrExpr>();
  const result = { stores, pushes, resizes, directReads, projected, branches, skip, narrowReads };
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const init = onceEnteredInitializer(mod);
  const counts = new Map<IrExpr | IrStmt, number>();
  const helpers = new Map<string, IndexedArrayHelper>();
  const tags = new Map(
    (mod.unions ?? []).filter((x) => !x.discriminant).map((x) => [x.id, x.arms]),
  );
  function countE(x: IrExpr): boolean {
    counts.set(x, (counts.get(x) ?? 0) + 1);
    return everyExprChild(x, countE, countS);
  }
  function countS(x: IrStmt): boolean {
    counts.set(x, (counts.get(x) ?? 0) + 1);
    return everyStmtChild(x, countE, countS);
  }
  for (const f of mod.functions) {
    f.body.every(countS);
    const h = indexedArrayHelper(f, tags);
    if (h) helpers.set(f.name, h);
  }
  const narrowHelpers = new Map<
    string,
    {
      test: Extract<IrExpr, { kind: "unionIsTag" }>;
      result: Extract<IrExpr, { kind: "unionNarrow" }>;
    }
  >();
  for (const f of mod.functions) {
    const p = f.params[0],
      head = f.body[0];
    if (
      !p ||
      p.type.kind !== "union" ||
      f.params.length !== 1 ||
      !f.name.startsWith("%union.narrow.") ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((x) => x.boxed || x.tdz) ||
      head?.kind !== "if" ||
      head.cond.kind !== "unionIsTag" ||
      head.cond.negated ||
      head.cond.unionId !== p.type.unionId ||
      !ref(head.cond.value, p.localId) ||
      head.then.length !== 1
    )
      continue;
    const ret = head.then[0];
    if (
      ret?.kind !== "return" ||
      ret.awaited ||
      ret.value?.kind !== "unionNarrow" ||
      ret.value.unionId !== head.cond.unionId ||
      ret.value.tag !== head.cond.tag ||
      !ref(ret.value.value, p.localId) ||
      !typeEquals(ret.value.type, f.returnType) ||
      !typeEquals(ret.value.value.type, p.type)
    )
      continue;
    narrowHelpers.set(f.name, { test: head.cond, result: ret.value });
  }
  const stableGlobals = (mod.globals ?? []).filter((x) => !x.mutable && !x.tdz && !x.initFlag);
  const maybePrimitive = (t: IrType): boolean =>
    plain(t) || (t.kind === "union" && tags.get(t.unionId)?.every(plain) === true);
  const pureFormatters = new Set<string>();
  for (const f of mod.functions) {
    // A recognized formatting helper observes its own primitive parameter
    // only; do not admit another operation merely based on its name.
    if (
      !f.name.startsWith("%util.fmtv.") ||
      f.params.length !== 1 ||
      f.returnType.kind !== "string" ||
      !maybePrimitive(f.params[0]!.type) ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length
    )
      continue;
    const param = f.params[0]!.localId;
    function e(x: IrExpr): boolean {
      if (x.kind === "varRef") return x.localId === param && maybePrimitive(x.type);
      return (
        ([
          "strLit",
          "boolLit",
          "numLit",
          "unitLit",
          "unionIsTag",
          "unionNarrow",
          "toString",
        ].includes(x.kind) &&
          everyExprChild(x, e, s)) ||
        (x.kind === "libCall" &&
          x.fn === "insp.f64" &&
          x.args.length === 1 &&
          x.args[0]?.type.kind === "f64" &&
          e(x.args[0]))
      );
    }
    function s(x: IrStmt): boolean {
      return (x.kind === "return" || x.kind === "if") && everyStmtChild(x, e, s);
    }
    if (f.body.length > 0 && f.body.every(s)) pureFormatters.add(f.name);
  }
  function observesE(x: IrExpr): boolean {
    if (x.kind === "dynFrom") return maybePrimitive(x.value.type) && observesE(x.value);
    if (x.kind === "arrayLit")
      return (
        x.type.kind === "array" &&
        x.type.elem.kind === "dyn" &&
        !x.spreads?.length &&
        x.elems.every((arg) => arg.kind === "dynFrom" && observesE(arg))
      );
    if (x.kind === "libCall") {
      // Primitive inspector packs contain no objects or conversion hooks.
      return (
        x.args.length === 1 &&
        ((x.fn === "insp.formatSpecifies" && x.args[0]?.type.kind === "string") ||
          (x.fn === "insp.formatPrimitives" && x.args[0]?.kind === "arrayLit")) &&
        observesE(x.args[0]!)
      );
    }
    if (x.kind === "call") return pureFormatters.has(x.callee) && x.args.every(observesE);
    if (x.kind === "intrinsic") return x.name === "console.log" && x.args.every(observesE);
    return (
      ["varRef", "strLit", "numLit", "boolLit", "unitLit", "unionIsTag"].includes(x.kind) &&
      maybePrimitive(x.type) &&
      everyExprChild(x, observesE, observesS)
    );
  }
  function observesS(x: IrStmt): boolean {
    return (x.kind === "exprStmt" || x.kind === "if") && everyStmtChild(x, observesE, observesS);
  }
  for (const f of mod.functions) {
    if (f.async || f.generator || f.tier || f.captures?.length || f.classCaptures?.length) continue;
    const bindings = new Map<string, Value>();
    const stable = new Map(
      [...(f === init ? stableGlobals : []), ...f.locals.filter((x) => !x.tdz && !x.boxed)].map(
        (x) => [x.id, x.type],
      ),
    );
    const known = (e: IrExpr): Value =>
      e.kind === "varRef" && stable.has(e.localId) && typeEquals(e.type, stable.get(e.localId)!)
        ? bindings.get(e.localId)
        : undefined;
    let epoch = 0;
    function forget(): undefined {
      bindings.clear();
      epoch++;
      return undefined;
    }
    function expr(e: IrExpr): Value {
      switch (e.kind) {
        case "numLit":
        case "boolLit":
          return e.value;
        case "varRef":
          return known(e);
        case "strLit":
        case "unitLit":
          return undefined;
        case "arrayLit": {
          if (!typeArray(e.type) || e.spreads?.length) return forget();
          const out: Owner = {
            kind: "owner",
            type: e.type,
            length: e.elems.length,
            slots: new Map(),
          };
          for (const [i, item] of e.elems.entries()) {
            const before = epoch,
              value = expr(item);
            if (before !== epoch || !typeEquals(item.type, out.type.elem)) return forget();
            out.slots.set(i, { value });
          }
          return out;
        }
        case "bin": {
          if (
            ["&&", "||", "??"].includes(e.op) ||
            !maybePrimitive(e.left.type) ||
            !maybePrimitive(e.right.type)
          )
            return forget();
          const l = expr(e.left),
            r = expr(e.right);
          if (typeof l === "number" && typeof r === "number") {
            if (e.op === "+") return l + r;
            if (e.op === "-") return l - r;
            if (e.op === "*") return l * r;
          }
          return undefined;
        }
        case "strConcat":
          expr(e.left);
          expr(e.right);
          return undefined;
        case "unary":
          if (!maybePrimitive(e.operand.type)) return forget();
          expr(e.operand);
          return undefined;
        case "toBool":
        case "toString":
          if (!maybePrimitive(e.operand.type)) return forget();
          expr(e.operand);
          return undefined;
        case "unionWrap":
          return { kind: "arm", union: e.unionId, tag: e.tag, value: expr(e.value) };
        case "unionNarrow": {
          const arm = expr(e.value);
          if (isArm(arm) && arm.union === e.unionId && arm.tag === e.tag) {
            if (counts.get(e) === 1) narrowReads.add(e);
            return arm.value;
          }
          return forget();
        }
        case "unionIsTag": {
          const arm = expr(e.value);
          if (isArm(arm) && arm.union === e.unionId)
            return (arm.tag === e.tag) !== (e.negated === true);
          return undefined;
        }
        case "ternary": {
          if (e.cond.kind !== "unionIsTag" || e.cond.value.kind !== "varRef") return forget();
          const take = expr(e.cond);
          if (typeof take !== "boolean") return forget();
          const chosen = take ? e.then : e.else_;
          if (counts.get(e) === 1 && typeEquals(e.type, chosen.type)) projected.set(e, chosen);
          return expr(chosen);
        }
        case "arrIntrinsic": {
          const arr = expr(e.receiver),
            before = epoch;
          const values = e.args.map(expr);
          if (!isOwner(arr) || before !== epoch || !typeEquals(e.receiver.type, arr.type))
            return forget();
          if (e.method === "length" && e.args.length === 0) return arr.length;
          if (
            e.method === "push" &&
            e.type.kind === "f64" &&
            counts.get(e) === 1 &&
            e.args.every((x) => typeEquals(x.type, arr.type.elem)) &&
            arr.length + values.length <= 4294967295
          ) {
            for (const value of values) arr.slots.set(arr.length++, { value });
            pushes.add(e);
            return arr.length;
          }
          return forget();
        }
        case "call": {
          const narrow = narrowHelpers.get(e.callee);
          if (narrow && e.args.length === 1 && counts.get(e) === 1) {
            const operand = e.args[0]!;
            const arm = expr(operand);
            if (
              isArm(arm) &&
              arm.union === narrow.test.unionId &&
              arm.tag === narrow.test.tag &&
              typeEquals(operand.type, narrow.result.value.type) &&
              typeEquals(e.type, narrow.result.type)
            ) {
              const replacement = { ...narrow.result, value: operand, loc: e.loc };
              projected.set(e, replacement);
              narrowReads.add(replacement);
              const used = usedNarrow.get(e.callee) ?? new Set();
              used.add(e);
              usedNarrow.set(e.callee, used);
              return arm.value;
            }
            return forget();
          }
          const h = helpers.get(e.callee);
          if (!h && !pureFormatters.has(e.callee)) return forget();
          if (!h) {
            e.args.forEach(expr);
            return undefined;
          }
          if (e.args.length !== 2 || e.type.kind !== "union" || e.type.unionId !== h.union)
            return forget();
          const arrExpr = e.args[0]!,
            indexExpr = e.args[1]!;
          const a = expr(arrExpr),
            before = epoch,
            i = expr(indexExpr);
          if (
            before !== epoch ||
            !isOwner(a) ||
            !typeEquals(arrExpr.type, h.source) ||
            !typeEquals(a.type, h.source) ||
            typeof i !== "number"
          )
            return undefined;
          const slot = canonical(i) ? a.slots.get(i) : undefined;
          if (!slot || slot.undefined)
            return { kind: "arm", union: h.union, tag: h.missing, value: undefined };

          return {
            kind: "arm",
            union: h.union,
            tag: h.present,
            value: slot.value,
          };
        }
        case "arrayHas":
        case "arrayState":
        case "arrayGet": {
          const a = expr(e.arr),
            before = epoch,
            n = expr(e.index);
          if (
            before !== epoch ||
            !isOwner(a) ||
            !typeEquals(a.type, e.arr.type) ||
            typeof n !== "number"
          )
            return undefined;
          const slot = canonical(n) ? a.slots.get(n) : undefined;
          if (e.kind === "arrayHas") return slot !== undefined;
          if (e.kind === "arrayState") return slot ? (slot.undefined ? 2 : 1) : 0;
          if (!slot || slot.undefined || !typeEquals(a.type.elem, e.type)) return forget();
          if (counts.get(e) === 1) directReads.add(e);
          return slot.value;
        }
        case "seqExpr": {
          if (e.diverges || e.generatorDelegate) return forget();
          e.stmts.forEach(stmt);
          return expr(e.result);
        }
        case "intrinsic":
          if (e.name !== "console.log" || !e.args.every((x) => maybePrimitive(x.type)))
            return forget();
          e.args.forEach(expr);
          return undefined;
        case "libCall":
          if (e.fn === "console.noop" && e.args.length === 0) return undefined;
          return forget();
        default:
          return forget();
      }
    }
    function stmt(s: IrStmt): void {
      switch (s.kind) {
        case "block":
          if (!s.labels?.length) {
            s.body.forEach(stmt);
            return;
          }
          break;
        case "exprStmt":
          expr(s.expr);
          return;
        case "varDecl":
        case "assign": {
          const e = s.kind === "varDecl" ? s.init : s.value;
          const value = e === null ? undefined : expr(e);
          const type = stable.get(s.localId);
          if (!type || !e || !typeEquals(e.type, type)) {
            bindings.delete(s.localId);
            return;
          }
          bindings.set(s.localId, value);
          return;
        }
        case "arraySet":
        case "arraySetUndefined":
        case "arrayDelete": {
          const a = expr(s.arr);
          const before = epoch;
          const n = expr(s.index);
          const value = s.kind === "arraySet" ? expr(s.value) : undefined;
          if (
            before !== epoch ||
            !isOwner(a) ||
            !typeEquals(s.arr.type, a.type) ||
            !canonical(n) ||
            (s.kind === "arraySet" && !typeEquals(s.value.type, a.type.elem))
          )
            break;
          if (s.kind === "arraySet") a.slots.set(n, { value });
          else if (s.kind === "arraySetUndefined")
            a.slots.set(n, { value: undefined, undefined: true });
          else a.slots.delete(n);
          if (s.kind !== "arrayDelete") a.length = Math.max(a.length, n + 1);
          if (counts.get(s) === 1) stores.add(s);
          return;
        }
        case "arraySetLength": {
          const a = expr(s.arr),
            before = epoch,
            n = expr(s.length);
          if (
            s.pop ||
            s.reserve ||
            before !== epoch ||
            !isOwner(a) ||
            !typeEquals(a.type, s.arr.type) ||
            !length(n)
          )
            break;
          a.length = n;
          if (counts.get(s) === 1) resizes.add(s);
          for (const i of a.slots.keys()) if (i >= n) a.slots.delete(i);
          return;
        }
        case "if": {
          if (observesS(s)) return;
          if (s.cond.kind !== "unionIsTag" || s.cond.value.kind !== "varRef") break;
          const choice = expr(s.cond);
          if (typeof choice !== "boolean") break;
          const body = choice ? s.then : (s.else_ ?? []);
          if (counts.get(s) === 1) branches.set(s, body);
          body.forEach(stmt);
          return;
        }
      }
      forget();
    }
    f.body.forEach(stmt);
  }
  for (const [name, sites] of usedNarrow) {
    let references = 0;
    function count(x: unknown) {
      if (x === name) references++;
      if (x !== null && typeof x === "object") Object.values(x).forEach(count);
    }
    count(mod);
    if (references === sites.size + 1) skip.add(name);
  }
  return result;
}
