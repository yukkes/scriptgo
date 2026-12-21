import {
  KEY_ORDER_FIELD,
  shapeKeyOrders,
  type IrExpr,
  type IrModule,
  type IrRecordShape,
  type IrStmt,
  type IrType,
} from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { dominatingStringLiterals } from "./dominating-string-literal.js";

export type JSONSnapshotLiteral =
  | string | number | boolean | null
  | JSONSnapshotLiteral[]
  | { fields: { key: string; value: JSONSnapshotLiteral }[] };

export type LiteralJSONProjection =
  | { kind: "f64"; value: number }
  | { kind: "bool"; value: boolean }
  | { kind: "string"; value: string }
  | { kind: "nullT" | "undefinedT" }
  | { kind: "union"; id: string; tag: number; arm: LiteralJSONProjection }
  | {
      kind: "record";
      id: string;
      order: number;
      props: { key: string; present: boolean; value: LiteralJSONProjection }[];
      source?: { keys: string[]; extras: { key: string; value: JSONSnapshotLiteral }[] };
    };

const primitive = new Set(["f64", "bool", "string", "undefinedT", "nullT"]);

/** Admit only closed JSON projections that need optional-slot semantics.
 * Ordinary records, arbitrary dynamic conversion, prototypes and index
 * signatures keep their existing independent backend boundaries. */
