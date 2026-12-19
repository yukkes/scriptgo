import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { afterAll, expect, test } from "vitest";
import { proveDenseArrayReads } from "../../compiler/src/backend/go/dense-array-reads.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { everyStmtChild } from "../../compiler/src/ir/traverse.js";

const root = fileURLToPath(new URL("../../../", import.meta.url));
const dir = mkdtempSync(join(tmpdir(), "scriptgo-fib-"));
const runtime = join(root, "packages", "go-runtime");
const cli = (...args: string[]) =>
  spawnSync(process.execPath, ["--import", "tsx", "packages/cli/src/main.ts", ...args], {
    cwd: root,
    encoding: "utf8",
    timeout: 60_000,
  });

afterAll(() => rmSync(dir, { recursive: true, force: true }));

const fib = `function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}
console.log(fib(10));
`;
function put(name: string, content: string): string {
  const path = join(dir, name);
  writeFileSync(path, content);
  return path;
}

function runGo(source: string, entry: string, stem: string): string {
  put(
    "go.mod",
    `module scriptgo-fib-test\n\ngo 1.24\n\nrequire github.com/yukkes/scriptgo/packages/go-runtime v0.0.0\n\nreplace github.com/yukkes/scriptgo/packages/go-runtime => ${JSON.stringify(runtime)}\n`,
  );
  const binary = join(dir, stem + (process.platform === "win32" ? ".exe" : ""));
  const result = spawnSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", binary, source], {
    cwd: dir,
    encoding: "utf8",
    timeout: 90_000,
    env: { ...process.env, CGO_ENABLED: "0", GOWORK: "off", GOTOOLCHAIN: "local", GOPROXY: "off" },
  });
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const native = spawnSync(binary, [], { cwd: dir, encoding: "utf8", timeout: 15_000 });
  const oracle = spawnSync(process.execPath, [entry], {
    cwd: dir,
    encoding: "utf8",
    timeout: 15_000,
  });
  expect([native.error, native.status, native.stderr]).toEqual([undefined, 0, ""]);
  expect([native.status, native.stdout, native.stderr]).toEqual([
    oracle.status,
    oracle.stdout,
    oracle.stderr,
  ]);
  return native.stdout;
}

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
  ["uncaught.ts", "throw 1;", /SC3002.*escape the program entry/],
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

test.each([
  [
    "101-arithmetic",
    "14\n20\n2.5\nInfinity\n-Infinity\nNaN\n1\n-1\n1.5\n1024\n1.4142135623730951\n0.25\n3\n",
  ],
  ["300-if-else", "big\nexactly ten\npositive\na or b\nboth\n"],
  ["301-while", "4950\n[0][1][2][3]\n"],
  ["2937-bitwise-hot-loop", ""],
])("unmodified upstream corpus input %s agrees with Node", (name, expected) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const output = runGo(source, entry, name);
  if (expected) expect(output).toBe(expected);
  else expect(output).toMatch(/^\d+\n$/);
});

test("unchanged upstream integer-bitwise arithmetic agrees with Node through both dense cursors", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const source = join(dir, "2973.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "2973").split("\n")).toHaveLength(192);
});

test.each([
  ["303-break-continue", 11],
  ["305-truthiness", 51],
])("unchanged upstream %s preserves exact control and scalar values", (name, lines) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, name).split("\n")).toHaveLength(lines + 1);
});

