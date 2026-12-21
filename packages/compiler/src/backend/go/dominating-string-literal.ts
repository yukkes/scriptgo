import type { IrExpr, IrFunction, IrModule, IrStmt } from "../../ir/ir.js";
import { everyExprChild, everyStmtChild } from "../../ir/traverse.js";

/**
 * Recover values of pure, immutable string reads dominated by one lexical
 * initializer. The facts are attached to individual expression nodes, not
 * binding names: a sibling function or an earlier read cannot borrow them.
 */
export function dominatingStringLiterals(mod: IrModule): WeakMap<IrExpr, string> {
  const factsByRead = new WeakMap<IrExpr, string>();
  const ambiguous = new WeakSet<IrExpr>();
  const globals = new Map((mod.globals ?? []).map((g) => [g.id, g]));
  const globalWrites = new Map<string, number>();

  function increment(map: Map<string, number>, id: string): void {
    map.set(id, 1 + (map.get(id) ?? 0));
  }

  function countInFunction(fn: IrFunction): Map<string, number> {
    const local = new Map<string, number>();
    function write(id: string): void {
      if (globals.has(id)) increment(globalWrites, id);
      else increment(local, id);
    }
    function use(e: IrExpr): boolean {
      if (e.kind === "assignExpr" || e.kind === "incDec") write(e.localId);
      return everyExprChild(e, use, statement);
    }
    function statement(s: IrStmt): boolean {
      if (s.kind === "assign" || s.kind === "varDecl") write(s.localId);
      else if (s.kind === "tryCatch" && s.catchLocalId !== null) write(s.catchLocalId);
      return everyStmtChild(s, use, statement);
    }
    fn.body.every(statement);
    return local;
  }
  const counts = new Map(mod.functions.map((f) => [f, countInFunction(f)]));

  for (const fn of mod.functions) {
    const locals = new Map(fn.locals.map((l) => [l.id, l]));
    const isModuleInit = fn.name.startsWith("%init.") && !fn.async && !fn.generator;
    function known(e: IrExpr | null, env: ReadonlyMap<string, string>): string | undefined {
      if (e?.type.kind !== "string") return;
      if (e.kind === "strLit") return e.value;
      if (e.kind === "varRef") return env.get(e.localId);
    }
    function rememberRead(e: IrExpr, env: ReadonlyMap<string, string>): void {
      if (ambiguous.has(e)) return;
      const value = known(e, env);
      const previous = factsByRead.get(e);
      if (value === undefined || (previous !== undefined && previous !== value)) {
        // Reused IR node objects must be justified at every visit.
        factsByRead.delete(e);
        ambiguous.add(e);
      } else {
        factsByRead.set(e, value);
      }
    }
    function read(e: IrExpr, env: ReadonlyMap<string, string>): boolean {
      if (e.kind === "varRef") rememberRead(e, env);
      return everyExprChild(e, (child) => read(child, env), (child) => {
        step(child, new Map(env));
        return true;
      });
    }
    function step(s: IrStmt, env: Map<string, string>): void {
      if (s.kind === "block") {
        const child = new Map(env);
        sequence(s.body, child);
        // Carry globals out only from the compiler's straight module
        // initializer wrappers, not from general lexical/labeled blocks.
        const initializationBlock = isModuleInit && s.body.every((item) =>
          item.kind === "assign" && globals.has(item.localId) &&
          (item.value.kind === "strLit" || item.value.kind === "varRef"));
        if (initializationBlock)
          for (const [id, text] of child) if (globals.has(id)) env.set(id, text);
        return;
      }
      if (s.kind === "if") {
        read(s.cond, env);
        sequence(s.then, new Map(env));
        if (s.else_ !== null) sequence(s.else_, new Map(env));
        return; // No facts from either conditionally executed branch escape it.
      }
      everyStmtChild(s, (e) => read(e, env), (inner) => {
        step(inner, new Map(env));
        return true;
      });
      if (s.kind === "varDecl") {
        const l = locals.get(s.localId);
        if (
          l?.type.kind === "string" && l.source && !l.mutable && !l.boxed && !l.tdz &&
          counts.get(fn)?.get(s.localId) === 1
        ) {
          const value = known(s.init, env);
          if (value !== undefined) env.set(s.localId, value);
        }
      } else if (s.kind === "assign" && isModuleInit) {
        const g = globals.get(s.localId);
        if (
          g?.type.kind === "string" && !g.mutable && !g.tdz && !g.initFlag &&
          g.source?.loc.file === s.loc.file && g.source.loc.start === s.loc.start &&
          globalWrites.get(s.localId) === 1
        ) {
          const value = known(s.value, env);
          if (value !== undefined) env.set(s.localId, value);
        }
      }
    }
    function sequence(body: readonly IrStmt[], env: Map<string, string>): void {
      for (const s of body) step(s, env);
    }
    sequence(fn.body, new Map());
  }
  return factsByRead;
}
