import type { IrExpr, IrType, IrUnionDef } from "../../ir/ir.js";
import { standardErrorType } from "./value-completion.js";

type ScalarDynamicArm = {
  tag: string;
  description: string;
  read?: string;
};

const arms: ReadonlyMap<IrType["kind"], ScalarDynamicArm> = new Map([
  ["f64", { tag: "NumberTag", description: "number", read: "NarrowNumber" }],
  ["bool", { tag: "BooleanTag", description: "boolean", read: "NarrowBoolean" }],
  ["string", { tag: "TextTag", description: "string", read: "NarrowText" }],
  ["nullT", { tag: "NullTag", description: "null" }],
  ["undefinedT", { tag: "UndefinedTag", description: "undefined" }],
]);

type Conversion =
  | {
      kind: "primitive";
      helper: "CheckedDynamicNumber" | "CheckedDynamicBoolean" | "CheckedDynamicText";
    }
  | { kind: "union"; def: IrUnionDef; arms: readonly ScalarDynamicArm[] }
  | { kind: "error"; errorClass: NonNullable<ReturnType<typeof standardErrorType>> };

export type CheckedDynamic = Conversion & { value: IrExpr; path: string };

/** The ordinary checked scalar boundary. Reference adoption, views and
 * inferred/declared origin diagnostics are distinct observable contracts. */
export function checkedDynamicConversion(
  e: IrExpr,
  unions: ReadonlyMap<string, IrUnionDef>,
): CheckedDynamic | undefined {
  if (
    e.kind !== "dynCheck" ||
    e.value.type.kind !== "dyn" ||
    e.adopt ||
    e.exact ||
    e.partialView ||
    e.origin !== undefined ||
    e.inferredSite !== undefined
  )
    return;
  let path = "$";
  if (e.pathIndex !== undefined) {
    if (!Number.isSafeInteger(e.pathIndex) || e.pathIndex < 0) return;
    path += `[${e.pathIndex}]`;
  } else {
    const key =
      e.pathKey ??
      (e.value.kind === "dynKeyGet" && e.value.key.kind === "strLit"
        ? e.value.key.value
        : undefined);
    // Upstream stores paths in C strings; keep embedded NUL and malformed
    // UTF-16 key spelling outside this exact rendering lane.
    if (key !== undefined) {
      if (/\0|[\uD800-\uDFFF]/u.test(key)) return;
      path += `.${key}`;
    }
  }
  const operand = { path, value: e.value };
  switch (e.type.kind) {
    case "f64":
      return { ...operand, kind: "primitive", helper: "CheckedDynamicNumber" };
    case "bool":
      return { ...operand, kind: "primitive", helper: "CheckedDynamicBoolean" };
    case "string":
      return { ...operand, kind: "primitive", helper: "CheckedDynamicText" };
    case "object": {
      const errorClass = standardErrorType(e.type.className);
      if (errorClass !== "Error") return;
      return { ...operand, kind: "error", errorClass };
    }
    case "union": {
      const def = unions.get(e.type.unionId);
      if (
        def === undefined ||
        def.discriminant ||
        def.arms.length < 2 ||
        def.arms.length > arms.size
      )
        return;
      const scalarArms = def.arms.map((arm) => arms.get(arm.kind));
      if (
        scalarArms.some((arm) => arm === undefined) ||
        new Set(scalarArms).size !== scalarArms.length
      )
        return;
      return { ...operand, kind: "union", def, arms: scalarArms as ScalarDynamicArm[] };
    }
  }
}
