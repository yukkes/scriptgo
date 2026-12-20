import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

const fib = `function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}
console.log(fib(10));
`;
test("official CLI lowers real TypeScript to IR 17 and a reproducible Go program", () => {
  const entry = put("fib.ts", fib);
  const first = join(dir, "main.go");
  const second = join(dir, "another.go");
  const ir = join(dir, "fib.ir.json");
  for (const [flag, out] of [
    ["--emit=ir", ir],
    ["--emit=go", first],
    ["--backend=go", second],
  ]) {
    const result = cli("build", entry, flag!, "-o", out!);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  }
  const module = JSON.parse(readFileSync(ir, "utf8"));
  expect(module).toMatchObject({ irVersion: 17, entry: "%main" });
  expect(module.functions).toEqual(
    expect.arrayContaining([expect.objectContaining({ name: "fib", returnType: { kind: "f64" } })]),
  );
  expect(readFileSync(first)).toEqual(readFileSync(second));
  expect(readFileSync(first, "utf8")).not.toContain("go-runtime/eventloop");

  expect(runGo(first, entry, "fib")).toBe("55\n");
});

test.each([
  ["type-error.ts", 'const n: number = "wrong"; console.log(n);', /TS2322|SC\d+/],
  ["unsupported.ts", 'const pattern = /x/; if (pattern.test("x")) console.log(1);', /SC3002/],
  ["unsupported-throw.ts", "throw new Date(0);", /SC3002/],
  ["error-stack.ts", 'console.log(new Error("stop").stack);', /SC3002/],
])("refusal preserves an existing output: %s", (name, source, error) => {
  const input = put(name, source);
  const to = put(name + ".go", "keep this file exactly\n");
  const result = cli("build", input, "--emit=go", "-o", to);
  expect(result.error).toBeUndefined();
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(error);
  expect(readFileSync(to, "utf8")).toBe("keep this file exactly\n");
});

test("explicit LLVM source lane remains usable", () => {
  const input = put("old.ts", fib);
  const out = join(dir, "old.ll");
  const result = cli("build", input, "--emit=llvm", "-o", out);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(out, "utf8")).toContain("define");
});

