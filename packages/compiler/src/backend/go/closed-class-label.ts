import { type IrExpr, type IrModule, type IrStmt, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { onceEnteredInitializer } from "./optional-record-proof.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

/** A non-reassigned module's concrete new instance may expose an exact
 * percent-free scalar field if the plain constructor assigned it from a
 * matching literal and no other write to that class field is possible. */
export function closedClassLabels(mod: IrModule): ReadonlySet<IrExpr> {
  const accepted = new Set<IrExpr>(),
    denied = new Set<IrExpr>();
  const globals = new Map(
    (mod.globals ?? [])
      .filter((g) => g.type.kind === "object" && !g.mutable && !g.tdz && !g.initFlag && g.source)
      .map((g) => [g.id, g.type]),
  );
  if (!globals.size) return accepted;
  const init = onceEnteredInitializer(mod);
  if (!init) return accepted;
  const fn = new Map(mod.functions.map((f) => [f.name, f]));
  const klass = new Map((mod.classes ?? []).map((c) => [c.name, c]));
  type Candidate = { node: IrStmt; index: number; cls: string; touched: Set<string> };
  const objects = new Map<string, Candidate>();
  const invalid = new Set<string>();
  const fields = new Map<string, Map<string, number>>();
  const callable = new Set<string>();

  const countExpr = (e: IrExpr): boolean => {
    if (e.kind === "call") callable.add(e.callee);
    if (e.kind === "closure") callable.add(e.fnName);
    return everyExprChild(e, countExpr, countStmt);
  };
  const countStmt = (s: IrStmt): boolean => {
    if (s.kind === "fieldSet") {
      let c = fields.get(s.className);
      if (!c) fields.set(s.className, (c = new Map()));
      c.set(s.field, (c.get(s.field) ?? 0) + 1);
    }
    return everyStmtChild(s, countExpr, countStmt);
  };
  mod.functions.forEach((f) => f.body.every(countStmt));

  init.body.forEach((root, index) => {
    const s = unwrapStraightStatement(root);
    if (s.kind !== "assign" || s.value.kind !== "new") return;
    const made = s.value;
    const declared = globals.get(s.localId);
    const ctor = fn.get(`%${made.className}.constructor`);
    const layout = klass.get(made.className);
    if (
      !declared ||
      !layout ||
      !typeEquals(declared, made.type) ||
      declared.kind !== "object" ||
      declared.className !== made.className ||
      !ctor ||
      callable.has(ctor.name) ||
      ctor.returnType.kind !== "void" ||
      ctor.tier ||
      ctor.async ||
      ctor.generator ||
      ctor.captures?.length ||
      ctor.classCaptures?.length ||
      ctor.params.length !== made.args.length + 1
    )
      return;
    if (objects.has(s.localId)) {
      invalid.add(s.localId);
      return;
    }
    const self = ctor.params[0];
    if (!self || !typeEquals(self.type, declared)) return;
    const touched = new Set<string>();
    const matching = (t: IrStmt) =>
      t.kind === "fieldSet" &&
      !t.sloppy &&
      !t.define &&
      !t.attributesChecked &&
      t.className === made.className &&
      t.obj.kind === "varRef" &&
      t.obj.localId === self.localId &&
      typeEquals(t.obj.type, self.type);
    for (const ctorStmt of ctor.body) {
      const t = unwrapStraightStatement(ctorStmt);
      if (t.kind !== "fieldSet" || !matching(t)) break;
      const value = t.value;
      const param =
        value.kind === "varRef" ? ctor.params.findIndex((p) => p.localId === value.localId) : -1;
      const direct = param > 0 ? made.args[param - 1] : value;
      if (
        direct?.kind === "strLit" &&
        !direct.value.includes("%") &&
        value.type.kind === "string" &&
        layout.fields.some((f) => f.name === t.field && f.type.kind === "string") &&
        fields.get(made.className)?.get(t.field) === 1
      )
        touched.add(t.field);
      if (
        !(value.kind === "mapNew" && !value.seed?.length) &&
        !["strLit", "numLit", "boolLit"].includes(value.kind) &&
        !(param > 0 && ["string", "f64", "bool"].includes(value.type.kind))
      )
        break;
    }
    if (touched.size) objects.set(s.localId, { node: s, index, cls: made.className, touched });
  });
  const approve = new Map<IrExpr, string>();
  for (const owner of mod.functions) {
    for (const local of owner.locals) if (objects.has(local.id)) invalid.add(local.id);
    for (const param of owner.params) if (objects.has(param.localId)) invalid.add(param.localId);
    owner.body.forEach((root, index) => {
      function expr(e: IrExpr): boolean {
        if (e.kind === "fieldGet" && e.obj.kind === "varRef" && e.type.kind === "string") {
          const o = objects.get(e.obj.localId);
          if (
            o &&
            owner === init &&
            o.index < index &&
            o.cls === e.className &&
            o.touched.has(e.field) &&
            e.obj.type.kind === "object" &&
            e.obj.type.className === o.cls
          )
            approve.set(e, e.obj.localId);
          else denied.add(e);
        }
        if (e.kind === "assignExpr" || e.kind === "incDec") invalid.add(e.localId);
        if (e.kind === "closure" || e.kind === "classRef")
          e.captures?.forEach((id) => invalid.add(id));
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if ("localId" in s) {
          const o = objects.get(s.localId);
          if (o && (o.node !== s || o.index !== index || owner !== init)) invalid.add(s.localId);
        }
        if (s.kind === "tryCatch" && s.catchLocalId !== null) invalid.add(s.catchLocalId);
        return everyStmtChild(s, expr, stmt);
      }
      stmt(root);
    });
  }
  for (const [e, id] of approve) if (!invalid.has(id) && !denied.has(e)) accepted.add(e);
  return accepted;
}
