import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test("all of discarded native void values waits and preserves input and reaction order", () => {
  const input = put(
    "all-void.ts",
    `
console.log("start");
function ready(label: string): Promise<void> {
  console.log(label);
  return Promise.resolve();
}
async function late(): Promise<void> {
  const n = await Promise.resolve(1);
  console.log("late", n);
}
Promise.all([ready("a"), late(), ready("b")]).then(() => console.log("group"));
queueMicrotask(() => console.log("micro"));
Promise.resolve().then(() => console.log("individual"));
console.log("sync end");
`,
  );
  const output = join(dir, "all-void.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "all-void")).toBe(
    "start\na\nb\nsync end\nlate 1\nmicro\nindividual\ngroup\n",
  );
});

test("all of already fulfilled reused void entries still schedules one job per entry", () => {
  const input = put(
    "all-void-ready.ts",
    `
console.log("sync");
const reused = Promise.resolve();
Promise.all([reused, reused]).then(() => console.log("group"));
queueMicrotask(() => console.log("micro"));
Promise.resolve().then(() => console.log("individual"));
`,
  );
  const output = join(dir, "all-void-ready.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "all-void-ready")).toBe("sync\nmicro\nindividual\ngroup\n");
});

test.each([
  [
    "all-observed-void.ts",
    "Promise.all([Promise.resolve(), Promise.resolve()]).then((values) => console.log(values.length));",
  ],
  [
    "all-dynamic-entries.ts",
    "const promises: Promise<void>[] = [Promise.resolve()]; Promise.all(promises).then(() => console.log(1));",
  ],
  [
    "all-unhandled-reject.ts",
    "Promise.all([Promise.reject(7), Promise.resolve()]).then(() => console.log(1));",
  ],
  ["all-empty-unproved.ts", "Promise.all([]).then(() => console.log(1));"],
])("unproved Promise.all remains explicitly refused: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("annotated native Promise.all builds one scalar array in input order for all observers", () => {
  const input = put(
    "all-observed-numbers.ts",
    `
async function slow(): Promise<number> {
  const n = await Promise.resolve(7);
  console.log("slow", n);
  return n;
}
const all: Promise<number[]> = Promise.all([slow(), Promise.resolve(2)]);
all.then((values) => {
  console.log("first", values.length, values[0] ?? -1, values[1] ?? -1);
  values[0] = 9;
});
all.then((values) => console.log("also", values.length, values[0] ?? -1));
queueMicrotask(() => console.log("micro"));
console.log("sync");
`,
  );
  const output = join(dir, "all-observed-numbers.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "all-observed-numbers")).toBe(
    "sync\nslow 7\nmicro\nfirst 2 7 2\nalso 2 9\n",
  );
});

test("annotated Promise.all keeps boolean false and UTF-16 scalar text values", () => {
  const input = put(
    "all-observed-bool-text.ts",
    `
const flags: Promise<boolean[]> = Promise.all([Promise.resolve(false), Promise.resolve(true)]);
const texts: Promise<string[]> = Promise.all([Promise.resolve(""), Promise.resolve("😀")]);
flags.then((values) => console.log("flags", values[0] ?? true, values[1] ?? false));
texts.then((values) => console.log("texts", (values[0] ?? "fallback").length, (values[1] ?? "fallback").length));
queueMicrotask(() => console.log("micro"));
`,
  );
  const output = join(dir, "all-observed-bool-text.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "all-observed-bool-text")).toBe(
    "micro\nflags false true\ntexts 0 2\n",
  );
});

