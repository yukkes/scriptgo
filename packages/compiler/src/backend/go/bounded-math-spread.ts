import type { IrExpr, IrFunction, IrModule, IrStmt, IrType } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { unwrapStraightStatement } from "./set-array-seed.js";

type Fold = Extract<IrExpr, { kind: "libCall" }>;
type Site = { owner: string; index: number };
type Binding = {
  writes: number;
  escaped: boolean;
  origin?: Site;
  reads: { at: Site; fold: Fold }[];
};
// Avoid the host argument-count cliff instead of silently accepting
// arbitrary array lengths as a drop-in for a Node spread call.
const maxLength = 256;

const numericArray = (type: IrType): boolean =>
  type.kind === "array" && !type.optionalElements && type.elem.kind === "f64";

const denseLiteral = (e: IrExpr | null | undefined): boolean =>
  e?.kind === "arrayLit" &&
  numericArray(e.type) &&
  !e.spreads?.length &&
  e.elems.length <= maxLength &&
  e.elems.every((el) => el.type.kind === "f64");

function freshDense(f: IrFunction | undefined): boolean {
  if (
    f === undefined ||
    !numericArray(f.returnType) ||
    f.async ||
    f.generator ||
    f.tier ||
    f.jsEntry ||
    f.captures?.length ||
    f.classCaptures?.length ||
    f.body.length !== 1
  )
    return false;
  const ret = f.body[0];
  return ret?.kind === "return" && !ret.awaited && denseLiteral(ret.value);
}

/** Read-only numeric spread consumers share the same origin/density proof.
 * A JS hole or present undefined must not be silently projected as zero;
 * accept only a bounded allocation with no escape or intervening write. */
export function proveBoundedNumberSpreads(mod: IrModule): ReadonlySet<Fold> {
  const proof = new Set<Fold>();
  if (mod.prototypeOverrideArrayKinds?.length) return proof;
  const fresh = new Set(mod.functions.filter(freshDense).map((f) => f.name));
  const bindings: Binding[] = [];
  function create(): Binding {
    const binding = { writes: 0, escaped: false, reads: [] };
    bindings.push(binding);
    return binding;
  }
  const globals = new Map<string, Binding>();
  for (const g of mod.globals ?? []) if (numericArray(g.type)) globals.set(g.id, create());
  for (const fn of mod.functions) {
    const scoped = new Map<string, Binding>();
    for (const l of fn.locals) if (numericArray(l.type)) scoped.set(l.id, create());
    const binding = (id: string) => scoped.get(id) ?? globals.get(id);
    for (const [index, top] of fn.body.entries()) {
      const at = { owner: fn.name, index };
      const straight = unwrapStraightStatement(top);
      function expr(e: IrExpr): boolean {
        if (
          e.kind === "libCall" &&
          (((e.fn === "math.maxArr" || e.fn === "math.minArr") && e.type.kind === "f64") ||
            (e.fn === "string.fromCharCode" && e.type.kind === "string")) &&
          e.args.length === 1 &&
          e.args[0] !== undefined &&
          numericArray(e.args[0].type)
        ) {
          const source = e.args[0];
          if (denseLiteral(source) || (source.kind === "call" && fresh.has(source.callee)))
            proof.add(e);
          if (source.kind === "varRef") {
            const fact = binding(source.localId);
            if (fact !== undefined) fact.reads.push({ at, fold: e });
            return true;
          }
        }
        if (e.kind === "varRef") {
          const fact = binding(e.localId);
          if (fact !== undefined) fact.escaped = true;
        } else if (e.kind === "assignExpr") {
          const fact = binding(e.localId);
          if (fact !== undefined) fact.writes++;
        } else if (e.kind === "closure") {
          for (const id of e.captures) {
            const fact = binding(id);
            if (fact !== undefined) fact.escaped = true;
          }
        }
        return everyExprChild(e, expr, stmt);
      }
      function stmt(s: IrStmt): boolean {
        if (s.kind === "varDecl" || s.kind === "assign" || s.kind === "forOf") {
          const fact = binding(s.localId);
          if (fact !== undefined) {
            fact.writes++;
            const value = s.kind === "assign" ? s.value : s.kind === "varDecl" ? s.init : null;
            if (s === straight && denseLiteral(value)) fact.origin = at;
          }
        }
        return everyStmtChild(s, expr, stmt);
      }
      stmt(top);
    }
  }
  for (const b of bindings) {
    const origin = b.origin;
    if (
      origin !== undefined &&
      b.writes === 1 &&
      !b.escaped &&
      b.reads.every(({ at }) => at.owner === origin.owner && at.index > origin.index)
    ) {
      for (const { fold } of b.reads) proof.add(fold);
    }
  }
  return proof;
}
