// Emits one Go file for one TypeScript source file. The output keeps the
// source's shape: a TS function is one Go function, a class is a struct with
// methods, and names stay as written. A construct the emitter does not handle
// is recorded in `unsupported` with its position; the emitter never falls back
// silently.
import ts from "typescript";
import { createTypeMapper, DYN, goName, type TypeMapper } from "./types.ts";

export interface Unsupported {
  kind: string;
  file: string;
  line: number;
  text: string;
}

interface Expr {
  /** Go source of the expression. */
  c: string;
  /** Go type of the expression ("" for no value). */
  t: string;
  /** The value, when the expression is a numeric constant. The generator
   * folds constant arithmetic itself: Go would fold it exactly, without
   * rounding each step to float64 as JavaScript does. */
  k?: number;
}

class Unhandled extends Error {}

export class Emitter {
  readonly unsupported: Unsupported[] = [];
  private readonly lines: string[] = [];
  private readonly packageLines: string[] = [];
  private indent = 0;
  private readonly imports = new Set<string>(["scriptgo/rt"]);
  private readonly mapper: TypeMapper;
  private readonly refs = new Map<ts.Symbol, number>();
  private readonly topLevelVars = new Set<ts.Symbol>();
  private returnType: string[] = [];
  private tmp = 0;

  private readonly program: ts.Program;
  private readonly checker: ts.TypeChecker;
  private readonly sf: ts.SourceFile;

  constructor(program: ts.Program, checker: ts.TypeChecker, sf: ts.SourceFile, classNames: Set<string>) {
    this.program = program;
    this.checker = checker;
    this.sf = sf;
    this.mapper = createTypeMapper(checker, classNames);
    this.countReferences(sf);
  }

  /** Whether every declaration of `symbol` is in a default library or in an
   * ambient declaration file the program did not write (lib.*.d.ts, @types). */
  private isLib(symbol: ts.Symbol | undefined): boolean {
    const decls = symbol?.declarations ?? [];
    return decls.length > 0 && decls.every((d) => {
      const file = d.getSourceFile();
      return this.program.isSourceFileDefaultLibrary(file) || file.fileName.includes("/node_modules/@types/");
    });
  }

  // ---- output helpers -------------------------------------------------

  private line(s: string): void {
    this.lines.push("\t".repeat(this.indent) + s);
  }

  private fail(node: ts.Node, kind: string): never {
    const { line } = this.sf.getLineAndCharacterOfPosition(node.getStart(this.sf));
    this.unsupported.push({
      kind,
      file: this.sf.fileName,
      line: line + 1,
      text: node.getText(this.sf).split("\n")[0]!.slice(0, 100),
    });
    throw new Unhandled(kind);
  }

  private typeOf(node: ts.Node): ts.Type {
    return this.checker.getTypeAtLocation(node);
  }

  private goTypeOf(node: ts.Node): string {
    return this.mapper.goType(this.typeOf(node));
  }

  private fresh(prefix: string): string {
    return `${prefix}${++this.tmp}`;
  }

  private countReferences(root: ts.Node): void {
    const visit = (node: ts.Node): void => {
      if (ts.isIdentifier(node)) {
        const parent = node.parent;
        const isDeclName =
          parent && (ts.isVariableDeclaration(parent) || ts.isParameter(parent)) && parent.name === node;
        if (!isDeclName) {
          const symbol = this.checker.getSymbolAtLocation(node);
          if (symbol) this.refs.set(symbol, (this.refs.get(symbol) ?? 0) + 1);
        }
      }
      ts.forEachChild(node, visit);
    };
    visit(root);
  }

  private unused(name: ts.Identifier): boolean {
    const symbol = this.checker.getSymbolAtLocation(name);
    return symbol !== undefined && (this.refs.get(symbol) ?? 0) === 0;
  }

  // ---- file -----------------------------------------------------------

  emitFile(): string {
    const main: ts.Statement[] = [];
    for (const statement of this.sf.statements) {
      if (ts.isFunctionDeclaration(statement)) this.guard(statement, () => this.functionDeclaration(statement));
      else if (ts.isClassDeclaration(statement)) this.guard(statement, () => this.classDeclaration(statement));
      else if (ts.isInterfaceDeclaration(statement) || ts.isTypeAliasDeclaration(statement)) continue;
      else if (ts.isVariableStatement(statement)) {
        for (const decl of statement.declarationList.declarations) {
          if (!ts.isIdentifier(decl.name)) continue;
          const symbol = this.checker.getSymbolAtLocation(decl.name);
          if (symbol) this.topLevelVars.add(symbol);
          this.packageLines.push(`var ${goName(decl.name.text)} ${this.declaredType(decl)}`);
        }
        main.push(statement);
      } else main.push(statement);
    }
    const body = this.lines.splice(0);
    this.line("func main() {");
    this.line("\trt.Run(func() {");
    this.indent += 2;
    for (const statement of main) this.guard(statement, () => this.statement(statement));
    this.indent -= 2;
    this.line("\t})");
    this.line("}");
    const mainLines = this.lines.splice(0);
    const imports = [...this.imports].sort().map((i) => `\t"${i}"`);
    return [
      "// Code generated by scriptgo. DO NOT EDIT.",
      "",
      "package main",
      "",
      "import (",
      ...imports,
      ")",
      "",
      ...this.packageLines,
      "",
      ...body,
      ...mainLines,
      "",
    ].join("\n");
  }

  private guard(node: ts.Node, f: () => void): void {
    const mark = this.lines.length;
    const indent = this.indent;
    try {
      f();
    } catch (e) {
      if (!(e instanceof Unhandled)) throw e;
      this.lines.length = mark;
      this.indent = indent;
      this.line(`panic("scriptgo: unsupported at ${this.position(node)}")`);
    }
  }

  private position(node: ts.Node): string {
    const { line } = this.sf.getLineAndCharacterOfPosition(node.getStart(this.sf));
    return `${this.sf.fileName.split("/").pop()}:${line + 1}`;
  }

  private declaredType(decl: ts.VariableDeclaration): string {
    return this.mapper.goType(this.checker.getTypeAtLocation(decl.name)) || DYN;
  }

  // ---- declarations ---------------------------------------------------

  private signature(node: ts.SignatureDeclaration): { params: string; ret: string; names: string[]; types: string[] } {
    const sig = this.checker.getSignatureFromDeclaration(node);
    if (!sig) this.fail(node, "signature");
    const names: string[] = [];
    const types: string[] = [];
    const params = node.parameters.map((p) => {
      if (!ts.isIdentifier(p.name)) this.fail(p, "destructured parameter");
      if (p.dotDotDotToken) this.fail(p, "rest parameter");
      if (p.questionToken || p.initializer) this.fail(p, "optional parameter");
      const name = goName(p.name.text);
      names.push(name);
      const type = this.goTypeOf(p.name) || DYN;
      types.push(type);
      return `${name} ${type}`;
    });
    const ret = this.mapper.goType(sig.getReturnType());
    return { params: params.join(", "), ret, names, types };
  }

  private typeParams(node: ts.SignatureDeclarationBase | ts.ClassLikeDeclaration): string {
    const tps = node.typeParameters;
    if (!tps || tps.length === 0) return "";
    return `[${tps.map((tp) => `${goName(tp.name.text)} any`).join(", ")}]`;
  }

  private functionDeclaration(node: ts.FunctionDeclaration): void {
    if (!node.name || !node.body) this.fail(node, "function without name or body");
    if (node.asteriskToken) this.fail(node, "generator function");
    if (node.modifiers?.some((m) => m.kind === ts.SyntaxKind.AsyncKeyword)) this.fail(node, "async function");
    const { params, ret } = this.signature(node);
    this.line(`func ${goName(node.name.text)}${this.typeParams(node)}(${params})${ret ? " " + ret : ""} {`);
    this.functionBody(node.body, ret);
    this.line("}");
    this.line("");
  }