test("numeric edge cases agree with Node across the actual Go output path", () => {
  const entry = put(
    "number.ts",
    `
function check(a: number, b: number): void {
  console.log(a / b);
  console.log(a % b);
  console.log(a & b);
  console.log(a | b);
  console.log(a ^ b);
  console.log(a << b);
  console.log(a >> b);
  console.log(a >>> b);
  console.log(~a);
  if (a) console.log(1); else console.log(0);
}
check(-4, 2);
check(-0, 0);
check(-1, 32);
check(-4294967297, -1);
check(9007199254740991, 33);
check(0 / 0, 1);
check(1 / 0, -2);
console.log(0.000001);
console.log(0.0000001);
console.log(100000000000000000000);
console.log(1e21);
`,
  );
  const source = join(dir, "number.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const actual = runGo(source, entry, "number");
  expect(actual.split("\n")).toHaveLength(75);
  expect(actual).toContain("-0\n");
  expect(actual).toContain("NaN\n");
  expect(actual).toContain("Infinity\n");
});

test("numeric exponentiation keeps ECMAScript special values and operand order", () => {
  const entry = put(
    "power.ts",
    `
function show(base: number, exponent: number): void {
  console.log(base ** exponent);
}
function mark(n: number): number { console.log(n); return n; }
show(1, 0 / 0);
show(1, 1 / 0);
show(-1, -1 / 0);
show(0 / 0, -0);
show(-0, 3);
show(-0, -3);
show(-1 / 0, -3);
show(-1 / 0, 3);
show(-2, 0.5);
show(0.5, -1 / 0);
show(2, -1 / 0);
show(-2, 7);
show(16, 0.5);
show(2, -3);
console.log(mark(2) ** mark(3));
`,
  );
  const source = join(dir, "power.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "power")).toBe(
    "NaN\nNaN\nNaN\n1\n-0\n-Infinity\n-0\n-Infinity\nNaN\nInfinity\n0\n-128\n4\n0.125\n2\n3\n8\n",
  );
});

test("numeric builtins preserve NaN priority, signed zeros and safe integers", () => {
  const entry = put(
    "numeric-builtins.ts",
    `
function probe(a: number, b: number): void {
  console.log(Math.max(a, b), Math.min(a, b), Object.is(a, b), Number.isSafeInteger(a));
}
probe(1 / 0, 0 / 0);
probe(-1 / 0, 0 / 0);
probe(0 / 0, 0 / 0);
probe(-0, 0);
probe(-0, -0);
probe(9007199254740991, 1);
probe(9007199254740992, 1);
probe(1.5, 1);
`,
  );
  const source = join(dir, "numeric-builtins.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "numeric-builtins")).toBe(
    "NaN NaN false false\nNaN NaN false false\nNaN NaN true false\n0 -0 false true\n-0 -0 true true\n9007199254740991 1 false true\n9007199254740992 1 false false\n1.5 1 false false\n",
  );
});

test("plain console arguments use Node spacing, primitive inspection and left-to-right evaluation", () => {
  const entry = put(
    "console-fields.ts",
    `
let state = 0;
function first(): number { state = state * 10 + 1; return -0; }
function second(): string { state = state * 10 + 2; return "😀"; }
function stop(): number { state = state * 10 + 3; throw 4; }
console.log();
console.log(false);
console.log("tag", first(), second(), true);
console.log(0 / 0, 1 / 0, "", "tail");
try { console.log("discard", stop(), first()); } catch { console.log("caught", state); }
`,
  );
  const source = join(dir, "console-fields.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "console-fields")).toBe(
    "\nfalse\ntag -0 😀 true\nNaN Infinity  tail\ncaught 123\n",
  );
});

test("console formatting directives are not silently printed as uninterpreted arguments", () => {
  const entry = put("console-format.ts", 'console.log("%s", 1);');
  const source = put("console-format.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*potential format string/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("assignment expressions snapshot earlier operands and mutate each relevant binding once", () => {
  const entry = put(
    "assignment-expression.ts",
    `
let globalValue = 1;
function sample(flag: boolean): void {
  let cell = 3;
  let other = 10;
  function read(): number { return cell; }
  function stamp(n: number): number { console.log(n); return n; }
  console.log(cell | (cell = 4294967297.75));
  console.log(read());
  console.log(cell = (other = stamp(17)), read(), other);
  console.log(globalValue + (globalValue = 4), globalValue);
  if (flag && (cell = 99) > 0) console.log(read());
  console.log(read());
}
sample(false);
sample(true);
`,
  );
  const source = join(dir, "assignment-expression.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "assignment-expression")).toBe(
    "3\n4294967297.75\n17\n17 17 17\n5 4\n17\n3\n4294967297.75\n17\n17 17 17\n8 4\n99\n99\n",
  );
});

test("scalar loops and switches preserve updates, continue and lazy case evaluation", () => {
  const entry = put(
    "flow.ts",
    `
function loops(n: number): number {
  let total = 0;
  for (let i = 0; i < n; i++) {
    if (i === 1) continue;
    total = total + i;
  }
  let j = 0;
  do {
    j = j + 1;
    if (j < 3) continue;
    total = total + j;
  } while (j < 3);
  while (total < 20) {
    total = total + 2;
    if (total === 18) break;
  }
  return total;
}
function printProbe(n: number): number {
  console.log(n);
  return n;
}
function cases(n: number): void {
  switch (printProbe(n)) {
    case printProbe(1): console.log(10); break;
    default: console.log(20);
    case printProbe(3): console.log(30);
    case printProbe(4): console.log(40); break;
  }
}
console.log(loops(5));
cases(1);
cases(3);
cases(5);
`,
  );
  const source = join(dir, "flow.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "flow")).toBe(
    "18\n1\n1\n10\n3\n1\n3\n30\n40\n5\n1\n3\n4\n20\n30\n40\n",
  );
});

test("scalar records preserve literal effect order, object identity and receiver snapshots", () => {
  const entry = put(
    "records.ts",
    `
type Pair = { a: number; z: number };
function mark(n: number): number { console.log(n); return n; }
function make(n: number): Pair { return { z: mark(n), a: mark(n + 1) }; }
function bump(p: Pair): number { p.a = p.a + 10; return p.a; }
function pair(a: number, b: number): number { return a * 100 + b; }
let p = make(2);
const alias = p;
console.log(p.a + bump(alias));
console.log(pair(p.a, bump(alias)));
console.log(p.a);
function replace(): number { p = make(30); return 0; }
p.a = replace();
console.log(alias.a);
console.log(p.a);
console.log(p.z);
if (alias === p) console.log(0);
if (alias !== p) console.log(1);
`,
  );
  const source = join(dir, "records.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "records")).toBe("2\n3\n16\n1323\n23\n30\n31\n0\n31\n30\n1\n");
});

test("scalar union values preserve the frontend tags and narrowing", () => {
  const entry = put(
    "union.ts",
    `
function choose(n: number): number | undefined {
  if (n < 0) return undefined;
  return n + 1;
}
function read(x: number | undefined): number {
  if (x === undefined) return -10;
  return x + 2;
}
function nullable(n: number): number | null {
  if (n === 0) return null;
  return n;
}
function readNullable(x: number | null): number {
  if (x !== null) return x * 2;
  return -20;
}
console.log(read(choose(-1)));
console.log(read(choose(3)));
console.log(read(choose(0)));
console.log(readNullable(nullable(0)));
console.log(readNullable(nullable(4)));
`,
  );
  const source = join(dir, "union.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "union")).toBe("-10\n6\n3\n-20\n8\n");
});

test("sparse scalar arrays distinguish holes and assigned data across growth and shrink", () => {
  const entry = put(
    "array.ts",
    `
const nums: (number | undefined)[] = [1, , 3];
console.log(nums.length);
if (nums[1] === undefined) console.log(100);
const alias = nums;
alias[5] = 8;
console.log(nums.length);
if (3 in nums) console.log(999); else console.log(200);
if (5 in nums) console.log(300);
function value(n: number): number { return n; }
const last = nums[5];
if (last !== undefined) console.log(value(last));
nums.length = 2;
console.log(alias.length);
if (nums[5] === undefined) console.log(400);
const mixed: (number | undefined)[] = [1, , undefined, 3];
if (1 in mixed) console.log(999); else console.log(500);
if (2 in mixed) console.log(600); else console.log(999);
if (mixed[1] === undefined) console.log(700);
if (mixed[2] === undefined) console.log(800);
`,
  );
  const source = join(dir, "array.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "array")).toBe(
    "3\n100\n6\n200\n300\n8\n2\n400\n500\n600\n700\n800\n",
  );
});

test("captured scalar bindings remain shared within an activation and separate across activations", () => {
  const entry = put(
    "closures.ts",
    `
function counter(start: number): () => number {
  let n = start;
  return () => { n = n + 1; return n; };
}
function observed(start: number): number {
  let n = start;
  const add = () => { n = n + 1; };
  const read = () => n;
  add();
  add();
  return read();
}
function run(): void {
  const a = counter(10);
  const b = counter(20);
  console.log(a());
  console.log(a());
  console.log(b());
  console.log(a());
  console.log(observed(5));
  let first = () => -1;
  let second = () => -1;
  let i = 0;
  while (i < 2) {
    const value = i;
    if (i === 0) first = () => value;
    else second = () => value;
    i = i + 1;
  }
  console.log(first());
  console.log(second());
}
run();
`,
  );
  const source = join(dir, "closures.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "closures")).toBe("11\n12\n21\n13\n7\n0\n1\n");
});

test("direct throwing calls unwind to catch and finally without Go panic control flow", () => {
  const entry = put(
    "exceptions.ts",
    `
function work(n: number): number {
  if (n < 0) throw 25;
  return n + 1;
}
function choose(n: number): number {
  try { return work(n); }
  catch { return 8; }
  finally { console.log(99); }
}
function replaceReturn(): number {
  try { return 1; }
  finally { return 4; }
}
function replaceThrow(): number {
  try { return work(-1); }
  finally { return 6; }
}
function caughtFinally(): number {
  try {
    try { return work(0); }
    finally { throw 37; }
  } catch { return 9; }
}
console.log(choose(0));
console.log(choose(-1));
console.log(replaceReturn());
console.log(replaceThrow());
console.log(caughtFinally());
`,
  );
  const source = join(dir, "exceptions.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "exceptions")).toBe("99\n1\n99\n8\n4\n6\n9\n");
});

test("plain Error remains the same object across catch, rethrow and finally", () => {
  const entry = put(
    "error-payload.ts",
    `
function msg(): string { console.log("message evaluated"); return "stop"; }
const kept = new Error(msg());
try {
  try {
    try { throw kept; } catch (error) { throw error; }
  } finally { console.log("finally"); }
} catch (error) {
  if (error instanceof Error) {
    console.log(error.name);
    console.log(error.message);
    console.log(error === kept);
  }
}
try { throw new Error(); }
catch (error) { if (error instanceof Error) console.log(error.message); }
try { throw 9; }
catch (error) { if (error instanceof Error) console.log("wrong"); else console.log("not Error"); }
`,
  );
  const source = join(dir, "error-payload.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "error-payload")).toBe(
    "message evaluated\nfinally\nError\nstop\ntrue\n\nnot Error\n",
  );
});

test("array iteration observes holes and reads length again after growth", () => {
  const entry = put(
    "array-loop.ts",
    `
const values: (number | undefined)[] = [1, , 3];
let sum = 0;
let count = 0;
for (const v of values) {
  count = count + 1;
  if (v === undefined) continue;
  sum = sum + v;
  if (v === 1) values[3] = 4;
}
console.log(count);
console.log(sum);
`,
  );
  const source = join(dir, "array-loop.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "array-loop")).toBe("4\n8\n");
});

test("text indexing, ordering and output follow UTF-16 code units", () => {
  const entry = put(
    "text.ts",
    `
function emit(input: string): void {
  const high = input.charAt(0);
  const low = input.charAt(1);
  console.log(input.length);
  console.log(high.length);
  console.log(high.charCodeAt(0));
  console.log(low.charCodeAt(0));
  console.log(high);
  console.log(low);
  console.log(high + low);
  console.log(input.charCodeAt(2));
  if (input.charAt(-0) === high) console.log(1);
  if (input < "") console.log(2);
  console.log(String(-0));
}
emit("😀");
`,
  );
  const source = join(dir, "text.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "text")).toBe("2\n1\n55357\n56832\n�\n�\n😀\nNaN\n1\n2\n0\n");
});

test("UTF-16 range and search helpers preserve code units, infinities and omitted bounds", () => {
  const entry = put(
    "text-search.ts",
    `
const s = "a😀b";
console.log("ranges", s.slice(1, 3), s.slice(-1), s.substring(3, 1), s.slice(3, 1).length);
console.log("units", s.slice(1, 2) === "\\uD83D", s.substring(2, 3) === "\\uDE00");
console.log("search", s.indexOf("b"), s.indexOf("", Infinity), s.indexOf("a", -Infinity));
console.log("bounds", s.includes("😀", NaN), s.startsWith("😀", 1), s.endsWith("😀", 3), s.endsWith("b"));
console.log("odd-byte", "\\u0001\\u0200".indexOf("\\u0102"), "\\u0001\\u0200\\u0102".indexOf("\\u0102"));
let original = "old";
function move(): number { original = "new"; return 3; }
console.log("receiver", original.slice(0, move()), original);
`,
  );
  const source = join(dir, "text-search.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "text-search")).toBe(
    "ranges 😀 b 😀 0\nunits true true\nsearch 3 4 0\nbounds true true true true\nodd-byte -1 2\nreceiver old new\n",
  );
});

test("captured UTF-16 strings and comma stores retain receiver and activation identity", () => {
  const entry = put(
    "text-capture.ts",
    `
function make(text: string): () => string {
  let shared = text;
  function change(): string {
    const old = shared.substring(0, (shared = shared + "!", 3));
    return old + "/" + shared;
  }
  return change;
}
function check(): void {
  const a = make("abc");
  const b = make("xyz");
  console.log(a());
  console.log(a());
  console.log(b());
}
check();
`,
  );
  const source = join(dir, "text-capture.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "text-capture")).toBe("abc/abc!\nabc/abc!!\nxyz/xyz!\n");
});

test("catch snapshots preserve thrown null, undefined, rethrows and scalar values", () => {
  const entry = put(
    "catch-bound.ts",
    `
function work(n: number): void {
  if (n === 0) throw undefined;
  if (n === 1) throw null;
  throw 45;
}
function test(n: number): void {
  try {
    try { work(n); }
    catch (inner) { throw inner; }
  } catch (e) {
    if (typeof e === "number") console.log(e + 2);
    if (e === undefined) console.log(100);
    if (e === null) console.log(200);
  }
}
test(0); test(1); test(2);
`,
  );
  const source = join(dir, "catch-bound.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "catch-bound")).toBe("100\n200\n47\n");
});

test("a general unknown function does not silently become a scalar-only program", () => {
  const entry = put(
    "unknown-support-boundary.ts",
    `
function equal(a: unknown, b: unknown): number { return a === b ? 1 : 0; }
console.log(equal(NaN, NaN));
console.log(equal(null, undefined));
`,
  );
  const source = put("unknown-support-boundary.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*dynamic-tier function/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("flat UTF-16 concatenation still captures reads and conversions in JS order", () => {
  const entry = put(
    "concat-order.ts",
    `
let current = "old";
function step(label: string): string {
  console.log(label);
  current = label;
  return label;
}
console.log(current + (step("first") + current) + step("second") + current);
let high = "\\uD83D";
let low = "\\uDE00";
function isolated(s: string, a: string, b: string): string { return s + (a + b); }
console.log(isolated(high, "", low));
function mark(n: number): number { console.log(n); return n; }
function flag(): boolean { console.log("flag"); return false; }
console.log(` +
      "`<${mark(12)}:${flag()}>`" +
      `);
`,
  );
  const source = join(dir, "concat-order.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "concat-order")).toBe(
    "first\nsecond\noldfirstfirstsecondsecond\n😀\n12\nflag\n<12:false>\n",
  );
});

test("a typed escaping throw carries stdout through nested calls to the entry boundary", () => {
  const input = put(
    "uncaught-call-chain.ts",
    `// @exit: 1
function leaf(): void {
  console.log(1);
  throw 7;
}
function middle(): void { leaf(); }
middle();
`,
  );
  const source = join(dir, "uncaught-call-chain.go");
  const result = cli("build", input, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, input, "uncaught-call-chain", 1)).toBe("1\n");
});

test("the unsupported effect diagnostic still points through nested calls", () => {
  const input = put(
    "unsupported-call-chain.ts",
    `function leaf(): void {
  console.log(1);
  console.log((100).toString(2));
}
function middle(): void { leaf(); }
middle();
`,
  );
  const source = put("unsupported-call-chain.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", source);
  expect(result.status).toBe(1);
  expect(result.stderr).toMatch(
    /unsupported-call-chain\.ts:3:\d+ - error SC3002: .*library call num\.toStringRadixF64/,
  );
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});
