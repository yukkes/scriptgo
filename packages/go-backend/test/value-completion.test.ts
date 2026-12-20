import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
function compare(stem: string, program: string, expected: string): void {
  const input = put(stem + ".ts", program);
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, stem)).toBe(expected);
}

test("a nested throw short-circuits later operands and preserves a missing receiver's standard error", () => {
  compare(
    "nested",
    `
type Row = { id: number };
function numberOrThrow(n: number): number {
  if (n < 0) throw n;
  return n + 1;
}
function left(): number {
  console.log("left");
  return 4;
}
function right(): number {
  console.log("right");
  return 8;
}
function combine(a: number, b: number, c: number): number { return a+b+c; }
function read(row: Row | undefined): number { return 10 + row!.id; }
try {
  console.log(0 + combine(left(), numberOrThrow(-2), right()));
} catch (e) { if (typeof e === "number") console.log(e); }
try {
  console.log("value " + (true ? numberOrThrow(0) : numberOrThrow(-1)));
  console.log("value " + (false ? numberOrThrow(0) : numberOrThrow(-1)));
} catch (e) { if (typeof e === "number") console.log(e); }
try { console.log(read({id: 6})); console.log(read(undefined)); }
catch (e) {
  if (e instanceof Error) { console.log(e.name); console.log(e.message); }
}
`,
    "left\n-2\nvalue 1\n-1\n16\nTypeError\nCannot read properties of undefined (reading 'id')\n",
  );
});

test("typed standard errors propagate through an if condition and finally", () => {
  compare(
    "classes",
    `
function boundary(n: number): number {
  if (n < 0) throw new RangeError("range");
  if (n === 0) throw new TypeError();
  return 1;
}
for (let i = -1; i <= 1; i++) {
  try {
    if (boundary(i) > 0) console.log("selected");
  } catch (e) {
    if (e instanceof Error) { console.log(e.name); console.log(e.message); }
  } finally { console.log("finally"); }
}
`,
    "RangeError\nrange\nfinally\nTypeError\n\nfinally\nselected\nfinally\n",
  );
});

test("an earlier argument is snapshotted before a later checked effect mutates its local", () => {
  compare(
    "snapshot-effect",
    `
let shared = 5;
function mutateOrThrow(x: number): number {
  shared = 6;
  if (x < 0) throw x;
  return shared;
}
function pack(first: number, second: number): number { return first * 10 + second; }
console.log(pack(shared, mutateOrThrow(1)));
try { console.log(pack(shared, mutateOrThrow(-2))); }
catch (e) { if (typeof e === "number") console.log(e); }
console.log(shared);
`,
    "56\n-2\n6\n",
  );
});
