import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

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

test("primitive-only dynamic inspection preserves numeric, unit, boolean, and text spellings", () => {
  const input = put(
    "inspect-primitives.ts",
    `
function show(x: unknown): void { console.log("value", x); }
show(undefined);
show(null);
show(-0);
show(0 / 0);
show(1 / 0);
show(false);
show(true);
show("😀");
try { throw 1; } catch { console.log("handled"); }
`,
  );
  const output = join(dir, "inspect-primitives.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "inspect-primitives")).toBe(
    "value undefined\nvalue null\nvalue -0\nvalue NaN\nvalue Infinity\nvalue false\nvalue true\nvalue 😀\nhandled\n",
  );
});

test("a caught Error cannot accidentally use scalar-only inspection", () => {
  const input = put(
    "inspect-caught-error.ts",
    `
function show(x: unknown): void { console.log("value", x); }
function stop(): void { throw new Error("stop"); }
try { stop(); } catch (value) {
  try { show(value); } catch { console.log("format error"); }
}
`,
  );
  const output = put("inspect-caught-error.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*dynamic inspection that is not proven scalar-only/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a proven immediate catch queues before its fulfilled child and preserves the eager reason", () => {
  const input = put(
    "handled-void-reject.ts",
    `
console.log("sync");
function reason(): number { console.log("reason"); return 7; }
Promise.reject(reason()).catch(() => {
  console.log("recover");
}).then(() => console.log("child"));
queueMicrotask(() => console.log("micro"));
console.log("end");
`,
  );
  const output = join(dir, "handled-void-reject.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "handled-void-reject")).toBe(
    "sync\nreason\nend\nrecover\nmicro\nchild\n",
  );
});

test.each([
  [
    "escaped-void-reject.ts",
    "const pending = Promise.reject(7); pending.catch(() => console.log(1));",
  ],
  ["throwing-catcher.ts", "Promise.reject(7).catch(() => { throw 3; });"],
  [
    "throwing-reason.ts",
    `
function reason(): number { throw 3; }
try {
  Promise.reject(reason()).catch(() => console.log("never"));
} catch { console.log("caught"); }
`,
  ],
  [
    "bound-rejection-type-test.ts",
    'Promise.reject(7).catch((reason: unknown) => { if (typeof reason === "number") console.log("reason", reason); });',
  ],
  [
    "bound-object-rejection.ts",
    'Promise.reject({ n: 7 }).catch((reason: unknown) => console.log("reason", reason));',
  ],
  [
    "mixed-rejection-and-catch.ts",
    'Promise.reject(7).catch((reason: unknown) => console.log("scalar", reason)); try { throw new Error("object"); } catch (error) { console.log("error", error); }',
  ],
])("rejection outside the proven immediate catch lane preserves output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("immediate primitive rejection inspection snapshots reasons and preserves microtask order", () => {
  const input = put(
    "inspect-immediate-reject.ts",
    `
console.log("sync");
function reason(): number {
 console.log("eager");
 return -0;
}
Promise.reject(reason()).catch((value: unknown) => {
 console.log("numeric", value);
}).then(() => console.log("after"));
Promise.reject(undefined).catch((value: unknown) => console.log("unit", value));
Promise.reject("😀").catch((value: unknown) => console.log("text", value));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
  );
  const output = join(dir, "inspect-immediate-reject.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.InspectScalar(sgRejectValue)");
  expect(runGo(output, input, "inspect-immediate-reject")).toBe(
    "sync\neager\nend\nnumeric -0\nunit undefined\ntext 😀\nqueued\nafter\n",
  );
});

test("discarded typed awaits preserve eager operand effects and queue order", () => {
  const input = put(
    "discarded-awaits.ts",
    `
function value(): number { console.log("eager"); return 7; }
function plain(): string { console.log("plain eager"); return "x"; }
async function work(): Promise<void> {
  console.log("start");
  await Promise.resolve();
  console.log("void");
  await Promise.resolve(value());
  console.log("discard");
  await Promise.resolve().then(() => console.log("produce"));
  console.log("resumed");
  await plain();
  console.log("direct");
}
work().then(() => console.log("done"));
queueMicrotask(() => console.log("first"));
console.log("end");
`,
  );
  const output = join(dir, "discarded-awaits.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toMatch(/_ = sgFunc\d+\(\)\n\s*sgMicrotasks\.Enqueue/);
  expect(runGo(output, input, "discarded-awaits")).toBe(
    "start\nend\nvoid\neager\nfirst\ndiscard\nproduce\nresumed\nplain eager\ndirect\ndone\n",
  );
});

test.each([
  [
    "throw",
    "function boom(): number { throw 1; } async function run(): Promise<void> { await boom(); } run();",
  ],
  ["reject", "async function run(): Promise<void> { await Promise.reject(1); } run();"],
  ["non-scalar", "async function run(): Promise<void> { await { value: 1 }; } run();"],
])("a discarded await still refuses an unsupported value: %s", (name, source) => {
  const input = put("discarded-await-" + name + ".ts", source);
  const output = put("discarded-await-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  [
    "branch",
    `
async function run(flag: boolean): Promise<number> {
  let n = 2;
  if (flag) {
    n += 3;
    console.log("first", n);
  } else console.log("other", n);
  await Promise.resolve();
  if (n > 2) {
    n *= 2;
    console.log("resumed", n);
  } else {
    n -= 1;
    console.log("kept", n);
  }
  return n;
}
run(true).then((value) => console.log("one", value));
run(false).then((value) => console.log("two", value));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
    "first 5\nother 2\nend\nresumed 10\nkept 1\nqueued\none 10\ntwo 1\n",
  ],
  [
    "final-await",
    `
function start(): Promise<number> {
  console.log("called");
  return Promise.resolve(7);
}
async function run(use: Promise<number>): Promise<number> {
  console.log("run");
  return await use;
}
run(start()).then((value) => console.log("returned",value));
queueMicrotask(() => console.log("first"));
console.log("end");
`,
    "called\nrun\nend\nfirst\nreturned 7\n",
  ],
  [
    "void",
    `
async function pendingVoid(p: Promise<void>): Promise<void> {
  console.log("enter pending");
  return await p;
}
async function settledVoid(p: Promise<void>): Promise<void> {
  console.log("enter settled");
  return await p;
}
const pending = Promise.resolve().then(() => console.log("producer"));
pendingVoid(pending).then(() => console.log("pending fulfilled"));
settledVoid(Promise.resolve()).then(() => console.log("settled fulfilled"));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
    "enter pending\nenter settled\nend\nproducer\nqueued\nsettled fulfilled\npending fulfilled\n",
  ],
])("linear async sequencing with %s matches Node", (name, fixture, stdout) => {
  const input = put("linear-" + name + ".ts", fixture);
  const output = join(dir, "linear-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "linear-" + name)).toBe(stdout);
});

test.each([
  [
    "branch-with-await",
    "async function run(flag: boolean): Promise<void> { if (flag) { await Promise.resolve(); } } run(true);",
  ],
  [
    "implicit-adoption",
    "async function run(p: Promise<number>): Promise<number> { return p; } run(Promise.resolve(42));",
  ],
])("linear async rejects %s rather than approximating suspension", (name, ts) => {
  const input = put("linear-unsupported-" + name + ".ts", ts);
  const output = put("linear-unsupported-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("an eager async function without suspension resolves before the next queued job", () => {
  const input = put(
    "eager-async.ts",
    `
async function nullHop(): Promise<void> {}
async function plain(flag: boolean): Promise<number> {
  if (flag) console.log("eager branch");
  return flag ? 7 : 8;
}
async function pause(): Promise<void> {
  console.log("eager pause");
  await nullHop();
  console.log("pause resumed");
}
plain(true).then((x) => console.log("plain result", x));
nullHop().then(() => console.log("void fulfilled"));
pause().then(() => console.log("pause fulfilled"));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
  );
  const output = join(dir, "eager-async.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(
    "return eventloop.Resolve(&sgMicrotasks, struct{}{})",
  );
  expect(runGo(output, input, "eager-async")).toBe(
    "eager branch\neager pause\nend\nplain result 7\nvoid fulfilled\npause resumed\nqueued\npause fulfilled\n",
  );
});

test.each([
  ["throw", "async function act(): Promise<void> { throw 1; } act();"],
  [
    "compiled-throw",
    "function fail(): number { throw 1; } async function act(): Promise<number> { return fail(); } act();",
  ],
])("an eager async function does not approximate rejection: %s", (name, ts) => {
  const input = put("eager-async-" + name + ".ts", ts);
  const output = put("eager-async-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  [
    "optional",
    `
function maybe(flag: boolean): Promise<void> | undefined {
  console.log("choose", flag);
  if (flag) return Promise.resolve();
  return undefined;
}
async function observe(flag: boolean): Promise<void> {
  console.log("before", flag);
  await maybe(flag);
  console.log("after", flag);
}
observe(false).then(() => console.log("done false"));
observe(true).then(() => console.log("done true"));
queueMicrotask(() => console.log("queue"));
console.log("end");
`,
    "before false\nchoose false\nbefore true\nchoose true\nend\nafter false\nafter true\nqueue\ndone false\ndone true\n",
  ],
  [
    "pending",
    `
function maybe(flag: boolean, p: Promise<void>): Promise<void> | undefined {
  if (flag) return p;
  return undefined;
}
async function observe(name: string, p: Promise<void> | undefined): Promise<void> {
  console.log("before", name, p === undefined);
  await p;
  console.log("after", name);
}
async function fresh(): Promise<void> {
  let p: Promise<void> | undefined;
  await p;
  console.log("local undefined");
}
const produced = Promise.resolve().then(() => console.log("produced"));
observe("pending", maybe(true, produced)).then(() => console.log("done pending"));
observe("absent", maybe(false, produced)).then(() => console.log("done absent"));
fresh().then(() => console.log("done fresh"));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
    "before pending false\nbefore absent true\nend\nproduced\nafter absent\nlocal undefined\nqueued\nafter pending\ndone absent\ndone fresh\ndone pending\n",
  ],
])("a standalone optional void promise await matches Node: %s", (name, fixture, stdout) => {
  const input = put("optional-void-" + name + ".ts", fixture);
  const output = join(dir, "optional-void-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toMatch(
    /type sgUnion\d+ = \*eventloop\.Promise\[struct\{\}\]/,
  );
  expect(runGo(output, input, "optional-void-" + name)).toBe(stdout);
});

test.each([
  [
    "numeric",
    "function choose(f: boolean): Promise<number> | undefined { if (f) return Promise.resolve(1); return undefined; } async function run(): Promise<void> { await choose(true); } run();",
  ],
  [
    "null",
    "function choose(f: boolean): Promise<void> | null { if (f) return Promise.resolve(); return null; } async function run(): Promise<void> { await choose(true); } run();",
  ],
  [
    "general-identity",
    "function same(a: Promise<void> | undefined, b: Promise<void> | undefined): boolean { return a === b; } console.log(same(Promise.resolve(), undefined));",
  ],
])("an optional promise outside the standalone void lane safely refuses: %s", (name, ts) => {
  const input = put("unsupported-optional-void-" + name + ".ts", ts);
  const output = put("unsupported-optional-void-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002|SC1090/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  [
    "loop",
    `
async function nullHop(): Promise<void> {}
async function rounds(label: string, count: number): Promise<number> {
  console.log("begin", label);
  let sum = 0;
  for (let i = 0; i < count; i++) {
    console.log("before", label, i);
    await nullHop();
    sum += i + 1;
    console.log("after", label, i, sum);
  }
  console.log("finish", label, sum);
  return sum;
}
rounds("a", 2).then((n) => console.log("done a", n));
rounds("b", 1).then((n) => console.log("done b", n));
rounds("zero", 0).then((n) => console.log("done zero", n));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
    "begin a\nbefore a 0\nbegin b\nbefore b 0\nbegin zero\nfinish zero 0\nend\nafter a 0 1\nbefore a 1\nafter b 0 1\nfinish b 1\ndone zero 0\nqueued\nafter a 1 3\nfinish a 3\ndone b 1\ndone a 3\n",
  ],
  [
    "stress",
    `
async function nullHop(): Promise<void> {}
async function run(count: number): Promise<number> {
  let sum = 0;
  for (let i = 0; i < count; i++) {
    await nullHop();
    sum = (sum + i + 1) | 0;
  }
  return sum;
}
run(50000).then((n) => console.log("sum", n));
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
    "end\nqueued\nsum 1250025000\n",
  ],
])("a counted async loop with a mandatory void await matches Node: %s", (name, fixture, stdout) => {
  const input = put("async-loop-" + name + ".ts", fixture);
  const output = join(dir, "async-loop-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toMatch(/var sgAsyncLoop\d+ func\(\)/);
  expect(runGo(output, input, "async-loop-" + name)).toBe(stdout);
});

test.each([
  [
    "break",
    "async function pause(): Promise<void> {} async function run(): Promise<void> { for (let i = 0; i < 3; i++) { if (i === 1) break; await pause(); } } run();\n",
  ],
  [
    "capture",
    "async function pause(): Promise<void> {} async function run(): Promise<void> { for (let i = 0; i < 3; i++) { await pause(); queueMicrotask(() => console.log(i)); } } run();\n",
  ],
  [
    "no-suspension",
    "async function pause(): Promise<void> {} async function run(): Promise<void> { for (let i = 0; i < 3; i++) console.log(i); await pause(); } run();\n",
  ],
])(
  "an async loop outside the mandatory-await lane refuses without replacing output: %s",
  (name, ts) => {
    const input = put("unsupported-async-loop-" + name + ".ts", ts);
    const output = put("unsupported-async-loop-" + name + ".go", "unchanged\n");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect(result.status).not.toBe(0);
    expect(result.stderr).toMatch(/SC3002/);
    expect(readFileSync(output, "utf8")).toBe("unchanged\n");
  },
);
