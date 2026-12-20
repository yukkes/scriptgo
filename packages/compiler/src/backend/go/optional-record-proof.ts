import { type IrFunction, type IrModule, type IrType } from "../../ir/ir.js";

export function optionalRecordTag(arms: readonly IrType[]): number | undefined {
  if (arms.length !== 2) return;
  const tag = arms.findIndex((a) => a.kind === "record");
  if (tag >= 0 && arms[1 - tag]?.kind === "undefinedT") return tag;
}

export function nativeScalarArray(t: IrType): boolean {
  return (
    t.kind === "array" && !t.optionalElements && ["f64", "bool", "string"].includes(t.elem.kind)
  );
}

export function optionalArrayTag(arms: readonly IrType[]): number | undefined {
  if (arms.length !== 2) return;
  const tag = arms.findIndex(nativeScalarArray);
  if (tag >= 0 && arms[1 - tag]?.kind === "undefinedT") return tag;
}

export function optionalPlainReferenceTag(arms: readonly IrType[]): number | undefined {
  return optionalRecordTag(arms) ?? optionalArrayTag(arms);
}

export function onceEnteredInitializer(mod: IrModule): IrFunction | undefined {
  // A candidate module initializer is the sole direct call of the entry
  // thunk, and neither can be called through another IR occurrence.
  const entry = mod.functions.find((fn) => fn.name === mod.entry);
  const entryStmt = entry?.body[0];
  const call =
    entryStmt?.kind === "exprStmt" && entryStmt.expr.kind === "call" ? entryStmt.expr : undefined;
  let initializer: IrFunction | undefined;
  if (
    entry?.body.length === 1 &&
    !entry.async &&
    !entry.generator &&
    !entry.tier &&
    entry.params.length === 0 &&
    !entry.captures?.length &&
    entry.returnType.kind === "void" &&
    call?.callee.startsWith("%init.") &&
    call.args.length === 0 &&
    call.type.kind === "void"
  ) {
    let entryReferences = 0;
    let initReferences = 0;
    function count(value: unknown) {
      if (value === entry!.name) entryReferences++;
      if (value === call!.callee) initReferences++;
      if (value !== null && typeof value === "object") Object.values(value).forEach(count);
    }
    count(mod);
    if (entryReferences === 2 && initReferences === 2) {
      const candidate = mod.functions.find((fn) => fn.name === call.callee);
      if (
        candidate?.params.length === 0 &&
        !candidate.captures?.length &&
        !candidate.async &&
        !candidate.generator &&
        !candidate.tier &&
        candidate.returnType.kind === "void"
      )
        initializer = candidate;
    }
  }
  return initializer;
}
