import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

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

test("queueMicrotask rejects throwing callbacks rather than dropping their exceptions", () => {
  const entry = put("throwing-microtask.ts", "queueMicrotask(() => { throw 3; });");
  const source = put("throwing-microtask.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("minimum-delay timers drain each callback's microtasks before the next timer", () => {
  const input = put(
    "minimum-timers.ts",
    `
console.log("start");
setTimeout(() => {
  console.log("timer-A");
  queueMicrotask(() => console.log("micro-A"));
  setTimeout(() => console.log("nested"), 0);
}, 0);
setTimeout(() => console.log("timer-B"), 1);
queueMicrotask(() => console.log("micro"));
Promise.resolve(1).then((n: number) => console.log(n));
console.log("end");
`,
  );
  const output = join(dir, "minimum-timers.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "minimum-timers")).toBe(
    "start\nend\nmicro\n1\ntimer-A\nmicro-A\ntimer-B\nnested\n",
  );
});

test.each([
  [
    "timer-variable",
    "function later(ms: number): void { setTimeout(() => console.log(1), ms); } later(3);",
  ],
  ["timer-handle", "const task = setTimeout(() => console.log(1), 0); clearTimeout(task);"],
  ["timer-callback-throw", "setTimeout(() => { throw 1; }, 0);"],
])("minimum-delay timer lane explicitly refuses %s", (name, code) => {
  const input = put(name + ".ts", code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  [
    "mts",
    "start\nend\nmicro\n1\ntick\ntick-from-micro\nmicro-from-tick\ntimer\ntimer-tick\ntimer-micro\n",
  ],
  [
    "cts",
    "start\nend\ntick\nmicro\n1\nmicro-from-tick\ntick-from-micro\ntimer\ntimer-tick\ntimer-micro\n",
  ],
])("nextTick matches %s bootstrap and the checkpoint after a timer", (ext, expected) => {
  const input = put(
    "next-tick." + ext,
    `
console.log("start");
process.nextTick(() => {
  console.log("tick");
  queueMicrotask(() => console.log("micro-from-tick"));
});
queueMicrotask(() => {
  console.log("micro");
  process.nextTick(() => console.log("tick-from-micro"));
});
Promise.resolve(1).then((n: number) => console.log(n));
setTimeout(() => {
  console.log("timer");
  queueMicrotask(() => console.log("timer-micro"));
  process.nextTick(() => console.log("timer-tick"));
}, 0);
console.log("end");
`,
  );
  const output = join(dir, "next-tick-" + ext + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "next-tick-" + ext)).toBe(expected);
});

test.each([
  ["next-tick-unknown.ts", "process.nextTick(() => console.log(1));", /explicit.*mts.*cts/],
  ["next-tick-throw.cts", "process.nextTick(() => { throw 1; });", /throwing function/],
])("nextTick preserves output on refusal: %s", (name, code, message) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(result.stderr).toMatch(message);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