export function literalJSONProjectionPlans(mod: IrModule) {
  const records = new Map((mod.records ?? []).map((r) => [r.id, r]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  const parsed = new WeakMap<IrExpr, LiteralJSONProjection>();
  const runtime = new WeakMap<IrExpr, { input: IrExpr; target: Extract<IrType, { kind: "record" }> }>();
  const boxed = new WeakSet<IrExpr>();
  const active = new Set<string>();
  const sourceShapes = new Set<string>();
  let literalReads: ReturnType<typeof dominatingStringLiterals> | undefined;

  function keys(shape: IrRecordShape) {
    const props = shape.fields.filter((f) => f.name !== KEY_ORDER_FIELD);
    if (
      shape.indexValue ||
      shape.tuple ||
      shape.freezable ||
      shape.accessorOrder ||
      !props.length ||
      props.some((f) => f.optional || f.name.startsWith("%") || f.name === "__proto__")
    )
      return;
    const lookup = new Set(props.map((f) => f.name));
    const orders = shapeKeyOrders(shape);
    const ord = shape.fields.find((f) => f.name === KEY_ORDER_FIELD);
    if ((!ord && shape.orderVariants) || (ord && (!shape.orderVariants || ord.type.kind !== "f64")))
      return;
    if (
      !orders.length ||
      orders.some((a) => a.length !== lookup.size || new Set(a).size !== lookup.size || a.some((k) => !lookup.has(k)))
    )
      return;
    return { props, orders, lookup };
  }

  function eligible(type: IrType, bounded: Set<string>, visiting: Set<string> = new Set()): boolean {
    if (primitive.has(type.kind)) return true;
    if (type.kind === "union") {
      const u = unions.get(type.unionId);
      return Boolean(u && !u.discriminant && u.arms.length && u.arms.every((arm) => primitive.has(arm.kind)));
    }
    if (type.kind !== "record" || visiting.has(type.shapeId)) return false;
    if (bounded.has(type.shapeId)) return true;
    const shape = records.get(type.shapeId);
    const definition = shape && keys(shape);
    if (!definition) return false;
    visiting.add(type.shapeId);
    const valid = definition.props.every((f) => eligible(f.type, bounded, visiting));
    visiting.delete(type.shapeId);
    if (valid) bounded.add(type.shapeId);
    return valid;
  }

  function snapshot(raw: unknown, depth: number): JSONSnapshotLiteral | undefined {
    if (depth > 1000) return;
    if (raw === null || typeof raw === "string" || typeof raw === "boolean" || typeof raw === "number")
      return raw;
    if (!raw || typeof raw !== "object") return;
    if (Array.isArray(raw)) {
      const values: JSONSnapshotLiteral[] = [];
      for (const item of raw as unknown[]) {
        const value = snapshot(item, depth + 1);
        if (value === undefined) return;
        values.push(value);
      }
      return values;
    }
    const fields: { key: string; value: JSONSnapshotLiteral }[] = [];
    for (const [key, item] of Object.entries(raw)) {
      const value = snapshot(item, depth + 1);
      if (value === undefined) return;
      fields.push({ key, value });
    }
    return { fields };
  }

  function trackSource(p: LiteralJSONProjection): void {
    if (p.kind === "record") {
      if (p.source !== undefined) sourceShapes.add(p.id);
      for (const member of p.props) trackSource(member.value);
    }
  }

  function project(type: IrType, raw: unknown, depth = 0): LiteralJSONProjection | undefined {
    if (depth >= 1000) return;
    switch (type.kind) {
      case "string":
        return typeof raw === "string" ? { kind: type.kind, value: raw } : undefined;
      case "bool":
        return typeof raw === "boolean" ? { kind: type.kind, value: raw } : undefined;
      case "f64":
        return typeof raw === "number" && Number.isSafeInteger(raw)
          ? { kind: type.kind, value: raw }
          : undefined;
      case "undefinedT":
        return raw === undefined ? { kind: type.kind } : undefined;
      case "nullT":
        return raw === null ? { kind: type.kind } : undefined;
      case "union": {
        const u = unions.get(type.unionId)!;
        for (let tag = 0; tag < u.arms.length; tag++) {
          const arm = project(u.arms[tag]!, raw, depth + 1);
          if (arm) return { kind: "union", id: u.id, tag, arm };
        }
        return;
      }
      case "record": {
        if (typeof raw !== "object" || !raw || Array.isArray(raw)) return;
        // raw came from JSON.parse and has already been narrowed to a non-array object.
        const value = raw as Record<string, unknown>;
        const { props, orders, lookup } = keys(records.get(type.shapeId)!)!;
        const own = Object.keys(value);
        const actual = own.filter((k) => lookup.has(k));
        const order = orders.findIndex((candidate) =>
          candidate.filter((k) => Object.hasOwn(value, k)).every((k, i) => k === actual[i]),
        );
        const extra = own.filter((k) => !lookup.has(k));
        const source = extra.length || order < 0
          ? { keys: own, extras: [] as { key: string; value: JSONSnapshotLiteral }[] }
          : undefined;
        for (const key of extra) {
          const item = snapshot(value[key], depth + 1);
          if (item === undefined) return;
          source!.extras.push({ key, value: item });
        }
        const members: Extract<LiteralJSONProjection, { kind: "record" }>["props"] = [];
        for (const f of props) {
          const present = Object.hasOwn(value, f.name);
          const next = project(f.type, present ? value[f.name] : undefined, depth + 1);
          if (!next) return;
          members.push({ key: f.name, present, value: next });
        }
        return {
          kind: "record", id: type.shapeId, order: Math.max(order, 0), props: members,
          ...(source === undefined ? {} : { source }),
        };
      }
    }
  }

  // Call only on an already validated finite record graph.
  function needsOptionalSlots(type: IrType): boolean {
    if (type.kind === "record")
      return records.get(type.shapeId)!.fields.some((field) => needsOptionalSlots(field.type));
    if (type.kind === "union")
      return unions.get(type.unionId)!.arms.some((arm) => arm.kind === "undefinedT");
    return false;
  }

  function expr(e: IrExpr): boolean {
    if (e.kind === "jsonStringify" && e.type.kind === "string" && e.value.type.kind === "record") {
      const shapes = new Set<string>();
      if (eligible(e.value.type, shapes) && needsOptionalSlots(e.value.type)) {
        boxed.add(e);
        for (const id of shapes) active.add(id);
      }
    }
    if (
      e.kind === "dynCheck" &&
      e.type.kind === "record" &&
      e.value.kind === "libCall" &&
      e.value.fn === "json.parse" &&
      e.value.args.length === 1
    ) {
      const source = e.value.args[0]!;
      const text = source.kind === "strLit" ? source.value
        : source.kind === "varRef" ? (literalReads ??= dominatingStringLiterals(mod)).get(source)
        : undefined;
      const shapes = new Set<string>();
      if (eligible(e.type, shapes) && needsOptionalSlots(e.type)) {
        if (text !== undefined && text.length <= 65535) {
          let result: LiteralJSONProjection | undefined;
          try { result = project(e.type, JSON.parse(text)); } catch { /* emit refusal as before */ }
          if (result) {
            parsed.set(e, result);
            trackSource(result);
            for (const id of shapes) active.add(id);
          }
        } else if (
          text === undefined && source.type.kind === "string" &&
          [...shapes].every((id) => keys(records.get(id)!)!.props.every(
            (f) => /^[A-Za-z_$][A-Za-z_$0-9]*$/.test(f.name),
          ))
        ) {
          // Preserve the effect of reading the source and use one checked
          // JSON parse for both native fields and the independent source
          // object's own-key layout.
          runtime.set(e, { input: source, target: e.type });
          for (const id of shapes) {
            active.add(id);
            sourceShapes.add(id);
          }
        }
      }
    }
    return everyExprChild(e, expr, stmt);
  }
  function stmt(s: IrStmt): boolean {
    return everyStmtChild(s, expr, stmt);
  }
  for (const f of mod.functions) f.body.every(stmt);
  return { parsed, runtime, boxed, active, sourceShapes };
}
