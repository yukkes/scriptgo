import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrRecordShape,
  type IrStmt,
  type IrType,
  type IrUnionDef,
  shapeKeyOrders,
  typeEquals,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

const primitive = new Set<IrType["kind"]>(["f64", "bool", "string", "nullT", "undefinedT"]);

type JSONPlan = {
  input: IrExpr;
  gap: string;
  propertyList?: readonly string[];
  callback?: IrFunction;
  optional?: IrUnionDef;
  raw?: true;
};

function ref(e: IrExpr, localId: string, type: IrType): boolean {
  return e.kind === "varRef" && e.localId === localId && typeEquals(e.type, type);
}

function arrayIndex(key: string): number | undefined {
  if (!/^(?:0|[1-9][0-9]{0,9})$/.test(key)) return;
  const value = Number(key);
  if (value < 4294967295) return value;
}

export function jsonKeyOrder(keys: readonly string[]): string[] {
  const indexed: [number, string][] = [];
  const other: string[] = [];
  for (const key of keys) {
    const id = arrayIndex(key);
    if (id === undefined) other.push(key);
    else indexed.push([id, key]);
  }
  return [...indexed.sort((a, b) => a[0] - b[0]).map((field) => field[1]), ...other];
}

/** The exact value slot may be tested, narrowed or returned unchanged. A
 * typed JSON view can never escape these bounded callers via ordinary dyn
 * variables/calls or be inspected as if it were a scalar. */
function closedReplacer(fn: IrFunction): boolean {
  const [key, value] = fn.params;
  if (
    fn.tier === "dynamic" ||
    fn.jsEntry ||
    fn.boxesSource ||
    fn.async ||
    fn.generator ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 2 ||
    key?.type.kind !== "string" ||
    value?.type.kind !== "dyn" ||
    fn.returnType.kind !== "dyn" ||
    fn.locals.some((slot) => slot.id === value.localId && slot.boxed)
  )
    return false;
  const id = value.localId;
  const direct = (expr: IrExpr): boolean => ref(expr, id, value.type);
  function e(expr: IrExpr): boolean {
    if (expr.kind === "varRef" && expr.localId === id) return false;
    if (
      (expr.kind === "closure" && expr.captures?.includes(id)) ||
      ((expr.kind === "assignExpr" || expr.kind === "incDec") && expr.localId === id) ||
      (expr.kind === "libCall" && expr.fn === "dyn.this")
    )
      return false;
    if (
      ((expr.kind === "dynTest" &&
        ["number", "boolean", "string", "null", "undefined", "truthy", "nullish"].includes(
          expr.test,
        )) ||
        (expr.kind === "dynCheck" && ["f64", "bool", "string"].includes(expr.type.kind))) &&
      direct(expr.value)
    )
      return true;
    if (
      expr.kind === "libCall" &&
      expr.fn === "dyn.typeof" &&
      expr.args.length === 1 &&
      direct(expr.args[0]!)
    )
      return true;
    return everyExprChild(expr, e, s);
  }
  function s(stmt: IrStmt): boolean {
    if (
      ("localId" in stmt && stmt.localId === id) ||
      (stmt.kind === "tryCatch" && stmt.catchLocalId === id)
    )
      return false;
    if (stmt.kind === "return") return stmt.value !== null && returned(stmt.value);
    return everyStmtChild(stmt, e, s);
  }
  function returned(expr: IrExpr): boolean {
    if (direct(expr)) return true;
    if (expr.kind === "dynFrom" && primitive.has(expr.value.type.kind)) return e(expr);
    if (expr.kind === "ternary") return e(expr.cond) && returned(expr.then) && returned(expr.else_);
    return false;
  }
  return fn.body.every(s);
}

/** Validate static traversal layouts separately from Go's general record
 * renderer. Index signatures, accessors, cycles, observable this/toJSON or
 * ambiguous key insertion never gain authority through this proof. */
