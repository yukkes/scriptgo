import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { indexedArrayHelper, type IndexedArrayHelper } from "./array-cardinality.js";
import { onceEnteredInitializer, optionalPlainReferenceTag } from "./optional-record-proof.js";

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
  const hofSources = new Map<IrExpr, number>();
  const projected = new Map<IrExpr, IrExpr>();
  const branches = new Map<IrStmt, readonly IrStmt[]>();
  const usedNarrow = new Map<string, Set<IrExpr>>();
  const skip = new Set<string>();
  const narrowReads = new Set<IrExpr>();
  const result = {
    stores,
    pushes,
    resizes,
    directReads,
    hofSources,
    projected,
    branches,
    skip,
    narrowReads,
  };
  if (mod.prototypeOverrideArrayKinds?.length) return result;
  const initFn = onceEnteredInitializer(mod);
  const counts = new Map<IrExpr | IrStmt, number>();
  type Call = Extract<IrExpr, { kind: "call" }>;
  const callers = new Map<string, Call[]>();
  const helpers = new Map<string, IndexedArrayHelper>();
  const tags = new Map(
    (mod.unions ?? []).filter((x) => !x.discriminant).map((x) => [x.id, x.arms]),
  );
  function countE(x: IrExpr): boolean {
    counts.set(x, (counts.get(x) ?? 0) + 1);
    if (x.kind === "call" && x.args.some((arg) => arg.kind === "arrayLit")) {
      const sites = callers.get(x.callee) ?? [];
      sites.push(x);
      callers.set(x.callee, sites);
    }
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
  // A compiler-owned proof cannot assume a user-visible function's normal
  // callers are its only callers. Count all other references, including
  // closures, entries and exported/method aliases stored in metadata.
  const references = new Map<string, number>();
  if (callers.size) {
    const visit = (x: unknown) => {
      if (typeof x === "string" && callers.has(x)) references.set(x, (references.get(x) ?? 0) + 1);
      if (x !== null && typeof x === "object") Object.values(x).forEach(visit);
    };
    visit(mod);
  }
  type PassRead = { array: Arr; union: string; missing: number };
  const sameUnionReads = new Map<string, PassRead>();
  for (const f of mod.functions) {
    const [a, i] = f.params,
      [s] = f.body;
    if (
      !a ||
      !typeArray(a.type) ||
      a.type.elem.kind !== "union" ||
      i?.type.kind !== "f64" ||
      f.params.length !== 2 ||
      f.body.length !== 1 ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((l) => l.boxed || l.tdz) ||
      s?.kind !== "return" ||
      s.awaited ||
      s.value?.kind !== "ternary" ||
      !typeEquals(f.returnType, a.type.elem)
    )
      continue;
    const u = tags.get(a.type.elem.unionId);
    if (!u || optionalPlainReferenceTag(u) === undefined) continue;
    const { cond, then, else_ } = s.value;
    if (
      cond.kind !== "bin" ||
      cond.op !== "===" ||
      cond.left.kind !== "arrayState" ||
      !ref(cond.left.arr, a.localId) ||
      !ref(cond.left.index, i.localId) ||
      cond.right.kind !== "numLit" ||
      cond.right.value !== 1 ||
      then.kind !== "arrayGet" ||
      !ref(then.arr, a.localId) ||
      !ref(then.index, i.localId) ||
      !typeEquals(then.type, a.type.elem) ||
      else_.kind !== "unionWrap" ||
      else_.unionId !== a.type.elem.unionId ||
      u[else_.tag]?.kind !== "undefinedT" ||
      else_.value.kind !== "unitLit" ||
      else_.value.unit !== "undefined"
    )
      continue;
    sameUnionReads.set(f.name, { array: a.type, union: a.type.elem.unionId, missing: else_.tag });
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
  const records = new Map((mod.records ?? []).map((r) => [r.id, r]));
  const plainField = (e: Extract<IrExpr, { kind: "recordGet" }>): boolean => {
    const r = records.get(e.shapeId);
    const field = r?.fields.find((f) => f.name === e.field);
    return (
      !!r &&
      !r.accessorOrder?.length &&
      !!field &&
      !field.optional &&
      e.obj.type.kind === "record" &&
      e.obj.type.shapeId === e.shapeId &&
      typeEquals(field.type, e.type)
    );
  };
  const taggedReferences = new Set(
    (mod.unions ?? [])
      .filter((u) => u.discriminant && u.arms.every((t) => t.kind === "record"))
      .map((u) => u.id),
  );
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
  const searches = new Set<string>();
  for (const f of mod.functions) {
    const array = f.params[0];
    if (
      !array ||
      !typeArray(array.type) ||
      !(f.name.startsWith("%arr.indexOf.") || f.name.startsWith("%arr.includes.")) ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((l) => l.boxed || l.tdz)
    )
      continue;
    const locals = new Set(f.locals.map((l) => l.id));
    function visit(e: IrExpr): boolean {
      switch (e.kind) {
        case "varRef":
          return locals.has(e.localId);
        case "arrayState":
        case "arrayGet":
          return ref(e.arr, array!.localId) && visit(e.index);
        case "arrIntrinsic":
          return (
            ref(e.receiver, array!.localId) &&
            ((e.method === "length" && e.args.length === 0) ||
              (e.method === "nextPresent" && e.args.length === 1 && visit(e.args[0]!)))
          );
        case "libCall":
          return ["num.isNaN", "math.trunc", "math.max"].includes(e.fn) && e.args.every(visit);
        default:
          return (
            [
              "numLit",
              "boolLit",
              "unitLit",
              "logical",
              "bin",
              "ternary",
              "unionEq",
              "unionWrap",
            ].includes(e.kind) && everyExprChild(e, visit, body)
          );
      }
    }
    function body(s: IrStmt): boolean {
      if (s.kind === "varDecl" || s.kind === "assign")
        if (!locals.has(s.localId) || f.params.some((p) => p.localId === s.localId)) return false;
      return (
        ["varDecl", "assign", "if", "while", "block", "return"].includes(s.kind) &&
        everyStmtChild(s, visit, body)
      );
    }
    if (f.body.every(body)) searches.add(f.name);
  }
  const ownedHofs = new Map<string, Arr>();
  for (const f of mod.functions) {
    if (
      !f.name.startsWith("%arr.loop.") ||
      f.params.length !== 1 ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((x) => x.boxed || x.tdz)
    )
      continue;
    const p = f.params[0]!,
      out = f.body[1];
    const input = p.type;
    if (
      !typeArray(input) ||
      input.elem.kind !== "union" ||
      optionalPlainReferenceTag(tags.get(input.elem.unionId) ?? []) === undefined ||
      out?.kind !== "varDecl" ||
      out.init?.kind !== "arrayLit" ||
      out.init.elems.length ||
      out.init.spreads?.length
    )
      continue;
    const output = out.localId,
      seed = out.init;
    const locals = new Set(f.locals.map((l) => l.id));
    function visit(x: IrExpr): boolean {
      if (x.kind === "varRef") return locals.has(x.localId);
      if (x.kind === "recordGet") return plainField(x) && visit(x.obj);
      if (x.kind === "arrIntrinsic")
        return (
          x.method === "length" &&
          x.args.length === 0 &&
          (ref(x.receiver, p.localId) || ref(x.receiver, output))
        );
      if (x.kind === "arrayHas" || x.kind === "arrayState" || x.kind === "arrayGet")
        return ref(x.arr, p.localId) && visit(x.index);
      if (x.kind === "arrayLit") return x === seed;
      return (
        [
          "numLit",
          "boolLit",
          "strLit",
          "unitLit",
          "bin",
          "unionIsTag",
          "unionNarrow",
          "unionWrap",
          "ternary",
        ].includes(x.kind) && everyExprChild(x, visit, body)
      );
    }
    function body(x: IrStmt): boolean {
      if (x.kind === "arraySet" || x.kind === "arraySetLength")
        return ref(x.arr, output) && everyStmtChild(x, visit, body);
      if (x.kind === "varDecl" || x.kind === "assign") {
        if (
          !locals.has(x.localId) ||
          x.localId === p.localId ||
          (x.localId === output && x !== out)
        )
          return false;
      }
      return (
        ["if", "for", "return", "assign", "varDecl"].includes(x.kind) &&
        everyStmtChild(x, visit, body)
      );
    }
    if (f.body.every(body)) ownedHofs.set(f.name, input);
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
          (x.fn === "insp.formatSpecifiesDyn" && x.args[0]?.kind === "dynFrom") ||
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
      [...(f === initFn ? stableGlobals : []), ...f.locals.filter((x) => !x.tdz && !x.boxed)].map(
        (x) => [x.id, x.type],
      ),
    );
    const known = (e: IrExpr): Value =>
      e.kind === "varRef" && stable.has(e.localId) && typeEquals(e.type, stable.get(e.localId)!)
        ? bindings.get(e.localId)
        : undefined;
    const sites = callers.get(f.name);
    if (
      sites?.length &&
      !f.jsEntry &&
      f.name !== mod.entry &&
      references.get(f.name) === sites.length + 1 + (f.sourceName === f.name ? 1 : 0)
    ) {
      for (const [index, param] of f.params.entries()) {
        const t = param.type;
        if (
          !stable.has(param.localId) ||
          !typeArray(t) ||
          !["f64", "bool", "string"].includes(t.elem.kind)
        )
          continue;
        const first: IrExpr | undefined = sites[0]?.args[index];
        if (
          first?.kind !== "arrayLit" ||
          !first.elems.length ||
          !sites.every((site) => {
            const e = site.args[index];
            return (
              e?.kind === "arrayLit" &&
              !e.spreads?.length &&
              typeEquals(e.type, t) &&
              e.elems.length === first.elems.length &&
              e.elems.every((item) => typeEquals(item.type, t.elem))
            );
          })
        )
          continue;
        bindings.set(param.localId, {
          kind: "owner",
          type: t,
          length: first.elems.length,
          slots: new Map(first.elems.map((_, i) => [i, { value: undefined }])),
        });
      }
    }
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
        case "recordGet":
          expr(e.obj);
          if (!plainField(e)) return forget();
          return undefined;
        case "recordLit":
          if (e.type.kind !== "record" || e.nullProto) return forget();
          for (const item of e.fields) expr(item.value);
          return undefined;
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
            if (e.op === "===") return l === r;
            if (e.op === ">") return l > r;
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
          if (
            e.method === "join" &&
            e.receiver.type.kind === "array" &&
            ["f64", "bool", "string"].includes(e.receiver.type.elem.kind) &&
            e.args.every((arg) => arg.type.kind === "string")
          )
            return undefined;
          if (!isOwner(arr) || before !== epoch || !typeEquals(e.receiver.type, arr.type))
            return forget();
          if (e.method === "length" && e.args.length === 0) return arr.length;
          if (e.method === "pop" && values.length === 0 && e.type.kind === "union") {
            const arms = tags.get(e.type.unionId);
            const live = arms?.findIndex((x) => typeEquals(x, arr.type.elem)) ?? -1;
            if (arms?.length !== 2 || live < 0 || arms[1 - live]?.kind !== "undefinedT")
              return forget();
            if (arr.length === 0)
              return { kind: "arm", union: e.type.unionId, tag: 1 - live, value: undefined };
            const item = arr.slots.get(--arr.length);
            arr.slots.delete(arr.length);
            return {
              kind: "arm",
              union: e.type.unionId,
              tag: item && !item.undefined ? live : 1 - live,
              value: item?.value,
            };
          }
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
          const hof = ownedHofs.get(e.callee);
          if (hof && e.args.length === 1 && typeEquals(e.args[0]!.type, hof)) {
            const a = expr(e.args[0]!);
            if (
              isOwner(a) &&
              a.slots.size === a.length &&
              counts.get(e) === 1 &&
              typeEquals(a.type, hof)
            )
              hofSources.set(e, a.length);
            // This body writes only its fresh result. Ownership survives,
            // but the output's exact density still belongs to the matcher.
            return undefined;
          }
          const identity = sameUnionReads.get(e.callee);
          if (
            identity &&
            e.args.length === 2 &&
            e.type.kind === "union" &&
            e.type.unionId === identity.union &&
            typeEquals(e.args[0]!.type, identity.array)
          ) {
            const a = expr(e.args[0]!),
              before = epoch,
              n = expr(e.args[1]!);
            if (!isOwner(a) || before !== epoch || typeof n !== "number") return undefined;
            const slot = canonical(n) ? a.slots.get(n) : undefined;
            return slot && !slot.undefined
              ? slot.value
              : { kind: "arm", union: identity.union, tag: identity.missing, value: undefined };
          }
          const h = helpers.get(e.callee);
          if (!h && !pureFormatters.has(e.callee) && !searches.has(e.callee)) return forget();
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
    function settleDenseCursor(s: Extract<IrStmt, { kind: "for" }>): boolean {
      const { init, cond, update, body } = s;
      if (
        s.labels?.length ||
        init?.kind !== "varDecl" ||
        !init.localId.startsWith("%arrayCursor.") ||
        init.init?.kind !== "numLit" ||
        init.init.value !== 0 ||
        cond?.kind !== "bin" ||
        cond.op !== "<" ||
        !ref(cond.left, init.localId) ||
        cond.right.kind !== "arrIntrinsic" ||
        cond.right.method !== "length" ||
        cond.right.args.length ||
        cond.right.receiver.kind !== "varRef" ||
        !cond.right.receiver.localId.startsWith("%arrayIterator.") ||
        update?.kind !== "assign" ||
        update.initializes ||
        update.localId !== init.localId ||
        update.value.kind !== "bin" ||
        update.value.op !== "+" ||
        !ref(update.value.left, init.localId) ||
        update.value.right.kind !== "numLit" ||
        update.value.right.value !== 1
      )
        return false;
      const cursor = init.localId,
        source = cond.right.receiver.localId;
      const a = known(cond.right.receiver);
      const row = body[0];
      const start = row?.kind === "varDecl" ? row.init : undefined;
      const optional =
        start?.kind === "ternary" &&
        start.type.kind === "union" &&
        start.cond.kind === "bin" &&
        start.cond.op === "===" &&
        start.cond.left.kind === "arrayState" &&
        ref(start.cond.left.arr, source) &&
        ref(start.cond.left.index, cursor) &&
        start.cond.right.kind === "numLit" &&
        start.cond.right.value === 1 &&
        start.else_.kind === "unionWrap" &&
        start.else_.unionId === start.type.unionId &&
        tags.get(start.type.unionId)?.[start.else_.tag]?.kind === "undefinedT";
      const load = optional && start?.kind === "ternary" ? start.then : start;
      if (
        !isOwner(a) ||
        !["f64", "bool", "string", "record", "union"].includes(a.type.elem.kind) ||
        (!optional &&
          (a.slots.size !== a.length || [...a.slots.values()].some((slot) => slot.undefined))) ||
        row?.kind !== "varDecl" ||
        load?.kind !== "arrayGet" ||
        !ref(load.arr, source) ||
        !ref(load.index, cursor) ||
        !typeEquals(load.type, a.type.elem) ||
        counts.get(load) !== 1
      )
        return false;
      const rowId = row.localId;
      const vars = new Set([
        ...f.locals.filter((l) => !l.boxed && !l.tdz).map((l) => l.id),
        ...(f === initFn
          ? (mod.globals ?? [])
              .filter((g) => !g.tdz && !g.initFlag && maybePrimitive(g.type))
              .map((g) => g.id)
          : []),
      ]);
      const write = new Map<string, (IrExpr | null)[]>();
      function loopType(t: IrType) {
        const arms = t.kind === "union" ? tags.get(t.unionId) : undefined;
        return (
          t.kind === "record" ||
          maybePrimitive(t) ||
          (arms && optionalPlainReferenceTag(arms) !== undefined) ||
          (t.kind === "union" && taggedReferences.has(t.unionId))
        );
      }
      function scalarRead(e: IrExpr): boolean {
        if (e.kind === "varRef") return vars.has(e.localId) && !!loopType(e.type);
        if (e.kind === "recordGet")
          return plainField(e) && scalarRead(e.obj) && maybePrimitive(e.type);
        return (
          [
            "numLit",
            "boolLit",
            "strLit",
            "unitLit",
            "unionIsTag",
            "unionNarrow",
            "unionWrap",
            "bin",
            "ternary",
            "toBool",
            "strConcat",
            "strEq",
            "unionDisc",
          ].includes(e.kind) &&
          !!loopType(e.type) &&
          everyExprChild(e, scalarRead, scalarWrite)
        );
      }
      function scalarWrite(w: IrStmt): boolean {
        if (w.kind === "exprStmt") {
          if (observesE(w.expr)) return true;
          if (w.expr.kind === "intrinsic" && w.expr.name === "console.log")
            return w.expr.args.every(scalarRead);
          if (
            w.expr.kind === "seqExpr" &&
            !w.expr.diverges &&
            !w.expr.generatorDelegate &&
            w.expr.type.kind === "void" &&
            w.expr.result.kind === "libCall" &&
            w.expr.result.fn === "console.noop" &&
            w.expr.result.args.length === 0
          )
            return w.expr.stmts.every(scalarWrite);
          return false;
        }
        if (w.kind === "if" && observesS(w)) return true;
        if (w.kind === "if" || (w.kind === "block" && !w.labels?.length))
          return everyStmtChild(w, scalarRead, scalarWrite);
        if (
          (w.kind !== "assign" && w.kind !== "varDecl") ||
          !vars.has(w.localId) ||
          w.localId === cursor ||
          w.localId === rowId ||
          w.localId === source
        )
          return false;
        const value = w.kind === "assign" ? w.value : w.init;
        if (value === null || !scalarRead(value)) return false;
        const stores = write.get(w.localId) ?? [];
        stores.push(value);
        write.set(w.localId, stores);
        return true;
      }
      if (!body.slice(1).every(scalarWrite)) return false;
      directReads.add(load);
      bindings.delete(row.localId);
      bindings.delete(init.localId);
      for (const [id, updates] of write) {
        const old = bindings.get(id);
        // The same tag at entry and at every possible write is an
        // invariant even when the comparison or iteration count is unknown.
        if (
          isArm(old) &&
          updates.every(
            (v) => v?.kind === "unionWrap" && v.unionId === old.union && v.tag === old.tag,
          )
        )
          bindings.set(id, { ...old, value: undefined });
        else bindings.delete(id);
      }
      return true;
    }
    function stmt(s: IrStmt): void {
      switch (s.kind) {
        case "block":
          if (!s.labels?.length) {
            s.body.forEach(stmt);
            return;
          }
          break;
        case "return":
          if (s.value !== null && !s.awaited) expr(s.value);
          forget();
          return;
        case "for":
          if (settleDenseCursor(s)) return;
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
          const select = s.cond.kind === "unionIsTag" && s.cond.value.kind === "varRef";
          const choice = expr(s.cond);
          if (typeof choice !== "boolean") break;
          const body = choice ? s.then : (s.else_ ?? []);
          if (select && counts.get(s) === 1) branches.set(s, body);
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
