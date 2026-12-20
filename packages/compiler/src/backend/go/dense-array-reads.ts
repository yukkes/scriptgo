import { type IrExpr, type IrModule, type IrStmt, type IrType, typeEquals } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

import { freshArraySpread } from "./fresh-array-spread.js";

type Counts = { refs: number; writes: number; reads: number; iterators: number };
type Usage = Map<string, Counts>;

function bump(usage: Usage, id: string, field: keyof Counts) {
  let tally = usage.get(id);
  if (tally === undefined) {
    tally = { refs: 0, writes: 0, reads: 0, iterators: 0 };
    usage.set(id, tally);
  }
  tally[field]++;
}

function arrayRank(type: IrType): number {
  if (type.kind === "array") {
    const inner = arrayRank(type.elem);
    return inner < 0 ? -1 : inner + 1;
  }
  return ["f64", "bool", "string", "record", "union"].includes(type.kind) ? 0 : -1;
}

function sameElementType(a: IrType, b: IrType): boolean {
  if (a.kind === "array" && b.kind === "array") return sameElementType(a.elem, b.elem);
  if (a.kind === "record" && b.kind === "record") return a.shapeId === b.shapeId;
  if (a.kind === "union" && b.kind === "union") return a.unionId === b.unionId;
  return a.kind === b.kind && arrayRank(a) === 0;
}

/** The number of dense layers in this allocation tree. A literal with
 * unknown inner rows is still dense at the outer layer, provided that it
 * has no holes and all slots hold the correctly represented row type. */
function denseLiteral(e: IrExpr | null): number {
  if (e?.kind !== "arrayLit" || e.type.kind !== "array" || e.type.optionalElements) return 0;
  // An admitted fresh spread proves only its outer layer. Record and
  // nested-array elements may still have identity or mutable inner slots.
  if (e.spreads?.length) return freshArraySpread(e) === undefined ? 0 : 1;
  const elem = e.type.elem;
  const rank = arrayRank(e.type);
  if (rank < 1) return 0;
  let children = rank - 1;
  for (const item of e.elems) {
    if (item.kind === "unitLit" || !sameElementType(item.type, elem)) return 0;
    if (children !== 0) children = Math.min(children, denseLiteral(item));
  }
  return 1 + children;
}