  private functionBody(body: ts.Block, ret: string): void {
    this.returnType.push(ret);
    this.indent++;
    for (const s of body.statements) this.statement(s);
    if (ret && !endsWithReturn(body)) this.line(`panic("scriptgo: missing return")`);
    this.indent--;
    this.returnType.pop();
  }

  private classDeclaration(node: ts.ClassDeclaration): void {
    if (!node.name) this.fail(node, "anonymous class");
    if (node.heritageClauses?.some((h) => h.token === ts.SyntaxKind.ExtendsKeyword))
      this.fail(node, "class inheritance");
    const name = goName(node.name.text);
    const fields: { name: string; type: string; init?: ts.Expression; node: ts.Node }[] = [];
    let ctor: ts.ConstructorDeclaration | undefined;
    for (const member of node.members) {
      if (ts.isPropertyDeclaration(member)) {
        if (member.modifiers?.some((m) => m.kind === ts.SyntaxKind.StaticKeyword)) this.fail(member, "static field");
        if (!ts.isIdentifier(member.name)) this.fail(member, "computed or private field name");
        fields.push({
          name: goName(member.name.text),
          type: this.goTypeOf(member.name) || DYN,
          ...(member.initializer ? { init: member.initializer } : {}),
          node: member,
        });
      } else if (ts.isConstructorDeclaration(member)) {
        ctor = member;
        for (const p of member.parameters)
          if (p.modifiers?.some((m) => ts.isParameterPropertyModifier(m.kind)) && ts.isIdentifier(p.name))
            fields.push({ name: goName(p.name.text), type: this.goTypeOf(p.name) || DYN, node: p });
      }
    }
    const tp = this.typeParams(node);
    const tpUse = tp ? `[${node.typeParameters!.map((t) => goName(t.name.text)).join(", ")}]` : "";
    this.line(`type ${name}${tp} struct {`);
    for (const f of fields) this.line(`\t${f.name} ${f.type}`);
    this.line("}");
    this.line("");
    // Constructor.
    const sig = ctor ? this.signature(ctor) : { params: "", ret: "", names: [], types: [] };
    this.line(`func New${name}${tp}(${sig.params}) *${name}${tpUse} {`);
    this.indent++;
    this.line(`this := &${name}${tpUse}{}`);
    for (const f of fields) {
      if (f.init) this.line(`this.${f.name} = ${this.coerce(this.expr(f.init), f.type, f.init)}`);
      else if (ts.isParameter(f.node)) this.line(`this.${f.name} = ${f.name}`);
    }
    if (ctor?.body) {
      this.returnType.push("");
      for (const s of ctor.body.statements) {
        if (ts.isReturnStatement(s)) this.fail(s, "return in constructor");
        this.statement(s);
      }
      this.returnType.pop();
    }
    this.line("return this");
    this.indent--;
    this.line("}");
    this.line("");
    for (const member of node.members) {
      if (ts.isMethodDeclaration(member) || ts.isGetAccessorDeclaration(member) || ts.isSetAccessorDeclaration(member)) {
        if (!ts.isIdentifier(member.name)) this.fail(member, "computed method name");
        if (!member.body) continue;
        if (ts.isMethodDeclaration(member) && member.asteriskToken) this.fail(member, "generator method");
        if (member.modifiers?.some((m) => m.kind === ts.SyntaxKind.AsyncKeyword)) this.fail(member, "async method");
        const isStatic = member.modifiers?.some((m) => m.kind === ts.SyntaxKind.StaticKeyword);
        const { params, ret } = this.signature(member);
        const method = ts.isGetAccessorDeclaration(member)
          ? `get_${member.name.text}`
          : ts.isSetAccessorDeclaration(member)
            ? `set_${member.name.text}`
            : goName(member.name.text);
        const head = isStatic
          ? `func ${name}_${method}${tp}(${params})`
          : `func (this *${name}${tpUse}) ${method}(${params})`;
        this.line(`${head}${ret ? " " + ret : ""} {`);
        this.functionBody(member.body, ret);
        this.line("}");
        this.line("");
      }
    }
    // console.log prints an instance as `Name { field: value }`.
    this.line(`func (this *${name}${tpUse}) InspectFields() (string, []string, []rt.Value) {`);
    this.line(`\treturn "${node.name.text}", []string{${fields.map((f) => `"${f.name}"`).join(", ")}}, []rt.Value{${fields
      .map((f) => `this.${f.name}`)
      .join(", ")}}`);
    this.line("}");
    this.line("");
  }

  // ---- statements -----------------------------------------------------

  private statement(node: ts.Statement): void {
    if (ts.isVariableStatement(node)) return this.variableStatement(node);
    if (ts.isExpressionStatement(node)) return this.expressionStatement(node.expression);
    if (ts.isReturnStatement(node)) {
      const ret = this.returnType[this.returnType.length - 1] ?? "";
      if (!node.expression) return this.line("return");
      if (!ret) {
        this.expressionStatement(node.expression);
        return this.line("return");
      }
      return this.line(`return ${this.coerce(this.expr(node.expression), ret, node.expression)}`);
    }
    if (ts.isIfStatement(node)) return this.ifStatement(node, "");
    if (ts.isBlock(node)) {
      this.line("{");
      this.block(node);
      return this.line("}");
    }
    if (ts.isForStatement(node)) return this.forStatement(node);
    if (ts.isForOfStatement(node)) return this.forOfStatement(node);
    if (ts.isWhileStatement(node)) {
      this.line(`for ${this.condition(node.expression)} {`);
      this.body(node.statement);
      return this.line("}");
    }
    if (ts.isDoStatement(node)) {
      const first = this.fresh("first");
      this.line(`for ${first} := true; ${first} || ${this.condition(node.expression)}; ${first} = false {`);
      this.body(node.statement);
      return this.line("}");
    }
    if (ts.isBreakStatement(node)) {
      if (node.label) this.fail(node, "labeled break");
      return this.line("break");
    }
    if (ts.isContinueStatement(node)) {
      if (node.label) this.fail(node, "labeled continue");
      return this.line("continue");
    }
    if (ts.isThrowStatement(node)) return this.line(`rt.Throw(${this.expr(node.expression).c})`);
    if (ts.isTryStatement(node)) return this.tryStatement(node);
    if (ts.isSwitchStatement(node)) return this.switchStatement(node);
    if (ts.isFunctionDeclaration(node)) return this.localFunction(node);
    if (ts.isEmptyStatement(node)) return;
    if (ts.isInterfaceDeclaration(node) || ts.isTypeAliasDeclaration(node)) return;
    if (ts.isImportDeclaration(node)) this.fail(node, "import");
    if (ts.isExportDeclaration(node) || ts.isExportAssignment(node)) this.fail(node, "export statement");
    this.fail(node, ts.SyntaxKind[node.kind]);
  }

  private block(node: ts.Block): void {
    this.indent++;
    for (const s of node.statements) this.statement(s);
    this.indent--;
  }

  private body(node: ts.Statement): void {
    if (ts.isBlock(node)) return this.block(node);
    this.indent++;
    this.statement(node);
    this.indent--;
  }

  private variableStatement(node: ts.VariableStatement): void {
    for (const decl of node.declarationList.declarations) {
      if (!ts.isIdentifier(decl.name)) this.fail(decl, "destructuring declaration");
      const name = goName(decl.name.text);
      const type = this.declaredType(decl);
      const symbol = this.checker.getSymbolAtLocation(decl.name);
      const topLevel = symbol !== undefined && this.topLevelVars.has(symbol);
      if (!decl.initializer) {
        if (!topLevel) this.line(`var ${name} ${type}`);
        if (!topLevel && type === DYN) this.line(`${name} = rt.Undefined`);
      } else {
        const value = this.coerce(this.expr(decl.initializer), type, decl.initializer);
        this.line(topLevel ? `${name} = ${value}` : `var ${name} ${type} = ${value}`);
      }
      if (!topLevel && this.unused(decl.name)) this.line(`_ = ${name}`);
    }
  }

