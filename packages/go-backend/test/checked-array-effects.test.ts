import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();
function compile(input: string, stem: string): string {
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return output;
}

test("upstream finally retains the order of checked array effects across calls and catches", () => {
  const input = join(root, "tests/corpus/984-exceptions-finally.ts");
  const output = compile(input, "upstream-finally");
  const stdout = runGo(output, input, "upstream-finally");
  expect(stdout).toContain("catch rethrows > finally D > outer took replacement\n");
  expect(stdout).toContain("inner finally > outer finally > landed\n");
});

test("checked joins and appends save their receiver before evaluating the argument", () => {
  const input = put(
    "held-receiver.ts",
    `
let a: string[] = ["original"];
function delimiter(): string {
  a = ["new"];
  return "|";
}
function item(): string {
  a = ["replacement"];
  return "argument";
}
const oldest = a;
console.log(a.join(delimiter()));
const beforePush = a;
a.push(item());
console.log(oldest.join(","));
console.log(beforePush.join(","));
console.log(a.join(","));
`,
  );
  const output = compile(input, "held-receiver");
  expect(runGo(output, input, "held-receiver")).toBe(
    "original\noriginal\nnew,argument\nreplacement\n",
  );
});

test("a checked array length error is catchable and can escape entry without printing later log lines", () => {
  const input = put(
    "checked-length.ts",
    `
// @exit: 1
let a: string[] = ["legacy"];
function invalid(n: number): void { a.length = n; }
console.log("start");
try { invalid(-1); } catch { console.log(a.join(",")); }
console.log("boundary");
invalid(-1);
console.log("unreached");
`,
  );
  const output = compile(input, "checked-length");
  expect(runGo(output, input, "checked-length", 1)).toBe("start\nlegacy\nboundary\n");
});

test("a typed explicit uncaught throw exits after preserving stdout", () => {
  const input = put(
    "uncaught-scalar.ts",
    `
// @exit: 1
console.log("before");
throw 1;
`,
  );
  const output = compile(input, "uncaught-scalar");
  expect(runGo(output, input, "uncaught-scalar", 1)).toBe("before\n");
});

test("an overflowing append still writes the index and ordinary numeric keys before throwing", () => {
  const input = put(
    "checked-append-overflow.ts",
    `
let a: string[] = [];
let last = 4294967294;
a.length = last;
try {
  a.push("last index", "ordinary key");
} catch {
  console.log(a.length, last in a, 4294967295 in a);
}
`,
  );
  const output = compile(input, "checked-append-overflow");
  expect(runGo(output, input, "checked-append-overflow")).toBe("4294967295 true true\n");
});