test("an inferred Promise.all tuple is not replaced with a different result layout", () => {
  const input = put(
    "all-tuple-unproved.ts",
    "Promise.all([Promise.resolve(1), Promise.resolve(2)]).then((pair) => console.log(pair.length));",
  );
  const output = put("all-tuple-unproved.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed Promise.race chooses the first reaction, not the first input or synchronous completion", () => {
  const input = put(
    "typed-race.ts",
    `
async function late(): Promise<number> {
  const n = await Promise.resolve(1);
  console.log("late", n);
  return n;
}
console.log("start");
Promise.race([late(), Promise.resolve(2)]).then((n) => console.log("winner", n));
Promise.race([Promise.resolve(8), Promise.resolve(9)]).then((n) => console.log("ready", n));
queueMicrotask(() => console.log("micro"));
console.log("end");
`,
  );
  const output = join(dir, "typed-race.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "typed-race")).toBe("start\nend\nlate 1\nmicro\nwinner 2\nready 8\n");
});

test("typed void Promise.race settles once even with a reused native input", () => {
  const input = put(
    "typed-race-void.ts",
    `
const reused = Promise.resolve();
Promise.race([reused, reused]).then(() => console.log("race"));
queueMicrotask(() => console.log("micro"));
console.log("sync");
`,
  );
  const output = join(dir, "typed-race-void.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "typed-race-void")).toBe("sync\nmicro\nrace\n");
});

test.each([
  [
    "race-rejecting.ts",
    "Promise.race([Promise.reject(7), Promise.resolve(2)]).then((value) => console.log(value));",
    /SC3002/,
  ],
  [
    "race-dynamic-list.ts",
    "const list = [Promise.resolve(1)]; Promise.race(list).then((value) => console.log(value));",
    /SC2020/,
  ],
])("unproved Promise.race preserves output: %s", (name, code, diagnostic) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(diagnostic);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("resolve-only Promise executors run synchronously and fulfill once", () => {
  const input = put(
    "resolve-only-promise.ts",
    `
console.log("start");
const pending = new Promise<number>((resolve) => {
  console.log("executor");
  queueMicrotask(() => { resolve(7); resolve(8); });
});
pending.then((value) => console.log("pending", value));
new Promise<number>((resolve) => { resolve(3); }).then((value) => console.log("ready", value));
queueMicrotask(() => console.log("ordinary"));
console.log("end");
`,
  );
  const output = join(dir, "resolve-only-promise.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "resolve-only-promise")).toBe(
    "start\nexecutor\nend\nready 3\nordinary\npending 7\n",
  );
});

test("resolve-only void Promise executors allow pending and discarded results", () => {
  const input = put(
    "resolve-only-void-promise.ts",
    `
const pending = new Promise<void>((resolve) => {
  console.log("pending");
});
pending.then(() => console.log("never"));
new Promise<void>((resolve) => { console.log("discarded"); resolve(); });
new Promise<void>((resolve) => { resolve(); }).then(() => console.log("ready"));
queueMicrotask(() => console.log("ordinary"));
console.log("end");
`,
  );
  const output = join(dir, "resolve-only-void-promise.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "resolve-only-void-promise")).toBe(
    "pending\ndiscarded\nend\nready\nordinary\n",
  );
});

test.each([
  [
    "executor-reject.ts",
    "const p = new Promise<number>((resolve, reject) => reject(new Error('no'))); p.then((n) => console.log(n));",
  ],
  [
    "executor-throw.ts",
    "const p = new Promise<number>((resolve) => { throw new Error('uncaught'); }); p.then((n) => console.log(n));",
  ],
  [
    "executor-adopting.ts",
    "const p = new Promise<number>((resolve) => resolve(Promise.resolve(4))); p.then((n) => console.log(n));",
  ],
])("unproved Promise executor preserves output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a captured function of the same shape gains no resolver privileges", () => {
  const input = put(
    "unrelated-resolver-shape.ts",
    `
function unrelated(resolve: () => void): void {
  queueMicrotask(() => { resolve(); });
}
const lane = new Promise<void>((resolve) => { resolve(); });
lane.then(() => console.log("expected"));
unrelated(() => console.log("not a Promise resolver"));
`,
  );
  const output = put("unrelated-resolver-shape.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*captured value of type func/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