export function typedJSONPlans(mod: IrModule) {
  const plans = new WeakMap<IrExpr, JSONPlan>();
  if (mod.prototypeOverrideArrayKinds?.length || mod.foreignElementKeys?.length) return plans;
  const records = new Map((mod.records ?? []).map((shape) => [shape.id, shape]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  const literals = new Map<string, Extract<IrExpr, { kind: "recordLit" }>[]>();
  const sites: IrExpr[] = [];
  const visitExpr = (expr: IrExpr): boolean => {
    if (expr.kind === "recordLit" && expr.type.kind === "record") {
      const id = expr.type.shapeId;
      const all = literals.get(id) ?? [];
      all.push(expr);
      literals.set(id, all);
    }
    if (
      expr.kind === "seqExpr" ||
      (expr.kind === "libCall" && expr.fn === "json.stringifyReplacer")
    )
      sites.push(expr);
    return everyExprChild(expr, visitExpr, visitStmt);
  };
  const visitStmt = (stmt: IrStmt): boolean => everyStmtChild(stmt, visitExpr, visitStmt);
  for (const fn of mod.functions) fn.body.every(visitStmt);

  function eligibleRecord(shape: IrRecordShape): readonly string[] | undefined {
    if (
      shape.tuple ||
      shape.indexValue ||
      shape.freezable ||
      shape.accessorOrder ||
      shape.orderVariants ||
      shape.fields.some((f) => f.optional || f.name.startsWith("%") || f.name === "__proto__")
    )
      return;
    const keys = jsonKeyOrder(shapeKeyOrders(shape)[0]!);
    const defined = new Set(shape.fields.map((f) => f.name));
    if (
      keys.length !== defined.size ||
      new Set(keys).size !== keys.length ||
      keys.some((k) => !defined.has(k))
    )
      return;
    const visible = literals.get(shape.id);
    if (!visible?.length) return;
    if (
      visible.some((r) => {
        const order = jsonKeyOrder(r.fields.map((f) => f.name));
        return (
          r.nullProto ||
          r.fields.some((f) => f.overflow) ||
          order.length !== keys.length ||
          order.some((key, i) => key !== keys[i])
        );
      })
    )
      return;
    return keys;
  }

  const validated = new Map<string, boolean>();
  const active = new Set<string>();
  function eligible(type: IrType): boolean {
    if (primitive.has(type.kind)) return true;
    if (type.kind === "array")
      return eligible(type.elem) && type.elem.kind !== "nullT" && type.elem.kind !== "undefinedT";
    if (type.kind === "union") {
      const u = unions.get(type.unionId);
      return u !== undefined && !u.discriminant && u.arms.every((arm) => primitive.has(arm.kind));
    }
    if (type.kind !== "record") return false;
    const id = type.shapeId,
      known = validated.get(id);
    if (known !== undefined) return known;
    if (active.has(id)) return false;
    const shape = records.get(id);
    if (!shape || !eligibleRecord(shape)) return false;
    // The ordinary Go record layout accepts plain required scalar fields
    // and plain nested records, not arrays/optionals/accessors/index maps.
    active.add(id);
    const result = shape.fields.every(
      (f) => ["f64", "bool", "string", "record"].includes(f.type.kind) && eligible(f.type),
    );
    active.delete(id);
    validated.set(id, result);
    return result;
  }

  function propertyList(value: IrExpr): readonly string[] | undefined {
    if (value.kind !== "arrayLit" || value.type.kind !== "array" || value.spreads?.length) return;
    const keys = new Set<string>();
    for (const elem of value.elems) {
      let item = elem;
      if (elem.kind === "unionWrap") {
        const shape = unions.get(elem.unionId);
        if (
          elem.type.kind !== "union" ||
          elem.type.unionId !== elem.unionId ||
          shape?.discriminant ||
          !shape?.arms[elem.tag] ||
          !typeEquals(shape.arms[elem.tag]!, elem.value.type)
        )
          return;
        item = elem.value;
      }
      if (item.kind === "unitLit" || item.kind === "boolLit") continue;
      const key =
        item.kind === "strLit"
          ? item.value
          : item.kind === "numLit"
            ? String(item.value)
            : undefined;
      // An absent name can resolve a prototype property in JSON's
      // PropertyList protocol. __proto__ is not an ordinary absent key.
      if (key === undefined || key === "__proto__" || /\0|[\uD800-\uDFFF]/u.test(key)) return;
      keys.add(key);
    }
    return [...keys];
  }

  function boxed(expr: IrExpr): IrExpr | undefined {
    if (expr.kind !== "dynFrom" || expr.type.kind !== "dyn" || !eligible(expr.value.type)) return;
    return expr.value;
  }

  function walk(expr: IrExpr) {
    if (
      expr.kind !== "libCall" ||
      expr.fn !== "json.stringifyReplacer" ||
      expr.type.kind !== "dyn" ||
      expr.args.length !== 3
    )
      return;
    const [source, rep, indent] = expr.args;
    if (
      source === undefined ||
      rep === undefined ||
      indent?.kind !== "strLit" ||
      indent.type.kind !== "string" ||
      indent.value.length > 10 ||
      /\0|[\uD800-\uDFFF]/u.test(indent.value)
    )
      return;
    const input = boxed(source);
    return input === undefined ? undefined : { input, rep, gap: indent.value };
  }

  for (const site of sites) {
    if (site.kind === "libCall") {
      const direct = walk(site);
      if (
        direct !== undefined &&
        direct.rep.kind === "dynFrom" &&
        direct.rep.value.kind === "unitLit" &&
        direct.rep.value.unit === "undefined"
      ) {
        plans.set(site, { input: direct.input, gap: direct.gap, raw: true });
      }
      continue;
    }
    if (
      site.kind !== "seqExpr" ||
      site.diverges ||
      site.generatorDelegate ||
      site.stmts.length !== 2
    )
      continue;
    const [inSlot, cbSlot] = site.stmts;
    if (
      inSlot?.kind !== "varDecl" ||
      inSlot.init === null ||
      !inSlot.localId.startsWith("%jsonInput.") ||
      cbSlot?.kind !== "varDecl" ||
      cbSlot.init?.kind !== "dynFrom" ||
      !cbSlot.localId.startsWith("%jsonCallback.") ||
      site.result.kind !== "dynCheck" ||
      site.result.adopt ||
      site.result.exact ||
      site.result.partialView ||
      site.result.inferredSite !== undefined ||
      site.result.origin !== undefined ||
      site.result.pathIndex !== undefined ||
      site.result.pathKey !== undefined ||
      site.type.kind !== "union" ||
      !typeEquals(site.type, site.result.type)
    )
      continue;
    const optional = unions.get(site.type.unionId);
    if (
      optional === undefined ||
      optional.discriminant ||
      optional.arms.length !== 2 ||
      !optional.arms.some((a) => a.kind === "string") ||
      !optional.arms.some((a) => a.kind === "undefinedT")
    )
      continue;
    const derived = walk(site.result.value);
    if (
      derived === undefined ||
      !ref(derived.input, inSlot.localId, inSlot.init.type) ||
      !ref(derived.rep, cbSlot.localId, { kind: "dyn" })
    )
      continue;
    const arg = cbSlot.init.value;
    const keys = propertyList(arg);
    if (keys !== undefined) {
      plans.set(site, { input: inSlot.init, gap: derived.gap, optional, propertyList: keys });
    } else if (
      arg.kind === "closure" &&
      !arg.captures.length &&
      !arg.adapts &&
      arg.type.kind === "func"
    ) {
      const f = functions.get(arg.fnName);
      if (
        f !== undefined &&
        typeEquals(arg.type, {
          kind: "func",
          params: f.params.map((p) => p.type),
          ret: f.returnType,
        }) &&
        closedReplacer(f)
      ) {
        plans.set(site, { input: inSlot.init, gap: derived.gap, optional, callback: f });
      }
    }
  }
  return plans;
}
