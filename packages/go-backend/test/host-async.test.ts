import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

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

test("a previously refused ordinary async scalar return compiles without adding output", () => {
  const input = put(
    "ordinary-async.ts",
    "async function run(): Promise<number> { return 9; } run();",
  );
  const output = join(dir, "ordinary-async.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "ordinary-async")).toBe("");
});

test("void Promise fulfillment and ignored values still use one microtask turn", () => {
  const input = put(
    "void-fulfillment.ts",
    `
console.log("sync");
Promise.resolve().then(() => console.log("void"));
Promise.resolve(undefined).then(() => 7).then((n) => console.log(n));
Promise.resolve(1).then(() => console.log("ignored"));
let order = 0;
function step(): void { order++; console.log("argument", order); }
Promise.resolve(step()).then(() => console.log("effect settled", order));
queueMicrotask(() => console.log("micro"));
console.log("end");
`,
  );
  const output = join(dir, "void-fulfillment.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "void-fulfillment")).toBe(
    "sync\nargument 1\nend\nvoid\nignored\neffect settled 1\nmicro\n7\n",
  );
});

test("an unsupported throwing Promise argument is not discarded", () => {
  const input = put(
    "throwing-void-fulfillment.ts",
    `
function stop(): void { throw 1; }
try {
  Promise.resolve(stop()).then(() => console.log("never"));
} catch { console.log("caught"); }
`,
  );
  const output = put("throwing-void-fulfillment.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("unchanged upstream void Promise delivers undefined and keeps argument effects", () => {
  const input = join(root, "tests", "corpus", "promise-resolve-void.ts");
  const output = join(dir, "promise-resolve-void.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "promise-resolve-void")).toBe(
    "argument 1\nsync 1\nfulfilled undefined 1\nundefined undefined\n",
  );
});