  private localFunction(node: ts.FunctionDeclaration): void {
    if (!node.name || !node.body) this.fail(node, "function without name or body");
    if (node.typeParameters?.length) this.fail(node, "generic local function");
    if (node.modifiers?.some((m) => m.kind === ts.SyntaxKind.AsyncKeyword)) this.fail(node, "async function");
    const { params, ret } = this.signature(node);
    const name = goName(node.name.text);
    this.line(`var ${name} func(${params})${ret ? " " + ret : ""}`);
    this.line(`${name} = func(${params})${ret ? " " + ret : ""} {`);
    this.functionBody(node.body, ret);
    this.line("}");
    if (this.unused(node.name)) this.line(`_ = ${name}`);
  }

  private ifStatement(node: ts.IfStatement, prefix: string): void {
    this.line(`${prefix}if ${this.condition(node.expression)} {`);
    this.body(node.thenStatement);
    const otherwise = node.elseStatement;
    if (!otherwise) return this.line("}");
    if (ts.isIfStatement(otherwise)) {
      this.lines[this.lines.length] = "";
      this.lines.pop();
      return this.ifStatement(otherwise, "} else ");
    }
    this.line("} else {");
    this.body(otherwise);
    this.line("}");
  }

  private forStatement(node: ts.ForStatement): void {
    let init = "";
    if (node.initializer) {
      if (ts.isVariableDeclarationList(node.initializer)) {
        const decls = node.initializer.declarations;
        if (decls.length !== 1 || !ts.isIdentifier(decls[0]!.name) || !decls[0]!.initializer)
          this.fail(node.initializer, "for initializer");
        const d = decls[0]!;
        const type = this.declaredType(d);
        init = `${goName((d.name as ts.Identifier).text)} := ${type}(${this.coerce(this.expr(d.initializer!), type, d.initializer!)})`;
      } else init = this.simpleStatement(node.initializer);
    }
    const cond = node.condition ? this.condition(node.condition) : "";
    const post = node.incrementor ? this.simpleStatement(node.incrementor) : "";
    this.line(`for ${init}; ${cond}; ${post} {`);
    this.body(node.statement);
    this.line("}");
  }

  private forOfStatement(node: ts.ForOfStatement): void {
    if (node.awaitModifier) this.fail(node, "for await");
    const init = node.initializer;
    if (!ts.isVariableDeclarationList(init) || init.declarations.length !== 1) this.fail(node, "for-of target");
    const target = init.declarations[0]!.name;
    const iterable = this.typeOf(node.expression);
    const src = this.expr(node.expression);
    if (this.mapper.arrayElement(iterable)) {
      if (!ts.isIdentifier(target)) this.fail(target, "destructured for-of over array");
      const items = this.fresh("items");
      const i = this.fresh("i");
      this.line(`for ${items}, ${i} := ${src.c}, 0; ${i} < len(${items}.Items); ${i}++ {`);
      this.line(`\t${goName(target.text)} := ${items}.Items[${i}]`);
      if (this.unused(target)) this.line(`\t_ = ${goName(target.text)}`);
      this.body(node.statement);
      return this.line("}");
    }
    if (this.mapper.mapTypes(iterable)) {
      if (!ts.isArrayBindingPattern(target) || target.elements.length !== 2) this.fail(target, "for-of over Map");
      const [k, v] = target.elements.map((e) =>
        ts.isBindingElement(e) && ts.isIdentifier(e.name) ? goName(e.name.text) : "_",
      );
      this.line(`for ${k}, ${v} := range ${src.c}.All() {`);
      this.body(node.statement);
      return this.line("}");
    }
    if (this.mapper.isString(iterable)) {
      if (!ts.isIdentifier(target)) this.fail(target, "destructured for-of over string");
      const r = this.fresh("r");
      this.line(`for _, ${r} := range ${src.c} {`);
      this.line(`\t${goName(target.text)} := string(${r})`);
      this.body(node.statement);
      return this.line("}");
    }
    this.fail(node.expression, "for-of over this iterable");
  }

  private tryStatement(node: ts.TryStatement): void {
    const escapes = (b: ts.Block | undefined) => b !== undefined && containsJump(b);
    if (escapes(node.tryBlock) || escapes(node.catchClause?.block) || escapes(node.finallyBlock))
      this.fail(node, "return, break or continue inside try");
    this.line("rt.Try(func() {");
    this.block(node.tryBlock);
    if (node.catchClause) {
      const v = node.catchClause.variableDeclaration;
      const name = v && ts.isIdentifier(v.name) ? goName(v.name.text) : "_";
      this.line(`}, func(${name} rt.Value) {`);
      this.block(node.catchClause.block);
    } else this.line("}, nil, func() {");
    if (node.finallyBlock) {
      if (node.catchClause) this.line("}, func() {");
      this.block(node.finallyBlock);
      this.line("})");
    } else this.line("}, nil)");
  }

  private switchStatement(node: ts.SwitchStatement): void {
    const subject = this.expr(node.expression);
    this.line(`switch ${subject.c} {`);
    let pending: string[] = [];
    for (const clause of node.caseBlock.clauses) {
      if (ts.isCaseClause(clause)) pending.push(this.coerce(this.expr(clause.expression), subject.t, clause.expression));
      if (clause.statements.length === 0) {
        if (ts.isDefaultClause(clause)) this.fail(clause, "default clause falling through");
        continue;
      }
      const stmts = [...clause.statements];
      const last = stmts[stmts.length - 1]!;
      const ends = ts.isBreakStatement(last) || ts.isReturnStatement(last) || ts.isThrowStatement(last) || ts.isContinueStatement(last);
      if (!ends) this.fail(clause, "case falling through");
      if (ts.isBreakStatement(last)) stmts.pop();
      this.line(ts.isDefaultClause(clause) && pending.length === 0 ? "default:" : `case ${pending.join(", ")}:`);
      if (ts.isDefaultClause(clause) && pending.length > 0) this.fail(clause, "case grouped with default");
      pending = [];
      this.indent++;
      for (const s of stmts) {
        if (ts.isBreakStatement(s)) this.fail(s, "break inside case");
        this.statement(s);
      }
      this.indent--;
    }
    this.line("}");
  }

  private expressionStatement(e: ts.Expression): void {
    this.line(this.simpleStatement(e));
  }

  /** An expression used as a statement: assignments and updates become Go
   * statements, anything else is evaluated for its effect. */
  private simpleStatement(e: ts.Expression): string {
    if (ts.isParenthesizedExpression(e)) return this.simpleStatement(e.expression);
    if (ts.isBinaryExpression(e) && isAssignment(e.operatorToken.kind)) return this.assignment(e);
    if (ts.isPrefixUnaryExpression(e) || ts.isPostfixUnaryExpression(e)) {
      const op = e.operator;
      if (op === ts.SyntaxKind.PlusPlusToken || op === ts.SyntaxKind.MinusMinusToken) {
        const delta = op === ts.SyntaxKind.PlusPlusToken ? "+" : "-";
        return this.store(e.operand, (cur) => `${cur} ${delta} 1`);
      }
    }
    const value = this.expr(e);
    if (ts.isCallExpression(e) || ts.isNewExpression(e)) {
      if (value.c.startsWith("func() ")) return `_ = ${value.c}`;
      return value.c;
    }
    return `_ = ${value.c}`;
  }

