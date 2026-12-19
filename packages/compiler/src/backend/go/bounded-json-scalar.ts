import type { IrExpr } from "../../ir/ir.js";

const maxUnits = Math.floor((16 * 1024 * 1024 - 2) / 6);

function index(e: IrExpr | undefined): number | undefined {
  if (e?.kind === "numLit" && Number.isFinite(e.value) && e.value >= 0) return Math.trunc(e.value);
  return;
}

/** Prove a small upper bound in UTF-16 units, not in UTF-8 bytes. A
 * truncated runtime text may be unbounded before the truncation. */
export function boundedTextUnits(root: IrExpr): number | undefined {
  let budget = 128;
  function bound(e: IrExpr): number | undefined {
    if (--budget < 0 || e.type.kind !== "string") return;
    switch (e.kind) {
      case "strLit":
        return e.value.length;
      case "strConcat": {
        const a = bound(e.left);
        const b = bound(e.right);
        return a === undefined || b === undefined ? undefined : a + b;
      }
      case "ternary": {
        const a = bound(e.then);
        const b = bound(e.else_);
        return a === undefined || b === undefined ? undefined : Math.max(a, b);
      }
      case "toString":
        if (e.operand.type.kind === "f64") return 32;
        if (e.operand.type.kind === "bool") return 5;
        return;
      case "strIntrinsic":
        if (e.method === "charAt") return 1;
        if (e.method === "slice" || e.method === "substring") {
          const a = index(e.args[0]);
          const b = index(e.args[1]);
          if (a !== undefined && b !== undefined)
            return e.method === "slice" ? Math.max(b - a, 0) : Math.abs(b - a);
          return bound(e.receiver);
        }
        if (
          e.method === "trim" ||
          e.method === "trimStart" ||
          e.method === "trimEnd" ||
          e.method === "toWellFormed"
        )
          return bound(e.receiver);
        return;
      default:
        return;
    }
  }
  return bound(root);
}

/** JSON can expand a single UTF-16 unit to a six-unit escape. Keep
 * dynamic lengths, replacers and nonprimitive roots out of this lane. */
export function boundedJSONScalar(e: IrExpr): boolean {
  if (
    e.kind !== "jsonStringify" ||
    e.indent !== undefined ||
    e.circular ||
    e.type.kind !== "string"
  )
    return false;
  if (e.value.type.kind === "f64" || e.value.type.kind === "bool") return true;
  if (e.value.kind === "unitLit" && e.value.unit === "null") return true;
  if (e.value.type.kind !== "string") return false;
  const length = boundedTextUnits(e.value);
  return length !== undefined && length <= maxUnits;
}
