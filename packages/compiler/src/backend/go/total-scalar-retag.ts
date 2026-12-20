import {
  type IrExpr,
  type IrFunction,
  type IrModule,
  type IrType,
  typeEquals,
} from "../../ir/ir.js";

const scalar = (t: IrType) => ["f64", "bool", "string", "undefinedT", "nullT"].includes(t.kind);
const ref = (e: IrExpr, id: string, t: IrType) =>
  e.kind === "varRef" && e.localId === id && typeEquals(e.type, t);

/**
 * The upstream checked retag helper guards each possible source tag. For a
 * total mapping between scalar/unit unions, the synthetic invalid-tag throw
 * isn't a JavaScript edge. Use the same total unionRetype IR that Go already
 * handles, preserving one original evaluation of the argument.
 */
export function normalizeTotalScalarRetags(mod: IrModule): IrModule {
  const unions = new Map((mod.unions ?? []).map((u) => [u.id, u]));
  function rewrite(f: IrFunction): IrFunction {
    const p = f.params[0];
    if (
      !p ||
      f.params.length !== 1 ||
      f.returnType.kind !== "union" ||
      p.type.kind !== "union" ||
      !f.name.startsWith("%union.retag.") ||
      f.async ||
      f.generator ||
      f.tier ||
      f.captures?.length ||
      f.classCaptures?.length ||
      f.locals.some((l) => l.boxed || l.tdz)
    )
      return f;
    const from = unions.get(p.type.unionId),
      to = unions.get(f.returnType.unionId);
    if (
      !from ||
      from.discriminant ||
      !from.arms.every(scalar) ||
      !to ||
      to.discriminant ||
      !to.arms.every(scalar) ||
      f.body.length !== from.arms.length + 1
    )
      return f;
    const tags = new Map<number, number>();
    for (const s of f.body.slice(0, -1)) {
      if (
        s.kind !== "if" ||
        s.else_ !== null ||
        s.then.length !== 1 ||
        s.cond.kind !== "unionIsTag" ||
        s.cond.negated ||
        s.cond.unionId !== from.id ||
        !ref(s.cond.value, p.localId, p.type) ||
        tags.has(s.cond.tag)
      )
        return f;
      const arm = from.arms[s.cond.tag],
        r = s.then[0];
      if (
        !arm ||
        r?.kind !== "return" ||
        r.awaited ||
        !r.value ||
        !typeEquals(r.value.type, f.returnType)
      )
        return f;
      const v = r.value;
      if (
        v.kind === "unionRetype" &&
        v.fromId === from.id &&
        v.unionId === to.id &&
        ref(v.value, p.localId, p.type)
      ) {
        // A lane valid only under the guard may carry other out-of-range
        // tags. The combined synthetic value must cover exactly every arm.
        const t = v.tags[s.cond.tag];
        if (t === undefined || !to.arms[t] || !typeEquals(arm, to.arms[t]!)) return f;
        tags.set(s.cond.tag, t);
      } else if (
        v.kind === "unionWrap" &&
        v.unionId === to.id &&
        to.arms[v.tag] &&
        typeEquals(arm, to.arms[v.tag]!) &&
        typeEquals(v.value.type, arm)
      ) {
        const value = v.value;
        if (arm.kind === "undefinedT" || arm.kind === "nullT") {
          if (
            value.kind !== "unitLit" ||
            (value.unit === "undefined") !== (arm.kind === "undefinedT")
          )
            return f;
        } else if (
          value.kind !== "unionNarrow" ||
          value.unionId !== from.id ||
          value.tag !== s.cond.tag ||
          !ref(value.value, p.localId, p.type)
        )
          return f;
        tags.set(s.cond.tag, v.tag);
      } else return f;
    }
    const invalid = f.body.at(-1);
    if (tags.size !== from.arms.length || invalid?.kind !== "throw") return f;
    return {
      ...f,
      body: [
        {
          kind: "return",
          loc: f.loc,
          value: {
            kind: "unionRetype",
            fromId: from.id,
            unionId: to.id,
            tags: from.arms.map((_, i) => tags.get(i)!),
            value: { kind: "varRef", localId: p.localId, type: p.type, loc: f.loc },
            type: f.returnType,
            loc: f.loc,
          },
        },
      ],
    };
  }
  return { ...mod, functions: mod.functions.map(rewrite) };
}