  private assignment(e: ts.BinaryExpression): string {
    const kind = e.operatorToken.kind;
    if (kind === ts.SyntaxKind.EqualsToken) {
      if (ts.isArrayLiteralExpression(e.left) || ts.isObjectLiteralExpression(e.left)) this.fail(e, "destructuring assignment");
      const target = this.lvalueType(e.left);
      return this.store(e.left, () => this.coerce(this.expr(e.right), target, e.right));
    }
    const op = compoundOperator(kind);
    if (!op) this.fail(e, "compound assignment " + ts.SyntaxKind[kind]);
    return this.store(e.left, (cur) => {
      const right = this.expr(e.right);
      return this.binaryCode(op, { c: cur, t: this.lvalueType(e.left) }, right, e.left, e.right, e);
    });
  }

  private lvalueType(target: ts.Expression): string {
    if (ts.isElementAccessExpression(target)) {
      const element = this.mapper.arrayElement(this.typeOf(target.expression));
      if (element) return this.mapper.goType(element);
    }
    return this.goTypeOf(target) || DYN;
  }

  /** Writes `value(current)` into `target`. */
  private store(target: ts.Expression, value: (current: string) => string): string {
    if (ts.isIdentifier(target)) {
      const name = goName(target.text);
      return `${name} = ${value(name)}`;
    }
    if (ts.isPropertyAccessExpression(target)) {
      const obj = this.expr(target.expression);
      const prop = target.name.text;
      if (obj.t.startsWith("*") && !obj.t.startsWith("*rt.")) {
        const symbol = this.checker.getSymbolAtLocation(target.name);
        if (symbol && (symbol.flags & ts.SymbolFlags.SetAccessor) !== 0)
          return `${obj.c}.set_${prop}(${value(`${obj.c}.get_${prop}()`)})`;
        return `${obj.c}.${goName(prop)} = ${value(`${obj.c}.${goName(prop)}`)}`;
      }
      if (obj.t === DYN) return `rt.SetProp(${obj.c}, "${prop}", ${value(`rt.GetProp(${obj.c}, "${prop}")`)})`;
      this.fail(target, "property assignment on " + obj.t);
    }
    if (ts.isElementAccessExpression(target)) {
      const obj = this.expr(target.expression);
      if (obj.t.startsWith("*rt.Array[")) {
        const index = this.coerce(this.expr(target.argumentExpression), "float64", target.argumentExpression);
        return `${obj.c}.Set(${index}, ${value(`${obj.c}.At(${index})`)})`;
      }
      this.fail(target, "element assignment on " + obj.t);
    }
    this.fail(target, "assignment target");
  }

  // ---- expressions ----------------------------------------------------

  /** Go code for `e` converted to the Go type `want`. */
  private coerce(e: Expr, want: string, node: ts.Node): string {
    if (!want || e.t === want) return e.c;
    if (want === DYN) {
      if (e.t === "") this.fail(node, "void value used");
      return e.c;
    }
    if (e.t === "nil") return "nil";
    if (e.t === DYN) {
      if (want === "float64") return `rt.ToNumber(${e.c})`;
      if (want === "string") return `rt.ToString(${e.c})`;
      if (want === "bool") return `rt.Truthy(${e.c})`;
      return `${e.c}.(${want})`;
    }
    if (e.t === "untyped") return e.c;
    // A Go func literal whose types match except for an unused trailing
    // parameter is handled by the callers that know the callback arity.
    this.fail(node, `conversion from ${e.t} to ${want}`);
  }

  private condition(e: ts.Expression): string {
    return this.truthy(this.expr(e), e);
  }

  private truthy(v: Expr, node: ts.Node): string {
    if (v.t === "bool") return v.c;
    if (v.t === "float64") return `(${v.c} != 0 && ${v.c} == ${v.c})`;
    if (v.t === "string") return `(${v.c} != "")`;
    if (v.t.startsWith("*") || v.t.startsWith("func(")) return `(${v.c} != nil)`;
    if (v.t === DYN) return `rt.Truthy(${v.c})`;
    this.fail(node, "truthiness of " + v.t);
  }

  private toStringCode(v: Expr): string {
    if (v.t === "string") return v.c;
    if (v.t === "float64") return `rt.NumberToString(${v.c})`;
    return `rt.ToString(${v.c})`;
  }

  expr(e: ts.Expression): Expr {
    if (ts.isParenthesizedExpression(e)) {
      const inner = this.expr(e.expression);
      return { c: `(${inner.c})`, t: inner.t };
    }
    if (ts.isAsExpression(e) || ts.isNonNullExpression(e) || ts.isSatisfiesExpression(e) || ts.isTypeAssertionExpression(e)) {
      const inner = this.expr(e.expression);
      const want = this.goTypeOf(e);
      if (inner.t === DYN && want && want !== DYN) return { c: this.coerce(inner, want, e), t: want };
      return inner;
    }
    if (ts.isNumericLiteral(e)) {
      const k = Number(e.text.replace(/_/g, ""));
      return { c: this.numberCode(k), t: "float64", k };
    }
    if (ts.isStringLiteral(e) || ts.isNoSubstitutionTemplateLiteral(e)) return { c: JSON.stringify(e.text), t: "string" };
    if (e.kind === ts.SyntaxKind.TrueKeyword) return { c: "true", t: "bool" };
    if (e.kind === ts.SyntaxKind.FalseKeyword) return { c: "false", t: "bool" };
    if (e.kind === ts.SyntaxKind.NullKeyword) return { c: "rt.Null", t: DYN };
    if (e.kind === ts.SyntaxKind.ThisKeyword) return { c: "this", t: this.goTypeOf(e) };
    if (ts.isIdentifier(e)) return this.identifier(e);
    if (ts.isTemplateExpression(e)) {
      const parts = [JSON.stringify(e.head.text)];
      for (const span of e.templateSpans) {
        parts.push(this.toStringCode(this.expr(span.expression)));
        if (span.literal.text) parts.push(JSON.stringify(span.literal.text));
      }
      return { c: parts.filter((p) => p !== '""').join(" + ") || '""', t: "string" };
    }
    if (ts.isArrayLiteralExpression(e)) return this.arrayLiteral(e);
    if (ts.isObjectLiteralExpression(e)) return this.objectLiteral(e);
    if (ts.isPrefixUnaryExpression(e)) return this.prefixUnary(e);
    if (ts.isPostfixUnaryExpression(e)) this.fail(e, "update expression used as a value");
    if (ts.isBinaryExpression(e)) {
      if (isAssignment(e.operatorToken.kind)) this.fail(e, "assignment used as a value");
      return this.binary(e);
    }
    if (ts.isConditionalExpression(e)) {
      const type = this.goTypeOf(e) || DYN;
      const cond = this.condition(e.condition);
      const a = this.coerce(this.expr(e.whenTrue), type, e.whenTrue);
      const b = this.coerce(this.expr(e.whenFalse), type, e.whenFalse);
      return { c: `func() ${type} { if ${cond} { return ${a} }; return ${b} }()`, t: type };
    }
    if (ts.isCallExpression(e)) return this.call(e);
    if (ts.isNewExpression(e)) return this.newExpression(e);
    if (ts.isPropertyAccessExpression(e)) return this.propertyAccess(e);
    if (ts.isElementAccessExpression(e)) return this.elementAccess(e);
    if (ts.isArrowFunction(e) || ts.isFunctionExpression(e)) return this.functionLiteral(e);
    if (ts.isTypeOfExpression(e)) {
      const v = this.expr(e.expression);
      return { c: `rt.TypeOf(${v.c})`, t: "string" };
    }
    if (ts.isAwaitExpression(e)) this.fail(e, "await");
    this.fail(e, ts.SyntaxKind[e.kind]);
  }