function childLists(stmt: IrStmt): readonly IrStmt[][] {
  switch (stmt.kind) {
    case "if":
      return stmt.else_ === null ? [stmt.then] : [stmt.then, stmt.else_];
    case "switch":
      return stmt.cases.map((arm) => arm.body);
    case "tryCatch":
      return [
        stmt.tryBody,
        ...(stmt.catchBody === null ? [] : [stmt.catchBody]),
        ...(stmt.finallyBody === null ? [] : [stmt.finallyBody]),
      ];
    case "block":
    case "while":
    case "doWhile":
    case "for":
    case "forOf":
      return [stmt.body];
    default:
      return [];
  }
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
    !sameElementType(value.type, value.arr.type.elem) ||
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
export function proveDenseArrayReads(
  mod: IrModule,
  denseResults: ReadonlyMap<IrExpr, number> = new Map(),
  eagerDenseSource: (value: IrExpr) => boolean = () => false,
  densityPreservingSort: (value: IrExpr) => boolean = () => false,
): ReadonlySet<IrExpr> {
  const immediateDensity = (e: IrExpr | null): number =>
    e !== null && eagerDenseSource(e) ? 1 : denseLiteral(e);
  const proven = new Set<IrExpr>();
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  const globalUse: Usage = new Map();
  const localUse: Usage[] = [];
  const occurrences = new Map<IrExpr, number>();
  const functions = new Map(mod.functions.map((fn) => [fn.name, fn]));
  const returnedLiterals = new Map<string, number>();
  const calls = new Map<string, Extract<IrExpr, { kind: "call" }>[]>();
  const firstClassFunctions = new Set<string>();

  for (const fn of mod.functions) {
    const local: Usage = new Map();
    localUse.push(local);
    const usage = (id: string) => (globals.has(id) ? globalUse : local);
    const touch = (id: string, field: keyof Counts) => bump(usage(id), id, field);
    let returns =
      fn.returnType.kind === "array" &&
      !fn.captures?.length &&
      !fn.classCaptures?.length &&
      !fn.async &&
      !fn.generator &&
      fn.tier !== "dynamic"
        ? arrayRank(fn.returnType)
        : 0;
    let returned = false;
    const visitExpr = (e: IrExpr): boolean => {
      if (e.kind === "call") {
        const sites = calls.get(e.callee);
        if (sites) sites.push(e);
        else calls.set(e.callee, [e]);
      }
      if (e.kind === "closure") firstClassFunctions.add(e.fnName);
      if (e.kind === "arrayGet") occurrences.set(e, (occurrences.get(e) ?? 0) + 1);
      if (
        e.kind === "arrIntrinsic" &&
        e.method === "length" &&
        e.args.length === 0 &&
        e.receiver.kind === "varRef"
      )
        touch(e.receiver.localId, "reads");
      if (e.kind === "call" && e.args[0]?.kind === "varRef" && densityPreservingSort(e))
        touch(e.args[0].localId, "reads");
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
      if (s.kind === "return") {
        returned = true;
        returns = Math.min(returns, immediateDensity(s.value));
      }
      return everyStmtChild(s, visitExpr, visitStmt);
    };
    for (const capture of [...(fn.captures ?? []), ...(fn.classCaptures ?? [])])
      touch(capture.localId, "refs");
    fn.body.every(visitStmt);
    if (returned && returns > 0) returnedLiterals.set(fn.name, returns);
  }

  const references = new Map<string, number>();
  // As in the straight-line array proof, look through metadata as well
  // as modeled closures. A coincidentally equal string just invalidates
  // a fact; it never introduces an optimistic call edge.
  const trackedNames = new Set(
    [...calls].flatMap(([name, sites]) =>
      !name.startsWith("%") &&
      sites.some((site) => site.args.some((arg) => arg.kind === "arrayLit"))
        ? [name]
        : [],
    ),
  );
  if (trackedNames.size) {
    const countReference = (value: unknown) => {
      if (typeof value === "string" && trackedNames.has(value))
        references.set(value, (references.get(value) ?? 0) + 1);
      if (value !== null && typeof value === "object") Object.values(value).forEach(countReference);
    };
    countReference(mod);
  }

  type Candidate = { source: IrExpr; element: IrExpr };
  const pairs: Map<IrStmt, Candidate>[] = [];
  // Account for each safe reference by its syntactic occurrence, not object
  // identity: one IR node may be repeated in two different contexts.
  for (const [i, fn] of mod.functions.entries()) {
    const local = localUse[i]!;
    const candidates = new Map<IrStmt, Candidate>();
    pairs.push(candidates);
    function collect(body: readonly IrStmt[]) {
      for (const [j, stmt] of body.entries()) {
        const prev = body[j - 1];
        if (
          stmt.kind === "for" &&
          prev?.kind === "varDecl" &&
          prev.localId.startsWith("%arrayIterator.") &&
          prev.init !== null
        ) {
          const element = validatedCursorRead(stmt, prev.localId, local);
          if (element !== undefined && occurrences.get(element) === 1) {
            candidates.set(stmt, { source: prev.init, element });
            if (prev.init.kind === "varRef")
              bump(
                globals.has(prev.init.localId) ? globalUse : local,
                prev.init.localId,
                "iterators",
              );
          }
        }
        for (const child of childLists(stmt)) collect(child);
      }
    }
    collect(fn.body);
  }

  for (const [i, fn] of mod.functions.entries()) {
    const local = localUse[i]!;
    const candidates = pairs[i]!;
    const safeBinding = (id: string) => {
      const global = globals.get(id);
      const use = (global === undefined ? local : globalUse).get(id);
      return (
        use?.writes === 1 &&
        use.refs === use.reads + use.iterators &&
        !global?.mutable &&
        !fn.locals.find((binding) => binding.id === id)?.boxed
      );
    };
    const denseSource = (src: IrExpr, env: ReadonlyMap<string, number>): number => {
      if (src.kind === "varRef") {
        const rank = env.get(src.localId) ?? 0;
        const use = (globals.has(src.localId) ? globalUse : local).get(src.localId);
        // Other loops can expose and mutate inner rows without touching any
        // outer slot. Only a unique outer cursor may supply deep density.
        return use?.iterators === 1 ? rank : Math.min(rank, 1);
      }
      if (src.kind === "call") {
        if (denseResults.has(src) || eagerDenseSource(src)) return 1;
        const fn = functions.get(src.callee);
        const rank = returnedLiterals.get(src.callee) ?? 0;
        return fn !== undefined && sameElementType(src.type, fn.returnType) ? rank : 0;
      }
      return immediateDensity(src);
    };
    const inspect = (body: readonly IrStmt[], inherited: ReadonlyMap<string, number>) => {
      const initialized = new Map(inherited);
      for (const stmt of body) {
        const pair = candidates.get(stmt);
        const depth = pair === undefined ? 0 : denseSource(pair.source, initialized);
        if (depth > 0 && pair !== undefined) proven.add(pair.element);

        const store =
          stmt.kind === "block" &&
          !stmt.labels?.length &&
          stmt.body.length === 1 &&
          stmt.body[0]?.kind === "assign" &&
          globals.has(stmt.body[0].localId)
            ? stmt.body[0] // Exact unconditional module-initializer wrapper.
            : stmt;
        if (store.kind === "varDecl" || store.kind === "assign") {
          const value = store.kind === "varDecl" ? store.init : store.value;
          const rank =
            value?.kind === "call" && denseResults.has(value) ? 1 : immediateDensity(value);
          if (rank !== 0 && safeBinding(store.localId)) initialized.set(store.localId, rank);
        }
        // A validated outer cursor gives each unaliased inner row the same
        // density proof. Never carry child facts back across a control-flow
        // merge or into any following sibling.
        for (const child of childLists(stmt)) {
          const binding = child[0];
          if (
            depth > 1 &&
            stmt.kind === "for" &&
            binding?.kind === "varDecl" &&
            binding.init === pair?.element &&
            safeBinding(binding.localId)
          ) {
            inspect(child, new Map(initialized).set(binding.localId, depth - 1));
          } else inspect(child, initialized);
        }
      }
    };
    const incoming = new Map<string, number>();
    const sites = calls.get(fn.name);
    // A direct closed authored function can borrow its callers' literal
    // density without losing identity. Every caller must allocate a new
    // outer array; no reference to that parameter may escape, mutate or
    // rebind it during the function. Do not transfer through methods,
    // callback values, boxed parameters, or unknown external call lanes.
    if (
      !mod.prototypeOverrideArrayKinds?.length &&
      !mod.declBoundary &&
      !mod.workers &&
      !mod.workerThreads &&
      fn.name !== mod.entry &&
      !fn.name.startsWith("%") &&
      fn.ownsPrototype &&
      !fn.jsEntry &&
      !fn.speculativeDispatch &&
      !fn.async &&
      !fn.generator &&
      !fn.tier &&
      !fn.captures?.length &&
      !fn.classCaptures?.length &&
      !firstClassFunctions.has(fn.name) &&
      sites?.length &&
      references.get(fn.name) === sites.length + 1 + (fn.sourceName === fn.name ? 1 : 0)
    ) {
      for (const [at, param] of fn.params.entries()) {
        const use = local.get(param.localId);
        if (
          param.type.kind !== "array" ||
          param.type.optionalElements ||
          fn.locals.find((binding) => binding.id === param.localId)?.boxed ||
          !use?.iterators ||
          use.writes !== 0 ||
          use.refs !== use.reads + use.iterators
        )
          continue;
        let rank = arrayRank(param.type);
        for (const site of sites) {
          const actual = site.args[at];
          if (
            site.args.length !== fn.params.length ||
            actual?.kind !== "arrayLit" ||
            actual.spreads?.length ||
            !typeEquals(actual.type, param.type)
          ) {
            rank = 0;
            break;
          }
          rank = Math.min(rank, denseLiteral(actual));
        }
        if (rank > 0) incoming.set(param.localId, rank);
      }
    }
    inspect(fn.body, incoming);
  }
  return proven;
}