test("a typed missing-return fence is rejected if loop mutation makes it reachable", () => {
  const input = join(root, "tests", "corpus", "303-break-continue.ts");
  const ir = join(dir, "303.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const fn = mod.functions.find((f) => f.sourceName === "firstMultiple");
  const loop = fn?.body.find((s) => s.kind === "while");
  expect(loop?.cond).toMatchObject({ kind: "boolLit", value: true });
  if (loop?.cond.kind !== "boolLit") throw new Error("expected original literal loop");
  loop.cond.value = false;
  expect(() => emitGoModule(mod)).toThrow(/runtime fence SC9002/);
});

test("unchanged upstream closed arithmetic loops preserve rounding and signed zero", () => {
  const entry = join(root, "tests", "corpus", "5321-integer-closed-arithmetic-loops.ts");
  const source = join(dir, "5321.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "5321").split("\n")).toHaveLength(23);
});

test("dense cursor proof refuses the unchanged loop shape when the array becomes mutable", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const ir = join(dir, "2973.ir.json");
  const result = cli("build", entry, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const valid = proveDenseArrayReads(mod);
  expect(valid.size).toBe(2);
  let changed = false;
  const replaceOne = (stmt: IrStmt): boolean => {
    const first = stmt.kind === "for" ? stmt.body[0] : undefined;
    const read = first?.kind === "varDecl" ? first.init : null;
    if (!changed && stmt.kind === "for" && read?.kind === "arrayGet" && valid.has(read)) {
      // Add an otherwise well-typed delete with the same array/cursor as
      // the original read. Future iterations can no longer assume density.
      stmt.body.push({
        kind: "arrayDelete",
        arr: { ...read.arr },
        index: { ...read.index },
        loc: stmt.loc,
      });
      changed = true;
    }
    return everyStmtChild(stmt, () => true, replaceOne);
  };
  for (const fn of mod.functions) fn.body.every(replaceOne);
  expect(changed).toBe(true);
  expect(proveDenseArrayReads(mod).size).toBe(1);
  expect(() => emitGoModule(mod)).toThrow(/an array read without a state-1 or dense cursor proof/);
});

test("plain classes preserve direct methods, constructor effects and instance identity", () => {
  const entry = put(
    "plain-class.ts",
    `
class Counter {
  value: number;
  constructor(n: number) { this.value = n; }
  add(n: number): number {
    this.value = this.value + n;
    return this.value;
  }
}
function arg(n: number): number { console.log(n); return n; }
const first = new Counter(arg(1));
const alias = first;
const other = new Counter(arg(10));
console.log(alias.add(2));
console.log(first.value);
console.log(other.add(2));
if (first === alias) console.log(100);
if (first !== other) console.log(200);
if (first instanceof Counter) console.log(300);
class Empty {}
const empty1 = new Empty();
const empty2 = new Empty();
if (empty1 !== empty2) console.log(400);
`,
  );
  const source = join(dir, "plain-class.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "plain-class")).toBe("1\n10\n3\n3\n12\n100\n200\n300\n400\n");
});

test("class inheritance is refused rather than laid out as an unrelated object", () => {
  const entry = put(
    "class-inheritance.ts",
    `
class Base { value = 1; }
class Derived extends Base {}
const x = new Derived();
console.log(x.value);
`,
  );
  const source = put("class-inheritance.go", "keep\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("keep\n");
});

test("numeric Map and Set operations normalize NaN and the signed zeros", () => {
  const entry = put(
    "numeric-map-set.ts",
    `
const m = new Map<number, number>();
m.set(NaN, 7);
m.set(-0, 9);
m.set(0, 10);
const ref = m;
console.log(ref.size);
const n = ref.get(NaN);
if (n !== undefined) console.log(n + 0);
if (ref.has(-0)) console.log(100);
if (m.delete(0)) console.log(200);
if (!ref.has(-0)) console.log(300);
if (ref.get(0) === undefined) console.log(350);
const s = new Set<number>();
s.add(NaN);
s.add(-0);
s.add(0);
console.log(s.size);
if (s.has(0 / 0)) console.log(400);
if (s.delete(0)) console.log(500);
s.clear();
console.log(s.size);
function probe(n: number): number { console.log(n); return n; }
const seeded = new Map<number, number>([[probe(1), probe(2)], [probe(1), probe(3)]]);
const value = seeded.get(1);
if (value !== undefined) console.log(value + 0);
seeded.clear();
console.log(seeded.size);
`,
  );
  const source = join(dir, "numeric-map-set.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "numeric-map-set")).toBe(
    "2\n7\n100\n200\n300\n350\n2\n400\n500\n0\n1\n2\n1\n3\n3\n0\n",
  );
});

test("Map/Set live cursors preserve forward order across deletion, reinsertion and clear", () => {
  const entry = put(
    "numeric-map-iter.ts",
    `
const m = new Map<number, number>([[1, 10], [2, 20], [3, 30]]);
for (const key of m.keys()) {
  console.log(key);
  if (key === 1) { m.delete(2); m.set(4, 40); m.set(2, 22); }
}
for (const value of m.values()) {
  console.log(value);
  if (value === 30) break;
}
const s = new Set<number>();
s.add(-0); s.add(2);
for (const key of s.values()) {
  console.log(key);
  if (key === 0) { s.clear(); s.add(3); }
}
`,
  );
  const source = join(dir, "numeric-map-iter.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "numeric-map-iter")).toBe("1\n3\n4\n2\n10\n30\n0\n3\n");
});

test("typed UTF-16 Map, Set and arrays preserve keys, aliases and live order", () => {
  const entry = put(
    "text-collections.ts",
    `
function check(): void {
  const map = new Map<string, string>([["é", "a"], ["\\uD800", "high"]]);
  const alias = map;
  alias.set("\\uDC00", "low");
  alias.set("\\uD800", "updated");
  const hit = map.get("\\uD800");
  if (hit !== undefined) console.log("hit", hit);
  console.log("missing", map.get("absent") === undefined);
  for (const k of map.keys()) {
    if (k === "é") { map.delete("\\uDC00"); map.set("\\uDC00", "tail"); }
    console.log("key", k === "\\uD800", k === "\\uDC00");
  }
  function seed(label: string, value: string): string { console.log("seed", label); return value; }
  const set = new Set<string>([seed("first", "a"), seed("duplicate", "a"), seed("last", "\\uD800")]);
  set.add("\\uDC00");
  for (const k of set) console.log("set", k === "\\uD800", k === "\\uDC00");
  const words = ["A", "😀", "Z"];
  for (const word of words) console.log("word", word);
}
check();
`,
  );
  const source = join(dir, "text-collections.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "text-collections")).toBe(
    "hit updated\nmissing true\nkey false false\nkey true false\nkey false true\nseed first\nseed duplicate\nseed last\nset false false\nset true false\nset false true\nword A\nword 😀\nword Z\n",
  );
});

test("finally runs across loop jumps and may replace either break or continue", () => {
  const entry = put(
    "finally-loop.ts",
    `
let i = 0;
let sum = 0;
while (i < 6) {
  i = i + 1;
  try {
    try {
      if (i === 1) continue;
      if (i === 2) break;
      if (i === 4) continue;
    } finally {
      sum = sum + 10;
    }
  } finally {
    sum = sum + 1;
    if (i === 2) continue;
    if (i === 4) break;
  }
  sum = sum + 100;
}
console.log(i);
console.log(sum);
let j = 0;
while (j < 3) {
  j = j + 1;
  switch (j) {
    case 1:
      try { break; } finally { console.log(21); }
    case 2:
      try { continue; } finally { console.log(22); }
  }
  console.log(j);
}
`,
  );
  const source = join(dir, "finally-loop.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "finally-loop")).toBe("4\n144\n21\n1\n22\n3\n");
});

test("queueMicrotask drains after synchronous work and appended jobs stay FIFO", () => {
  const entry = put(
    "microtasks.ts",
    `
function schedule(): void {
  let captured = 1;
  queueMicrotask(() => {
    console.log(captured);
    queueMicrotask(() => console.log(3));
  });
  captured = 2;
}
schedule();
queueMicrotask(() => {
  console.log(4);
  queueMicrotask(() => console.log(5));
});
console.log(0);
`,
  );
  const source = join(dir, "microtasks.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "microtasks")).toBe("0\n2\n4\n3\n5\n");
});

test("Node POSIX path lexical operations preserve root, suffix and UTF-16 edges", () => {
  const entry = put(
    "path-posix.ts",
    `
import { posix } from "node:path";
console.log("base", posix.basename("/x/y.ts", ".ts"), posix.basename("/x/y", "y"), posix.basename("y", "y"));
console.log("dirs", posix.dirname("//name"), posix.dirname("name"), posix.dirname("/a//b/"), posix.extname(".profile"), posix.extname("..."));
console.log("norm", posix.normalize("/x//./y/../"), posix.normalize("x/../"), posix.join("", "/x/", "./y"), posix.join());
console.log("roots", posix.isAbsolute("/a"), posix.isAbsolute("a"), posix.basename("/\\uD800.txt", ".txt") === "\\uD800");
`,
  );
  const source = join(dir, "path-posix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "path-posix")).toBe(
    "base y y \ndirs // . /a/  .\nnorm /x/ ./ /x/y .\nroots true false true\n",
  );
});

test("Node POSIX path scalar matrix matches the fixed Node path oracle", () => {
  const paths = [
    "",
    "/",
    "//",
    "///",
    ".",
    "..",
    "...",
    "/.x",
    "/a/../",
    "a//b///",
    "////a",
    "/a//b/",
    "a..",
    ".a.b",
    "a.b.",
    "a/../../b",
    "../a/../../",
    "C:\\dir\\file.txt",
    "a\x00b.txt",
    "😀/file😀.txt",
    "/\uD800.txt",
  ];
  const suffixes = ["", "b", ".txt", "file😀.txt", "/", "///", "."];
  const code = ['import { posix } from "node:path";'];
  for (const path of paths) {
    const p = JSON.stringify(path);
    code.push(
      `console.log("lex", posix.dirname(${p}), posix.extname(${p}), posix.normalize(${p}), posix.join("/x", ${p}, "../z/"), posix.isAbsolute(${p}));`,
    );
    for (const suffix of suffixes)
      code.push(`console.log("base", posix.basename(${p}, ${JSON.stringify(suffix)}));`);
  }
  const entry = put("path-posix-matrix.ts", code.join("\n"));
  const source = join(dir, "path-posix-matrix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "path-posix-matrix").split("\n")).toHaveLength(
    paths.length * (1 + suffixes.length) + 1,
  );
});

test("Win32 path operations are not silently replaced with POSIX operations", () => {
  const entry = put(
    "win32-path.ts",
    'import { win32 } from "node:path"; console.log(win32.normalize("C:/x/y/../z"));',
  );
  const source = put("win32-path.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*path\.win32Normalize/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("Node UTF-8 file reads match bytes and use a local bindingless catch for failed reads", () => {
  put("filesystem-input.txt", "漢字😀");
  writeFileSync(
    join(dir, "filesystem-invalid.txt"),
    Buffer.from([0xe2, 0x82, 0x21, 0xed, 0xa0, 0x80, 0xf0, 0x9f, 0xa6]),
  );
  const entry = put(
    "file-read.ts",
    `
import { readFileSync } from "node:fs";
try {
  console.log(readFileSync("./filesystem-input.txt", "utf8"));
  const invalid = readFileSync("./filesystem-invalid.txt", "utf8");
  console.log(invalid);
  readFileSync("./filesystem-always-missing.txt", "utf8");
  console.log("not reached");
} catch {
  console.log("caught");
} finally {
  console.log("finally");
}
`,
  );
  const source = join(dir, "file-read.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "file-read")).toBe("漢字😀\n�!����\ncaught\nfinally\n");
});

test("Node file errors cannot be exposed as placeholder values through a bound catch", () => {
  const entry = put(
    "bound-file-error.ts",
    `import { readFileSync } from "node:fs";
try { console.log(readFileSync("missing", "utf8")); }
catch (err) { if (err instanceof Error) console.log(err.message); }`,
  );
  const source = put("bound-file-error.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*readFileSync without a local catch/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("an unhandled file read is not lowered to an invented Node system error", () => {
  const entry = put(
    "unhandled-file-error.ts",
    'import { readFileSync } from "node:fs"; console.log(readFileSync("missing", "utf8"));',
  );
  const source = put("unhandled-file-error.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*readFileSync without a local catch/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("scalar Promise fulfillment interleaves chained continuations with queueMicrotask", () => {
  const entry = put(
    "promise-reactions.ts",
    `
const p = Promise.resolve(4);
p.then((n) => console.log(n));
queueMicrotask(() => console.log(5));
p.then((n) => { console.log(n + 10); return n + 2; }).then((n) => console.log(n));
queueMicrotask(() => console.log(7));
Promise.resolve("text").then((s) => console.log(s));
console.log(0);
`,
  );
  const source = join(dir, "promise-reactions.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "promise-reactions")).toBe("0\n4\n5\n14\n7\ntext\n6\n");
});

test("linear scalar async runs its prefix immediately and resumes each await through the FIFO", () => {
  const entry = put(
    "linear-async.ts",
    `
async function run(input: Promise<number>): Promise<number> {
  console.log("start");
  const a = await input;
  console.log(a);
  queueMicrotask(() => console.log("captured", a));
  const b = await Promise.resolve(a + 1);
  console.log(b);
  return b + 1;
}
const output = run(Promise.resolve(3));
queueMicrotask(() => console.log("other"));
output.then((value) => console.log(value));
console.log("end");
`,
  );
  const source = join(dir, "linear-async.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "linear-async")).toBe("start\nend\n3\nother\ncaptured 3\n4\n5\n");
});

test.each([
  ["promise-rejection.ts", "const p = Promise.reject(7);"],
  ["promise-adoption.ts", "Promise.resolve(7).then((n) => Promise.resolve(n + 1));"],
  ["promise-throw.ts", "Promise.resolve(7).then(() => { throw 9; });"],
  ["ordinary-async.ts", "async function run(): Promise<number> { return 9; } run();"],
  [
    "branching-async.ts",
    "async function run(flag: boolean): Promise<number> { if (flag) return await Promise.resolve(9); return 0; } run(true);",
  ],
])("unsupported Promise or async behavior fails without replacing output: %s", (name, input) => {
  const entry = put(name, input);
  const source = put(name + ".go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("queueMicrotask rejects throwing callbacks rather than dropping their exceptions", () => {
  const entry = put("throwing-microtask.ts", "queueMicrotask(() => { throw 3; });");
  const source = put("throwing-microtask.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("source labels target the correct loop, switch and block across finally", () => {
  const entry = put(
    "labels.ts",
    `
let total = 0;
outer: for (let i = 0; i < 3; i++) {
  inner: for (let j = 0; j < 3; j++) {
    try { if (j === 1) continue outer; }
    finally { total = total + 1; }
    total = total + 100;
  }
}
console.log(total);
blockName: {
  try { break blockName; } finally { total = total + 2; }
  total = total + 999;
}
console.log(total);
while (total < 315) {
  innerBlock: { total = total + 3; break; }
  total = total + 99;
}
console.log(total);
let n = 0;
stop: switch (1) {
  case 1:
    try { break stop; } finally { n = n + 1; }
    n = n + 99;
  default: n = n + 5;
}
console.log(n);
`,
  );
  const source = join(dir, "labels.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "labels")).toBe("306\n308\n311\n1\n");
});
