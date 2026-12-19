import type { IrExpr, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

type Counts = { refs: number; writes: number };
type Usage = Map<string, Counts>;

function bump(usage: Usage, id: string, field: keyof Counts) {
  let tally = usage.get(id);
  if (tally === undefined) {
    tally = { refs: 0, writes: 0 };
    usage.set(id, tally);
  }
  tally[field]++;
}

function denseLiteral(e: IrExpr | null): boolean {
  return (
    e?.kind === "arrayLit" &&
    e.type.kind === "array" &&
    !e.type.optionalElements &&
    !e.spreads?.length &&
    ["f64", "bool", "string"].includes(e.type.elem.kind) &&
    e.elems.every((item) => item.kind !== "unitLit")
  );
}

const read = (e: IrExpr | null, id: string) => e?.kind === "varRef" && e.localId === id;
const number = (e: IrExpr | null, n: number) => e?.kind === "numLit" && e.value === n;

function validatedCursorRead(
  loop: Extract<IrStmt, { kind: "for" }>,
  arrayId: string,
  local: Usage,
): IrExpr | undefined {
  const { init, cond, update, body } = loop;
  if (init?.kind !== "varDecl" || !number(init.init, 0)) return;
  const index = init.localId;
  if (!index.startsWith("%arrayCursor.")) return;
  if (
    cond?.kind !== "bin" ||
    cond.op !== "<" ||
    !read(cond.left, index) ||
    cond.right.kind !== "arrIntrinsic" ||
    cond.right.method !== "length" ||
    cond.right.args.length ||
    !read(cond.right.receiver, arrayId) ||
    update?.kind !== "assign" ||
    update.localId !== index ||
    update.value.kind !== "bin" ||
    update.value.op !== "+" ||
    !read(update.value.left, index) ||
    !number(update.value.right, 1)
  )
    return;
  const binding = body[0];
  const value = binding?.kind === "varDecl" ? binding.init : null;
  if (
    value?.kind !== "arrayGet" ||
    value.arr.type.kind !== "array" ||
    value.type.kind !== value.arr.type.elem.kind ||
    value.index.type.kind !== "f64" ||
    !read(value.arr, arrayId) ||
    !read(value.index, index)
  )
    return;
  const arrayUse = local.get(arrayId);
  const cursorUse = local.get(index);
  // No extra aliases/uses, including closure captures. The array can only
  // appear as length/read receiver, and the only writes are the init/update.
  if (
    arrayUse?.refs !== 2 ||
    arrayUse.writes !== 1 ||
    cursorUse?.refs !== 3 ||
    cursorUse.writes !== 2
  )
    return;
  return value;
}

/** Verify the lowered for-of cursor before using the present-slot accessor.
 * The runtime still checks its invariant; length alone is not a density proof. */
export function proveDenseArrayReads(mod: IrModule): ReadonlySet<IrExpr> {
  const proven = new Set<IrExpr>();
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  const globalUse: Usage = new Map();
  const localUse: Usage[] = [];

  for (const fn of mod.functions) {
    const local: Usage = new Map();
    localUse.push(local);
    const usage = (id: string) => (globals.has(id) ? globalUse : local);
    const touch = (id: string, field: keyof Counts) => bump(usage(id), id, field);
    const visitExpr = (e: IrExpr): boolean => {
      if (e.kind === "varRef") touch(e.localId, "refs");
      if (e.kind === "assignExpr" || e.kind === "incDec") touch(e.localId, "writes");
      if (e.kind === "incDec") touch(e.localId, "refs");
      if (e.kind === "closure" || e.kind === "classRef")
        for (const capture of e.captures ?? []) touch(capture, "refs");
      return everyExprChild(e, visitExpr, visitStmt);
    };
    const visitStmt = (s: IrStmt): boolean => {
      if (s.kind === "varDecl" || s.kind === "assign" || s.kind === "forOf")
        touch(s.localId, "writes");
      if (s.kind === "tryCatch" && s.catchLocalId !== null) touch(s.catchLocalId, "writes");
      if (s.kind === "rethrow") touch(s.localId, "refs");
      return everyStmtChild(s, visitExpr, visitStmt);
    };
    for (const capture of [...(fn.captures ?? []), ...(fn.classCaptures ?? [])])
      touch(capture.localId, "refs");
    fn.body.every(visitStmt);
  }

  for (const [i, fn] of mod.functions.entries()) {
    const local = localUse[i]!;
    const inspect = (body: readonly IrStmt[], inherited: ReadonlySet<string>) => {
      const initialized = new Set(inherited);
      for (const [j, stmt] of body.entries()) {
        const previous = body[j - 1];
        if (stmt.kind === "for" && previous?.kind === "varDecl") {
          const src = previous.init;
          if (
            previous.localId.startsWith("%arrayIterator.") &&
            (denseLiteral(src) || (src?.kind === "varRef" && initialized.has(src.localId)))
          ) {
            const get = validatedCursorRead(stmt, previous.localId, local);
            if (get !== undefined) proven.add(get);
          }
        }
        if (
          (stmt.kind === "varDecl" && denseLiteral(stmt.init)) ||
          (stmt.kind === "assign" && denseLiteral(stmt.value))
        ) {
          const global = globals.get(stmt.localId);
          const use = (global === undefined ? local : globalUse).get(stmt.localId);
          if (use?.refs === 1 && use.writes === 1 && !global?.mutable)
            initialized.add(stmt.localId);
        }
        // Only carry initializers that dominate this statement into a child;
        // never learn a new initializer at a control-flow merge. A for body
        // is entered only after its test and never exports its local proof.
        switch (stmt.kind) {
          case "if":
            inspect(stmt.then, initialized);
            if (stmt.else_ !== null) inspect(stmt.else_, initialized);
            break;
          case "switch":
            for (const arm of stmt.cases) inspect(arm.body, initialized);
            break;
          case "tryCatch":
            inspect(stmt.tryBody, initialized);
            if (stmt.catchBody !== null) inspect(stmt.catchBody, initialized);
            if (stmt.finallyBody !== null) inspect(stmt.finallyBody, initialized);
            break;
          case "block":
          case "while":
          case "doWhile":
          case "for":
          case "forOf":
            inspect(stmt.body, initialized);
            break;
        }
      }
    };
    inspect(fn.body, new Set());
  }
  return proven;
}
