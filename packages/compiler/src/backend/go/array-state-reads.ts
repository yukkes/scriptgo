import { type IrExpr, type IrModule, type IrStmt, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type State = { local: string; array: string; index: string };

function stateTest(e: IrExpr, local: string, expected?: 0 | 1 | 2): boolean {
  return (
    e.kind === "bin" &&
    e.op === "===" &&
    e.left.kind === "varRef" &&
    e.left.localId === local &&
    e.right.kind === "numLit" &&
    (expected === undefined ? [0, 1, 2].includes(e.right.value) : e.right.value === expected)
  );
}

function directArrayRead(e: IrExpr): Extract<IrExpr, { kind: "arrayGet" }> | undefined {
  const value = e.kind === "unionWrap" ? e.value : e;
  return value.kind === "arrayGet" ? value : undefined;
}

function guardedBranchRead(
  e: IrExpr,
  pureLocals: ReadonlySet<string>,
): Extract<IrExpr, { kind: "arrayGet" }> | undefined {
  const direct = directArrayRead(e);
  if (direct !== undefined) return direct;
  // Loading an argument happens before the callback runs. The proof can
  // reach that argument only through pure local reads, never through a
  // computed callee, receiver, coercion or earlier effectful argument.
  if (
    e.kind !== "callValue" ||
    e.callee.kind !== "varRef" ||
    !pureLocals.has(e.callee.localId) ||
    e.callee.type.kind !== "func" ||
    !typeEquals(e.type, e.callee.type.ret) ||
    e.receiver !== undefined ||
    e.untyped ||
    e.args.length !== e.callee.type.params.length
  )
    return undefined;
  const parameters = e.callee.type.params;
  let read: Extract<IrExpr, { kind: "arrayGet" }> | undefined;
  for (const [i, operand] of e.args.entries()) {
    const param = parameters[i];
    if (param === undefined || !typeEquals(operand.type, param)) return undefined;
    const get = directArrayRead(operand);
    if (get === undefined) {
      if (operand.kind !== "varRef" || !pureLocals.has(operand.localId)) return undefined;
    } else {
      if (read !== undefined) return undefined;
      read = get;
    }
  }
  return read;
}

/** The front end can save a slot state and immediately branch on it. No
 * fact survives a statement between that test and the first value load,
 * evaluation of any effectful call operand, or a change of either captured operand. */
export function proveImmediateArrayStateReads(mod: IrModule): ReadonlySet<IrExpr> {
  const counts = new Map<IrExpr, number>();
  const inline = new Set<IrExpr>();
  let pureLocals: ReadonlySet<string> = new Set();
  const sameOperand = (a: IrExpr, b: IrExpr) =>
    typeEquals(a.type, b.type) &&
    ((a.kind === "varRef" && b.kind === "varRef" && a.localId === b.localId) ||
      (a.kind === "numLit" && b.kind === "numLit" && Object.is(a.value, b.value)));
  const visitExpr = (e: IrExpr): boolean => {
    if (e.kind === "arrayGet") counts.set(e, (counts.get(e) ?? 0) + 1);
    if (
      e.kind === "ternary" &&
      e.cond.kind === "bin" &&
      e.cond.op === "===" &&
      e.cond.left.kind === "arrayState" &&
      e.cond.right.kind === "numLit" &&
      e.cond.right.value === 1
    ) {
      const guard = e.cond.left;
      const v = guardedBranchRead(e.then, pureLocals);
      if (
        v !== undefined &&
        v.arr.type.kind === "array" &&
        sameOperand(guard.arr, v.arr) &&
        sameOperand(guard.index, v.index) &&
        typeEquals(v.type, v.arr.type.elem)
      )
        inline.add(v);
    }
    return everyExprChild(e, visitExpr, visitStmt);
  };
  const visitStmt = (s: IrStmt): boolean => {
    if (
      s.kind === "if" &&
      s.cond.kind === "bin" &&
      s.cond.op === "===" &&
      s.cond.left.kind === "arrayState" &&
      s.cond.right.kind === "numLit" &&
      s.cond.right.value === 1
    ) {
      const guard = s.cond.left;
      const first = s.then[0];
      const get =
        first?.kind === "varDecl" && first.init?.kind === "arrayGet"
          ? first.init
          : first?.kind === "exprStmt" && first.expr.kind === "callValue"
            ? guardedBranchRead(first.expr, pureLocals)
            : undefined;
      // A split callback can consume the value directly in the first
      // statement. Its arguments still load before the callback body.
      // Presence alone is not state 1: state 2 is own undefined.
      if (
        get !== undefined &&
        get.arr.type.kind === "array" &&
        sameOperand(guard.arr, get.arr) &&
        sameOperand(guard.index, get.index) &&
        typeEquals(get.type, get.arr.type.elem)
      )
        inline.add(get);
    }
    return everyStmtChild(s, visitExpr, visitStmt);
  };
  for (const f of mod.functions) {
    pureLocals = new Set(
      f.locals.filter((local) => !local.boxed && !local.tdz).map((local) => local.id),
    );
    f.body.every(visitStmt);
  }

  const reads = new Set<IrExpr>([...inline].filter((expr) => counts.get(expr) === 1));
  let unboxed: ReadonlySet<string> = new Set();
  function examineFirst(stmt: IrStmt | undefined, state: State) {
    if (stmt?.kind === "if" && stateTest(stmt.cond, state.local)) {
      examineFirst(stmt.then[0], state);
      examineFirst(stmt.else_?.[0], state);
    } else if (stmt?.kind === "varDecl" && stmt.init?.kind === "ternary") {
      const init = stmt.init;
      if (!stateTest(init.cond, state.local, 1)) return;
      const get = init.then.kind === "unionWrap" ? init.then.value : init.then;
      if (
        get.kind === "arrayGet" &&
        get.arr.kind === "varRef" &&
        get.arr.localId === state.array &&
        get.index.kind === "varRef" &&
        get.index.localId === state.index &&
        counts.get(get) === 1
      )
        reads.add(get);
    }
  }
  const exploreStatement = (s: IrStmt): boolean => {
    switch (s.kind) {
      case "block":
      case "for":
      case "forOf":
      case "while":
      case "doWhile":
        exploreBody(s.body);
        break;
      case "if":
        exploreBody(s.then);
        if (s.else_ !== null) exploreBody(s.else_);
        break;
      case "tryCatch":
        exploreBody(s.tryBody);
        if (s.catchBody !== null) exploreBody(s.catchBody);
        if (s.finallyBody !== null) exploreBody(s.finallyBody);
        break;
      case "switch":
        for (const arm of s.cases) exploreBody(arm.body);
    }
    return true;
  };
  function exploreBody(body: readonly IrStmt[]) {
    for (const [i, stmt] of body.entries()) {
      if (
        stmt.kind === "varDecl" &&
        stmt.init?.kind === "arrayState" &&
        stmt.init.arr.kind === "varRef" &&
        stmt.init.index.kind === "varRef" &&
        stmt.localId !== stmt.init.index.localId &&
        stmt.localId !== stmt.init.arr.localId &&
        unboxed.has(stmt.localId)
      )
        examineFirst(body[i + 1], {
          local: stmt.localId,
          array: stmt.init.arr.localId,
          index: stmt.init.index.localId,
        });
      exploreStatement(stmt);
    }
  }
  for (const f of mod.functions) {
    unboxed = new Set(f.locals.filter((local) => !local.boxed).map((local) => local.id));
    exploreBody(f.body);
  }
  return reads;
}
