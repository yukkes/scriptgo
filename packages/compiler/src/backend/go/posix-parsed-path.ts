import type { IrFunction } from "../../ir/ir.js";

const names = ["root", "dir", "base", "ext", "name"] as const;

/** Recognize the actual typed frontend adapter. This may bypass its
 * temporary array because all five scalar slots are immediately copied
 * from one path.parse result into the fresh record. */
export function typedParsedPath(fn: IrFunction) {
  if (
    !fn.name.startsWith("%path.parse.") ||
    fn.returnType.kind !== "record" ||
    fn.async ||
    fn.generator ||
    fn.jsEntry ||
    fn.tier ||
    fn.captures?.length ||
    fn.classCaptures?.length ||
    fn.params.length !== 1 ||
    fn.body.length !== 2
  )
    return undefined;
  const initial = fn.body[0];
  const ret = fn.body[1];
  const param = fn.params[0];
  if (
    param?.type.kind !== "string" ||
    initial?.kind !== "varDecl" ||
    initial.init?.kind !== "libCall" ||
    (initial.init.fn !== "path.parse" && initial.init.fn !== "path.win32Parse") ||
    initial.init.type.kind !== "array" ||
    initial.init.type.elem.kind !== "string" ||
    initial.init.type.optionalElements ||
    initial.init.args.length !== 1 ||
    initial.init.args[0]?.kind !== "varRef" ||
    initial.init.args[0].localId !== param.localId ||
    initial.init.args[0].type.kind !== "string" ||
    ret?.kind !== "return" ||
    ret.awaited ||
    ret.value?.kind !== "recordLit" ||
    ret.value.type.kind !== "record" ||
    ret.value.type.shapeId !== fn.returnType.shapeId ||
    ret.value.fields.length !== names.length
  )
    return undefined;
  const seen = new Set<number>();
  const fields: { name: string; index: number }[] = [];
  for (const { name, value } of ret.value.fields) {
    if (
      value.kind !== "arrayGet" ||
      value.type.kind !== "string" ||
      value.arr.kind !== "varRef" ||
      value.arr.localId !== initial.localId ||
      value.arr.type.kind !== "array" ||
      value.arr.type.elem.kind !== "string" ||
      value.index.kind !== "numLit" ||
      names[value.index.value] !== name ||
      seen.has(value.index.value)
    )
      return undefined;
    seen.add(value.index.value);
    fields.push({ name, index: value.index.value });
  }
  return {
    shapeId: fn.returnType.shapeId,
    fields,
    family: initial.init.fn === "path.parse" ? "pathposix" : "pathwin32",
  } as const;
}