  private identifier(e: ts.Identifier): Expr {
    if (e.text === "undefined") {
      const want = this.contextualGoType(e);
      return want.startsWith("*") || want.startsWith("func(") ? { c: "nil", t: want } : { c: "rt.Undefined", t: DYN };
    }
    if (e.text === "NaN") return { c: "math.NaN()", t: "float64", ...this.use("math") };
    if (e.text === "Infinity") return { c: "math.Inf(1)", t: "float64", ...this.use("math") };
    const symbol = this.checker.getSymbolAtLocation(e);
    const decl = symbol?.valueDeclaration;
    let t = this.goTypeOf(e);
    if (decl && (ts.isVariableDeclaration(decl) || ts.isParameter(decl)) && ts.isIdentifier(decl.name)) {
      // The Go variable keeps its declared type; narrowing does not change it.
      t = this.mapper.goType(this.checker.getTypeAtLocation(decl.name)) || DYN;
      if (ts.isCatchClause(decl.parent)) t = DYN;
    }
    if (decl && ts.isFunctionDeclaration(decl)) t = this.mapper.goType(this.checker.getTypeOfSymbolAtLocation(symbol!, e));
    return { c: goName(e.text), t };
  }

  private numberCode(k: number): string {
    if (Number.isNaN(k) || !Number.isFinite(k) || Object.is(k, -0)) {
      this.imports.add("math");
      if (Number.isNaN(k)) return "math.NaN()";
      if (Object.is(k, -0)) return "math.Copysign(0, -1)";
      return k > 0 ? "math.Inf(1)" : "math.Inf(-1)";
    }
    return numberLiteral(k);
  }

  private use(pkg: string): object {
    this.imports.add(pkg);
    return {};
  }

  private contextualGoType(e: ts.Expression): string {
    const ctx = this.checker.getContextualType(e);
    return ctx ? this.mapper.goType(ctx) : DYN;
  }

  private arrayLiteral(e: ts.ArrayLiteralExpression): Expr {
    let type = this.goTypeOf(e);
    if (e.elements.length === 0 || type === "*rt.Array[" + DYN + "]") {
      const ctx = this.contextualGoType(e);
      if (ctx.startsWith("*rt.Array[")) type = ctx;
    }
    if (!type.startsWith("*rt.Array[")) this.fail(e, "array literal of type " + type);
    const element = type.slice("*rt.Array[".length, -1);
    if (e.elements.some(ts.isSpreadElement)) this.fail(e, "array spread");
    const items = e.elements.map((x) => this.coerce(this.expr(x), element, x));
    return { c: `rt.NewArray[${element}](${items.join(", ")})`, t: type };
  }

  private objectLiteral(e: ts.ObjectLiteralExpression): Expr {
    const parts: string[] = [];
    for (const p of e.properties) {
      if (ts.isPropertyAssignment(p) && (ts.isIdentifier(p.name) || ts.isStringLiteral(p.name)))
        parts.push(`"${p.name.text}"`, this.expr(p.initializer).c);
      else if (ts.isShorthandPropertyAssignment(p)) parts.push(`"${p.name.text}"`, goName(p.name.text));
      else this.fail(p, "object literal member");
    }
    return { c: `rt.NewObject(${parts.join(", ")})`, t: DYN };
  }

  private prefixUnary(e: ts.PrefixUnaryExpression): Expr {
    const v = this.expr(e.operand);
    switch (e.operator) {
      case ts.SyntaxKind.ExclamationToken:
        return { c: `!${this.truthy(v, e.operand)}`, t: "bool" };
      case ts.SyntaxKind.MinusToken:
        if (v.k !== undefined) return { c: this.numberCode(-v.k), t: "float64", k: -v.k };
        return { c: `-${this.coerce(v, "float64", e.operand)}`, t: "float64" };
      case ts.SyntaxKind.PlusToken:
        return { c: this.coerce(v, "float64", e.operand), t: "float64" };
      case ts.SyntaxKind.TildeToken:
        return { c: `float64(^rt.ToInt32(${this.coerce(v, "float64", e.operand)}))`, t: "float64" };
    }
    this.fail(e, "prefix " + ts.SyntaxKind[e.operator]);
  }

  private binary(e: ts.BinaryExpression): Expr {
    const kind = e.operatorToken.kind;
    if (kind === ts.SyntaxKind.AmpersandAmpersandToken || kind === ts.SyntaxKind.BarBarToken || kind === ts.SyntaxKind.QuestionQuestionToken)
      return this.logical(e);
    if (kind === ts.SyntaxKind.InstanceOfKeyword) {
      const v = this.expr(e.left);
      const cls = this.checker.getSymbolAtLocation(e.right);
      const name = cls?.getName();
      const target = name === "Error" ? "*rt.Error" : name ? `*${goName(name)}` : this.fail(e.right, "instanceof target");
      return { c: `func() bool { _, ok := any(${v.c}).(${target}); return ok }()`, t: "bool" };
    }
    const left = this.expr(e.left);
    const right = this.expr(e.right);
    const op = e.operatorToken.getText(this.sf);
    if (left.k !== undefined && right.k !== undefined) {
      const k = foldNumber(op, left.k, right.k);
      if (k !== null) return { c: this.numberCode(k), t: "float64", k };
    }
    return { c: this.binaryCode(op, left, right, e.left, e.right, e), t: binaryResultType(op, left, right) };
  }

  private binaryCode(op: string, left: Expr, right: Expr, ln: ts.Node, rn: ts.Node, node: ts.Node): string {
    const num = (v: Expr, n: ts.Node) => this.coerce(v, "float64", n);
    switch (op) {
      case "+":
        if (left.t === "float64" && right.t === "float64") return `${left.c} + ${right.c}`;
        if (left.t === "string" || right.t === "string") return `${this.toStringCode(left)} + ${this.toStringCode(right)}`;
        return `rt.Add(${left.c}, ${right.c})`;
      case "-":
      case "*":
      case "/":
        return `${num(left, ln)} ${op} ${num(right, rn)}`;
      case "%":
        return `rt.Mod(${num(left, ln)}, ${num(right, rn)})`;
      case "**":
        this.imports.add("math");
        return `math.Pow(${num(left, ln)}, ${num(right, rn)})`;
      case "<":
      case ">":
      case "<=":
      case ">=":
        if (left.t === "string" && right.t === "string") return `${left.c} ${op} ${right.c}`;
        return `${num(left, ln)} ${op} ${num(right, rn)}`;
      case "===":
      case "!==":
      case "==":
      case "!=": {
        const negate = op.startsWith("!");
        const loose = op.length === 2;
        const nullish = (v: Expr, n: ts.Node) =>
          n.kind === ts.SyntaxKind.NullKeyword || (ts.isIdentifier(n) && n.text === "undefined") ? v : null;
        const other = nullish(right, rn) ? left : nullish(left, ln) ? right : null;
        if (other && (other.t.startsWith("*") || other.t.startsWith("func("))) return `${other.c} ${negate ? "!=" : "=="} nil`;
        if (other && loose) return `${negate ? "!" : ""}rt.IsNullish(${other.c})`;
        if (left.t === right.t && left.t !== DYN && left.t !== "") return `${left.c} ${negate ? "!=" : "=="} ${right.c}`;
        const f = loose ? "rt.LooseEquals" : "rt.StrictEquals";
        return `${negate ? "!" : ""}${f}(${left.c}, ${right.c})`;
      }
      case "&":
      case "|":
      case "^":
        return `float64(rt.ToInt32(${num(left, ln)}) ${op} rt.ToInt32(${num(right, rn)}))`;
      case "<<":
      case ">>":
        return `float64(rt.ToInt32(${num(left, ln)}) ${op} (rt.ToUint32(${num(right, rn)}) & 31))`;
      case ">>>":
        return `float64(rt.ToUint32(${num(left, ln)}) >> (rt.ToUint32(${num(right, rn)}) & 31))`;
    }
    this.fail(node, "operator " + op);
  }

