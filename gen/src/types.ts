// Maps TypeScript checker types to Go types. A type the generator cannot map
// to a plain Go type becomes rt.Value, the dynamic value.
import ts from "typescript";

export const DYN = "rt.Value";

const GO_RESERVED = new Set([
  "break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough", "for",
  "func", "go", "goto", "if", "import", "interface", "map", "package", "range", "return", "select",
  "struct", "switch", "type", "var",
  // Predeclared names the generated code relies on.
  "any", "append", "bool", "cap", "close", "copy", "delete", "error", "false", "float64", "int",
  "iota", "len", "make", "max", "min", "new", "nil", "panic", "print", "println", "real",
  "recover", "string", "true", "rt", "math", "strings", "main", "init",
]);

/** A Go identifier for a TypeScript name: `$` is not allowed in Go, and Go
 * keywords and the predeclared names the output uses get a trailing `_`. */
export function goName(name: string): string {
  const safe = name.replace(/\$/g, "_S_");
  return GO_RESERVED.has(safe) ? safe + "_" : safe;
}

function isLibSymbol(symbol: ts.Symbol): boolean {
  return (symbol.declarations ?? []).some((d) => d.getSourceFile().hasNoDefaultLib);
}

export interface TypeMapper {
  goType(type: ts.Type): string;
  isNumber(type: ts.Type): boolean;
  isString(type: ts.Type): boolean;
  isBoolean(type: ts.Type): boolean;
  arrayElement(type: ts.Type): ts.Type | null;
  mapTypes(type: ts.Type): [ts.Type, ts.Type] | null;
  className(type: ts.Type): string | null;
  /** The type without undefined and null, and whether either was present. */
  withoutNullish(type: ts.Type): { type: ts.Type; nullish: boolean };
}

export function createTypeMapper(checker: ts.TypeChecker, classNames: Set<string>): TypeMapper {
  const flagsOf = (t: ts.Type) => t.flags;
  const isNumber = (t: ts.Type) => (flagsOf(t) & ts.TypeFlags.NumberLike) !== 0;
  const isString = (t: ts.Type) => (flagsOf(t) & ts.TypeFlags.StringLike) !== 0;
  const isBoolean = (t: ts.Type) => (flagsOf(t) & ts.TypeFlags.BooleanLike) !== 0;

  const withoutNullish = (t: ts.Type) => {
    if (!t.isUnion()) return { type: t, nullish: false };
    const kept = t.types.filter((p) => (p.flags & (ts.TypeFlags.Undefined | ts.TypeFlags.Null)) === 0);
    const nullish = kept.length !== t.types.length;
    if (kept.length === 1) return { type: kept[0]!, nullish };
    // boolean is the union true | false.
    if (kept.length > 1 && kept.every(isBoolean)) return { type: checker.getBooleanType(), nullish };
    return { type: t, nullish };
  };

  const arrayElement = (t: ts.Type): ts.Type | null => {
    if (checker.isArrayType(t)) return checker.getTypeArguments(t as ts.TypeReference)[0] ?? null;
    return null;
  };

  const mapTypes = (t: ts.Type): [ts.Type, ts.Type] | null => {
    const symbol = t.getSymbol();
    if (symbol?.getName() !== "Map") return null;
    const args = checker.getTypeArguments(t as ts.TypeReference);
    return args.length === 2 ? [args[0]!, args[1]!] : null;
  };

  const className = (t: ts.Type): string | null => {
    const symbol = t.getSymbol();
    if (!symbol || (symbol.flags & ts.SymbolFlags.Class) === 0) return null;
    return classNames.has(symbol.getName()) ? symbol.getName() : null;
  };

  const goType = (t: ts.Type): string => {
    if ((t.flags & ts.TypeFlags.Void) !== 0) return "";
    if (isNumber(t)) return "float64";
    if (isString(t)) return "string";
    if (isBoolean(t)) return "bool";
    const stripped = withoutNullish(t);
    if (stripped.type !== t) {
      // T | undefined is representable only when T's Go zero value is nil.
      const inner = goType(stripped.type);
      return inner.startsWith("*") || inner.startsWith("func(") ? inner : DYN;
    }
    if (t.isUnion() && t.types.every(isBoolean)) return "bool";
    const element = arrayElement(t);
    if (element) return `*rt.Array[${goType(element)}]`;
    const kv = mapTypes(t);
    if (kv) {
      const key = goType(kv[0]);
      // A Go map key must be comparable; every mapped key type is.
      return `*rt.OrderedMap[${key}, ${goType(kv[1])}]`;
    }
    const cls = className(t);
    if (cls) return `*${cls}`;
    if (t.getSymbol()?.getName() === "Error" && isLibSymbol(t.getSymbol()!)) return "*rt.Error";
    if ((t.flags & ts.TypeFlags.TypeParameter) !== 0) return goName(t.getSymbol()!.getName());
    const signatures = t.getCallSignatures();
    if (signatures.length === 1 && t.getProperties().length === 0) {
      const sig = signatures[0]!;
      const params = sig.getParameters().map((p) => goType(checker.getTypeOfSymbol(p)));
      const ret = goType(sig.getReturnType());
      return `func(${params.join(", ")})${ret ? " " + ret : ""}`;
    }
    return DYN;
  };

  return { goType, isNumber, isString, isBoolean, arrayElement, mapTypes, className, withoutNullish };
}
