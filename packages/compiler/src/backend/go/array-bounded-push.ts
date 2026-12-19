import type { IrExpr, IrModule } from "../../ir/ir.js";
import { straightInitializer, unwrapStraightStatement } from "./set-array-seed.js";

type Scalar = "f64" | "bool" | "string";
type ArrayBound = { id: string; element: Scalar; length: number };
const isScalar = (kind: string): kind is Scalar =>
  kind === "f64" || kind === "bool" || kind === "string";
const plainOperand = (e: IrExpr): boolean =>
  e.kind === "numLit" || e.kind === "boolLit" || e.kind === "strLit" || e.kind === "varRef";

function knownHarmless(e: IrExpr, bound: ArrayBound, seedProof: ReadonlySet<IrExpr>): boolean {
  if (plainOperand(e)) return e.kind !== "varRef" || e.localId !== bound.id;
  if (e.kind === "setNew") return e.seed?.kind === "varRef" && seedProof.has(e);
  if (e.kind === "arrIntrinsic")
    return e.method === "length" && e.args.length === 0 && e.receiver.kind === "varRef";
  if (e.kind === "setIntrinsic")
    return (
      (e.method === "size" || e.method === "has") &&
      knownHarmless(e.receiver, bound, seedProof) &&
      e.args.every((arg) => knownHarmless(arg, bound, seedProof))
    );
  return (
    e.kind === "intrinsic" &&
    e.name === "console.log" &&
    e.args.every((arg) => knownHarmless(arg, bound, seedProof))
  );
}

/** Admit literal-capacity push only on a known fresh scalar array.
 * Unproved reentry, escape, mutation or control flow forgets the bound.
 * This does not implement RangeError for potentially overflowing arrays. */
export function proveBoundedArrayPush(
  mod: IrModule,
  seedProof: ReadonlySet<IrExpr>,
  freshLimit: (e: IrExpr) => number | undefined,
) {
  const proven = new Set<IrExpr>();
  if (mod.prototypeOverrideArrayKinds?.length) return proven;
  for (const f of mod.functions) {
    let bound: ArrayBound | undefined;
    for (const stmt of f.body) {
      const init = straightInitializer(stmt);
      if (
        init?.value.type.kind === "array" &&
        isScalar(init.value.type.elem.kind) &&
        !init.value.type.optionalElements
      ) {
        const e = init.value;
        const length =
          e.kind === "arrayLit" &&
          !e.spreads?.length &&
          e.elems.every((item) => isScalar(item.type.kind))
            ? e.elems.length
            : e.kind === "call"
              ? freshLimit(e)
              : undefined;
        if (length !== undefined) {
          bound = { id: init.localId, length, element: init.value.type.elem.kind };
          continue;
        }
      }
      if (bound === undefined) continue;
      const s = unwrapStraightStatement(stmt);
      const direct = s.kind === "exprStmt" ? s.expr : undefined;
      const current = bound;
      if (
        direct?.kind === "arrIntrinsic" &&
        direct.method === "push" &&
        direct.type.kind === "f64" &&
        direct.receiver.kind === "varRef" &&
        direct.receiver.localId === current.id &&
        direct.receiver.type.kind === "array" &&
        direct.receiver.type.elem.kind === current.element &&
        direct.args.every((arg) => arg.type.kind === current.element && plainOperand(arg)) &&
        current.length + direct.args.length <= 4294967295
      ) {
        proven.add(direct);
        bound.length += direct.args.length;
        continue;
      }
      if (
        (direct !== undefined && knownHarmless(direct, current, seedProof)) ||
        (init !== undefined &&
          init.localId !== current.id &&
          knownHarmless(init.value, current, seedProof))
      )
        continue;
      bound = undefined;
    }
  }
  return proven;
}