  private logical(e: ts.BinaryExpression): Expr {
    const kind = e.operatorToken.kind;
    const left = this.expr(e.left);
    const type = this.goTypeOf(e) || DYN;
    if (kind !== ts.SyntaxKind.QuestionQuestionToken && type === "bool" && left.t === "bool") {
      const right = this.coerce(this.expr(e.right), "bool", e.right);
      return { c: `${left.c} ${kind === ts.SyntaxKind.AmpersandAmpersandToken ? "&&" : "||"} ${right}`, t: "bool" };
    }
    const v = this.fresh("v");
    const lv: Expr = { c: v, t: left.t };
    const test =
      kind === ts.SyntaxKind.QuestionQuestionToken
        ? left.t.startsWith("*") || left.t.startsWith("func(")
          ? `${v} != nil`
          : left.t === DYN
            ? `!rt.IsNullish(${v})`
            : "true"
        : kind === ts.SyntaxKind.BarBarToken
          ? this.truthy(lv, e.left)
          : `!${this.truthy(lv, e.left)}`;
    const keep = this.coerce(lv, type, e.left);
    const right = this.coerce(this.expr(e.right), type, e.right);
    return { c: `func() ${type} { if ${v} := ${left.c}; ${test} { return ${keep} }; return ${right} }()`, t: type };
  }

  private functionLiteral(e: ts.ArrowFunction | ts.FunctionExpression, arity?: number): Expr {
    if (e.modifiers?.some((m) => m.kind === ts.SyntaxKind.AsyncKeyword)) this.fail(e, "async function");
    if (ts.isFunctionExpression(e) && containsThis(e.body)) this.fail(e, "function expression using this");
    const { params, ret, names, types } = this.signature(e);
    let paramList = params;
    const paramTypes = [...types];
    // Callbacks of array methods always receive (value, index).
    if (arity !== undefined && names.length < arity) {
      paramList += (paramList ? ", " : "") + "_ float64";
      paramTypes.push("float64");
    }
    const head = `func(${paramList})${ret ? " " + ret : ""}`;
    const saved = this.lines.splice(0);
    const indent = this.indent;
    this.indent = 1;
    if (ts.isBlock(e.body)) {
      this.functionBody(e.body, ret);
    } else {
      this.returnType.push(ret);
      this.indent++;
      if (ret) this.line(`return ${this.coerce(this.expr(e.body), ret, e.body)}`);
      else this.expressionStatement(e.body);
      this.indent--;
      this.returnType.pop();
    }
    const body = this.lines.splice(0);
    this.lines.push(...saved);
    this.indent = indent;
    const pad = "\t".repeat(indent);
    const t = `func(${paramTypes.join(", ")})${ret ? " " + ret : ""}`;
    return { c: `${head} {\n${body.map((l) => pad + l).join("\n")}\n${pad}}`, t };
  }

  private call(e: ts.CallExpression): Expr {
    if (e.questionDotToken) this.fail(e, "optional call");
    const callee = e.expression;
    const args = e.arguments;
    if (args.some(ts.isSpreadElement)) this.fail(e, "spread argument");
    if (ts.isPropertyAccessExpression(callee)) {
      if (callee.questionDotToken) this.fail(callee, "optional chaining");
      const special = this.builtinCall(callee, args, e);
      if (special) return special;
      const objType = this.typeOf(callee.expression);
      const method = callee.name.text;
      const staticTarget = ts.isIdentifier(callee.expression) ? this.checker.getSymbolAtLocation(callee.expression) : undefined;
      const obj = staticTarget && (staticTarget.flags & ts.SymbolFlags.Class) !== 0 ? { c: "", t: "" } : this.expr(callee.expression);
      const staticClass = staticTarget;
      if (staticClass && (staticClass.flags & ts.SymbolFlags.Class) !== 0) {
        const sig = this.checker.getResolvedSignature(e);
        return { c: `${goName(staticClass.getName())}_${goName(method)}(${this.arguments(args, sig, e)})`, t: this.goTypeOf(e) };
      }
      if (this.mapper.className(objType)) {
        const sig = this.checker.getResolvedSignature(e);
        return { c: `${obj.c}.${goName(method)}(${this.arguments(args, sig, e)})`, t: this.goTypeOf(e) };
      }
      this.fail(e, `method call ${method} on ${obj.t}`);
    }
    if (ts.isIdentifier(callee)) {
      const fn = this.builtinFunction(callee.text, args, e);
      if (fn) return fn;
      const target = this.expr(callee);
      const sig = this.checker.getResolvedSignature(e);
      if (target.t === DYN) this.fail(e, "call of a dynamic value");
      return { c: `${target.c}(${this.arguments(args, sig, e)})`, t: this.goTypeOf(e) };
    }
    this.fail(e, "call of " + ts.SyntaxKind[callee.kind]);
  }

  private arguments(args: ts.NodeArray<ts.Expression>, sig: ts.Signature | undefined, node: ts.Node): string {
    if (!sig) this.fail(node, "unresolved call");
    const params = sig.getParameters();
    if (args.length !== params.length) this.fail(node, "call with omitted or extra arguments");
    return args
      .map((a, i) => this.coerce(this.expr(a), this.mapper.goType(this.checker.getTypeOfSymbol(params[i]!)) || DYN, a))
      .join(", ");
  }

  private callback(arg: ts.Expression, arity: number): string {
    if (ts.isArrowFunction(arg) || ts.isFunctionExpression(arg)) return this.functionLiteral(arg, arity).c;
    this.fail(arg, "callback that is not a function literal");
  }

  private builtinFunction(name: string, args: ts.NodeArray<ts.Expression>, e: ts.CallExpression): Expr | null {
    const symbol = this.checker.getSymbolAtLocation(e.expression);
    const isLib = this.isLib(symbol);
    if (!isLib) return null;
    const a = (i: number) => this.expr(args[i]!);
    switch (name) {
      case "String":
        return { c: this.toStringCode(a(0)), t: "string" };
      case "Number":
        return { c: this.coerce(a(0), "float64", args[0]!), t: "float64" };
      case "Boolean":
        return { c: this.truthy(a(0), args[0]!), t: "bool" };
      case "parseInt":
        return { c: `rt.ParseInt(${this.coerce(a(0), "string", args[0]!)}, ${args[1] ? this.coerce(a(1), "float64", args[1]) : "10"})`, t: "float64" };
      case "parseFloat":
        return { c: `rt.StringToNumber(${this.coerce(a(0), "string", args[0]!)})`, t: "float64" };
      case "isNaN":
        this.imports.add("math");
        return { c: `math.IsNaN(${this.coerce(a(0), "float64", args[0]!)})`, t: "float64" };
    }
    this.fail(e, "global function " + name);
  }

