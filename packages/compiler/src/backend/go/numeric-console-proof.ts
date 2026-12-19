import type { IrExpr, IrModule, IrStmt } from "../../ir/ir.js";

/** The pinned numeric or boolean optional formatter cannot introduce a
 * percent character from either the scalar or the undefined arm. */
export function numericConsoleProof(mod: IrModule) {
  const functions = new Map(mod.functions.map((f) => [f.name, f]));
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  return (e: IrExpr): boolean => {
    if (
      e.kind !== "call" ||
      !e.callee.startsWith("%util.fmtv.") ||
      e.args.length !== 1 ||
      e.type.kind !== "string"
    )
      return false;
    const input = e.args[0];
    if (input?.type.kind !== "union") return false;
    const shape = unions.get(input.type.unionId);
    if (shape?.discriminant || shape?.arms.length !== 2) return false;
    const tag = shape.arms.findIndex((a) => a.kind === "f64" || a.kind === "bool");
    const member = shape.arms[tag];
    if (!member || shape.arms[1 - tag]?.kind !== "undefinedT") return false;
    const f = functions.get(e.callee),
      param = f?.params[0];
    if (
      !f ||
      f.async ||
      f.generator ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.tier === "dynamic" ||
      f.params.length !== 1 ||
      f.returnType.kind !== "string" ||
      param?.type.kind !== "union" ||
      param.type.unionId !== shape.id ||
      f.body.length !== 3
    )
      return false;
    const id = param.localId;
    const pattern = (s: IrStmt | undefined, expected: number) => {
      if (
        s?.kind !== "if" ||
        s.cond.kind !== "unionIsTag" ||
        s.cond.unionId !== shape.id ||
        s.cond.tag !== expected ||
        s.cond.negated ||
        s.cond.value.kind !== "varRef" ||
        s.cond.value.localId !== id ||
        s.then.length !== 1 ||
        s.else_ !== null ||
        s.then[0]?.kind !== "return" ||
        s.then[0].awaited
      )
        return undefined;
      return s.then[0].value ?? undefined;
    };
    const onValue = pattern(f.body[0], tag),
      onMissing = pattern(f.body[1], 1 - tag),
      tail = f.body[2];
    const scalar =
      member.kind === "f64" &&
      onValue?.kind === "libCall" &&
      onValue.fn === "insp.f64" &&
      onValue.args.length === 1
        ? onValue.args[0]
        : member.kind === "bool" && onValue?.kind === "toString"
          ? onValue.operand
          : undefined;
    return (
      onValue?.type.kind === "string" &&
      scalar?.kind === "unionNarrow" &&
      scalar.unionId === shape.id &&
      scalar.tag === tag &&
      scalar.type.kind === member.kind &&
      scalar.value.kind === "varRef" &&
      scalar.value.localId === id &&
      onMissing?.kind === "strLit" &&
      onMissing.value === "undefined" &&
      tail?.kind === "return" &&
      !tail.awaited &&
      tail.value?.kind === "strLit" &&
      tail.value.value === ""
    );
  };
}
