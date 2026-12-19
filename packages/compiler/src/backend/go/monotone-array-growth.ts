import type { IrExpr, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";
import { straightInitializer, unwrapStraightStatement } from "./set-array-seed.js";

const read = (e: IrExpr | null | undefined, id: string) => e?.kind === "varRef" && e.localId === id;
const lit = (e: IrExpr | null | undefined, n: number) => e?.kind === "numLit" && e.value === n;
const denseNum = (e: IrExpr) =>
  e.type.kind === "array" && e.type.elem.kind === "f64" && !e.type.optionalElements;
const integer = (e: IrExpr | null | undefined): e is Extract<IrExpr, { kind: "numLit" }> =>
  e?.kind === "numLit" && Number.isSafeInteger(e.value) && Math.abs(e.value) <= 1_000_000;

/** Prove live dense iteration with an explicitly bounded monotone append.
 * No alias can insert holes, and each starting value feeds a finite
 * increasing chain below the fixed integer condition. */
export function proveMonotoneArrayGrowth(mod: IrModule) {
  const reads = new Set<IrExpr>();
  const pushes = new Set<IrExpr>();
  if (mod.prototypeOverrideArrayKinds?.length) return { reads, pushes };
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  type Candidate = {
    initializer: IrStmt;
    permitted: Set<IrExpr>;
    read: IrExpr;
    push: IrExpr;
    invalid: boolean;
  };
  const plans = new Map<string, Candidate | null>();
  for (const owner of mod.functions) {
    for (const [i, s] of owner.body.entries()) {
      if (s.kind !== "block" || s.labels?.length || s.body.length !== 2 || i === 0) continue;
      const [iter, loop] = s.body;
      const initial = straightInitializer(owner.body[i - 1]!);
      const source = initial?.value;
      if (
        initial === undefined ||
        source?.kind !== "arrayLit" ||
        !denseNum(source) ||
        source.spreads?.length ||
        source.elems.length > 256 ||
        !source.elems.every(integer) ||
        iter?.kind !== "varDecl" ||
        !iter.localId.startsWith("%arrayIterator.") ||
        iter.init?.kind !== "varRef" ||
        iter.init.localId !== initial.localId ||
        !denseNum(iter.init) ||
        loop?.kind !== "for" ||
        loop.labels?.length ||
        loop.body.length < 2
      )
        continue;
      const id = initial.localId;
      const initializer = unwrapStraightStatement(owner.body[i - 1]!);
      const array = globals.get(id) ?? owner.locals.find((l) => l.id === id);
      if (!array || array.mutable || array.tdz || ("boxed" in array && array.boxed)) continue;

      const { init, cond, update, body } = loop;
      if (
        init?.kind !== "varDecl" ||
        !init.localId.startsWith("%arrayCursor.") ||
        !lit(init.init, 0) ||
        cond?.kind !== "bin" ||
        cond.op !== "<" ||
        !read(cond.left, init.localId) ||
        cond.right.kind !== "arrIntrinsic" ||
        cond.right.method !== "length" ||
        cond.right.args.length !== 0 ||
        !read(cond.right.receiver, iter.localId) ||
        update?.kind !== "assign" ||
        update.localId !== init.localId ||
        update.initializes ||
        update.value.kind !== "bin" ||
        update.value.op !== "+" ||
        !read(update.value.left, init.localId) ||
        !lit(update.value.right, 1)
      )
        continue;
      const [binding, guard, ...tail] = body;
      if (
        binding?.kind !== "varDecl" ||
        binding.init?.kind !== "arrayGet" ||
        binding.init.type.kind !== "f64" ||
        !read(binding.init.arr, iter.localId) ||
        !read(binding.init.index, init.localId) ||
        guard?.kind !== "if" ||
        guard.else_ !== null ||
        guard.then.length !== 1 ||
        guard.cond.kind !== "bin" ||
        guard.cond.op !== "<" ||
        !read(guard.cond.left, binding.localId) ||
        !integer(guard.cond.right)
      )
        continue;
      const growth = guard.then[0];
      if (
        growth?.kind !== "exprStmt" ||
        growth.expr.kind !== "arrIntrinsic" ||
        growth.expr.method !== "push" ||
        growth.expr.type.kind !== "f64" ||
        !read(growth.expr.receiver, id) ||
        !denseNum(growth.expr.receiver) ||
        growth.expr.args.length !== 1
      )
        continue;
      const step = growth.expr.args[0];
      if (
        step?.kind !== "bin" ||
        step.op !== "+" ||
        step.type.kind !== "f64" ||
        !read(step.left, binding.localId) ||
        !integer(step.right) ||
        step.right.value <= 0
      )
        continue;
      if (
        !tail.every(
          (s) =>
            s.kind === "exprStmt" &&
            s.expr.kind === "intrinsic" &&
            s.expr.name === "console.log" &&
            s.expr.args.every(
              (e) =>
                e.kind === "strLit" ||
                e.kind === "numLit" ||
                e.kind === "boolLit" ||
                read(e, binding.localId),
            ),
        )
      )
        continue;

      // Every seed begins a separate monotone chain; an integer step moves
      // strictly towards the fixed guard threshold. Check an explicit safe
      // capacity before admitting a path through Array.push.
      const threshold = guard.cond.right.value;
      const increment = step.right.value;
      let upper = source.elems.length;
      for (const seed of source.elems) {
        if (!integer(seed)) return { reads, pushes };
        upper += Math.max(0, Math.ceil((threshold - seed.value) / increment));
      }
      if (upper > 1_000_000) continue;
      if (plans.has(id)) {
        plans.set(id, null);
      } else {
        plans.set(id, {
          initializer,
          permitted: new Set([iter.init, growth.expr.receiver]),
          read: binding.init,
          push: growth.expr,
          invalid: false,
        });
      }
    }
  }
  if (plans.size > 0) {
    const invalidate = (id: string) => {
      const p = plans.get(id);
      if (p) p.invalid = true;
    };
    const e = (node: IrExpr): boolean => {
      if (node.kind === "varRef" || node.kind === "assignExpr" || node.kind === "incDec") {
        const p = plans.get(node.localId);
        if (p && !p.permitted.has(node)) p.invalid = true;
      }
      if (node.kind === "closure" || node.kind === "classRef") node.captures?.forEach(invalidate);
      if (
        node.kind === "arrIntrinsic" &&
        node.method === "length" &&
        node.args.length === 0 &&
        node.receiver.kind === "varRef" &&
        plans.has(node.receiver.localId)
      )
        return true;
      return everyExprChild(node, e, t);
    };
    const t = (node: IrStmt): boolean => {
      if ("localId" in node) {
        const p = plans.get(node.localId);
        if (p && node !== p.initializer) p.invalid = true;
      }
      if (node.kind === "tryCatch" && node.catchLocalId !== null) invalidate(node.catchLocalId);
      return everyStmtChild(node, e, t);
    };
    for (const f of mod.functions) {
      for (const c of [...(f.captures ?? []), ...(f.classCaptures ?? [])]) invalidate(c.localId);
      f.body.every(t);
    }
    for (const p of plans.values())
      if (p && !p.invalid) {
        reads.add(p.read);
        pushes.add(p.push);
      }
  }
  return { reads, pushes };
}
