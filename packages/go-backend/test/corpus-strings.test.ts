import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("typed trim and its legacy aliases use ECMAScript whitespace over UTF-16", () => {
  const input = put(
    "trim-ecmascript.ts",
    `
function sample(s: string): void {
  console.log(s.trim().length, s.trimStart().length, s.trimEnd().length);
}
sample("\\ufeff \\r\\n😀\\u2028\\u2009");
sample("\\ufeff\\u0085\\u0085\\u3000");
sample("\\u200b\\u180e\\u2000");
sample("\\u2028\\ufeff\\u00a0");
console.log("\\ufeff\\uD800\\u2029".trim().charCodeAt(0));
console.log("\\u00a0 x\\u200A".trimLeft().length, "\\u00a0 x\\u200A".trimRight().length);
`,
  );
  const output = join(dir, "trim-ecmascript.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "trim-ecmascript")).toBe("2 4 6\n2 3 3\n2 3 2\n0 0 0\n55296\n2 3\n");
});

test("bounded typed padding preserves UTF-16, default fill and operand evaluation", () => {
  const input = put(
    "bounded-pad.ts",
    `
function source(): string { console.log("source"); return "wide"; }
function fill(): string { console.log("fill"); return "😍"; }
console.log(source().padStart(1, fill()));
console.log("v".padStart(6, "ab"), "v".padEnd(6, "ab"));
console.log("😀".padEnd(4, "!").length);
console.log("x".padStart(2, "😀").charCodeAt(0), "x".padEnd(2, "😀").charCodeAt(1));
console.log("x".padEnd(4.9, "-").length, "m".padStart(-2, "x"), "z".padStart(3));
let held = "a";
function change(): string { held = "after"; return "z"; }
console.log(held.padStart(3, change()));
console.log(held);
`,
  );
  const output = join(dir, "bounded-pad.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "bounded-pad")).toBe(
    "source\nfill\nwide\nababav vababa\n4\n55357 55357\n4 m   z\nzza\nafter\n",
  );
});

test.each([
  [
    "unproven-padding.ts",
    'function pad(width: number): string { return "x".padStart(width, "z"); } console.log(pad(3));',
    /bounded literal target/,
  ],
  ["oversized-padding.ts", 'console.log("x".padEnd(1e9, "z"));', /bounded literal target/],
])("padding outside the supported lane does not replace output: %s", (name, code, detail) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(result.stderr).toMatch(detail);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("bounded primitive JSON.stringify preserves lone surrogates, controls and numbers", () => {
  const input = put(
    "scalar-json.ts",
    `
function show(value: string): void { console.log(JSON.stringify(value.slice(0, 1024))); }
show("");
show("\\u0000\\b\\t\\n\\f\\r\\u001f\\"\\\\<> &");
show("甲😀\\u2028\\u2029\\ud800Z\\udfff");
console.log(JSON.stringify("\\uD800"));
console.log(JSON.stringify(-0));
console.log(JSON.stringify(0/0));
console.log(JSON.stringify(1/0));
console.log(JSON.stringify(true));
console.log(JSON.stringify(null));
console.log(JSON.stringify(0 / 0), "still null");
`,
  );
  const output = join(dir, "scalar-json.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "scalar-json");
  expect(stdout.split("\n")).toHaveLength(11);
  expect(stdout).toContain("\\u0000\\b\\t\\n\\f\\r\\u001f");
  expect(stdout).toContain("<> &");
  expect(stdout).toContain("\\ud800Z\\udfff");
  expect(stdout).toContain('"\\ud800"\n');
  expect(stdout.endsWith("0\nnull\nnull\ntrue\nnull\nnull still null\n")).toBe(true);
});

test("checked primitive JSON.stringify handles runtime text without a static size bound", () => {
  const input = put(
    "unbounded-json-input.ts",
    `
function quote(value: string): string { return JSON.stringify(value); }
console.log(quote("hi"));
console.log(quote('\\ud800 \\u0000"甲😀'));
const longerQuoted = quote("x".repeat(96));
console.log(longerQuoted.length);
`,
  );
  const output = join(dir, "unbounded-json-input.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JSONQuoteChecked");
  expect(runGo(output, input, "unbounded-json-input")).toBe(
    '"hi"\n"\\ud800 \\u0000\\\"甲😀"\n98\n',
  );
});

test("non-scalar JSON.stringify stays refused without replacing output", () => {
  const input = put("non-scalar-json.ts", "console.log(JSON.stringify({ a: 1 }));");
  const output = put("non-scalar-json.ts.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*outside bounded primitive/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  ["format-padding", 'console.log("".padStart(2, "%s"), "not literal");', "not literal\n"],
  ["format-json", 'console.log(JSON.stringify("%s"), "not literal");', '"not literal"\n'],
])(
  "primitive formatting uses the evaluated string without treating it as inert: %s",
  (name, source, want) => {
    const input = put(name + ".ts", source);
    const output = join(dir, name + ".go");
    expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
    expect(runGo(output, input, name)).toBe(want);
  },
);

test("unchanged upstream 3020 keeps lastIndexOf positions and optional undefined", () => {
  const input = join(root, "tests", "corpus", "3020-string-last-index-position.ts");
  const output = join(dir, "3020-string-last-index-position.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "3020-string-last-index-position");
  expect(stdout.split("\n")).toHaveLength(25);
  expect(stdout.endsWith("4 4\n2 4\n")).toBe(true);
});

test("UTF-16 repair preserves valid pairs and reverse search rejects odd byte offsets", () => {
  const input = put(
    "utf16-wellformed.ts",
    `
function sample(s: string): void {
  console.log(s.isWellFormed(), s.toWellFormed().isWellFormed(), s.length, s.toWellFormed().length);
}
sample("");
sample("abc");
sample("漢😀");
sample("\\uD800");
sample("\\uDC00");
sample("x\\uD800\\uD83D\\uDE00\\uDC00y");
const s = "\\uD800\\uD83D\\uDE00\\uDC00";
console.log(s.toWellFormed().charCodeAt(0), s.toWellFormed().charCodeAt(1), s.toWellFormed().charCodeAt(2), s.toWellFormed().charCodeAt(3));
console.log("a\\u0100\\u6100".lastIndexOf("a"), "\\u0100\\u6100".lastIndexOf("a"), "a\\u0100\\u6100".lastIndexOf("", 0/0));
console.log("😀x😀y".lastIndexOf("\\ud83d"), "😀x😀y".lastIndexOf("\\ude00", 2), "😀x😀y".lastIndexOf("\\ude00", Infinity));
`,
  );
  const output = join(dir, "utf16-wellformed.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "utf16-wellformed")).toBe(
    "true true 0 0\ntrue true 3 3\ntrue true 3 3\nfalse true 1 1\nfalse true 1 1\nfalse true 6 6\n65533 55357 56832 65533\n0 -1 3\n3 1 4\n",
  );
});

test("typed optional nullish fallback evaluates each operand at most once and retains falsy values", () => {
  const input = put(
    "optional-nullish-order.ts",
    `
let count = 0;
function pick(value: boolean): number | undefined { count += 1; return value ? 0 : undefined; }
function fallback(): number { count += 10; return 7; }
console.log(pick(true) ?? fallback(), count, pick(false) ?? fallback(), count);
function text(value: boolean): string | null { return value ? "" : null; }
console.log((text(true) ?? "fallback").length, (text(false) ?? "fallback").length);
`,
  );
  const output = join(dir, "optional-nullish-order.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "optional-nullish-order")).toBe("0 1 7 12\n0 8\n");
});

test("a mixed-result nullish union stays explicitly unsupported", () => {
  const input = put(
    "mixed-nullish.ts",
    `
function value(key: number): number | string | undefined { return key === 1 ? 1 : key === 2 ? "two" : undefined; }
function get(key: number): number | string { return value(key) ?? "fallback"; }
console.log(get(1) === 1);
`,
  );
  const output = put("mixed-nullish.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("bounded number character codes preserve UTF-16, wrapping, and evaluation order", () => {
  const entry = put(
    "character-codes.ts",
    `
console.log(String.fromCharCode().length);
console.log(String.fromCharCode(65, 66, 67));
console.log("pair", String.fromCharCode(0xd83d, 0xde00), String.fromCharCode(0xd83d, 0xde00).length);
console.log("point", String.fromCodePoint(69, 0x1f9ea, 0xd800).length);
console.log("literal-unit", String.fromCodePoint(0xd800).charCodeAt(0));
function code(n: number): string { return String.fromCharCode(n); }
for (const n of [0, -0, -1, -1.9, 65.9, 65536+66, NaN, Infinity, -Infinity, 549755813952, 9007199254740991])
  console.log("code", n, code(n).charCodeAt(0));
const mixed = String.fromCharCode(65, 0, 0xd800, 0xdc01);
console.log("layout", mixed.length, mixed.charCodeAt(1), mixed.charCodeAt(2), mixed.charCodeAt(3));
let count = 64;
function next(): number { count += 1; console.log("arg", count); return count; }
console.log("order", String.fromCharCode(next(), next(), next()), count);
`,
  );
  const output = join(dir, "character-codes.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.FromCharCodes");
  expect(generated).not.toContain("core.FromCodePoints");
  const actual = runGo(output, entry, "character-codes");
  expect(actual.split("\n")).toHaveLength(22);
  expect(actual.endsWith("arg 65\narg 66\narg 67\norder ABC 67\n")).toBe(true);
});

test.each([
  [
    "dynamic-character-pack.ts",
    "function print(codes: number[]): void { console.log(String.fromCharCode(...codes)); } print([65]);",
  ],
  [
    "dynamic-code-point.ts",
    "function print(n: number): void { console.log(String.fromCodePoint(n)); } print(65);",
  ],
  ["invalid-literal-code-point.ts", "console.log(String.fromCodePoint(0x110000));"],
])("unproved character codes preserve existing output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("scalar optional chains short-circuit and snapshot original UTF-16 receivers", () => {
  const entry = put(
    "scalar-optional-chain.ts",
    String.raw`
function inspect(s: string, i: number): void {
 const a = s.at(i);
 const c = s.codePointAt(i);
 console.log("at", i, a?.charCodeAt(0) ?? -1, c ?? -1);
}
for (const p of [-10, -5, -4, -3, -2, -1.9, -1, -0.6, -0, 0, 0.8, 1, 2, 3, 4, 5, NaN, Infinity, -Infinity])
  inspect("A😀\ud800Z", p);
inspect("", 0);
inspect("\udc00\ud800", 0);
inspect("\udc00\ud800", 1);
let receivers = 0;
let indexes = 0;
function receiver(which: number): string | null | undefined {
 receivers += 1;
 if (which === 0) return null;
 if (which === 1) return undefined;
 if (which === 2) return "";
 return "ABC";
}
function index(): number { indexes += 1; return 0; }
function run(which: number): number { return receiver(which)?.slice(1)?.charCodeAt(index()) ?? -1; }
for (const mode of [0, 1, 2, 3]) console.log("optional", run(mode), receivers, indexes);
let watched = "A";
function readWatched(flag: boolean): string | undefined { return flag ? watched : undefined; }
function overwrite(): number { watched = "Z"; return 0; }
console.log("snapshot", readWatched(true)?.charCodeAt(overwrite()) ?? -1, watched);
`,
  );
  const output = join(dir, "scalar-optional-chain.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("switch sgChain");
  const actual = runGo(output, entry, "scalar-optional-chain");
  expect(actual.split("\n")).toHaveLength(28);
  expect(
    actual.endsWith(
      "optional -1 1 0\noptional -1 2 0\noptional NaN 3 1\noptional 66 4 2\nsnapshot 65 Z\n",
    ),
  ).toBe(true);
});

test("mixed scalar optional-chain receivers still preserve existing output", () => {
  const entry = put(
    "mixed-optional-chain.ts",
    'function render(x: string | number | undefined): string { return x?.toString() ?? "-"; } console.log(render(12), render("x"), render(undefined));',
  );
  const output = put("mixed-optional-chain.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("bounded typed repetition preserves UTF-16 and zero-count receiver effects", () => {
  const entry = put(
    "bounded-text-repeat.ts",
    String.raw`
console.log("simple", "ab".repeat(3), "ab".repeat(0), "".repeat(7), "z".repeat(3.9));
console.log("special", "ab".repeat(NaN).length, "x".repeat(-0).length);
console.log("pair", "😀".repeat(3), "😀".repeat(3).length, "\uD800".repeat(2).charCodeAt(1));
let hits = 0;
function next(s: string): string { hits += 1; return s; }
function zero(s: string): string { return next(s).repeat(0); }
function once(s: string): string { return next(s).repeat(1); }
function cut(s: string): string { return next(s).slice(0, 2).repeat(2); }
console.log("zero", zero("ignored"), hits);
console.log("once", once("kept"), hits);
console.log("slices", cut("🍋abc"), cut("x"), hits);
function round(n: number): string { return ("" + n).repeat(2); }
console.log("numbers", round(10), round(-0), round(NaN), round(Infinity));
try {
  console.log("caught-lane", cut("abcd"));
} catch {
  console.log("unexpected catch");
}
`,
  );
  const output = join(dir, "bounded-text-repeat.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".Repeat(");
  const actual = runGo(output, entry, "bounded-text-repeat");
  expect(actual.split("\n")).toHaveLength(9);
  expect(actual).toContain("zero  1\nonce kept 2\n");
});

test.each([
  [
    "dynamic-repeat-count.ts",
    'function rep(n: number): string { return "ab".repeat(n); } console.log(rep(2));',
  ],
  [
    "repeat-unbounded-source.ts",
    'function rep(s: string): string { return s.repeat(2); } console.log(rep("ab"));',
  ],
  ["repeat-infinite-count.ts", 'console.log("ab".repeat(Infinity));'],
])("unproved bounded repetition preserves output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*String.repeat without a bounded count/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("unchanged upstream 1427 matches Node with a proven dense character-code spread", () => {
  const entry = join(root, "tests", "corpus", "1427-fromcharcode-lastindexof.ts");
  const output = join(dir, "1427.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.FromDenseCharCodes");
  expect(runGo(output, entry, "1427").split("\n")).toHaveLength(14);
});

test("closed numeric arrays share the same proof across Math and character-code spreads", () => {
  const input = put(
    "shared-number-spread.ts",
    `
const plain = [65, 66];
console.log("shared", Math.max(...plain), String.fromCharCode(...plain), Math.min(...plain));
let evaluations = 0;
function checked(n: number): number { evaluations += 1; return n; }
function fresh(n: number): number[] { return [n, n + 1]; }
console.log("fresh", String.fromCharCode(...fresh(checked(67))), evaluations);
const empty: number[] = [];
console.log("empty", String.fromCharCode(...empty).length, Math.max(...empty));
`,
  );
  const output = join(dir, "shared-number-spread.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "shared-number-spread")).toBe(
    "shared 66 AB 65\nfresh CD 1\nempty 0 -Infinity\n",
  );
});

test.each([
  ["mutated-codes-spread.ts", "const a = [65]; a[0] = 66; console.log(String.fromCharCode(...a));"],
  [
    "aliased-codes-spread.ts",
    "const a = [65]; const alias = a; alias[0] = 66; console.log(String.fromCharCode(...a));",
  ],
])("unproved dense character-code spreads preserve existing output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("shared integer ranges prove valid code points without constant arguments", () => {
  const input = put(
    "proven-code-points.ts",
    `
function text(n: number): string {
 return String.fromCodePoint(65 + (n & 31), 0x1f600 + (n & 15), 0x100000 + (n & 65535), 0xd800 + (n & 15));
}
for (const n of [0, 1, 15, 31, 65535, -1, NaN, Infinity]) {
 const s = text(n);
 console.log("units", s.length, s.codePointAt(0) ?? -1, s.codePointAt(1) ?? -1,
   s.codePointAt(3) ?? -1, s.charCodeAt(5));
}
let seen = 0;
function tap(n: number): number { seen = seen * 10 + n; return n; }
const value = String.fromCodePoint(65 + (tap(3) & 7), 0x1F600 + (tap(2) & 7));
console.log("ordered", value, seen);
try {
 console.log("known", String.fromCodePoint(0x10ff00 + (tap(1) & 255)).codePointAt(0) ?? -1);
} catch {
 console.log("unexpected range error");
}
`,
  );
  const output = join(dir, "proven-code-points.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.FromValidCodePoints");
  const actual = runGo(output, input, "proven-code-points");
  expect(actual.split("\n")).toHaveLength(11);
  expect(actual.endsWith("ordered D😂 32\nknown 1113857\n")).toBe(true);
});

test("a mask with a potentially invalid code point preserves existing output", () => {
  const input = put(
    "possible-code-point-error.ts",
    "function f(n: number): string { return String.fromCodePoint(n & 0x7fffffff); } console.log(f(65));",
  );
  const output = put("possible-code-point-error.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*proven valid code points/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed parseFloat keeps the longest ECMAScript decimal prefix", () => {
  const input = put(
    "parse-float-prefix.ts",
    `
function text(value: string): number { console.log("read", value); return parseFloat(value); }
const n = text("  -7.5abc");
console.log("value", n);
console.log("grammar", Number.parseFloat("+.5E+1;"), Number.parseFloat("1.2e-"), Number.parseFloat(".e2"), Number.parseFloat("0x10"));
console.log("zeros", 1 / Number.parseFloat("-0.0"), 1 / Number.parseFloat("-5e-999"));
console.log("whitespace", Number.parseFloat("\\ufeff\\u2028\\u20023.5"), Number.parseFloat("\\u00853.5"), Number.parseFloat("2\\ud800999"));
console.log("overflow", Number.parseFloat("+Infinity!"), Number.parseFloat("-Infinity!"), Number.parseFloat("9e999"), Number.parseFloat("Inf"), Number.parseFloat("infinity"));
console.log("rounding", parseFloat("9007199254740993"), parseFloat("1.00000000000000011102230246251565404236316680908203125"), parseFloat("2.2250738585072012e-308"));
`,
  );
  const output = join(dir, "parse-float-prefix.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.ParseFloatPrefix");
  expect(runGo(output, input, "parse-float-prefix")).toBe(
    "read   -7.5abc\nvalue -7.5\ngrammar 5 1.2 NaN 0\nzeros -Infinity -Infinity\nwhitespace 3.5 NaN 2\noverflow Infinity -Infinity Infinity NaN NaN\nrounding 9007199254740992 1 2.2250738585072014e-308\n",
  );
});

test.each([
  [
    "integer-dynamic",
    'function read(value: any): number { return Number.parseInt(value, 2); } console.log(read("101"));',
    /SC3002.*dynamic-tier/,
  ],
  [
    "dynamic",
    'function read(value: any): number { return Number.parseFloat(value); } console.log(read("2.0"));',
    /SC3002.*dynamic-tier/,
  ],
])("other parser lanes preserve output: %s", (kind, source, diagnostic) => {
  const input = put("parse-refused-" + kind + ".ts", source);
  const output = put("parse-refused-" + kind + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(diagnostic);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  ["1522-parseint-static", 16],
  ["1421-number-parse-strings", 4],
])("unchanged upstream typed parser fixture %s agrees with Node", (name, lines) => {
  const input = join(root, "tests", "corpus", name + ".ts");
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.ParseIntPrefix");
  expect(runGo(output, input, name).trimEnd().split("\n")).toHaveLength(lines);
});

test("bounded string replace follows Node's literal UTF-16 match and substitution rules", () => {
  const input = put(
    "bounded-string-replace.ts",
    `
let n = 0;
function observedNeedle(): string { n++; console.log("needle", n); return "b"; }
function observedReplacement(): boolean { n++; console.log("replacement", n); return true; }
console.log("first", "abcabc".replace("ab", "X"));
console.log("substitutions", "left-M-right".replace("M", "[$$][$&][$\`][$'][$1][$<name>]"));
console.log("empty", "😀".replace("", "$&-$'-"), "abc".replace("", "$\`$$"));
console.log("effect", "abc".replace(observedNeedle(), observedReplacement() ? "X" : "Y"), n);
console.log("skip", "abc".replace("z", "<$&>"));
const split = "😀".replace("\\ud83d", "!");
console.log("split units", split.length, split.charCodeAt(0), split.charCodeAt(1));
`,
  );
  const output = join(dir, "bounded-string-replace.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".ReplaceLiteral(");
  expect(runGo(output, input, "bounded-string-replace")).toBe(
    "first Xcabc\nsubstitutions left-[$][M][left-][-right][$1][$<name>]-right\nempty -😀-😀 $abc\nneedle 1\nreplacement 2\neffect aXc 2\nskip abc\nsplit units 2 33 56832\n",
  );
});

test.each([
  ["replace-all", 'console.log("aaba".replaceAll("a", "b"));'],
  [
    "unbounded",
    'function f(s: string): string { return s.replace("x", "yy"); } console.log(f("xxx"));',
  ],
])("unproved first string replacement preserves output: %s", (name, ts) => {
  const input = put("unsupported-string-" + name + ".ts", ts);
  const output = put("unsupported-string-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*bounded literal-string lane/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("direct unflagged literal RegExp.test uses exact text tests, not a regex engine", () => {
  const input = put(
    "literal-regex.ts",
    `
function text(word: string): string {
  console.log("text", word);
  return word;
}
console.log("contains", /cat/.test(text("concatenate")), /cat/.test("CAT"), /abc/.test("ab"));
console.log("suffix", /cat$/.test("copycat"), /cat$/.test("cat\\n"));
console.log("start", /^cat/.test("catfish"), /^cat/.test("bobcat"));
console.log("exact", /^cat$/.test("cat"), /^cat$/.test("catfish"));
console.log("segments", /a-b/.test("ba-bb"), /a\\/b/.test("xa/by"), /\\u00e9/.test("xéy"));
`,
  );
  const output = join(dir, "literal-regex.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).toContain(".Includes(");
  expect(go).toContain(".StartsWith(");
  expect(go).toContain(".EndsWith(");
  expect(go).not.toContain('"regexp"');
  expect(runGo(output, input, "literal-regex")).toBe(
    "text concatenate\ncontains true false false\nsuffix true false\nstart true false\nexact true false\nsegments true true true\n",
  );
});

test.each([
  ["flag", 'console.log(/x/i.test("X"));'],
  ["wildcard", 'console.log(/a.b/.test("acb"));'],
  ["classes", 'console.log(/[ab]/.test("a"));'],
  ["capturing", 'console.log(/(a)/.test("a"));'],
])("regular expressions beyond the literal test leave output intact: %s", (name, ts) => {
  const input = put("unsupported-regex-" + name + ".ts", ts);
  const output = put("unsupported-regex-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*unflagged literal pattern/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