  private builtinCall(callee: ts.PropertyAccessExpression, args: ts.NodeArray<ts.Expression>, e: ts.CallExpression): Expr | null {
    const method = callee.name.text;
    const objNode = callee.expression;
    const num = (i: number) => this.coerce(this.expr(args[i]!), "float64", args[i]!);
    const str = (i: number) => this.coerce(this.expr(args[i]!), "string", args[i]!);
    if (ts.isIdentifier(objNode)) {
      const symbol = this.checker.getSymbolAtLocation(objNode);
      const isLib = this.isLib(symbol);
      if (isLib && objNode.text === "console") {
        const f = method === "error" || method === "warn" ? "rt.ErrorLog" : method === "log" || method === "info" ? "rt.Log" : null;
        if (!f) this.fail(e, "console." + method);
        return { c: `${f}(${args.map((x) => this.expr(x).c).join(", ")})`, t: "" };
      }
      if (isLib && objNode.text === "Math") {
        const unary: Record<string, string> = {
          floor: "math.Floor", ceil: "math.Ceil", abs: "math.Abs", sqrt: "math.Sqrt", trunc: "math.Trunc",
          log: "math.Log", exp: "math.Exp", sin: "math.Sin", cos: "math.Cos", log2: "math.Log2", log10: "math.Log10",
        };
        if (unary[method]) {
          this.imports.add("math");
          return { c: `${unary[method]}(${num(0)})`, t: "float64" };
        }
        if (method === "round") return { c: `rt.MathRound(${num(0)})`, t: "float64" };
        if (method === "pow") {
          this.imports.add("math");
          return { c: `math.Pow(${num(0)}, ${num(1)})`, t: "float64" };
        }
        if (method === "max" || method === "min")
          return { c: `rt.Math${method === "max" ? "Max" : "Min"}(${args.map((_, i) => num(i)).join(", ")})`, t: "float64" };
        this.fail(e, "Math." + method);
      }
      if (isLib && objNode.text === "Number" && method === "isInteger") return { c: `rt.IsInteger(${num(0)})`, t: "bool" };
      if (isLib && objNode.text === "Object" && method === "keys") {
        const v = this.expr(args[0]!);
        if (v.t !== DYN) this.fail(e, "Object.keys of " + v.t);
        return { c: `${v.c}.(*rt.Object).Keys()`, t: "*rt.Array[string]" };
      }
    }
    const objType = this.typeOf(objNode);
    if (this.mapper.isString(objType)) {
      const s = this.coerce(this.expr(objNode), "string", objNode);
      const rest = (from: number) => args.slice(from).map((_, i) => num(i + from));
      switch (method) {
        case "toUpperCase":
          this.imports.add("strings");
          return { c: `strings.ToUpper(${s})`, t: "string" };
        case "toLowerCase":
          this.imports.add("strings");
          return { c: `strings.ToLower(${s})`, t: "string" };
        case "trim":
          return { c: `rt.StrTrim(${s})`, t: "string" };
        case "includes":
          this.imports.add("strings");
          return { c: `strings.Contains(${s}, ${str(0)})`, t: "bool" };
        case "startsWith":
          this.imports.add("strings");
          return { c: `strings.HasPrefix(${s}, ${str(0)})`, t: "bool" };
        case "endsWith":
          this.imports.add("strings");
          return { c: `strings.HasSuffix(${s}, ${str(0)})`, t: "bool" };
        case "indexOf":
          return { c: `rt.StrIndexOf(${s}, ${str(0)})`, t: "float64" };
        case "slice":
          return { c: `rt.StrSlice(${[s, ...rest(0)].join(", ")})`, t: "string" };
        case "substring":
          return { c: `rt.StrSubstring(${[s, ...rest(0)].join(", ")})`, t: "string" };
        case "charAt":
          return { c: `rt.StrCharAt(${s}, ${num(0)})`, t: "string" };
        case "charCodeAt":
          return { c: `rt.StrCharCodeAt(${s}, ${num(0)})`, t: "float64" };
        case "repeat":
          return { c: `rt.StrRepeat(${s}, ${num(0)})`, t: "string" };
        case "padStart":
        case "padEnd":
          return {
            c: `rt.Str${method === "padStart" ? "PadStart" : "PadEnd"}(${s}, ${num(0)}${args[1] ? ", " + str(1) : ""})`,
            t: "string",
          };
        case "split":
          if (!args[0] || !this.mapper.isString(this.typeOf(args[0]))) this.fail(e, "split without a string separator");
          return { c: `rt.StrSplit(${s}, ${str(0)})`, t: "*rt.Array[string]" };
        case "replaceAll":
        case "replace":
          if (!this.mapper.isString(this.typeOf(args[0]!)) || !this.mapper.isString(this.typeOf(args[1]!)))
            this.fail(e, "replace with a pattern or a function");
          this.imports.add("strings");
          return { c: `strings.${method === "replace" ? "Replace" : "ReplaceAll"}(${s}, ${str(0)}, ${str(1)}${method === "replace" ? ", 1" : ""})`, t: "string" };
        case "toString":
          return { c: s, t: "string" };
      }
      this.fail(e, "string method " + method);
    }
    if (this.mapper.isNumber(objType) && method === "toString" && args.length === 0)
      return { c: `rt.NumberToString(${this.coerce(this.expr(objNode), "float64", objNode)})`, t: "string" };
    const element = this.mapper.arrayElement(objType);
    if (element) {
      const arr = this.expr(objNode).c;
      const elem = this.mapper.goType(element);
      const resultType = this.goTypeOf(e);
      switch (method) {
        case "push":
          return { c: `${arr}.Push(${args.map((x) => this.coerce(this.expr(x), elem, x)).join(", ")})`, t: "float64" };
        case "pop":
          return { c: `${arr}.Pop()`, t: elem };
        case "join":
          return { c: `${arr}.Join(${args[0] ? str(0) : ""})`, t: "string" };
        case "indexOf":
        case "includes":
          return { c: `${arr}.${method === "indexOf" ? "IndexOf" : "Includes"}(${this.coerce(this.expr(args[0]!), elem, args[0]!)})`, t: method === "indexOf" ? "float64" : "bool" };
        case "slice":
          return { c: `${arr}.Slice(${args.map((_, i) => num(i)).join(", ")})`, t: resultType };
        case "map": {
          const out = resultType.slice("*rt.Array[".length, -1);
          return { c: `rt.Map[${elem}, ${out}](${arr}, ${this.callback(args[0]!, 2)})`, t: resultType };
        }
        case "filter":
          return { c: `${arr}.Filter(${this.callback(args[0]!, 2)})`, t: resultType };
        case "forEach":
          return { c: `${arr}.ForEach(${this.callback(args[0]!, 2)})`, t: "" };
        case "some":
        case "every":
          return { c: `${arr}.${method === "some" ? "Some" : "Every"}(${this.callback(args[0]!, 2)})`, t: "bool" };
        case "reduce": {
          if (!args[1]) this.fail(e, "reduce without an initial value");
          const acc = this.goTypeOf(e);
          return { c: `rt.Reduce[${elem}, ${acc}](${arr}, ${this.callback(args[0]!, 3)}, ${this.coerce(this.expr(args[1]), acc, args[1])})`, t: acc };
        }
      }
      this.fail(e, "array method " + method);
    }
    const kv = this.mapper.mapTypes(objType);
    if (kv) {
      const m = this.expr(objNode).c;
      const [k, v] = kv.map((t) => this.mapper.goType(t));
      const key = () => this.coerce(this.expr(args[0]!), k!, args[0]!);
      switch (method) {
        case "get":
          return { c: `${m}.Get(${key()})`, t: v! === "float64" || v! === "string" || v! === "bool" ? this.fail(e, "Map.get of a primitive value") : v! };
        case "set":
          return { c: `${m}.Set(${key()}, ${this.coerce(this.expr(args[1]!), v!, args[1]!)})`, t: this.goTypeOf(e) };
        case "has":
          return { c: `${m}.Has(${key()})`, t: "bool" };
        case "delete":
          return { c: `${m}.Delete(${key()})`, t: "bool" };
      }
      this.fail(e, "Map method " + method);
    }
    return null;
  }

