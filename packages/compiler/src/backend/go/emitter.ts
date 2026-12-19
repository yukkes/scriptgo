import type { IrExpr, IrModule, IrStmt, IrType, SrcLoc } from "../../ir/ir.js";

export class UnsupportedGoIr extends Error {
  constructor(
    feature: string,
    readonly loc: SrcLoc,
  ) {
    super(`Go source emission does not support ${feature}`);
  }
}

/** The first Go lane only accepts the static scalar subset of the pinned IR.
 * Validate and render entirely in memory before the driver writes any output. */
export function emitGoModule(mod: IrModule): string {
  const entryLoc = { file: mod.sourceFile, start: 0, end: 0 };
  const fail = (feature: string, loc: SrcLoc = entryLoc): never => {
    throw new UnsupportedGoIr(feature, loc);
  };
  if (mod.irVersion !== 17) fail(`IR version ${String(mod.irVersion)}`);
  if (mod.nodeIsland !== undefined) fail("Node island modules");
  if (mod.workers || mod.workerThreads) fail("worker modules");
  // The frontend emits built-in shape tables even for scalar programs. Reject
  // unsupported values at their use, not the mere presence of metadata.

  function goType(type: IrType, loc: SrcLoc): string {
    switch (type.kind) {
      case "f64":
        return "float64";
      case "bool":
        return "bool";
      case "void":
        return "";
      default:
        return fail(`type ${type.kind}`, loc);
    }
  }

  const globals = new Map((mod.globals ?? []).map((g, i) => [g.id, `sgGlobal${i}`]));
  const functions = new Map(mod.functions.map((fn, i) => [fn.name, `sgFunc${i}`]));
  const entry = functions.get(mod.entry) ?? fail("a module without an entry function");
  const output: string[] = [];
  let needsConsole = false;
  let needsCore = false;
  const bitHelpers = new Map<string, string>([
    ["%", "Remainder"],
    ["&", "BitAnd"],
    ["|", "BitOr"],
    ["^", "BitXor"],
    ["<<", "ShiftLeft"],
    [">>", "ShiftRight"],
    [">>>", "ShiftRightUnsigned"],
  ]);
  function core(name: string, ...args: string[]): string {
    needsCore = true;
    return `core.${name}(${args.join(", ")})`;
  }
  let needsNumber = false;
  for (const g of mod.globals ?? []) {
    if (g.tdz || g.initFlag !== undefined) fail(`TDZ global ${g.name}`, g.source?.loc);
    output.push(`var ${globals.get(g.id)} ${goType(g.type, entryLoc)}`);
  }
  for (const fn of mod.functions) {
    if (
      fn.tier === "dynamic" ||
      fn.jsEntry ||
      fn.captures?.length ||
      fn.classCaptures?.length ||
      fn.async ||
      fn.generator
    )
      fail(`non-scalar function ${fn.name}`, fn.loc);
    const locals = new Map(fn.locals.map((local, i) => [local.id, `sgLocal${i}`]));
    const local = (id: string, loc: SrcLoc) =>
      locals.get(id) ?? globals.get(id) ?? fail(`binding ${id}`, loc);
    const params = fn.params.map((p) => `${local(p.localId, fn.loc)} ${goType(p.type, fn.loc)}`);
    const paramIds = new Set(fn.params.map((p) => p.localId));

    function expr(e: IrExpr): string {
      goType(e.type, e.loc);
      switch (e.kind) {
        case "numLit":
          if (Number.isNaN(e.value)) return core("NaN");
          if (e.value === Infinity) return core("Infinity");
          if (e.value === -Infinity) return `(-${core("Infinity")})`;
          if (Object.is(e.value, -0)) return core("NegativeZero");
          needsNumber = true;
          return `sgNumber(${String(e.value)})`;
        case "boolLit":
          return String(e.value);
        case "varRef":
          return local(e.localId, e.loc);
        case "call": {
          const name = functions.get(e.callee) ?? fail(`callee ${e.callee}`, e.loc);
          return `${name}(${e.args.map(expr).join(", ")})`;
        }
        case "bin": {
          const op = e.op === "===" ? "==" : e.op === "!==" ? "!=" : e.op;
          if (
            e.left.type.kind === "bool" &&
            e.right.type.kind === "bool" &&
            (op === "==" || op === "!=")
          )
            return `(${expr(e.left)} ${op} ${expr(e.right)})`;
          if (e.left.type.kind !== "f64" || e.right.type.kind !== "f64")
            return fail("non-number binary operands", e.loc);
          const helper = bitHelpers.get(op);
          if (e.type.kind === "f64" && helper !== undefined)
            return core(helper, expr(e.left), expr(e.right));
          if (e.type.kind === "f64" && ["+", "-", "*", "/"].includes(op))
            return `float64(${expr(e.left)} ${op} ${expr(e.right)})`;
          if (e.type.kind === "bool" && ["<", "<=", ">", ">=", "==", "!="].includes(op))
            return `(${expr(e.left)} ${op} ${expr(e.right)})`;
          return fail(`numeric operator ${e.op}`, e.loc);
        }
        case "unary":
          if (e.op === "-" && e.operand.type.kind === "f64") return `(-${expr(e.operand)})`;
          if (e.op === "~" && e.operand.type.kind === "f64") return core("BitNot", expr(e.operand));
          if (e.op === "!" && e.operand.type.kind === "bool") return `(!${expr(e.operand)})`;
          return fail(`unary operator ${e.op} on ${e.operand.type.kind}`, e.loc);
        case "logical":
          if (e.type.kind === "bool") return `(${expr(e.left)} ${e.op} ${expr(e.right)})`;
          return fail(`logical operator on ${e.type.kind}`, e.loc);
        case "toBool":
          if (e.operand.type.kind === "bool") return expr(e.operand);
          if (e.operand.type.kind === "f64") return core("NumberTruth", expr(e.operand));
          return fail(`truthiness on ${e.operand.type.kind}`, e.loc);
        default:
          return fail(`expression ${e.kind}`, e.loc);
      }
    }

    let sequence = 0;
    function scalarAssign(stmt: IrStmt): string | undefined {
      switch (stmt.kind) {
        case "varDecl":
          return stmt.init === null
            ? undefined
            : `${local(stmt.localId, stmt.loc)} = ${expr(stmt.init)}`;
        case "assign":
          if (stmt.initializes) return fail("TDZ initialization", stmt.loc);
          return `${local(stmt.localId, stmt.loc)} = ${expr(stmt.value)}`;
        default:
          return fail(`a loop clause using ${stmt.kind}`, stmt.loc);
      }
    }

    function stmts(body: readonly IrStmt[], indent: string): string[] {
      const lines: string[] = [];
      for (const s of body) {
        const add = (line: string) => lines.push(indent + line);
        switch (s.kind) {
          case "if":
            add(`if ${expr(s.cond)} {`);
            lines.push(...stmts(s.then, indent + "\t"));
            if (s.else_ !== null) {
              add("} else {");
              lines.push(...stmts(s.else_, indent + "\t"));
            }
            add("}");
            break;
          case "block":
            if (s.labels?.length) fail("labeled blocks", s.loc);
            add("{");
            lines.push(...stmts(s.body, indent + "\t"));
            add("}");
            break;
          case "while":
            if (s.labels?.length) fail("labeled loops", s.loc);
            add(`for ${expr(s.cond)} {`);
            lines.push(...stmts(s.body, indent + "\t"));
            add("}");
            break;
          case "doWhile": {
            if (s.labels?.length) fail("labeled loops", s.loc);
            // The post clause runs even on continue; a continue must not
            // bypass the condition, and the first iteration always runs.
            const first = `sgFirst${sequence++}`;
            add(`for ${first} := true; ${first} || ${expr(s.cond)}; ${first} = false {`);
            lines.push(...stmts(s.body, indent + "\t"));
            add("}");
            break;
          }
          case "for": {
            if (s.labels?.length) fail("labeled loops", s.loc);
            const pre = s.init === null ? "" : (scalarAssign(s.init) ?? "");
            const cond = s.cond === null ? "" : expr(s.cond);
            const post = s.update === null ? "" : (scalarAssign(s.update) ?? "");
            add(`for ${pre}; ${cond}; ${post} {`);
            lines.push(...stmts(s.body, indent + "\t"));
            add("}");
            break;
          }
          case "switch":
            if (s.labels?.length) fail("labeled switches", s.loc);
            if (s.disc.type.kind !== "f64" && s.disc.type.kind !== "bool")
              fail("non-scalar switch", s.loc);
            add(`switch ${expr(s.disc)} {`);
            for (const [i, c] of s.cases.entries()) {
              add(c.test === null ? "default:" : `case ${expr(c.test)}:`);
              lines.push(...stmts(c.body, indent + "\t"));
              const last = c.body.at(-1)?.kind;
              if (
                i + 1 < s.cases.length &&
                last !== "break" &&
                last !== "continue" &&
                last !== "return"
              )
                add("\tfallthrough");
            }
            add("}");
            break;
          case "break":
          case "continue":
            if (s.label !== undefined) fail(`labeled ${s.kind}`, s.loc);
            add(s.kind);
            break;
          case "return":
            if (s.awaited) fail("awaited return", s.loc);
            add(s.value === null ? "return" : `return ${expr(s.value)}`);
            break;
          case "varDecl":
            if (s.init !== null) add(`${local(s.localId, s.loc)} = ${expr(s.init)}`);
            break;
          case "assign":
            if (s.initializes) fail("TDZ initialization", s.loc);
            add(`${local(s.localId, s.loc)} = ${expr(s.value)}`);
            break;
          case "exprStmt": {
            const e = s.expr;
            if (
              e.kind === "intrinsic" &&
              e.name === "console.log" &&
              e.args.length === 1 &&
              e.args[0]?.type.kind === "f64"
            ) {
              needsConsole = true;
              const call = core("ConsoleNumber", "os.Stdout", expr(e.args[0]));
              add(`if err := ${call}; err != nil { os.Exit(1) }`);
            } else if (e.kind === "call") add(expr(e));
            else fail(`statement expression ${e.kind}`, e.loc);
            break;
          }
          default:
            fail(`statement ${s.kind}`, s.loc);
        }
      }
      return lines;
    }

    const result = goType(fn.returnType, fn.loc);
    output.push(
      `func ${functions.get(fn.name)}(${params.join(", ")})${result ? ` ${result}` : ""} {`,
    );
    for (const l of fn.locals) {
      if (l.boxed || l.tdz) fail(`boxed or TDZ binding ${l.name}`, fn.loc);
      if (!paramIds.has(l.id)) {
        output.push(`\tvar ${locals.get(l.id)} ${goType(l.type, fn.loc)}`);
        output.push(`\t_ = ${locals.get(l.id)}`);
      }
    }
    output.push(...stmts(fn.body, "\t"), "}");
  }

  const importPaths = [
    ...(needsConsole ? ['\t"os"'] : []),
    ...(needsCore ? ['\t"github.com/yukkes/scriptgo/packages/go-runtime/core"'] : []),
  ];
  const imports =
    importPaths.length > 0 ? ["", "import (", ...importPaths, ")", ""].join("\n") : "";
  return [
    "// Code generated by ScriptGo. DO NOT EDIT.",
    "package main",
    imports,
    ...(needsNumber ? ["func sgNumber(n float64) float64 { return n }"] : []),
    ...output,
    `func main() { ${entry}() }`,
    "",
  ].join("\n");
}
