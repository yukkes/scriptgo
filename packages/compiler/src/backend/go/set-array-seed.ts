import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Seed = Extract<IrExpr, { kind: "setNew" }>;
type Key = "f64" | "string";

function denseLiteral(e: IrExpr | null | undefined, element: Key): boolean {
  return (
    e?.kind === "arrayLit" &&
    e.type.kind === "array" &&
    !e.type.optionalElements &&
    e.type.elem.kind === element &&
    !e.spreads?.length &&
    e.elems.every((value) => value.type.kind === element)
  );
}

function returnedDense(f: IrFunction | undefined, element: Key): boolean {
  if (
    f === undefined ||
    f.async ||
    f.generator ||
    f.tier ||
    f.jsEntry ||
    f.captures?.length ||
    f.classCaptures?.length ||
    f.body.length !== 1
  )
    return false;
  const body = f.body[0];
  return body?.kind === "return" && !body.awaited && denseLiteral(body.value, element);
}

export function unwrapStraightStatement(s: IrStmt): IrStmt {
  while (s.kind === "block" && !s.labels?.length && s.body.length === 1) s = s.body[0]!;
  return s;
}

export function straightInitializer(s: IrStmt): { localId: string; value: IrExpr } | undefined {
  const next = unwrapStraightStatement(s);
  if (next.kind === "varDecl" && next.init !== null)
    return { localId: next.localId, value: next.init };
  if (next.kind === "assign") return next;
  return undefined;
}

function key(e: Seed): Key | undefined {
  if (e.type.kind !== "set") return undefined;
  const kind = e.type.elem.kind;
  if (
    (kind === "f64" || kind === "string") &&
    e.seed?.type.kind === "array" &&
    !e.seed.type.optionalElements &&
    e.seed.type.elem.kind === kind
  )
    return kind;
  return undefined;
}

/** This proof admits two density-preserving expressions beyond a literal:
 * a direct known fresh dense return, or a simple seed borrowed in the
 * next statement immediately after it was allocated. A previous mutation,
 * call, branch or alias makes the latter unproven rather than treating
 * holes or explicit undefined as false or zero. */
export function proveDenseSetSeeds(mod: IrModule): ReadonlySet<Seed> {
  const proofs = new Set<Seed>();
  if (mod.prototypeOverrideArrayKinds?.length) return proofs;
  const declarations = new Map(mod.functions.map((fn) => [fn.name, fn]));
  function walk(e: IrExpr): boolean {
    if (e.kind === "setNew" && e.seed?.kind === "call") {
      const kind = key(e);
      if (kind !== undefined && returnedDense(declarations.get(e.seed.callee), kind)) proofs.add(e);
    }
    return everyExprChild(e, walk, walkStmt);
  }
  function walkStmt(s: IrStmt): boolean {
    return everyStmtChild(s, walk, walkStmt);
  }
  for (const fn of mod.functions) {
    // An adjacent initializer and construction in a straight-line list
    // have no intervening operation. Never look through a labeled block.
    for (let i = 1; i < fn.body.length; i++) {
      const previous = straightInitializer(fn.body[i - 1]!);
      const current = straightInitializer(fn.body[i]!)?.value;
      if (
        previous !== undefined &&
        current?.kind === "setNew" &&
        current.seed?.kind === "varRef" &&
        current.seed.localId === previous.localId
      ) {
        const kind = key(current);
        if (kind !== undefined && denseLiteral(previous.value, kind)) proofs.add(current);
      }
    }
    fn.body.every(walkStmt);
  }
  return proofs;
}