  private newExpression(e: ts.NewExpression): Expr {
    const args = e.arguments ?? ts.factory.createNodeArray();
    if (!ts.isIdentifier(e.expression)) this.fail(e, "new of an expression");
    const name = e.expression.text;
    const symbol = this.checker.getSymbolAtLocation(e.expression);
    const isLib = this.isLib(symbol);
    if (isLib) {
      if (name === "Error" || name === "TypeError") {
        const msg = args[0] ? this.coerce(this.expr(args[0]), "string", args[0]) : '""';
        return { c: name === "Error" ? `rt.NewError(${msg})` : `rt.NewTypeError(${msg})`, t: "*rt.Error" };
      }
      if (name === "Map") {
        if (args.length) this.fail(e, "new Map with entries");
        const type = this.goTypeOf(e);
        const ctx = type.includes(DYN) ? this.contextualGoType(e) : type;
        return { c: `rt.NewMap[${ctx.slice("*rt.OrderedMap[".length, -1)}]()`, t: ctx };
      }
      this.fail(e, "new " + name);
    }
    const sig = this.checker.getResolvedSignature(e);
    const type = this.goTypeOf(e);
    const typeArgs = type.includes("[") ? type.slice(type.indexOf("[")) : "";
    return { c: `New${goName(name)}${typeArgs}(${this.arguments(args, sig, e)})`, t: type };
  }

  private propertyAccess(e: ts.PropertyAccessExpression): Expr {
    if (e.questionDotToken) this.fail(e, "optional chaining");
    const name = e.name.text;
    if (ts.isIdentifier(e.expression)) {
      const symbol = this.checker.getSymbolAtLocation(e.expression);
      const isLib = this.isLib(symbol);
      if (isLib && e.expression.text === "Math") {
        const constants: Record<string, string> = { PI: "math.Pi", E: "math.E" };
        if (!constants[name]) this.fail(e, "Math." + name);
        this.imports.add("math");
        return { c: constants[name]!, t: "float64" };
      }
      if (symbol && (symbol.flags & ts.SymbolFlags.Class) !== 0 && !isLib) this.fail(e, "static property");
    }
    const objType = this.typeOf(e.expression);
    const obj = this.expr(e.expression);
    if (name === "length" && (this.mapper.isString(objType) || obj.t === "string"))
      return { c: `rt.StrLen(${this.coerce(obj, "string", e.expression)})`, t: "float64" };
    if (name === "length" && obj.t.startsWith("*rt.Array[")) return { c: `${obj.c}.Length()`, t: "float64" };
    if (name === "size" && obj.t.startsWith("*rt.OrderedMap[")) return { c: `${obj.c}.Size()`, t: "float64" };
    if (obj.t === "*rt.Error" && (name === "message" || name === "name"))
      return { c: `${obj.c}.${name === "message" ? "Message" : "Name"}`, t: "string" };
    if (obj.t.startsWith("*") && !obj.t.startsWith("*rt.")) {
      const symbol = this.checker.getSymbolAtLocation(e.name);
      if (symbol && (symbol.flags & ts.SymbolFlags.GetAccessor) !== 0) return { c: `${obj.c}.get_${name}()`, t: this.goTypeOf(e) };
      const decl = symbol?.valueDeclaration;
      const t = decl && (ts.isPropertyDeclaration(decl) || ts.isParameter(decl)) ? this.mapper.goType(this.checker.getTypeAtLocation(decl.name)) || DYN : this.goTypeOf(e);
      return { c: `${obj.c}.${goName(name)}`, t };
    }
    if (obj.t === DYN) return { c: `rt.GetProp(${obj.c}, "${name}")`, t: DYN };
    this.fail(e, `property ${name} of ${obj.t}`);
  }

  private elementAccess(e: ts.ElementAccessExpression): Expr {
    if (e.questionDotToken) this.fail(e, "optional chaining");
    const obj = this.expr(e.expression);
    const objType = this.typeOf(e.expression);
    if (obj.t.startsWith("*rt.Array[")) {
      const element = obj.t.slice("*rt.Array[".length, -1);
      const index = this.coerce(this.expr(e.argumentExpression), "float64", e.argumentExpression);
      return { c: `${obj.c}.At(${index})`, t: element };
    }
    if (this.mapper.isString(objType))
      return { c: `rt.StrCharAt(${this.coerce(obj, "string", e.expression)}, ${this.coerce(this.expr(e.argumentExpression), "float64", e.argumentExpression)})`, t: "string" };
    if (obj.t === DYN && ts.isStringLiteral(e.argumentExpression))
      return { c: `rt.GetProp(${obj.c}, ${JSON.stringify(e.argumentExpression.text)})`, t: DYN };
    this.fail(e, "element access on " + obj.t);
  }
}

function numberLiteral(n: number): string {
  const s = String(n);
  return /[.e]/.test(s) ? s : s + ".0";
}

function foldNumber(op: string, a: number, b: number): number | null {
  switch (op) {
    case "+": return a + b;
    case "-": return a - b;
    case "*": return a * b;
    case "/": return a / b;
    case "%": return a % b;
    case "**": return a ** b;
    case "&": return a & b;
    case "|": return a | b;
    case "^": return a ^ b;
    case "<<": return a << b;
    case ">>": return a >> b;
    case ">>>": return a >>> b;
  }
  return null;
}

function isAssignment(kind: ts.SyntaxKind): boolean {
  return kind >= ts.SyntaxKind.FirstAssignment && kind <= ts.SyntaxKind.LastAssignment;
}

function compoundOperator(kind: ts.SyntaxKind): string | null {
  const map: Partial<Record<ts.SyntaxKind, string>> = {
    [ts.SyntaxKind.PlusEqualsToken]: "+",
    [ts.SyntaxKind.MinusEqualsToken]: "-",
    [ts.SyntaxKind.AsteriskEqualsToken]: "*",
    [ts.SyntaxKind.SlashEqualsToken]: "/",
    [ts.SyntaxKind.PercentEqualsToken]: "%",
    [ts.SyntaxKind.AmpersandEqualsToken]: "&",
    [ts.SyntaxKind.BarEqualsToken]: "|",
    [ts.SyntaxKind.CaretEqualsToken]: "^",
    [ts.SyntaxKind.LessThanLessThanEqualsToken]: "<<",
    [ts.SyntaxKind.GreaterThanGreaterThanEqualsToken]: ">>",
  };
  return map[kind] ?? null;
}

function binaryResultType(op: string, left: Expr, right: Expr): string {
  if (["<", ">", "<=", ">=", "===", "!==", "==", "!="].includes(op)) return "bool";
  if (op === "+") {
    if (left.t === "float64" && right.t === "float64") return "float64";
    if (left.t === "string" || right.t === "string") return "string";
    return DYN;
  }
  return "float64";
}

function endsWithReturn(body: ts.Block): boolean {
  const last = body.statements[body.statements.length - 1];
  if (!last) return false;
  if (ts.isReturnStatement(last) || ts.isThrowStatement(last)) return true;
  if (ts.isIfStatement(last) && last.elseStatement) {
    const branch = (s: ts.Statement) => (ts.isBlock(s) ? endsWithReturn(s) : ts.isReturnStatement(s) || ts.isThrowStatement(s));
    return branch(last.thenStatement) && branch(last.elseStatement);
  }
  return false;
}

function containsJump(node: ts.Node): boolean {
  let found = false;
  const visit = (n: ts.Node, loops: number): void => {
    if (found || ts.isFunctionLike(n)) return;
    if (ts.isReturnStatement(n)) found = true;
    if ((ts.isBreakStatement(n) || ts.isContinueStatement(n)) && loops === 0) found = true;
    const inner = ts.isIterationStatement(n, false) || ts.isSwitchStatement(n) ? loops + 1 : loops;
    ts.forEachChild(n, (c) => visit(c, inner));
  };
  ts.forEachChild(node, (c) => visit(c, 0));
  return found;
}

function containsThis(node: ts.Node): boolean {
  let found = false;
  const visit = (n: ts.Node): void => {
    if (found) return;
    if (n.kind === ts.SyntaxKind.ThisKeyword) found = true;
    if (ts.isFunctionDeclaration(n) || ts.isFunctionExpression(n)) return;
    ts.forEachChild(n, visit);
  };
  ts.forEachChild(node, visit);
  return found;
}
