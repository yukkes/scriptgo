import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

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

test("unchanged upstream 518 optional callbacks match the complete Node job order", () => {
  const input = join(root, "tests", "corpus", "518-promise-void-union-callbacks.ts");
  const output = join(dir, "upstream-518.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "upstream-518").trimEnd().split("\n")).toHaveLength(33);
});

test("an optional callback distinguishes absent, explicit undefined, assignment and deletion", () => {
  const input = put(
    "optional-callback-presence.ts",
    `
interface Hook {
  name: string;
  after?: (value: number) => Promise<void> | void;
}
function print(hook: Hook): void {
  console.log("own", hook.name, Object.hasOwn(hook, "after"), "after" in hook, hook.after === undefined);
}
async function once(hook: Hook): Promise<void> {
  await hook.after?.(3);
  console.log("after", hook.name);
}
const absent: Hook = { name: "absent" };
const explicit: Hook = { name: "explicit", after: undefined };
const set: Hook = { name: "set", after: (n) => { console.log("callback", n); } };
print(absent);
print(explicit);
print(set);
absent.after = undefined;
print(absent);
delete set.after;
print(set);
once(absent);
once(explicit);
once(set);
queueMicrotask(() => console.log("queued"));
console.log("end");
`,
  );
  const output = join(dir, "optional-callback-presence.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "optional-callback-presence")).toBe(
    "own absent false false true\nown explicit true true true\nown set true true false\nown absent true true true\nown set false false true\nend\nafter absent\nafter explicit\nafter set\nqueued\n",
  );
});

test.each([
  [
    "receiver",
    `
interface Hook { name: string; after?: (this: Hook, n: number) => Promise<void> | void }
const h: Hook = {name:"receiver", after(n) { console.log(this.name, n); }};
async function run(): Promise<void> { await h.after?.(3); }
run();
`,
  ],
  [
    "throwing",
    `
interface Hook { name: string; after?: (n: number) => Promise<void> | void }
const h: Hook = {name:"throwing", after: (n) => { throw n; }};
async function run(): Promise<void> { await h.after?.(3); }
run();
`,
  ],
  [
    "mutable-cell",
    `
interface Hook { name: string; after?: (n: number) => Promise<void> | void }
function make(): Hook {
  let callback: (n: number) => Promise<void> | void = (n) => { console.log("first",n); };
  const h: Hook = {name:"mutable", after: (n) => callback(n)};
  callback = (n) => { console.log("second",n); };
  return h;
}
const h = make();
async function run(): Promise<void> { await h.after?.(3); }
run();
`,
  ],
])("an optional callback outside the native nonthrowing lane safely refuses: %s", (name, ts) => {
  const input = put("optional-callback-" + name + ".ts", ts);
  const output = put("optional-callback-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test.each([
  [
    "optional",
    `
async function hop(): Promise<void> {}
async function pending(label: string): Promise<string> {
  console.log("start", label);
  await hop();
  return label;
}
async function read(p: Promise<string> | undefined): Promise<string> {
  console.log("before");
  const got: string | undefined = await p;
  console.log("after", got === undefined);
  return got ?? "(miss)";
}
async function main(): Promise<void> {
  const pendingValue = await read(pending("name"));
  console.log("pending", pendingValue);
  const missingValue = await read(undefined);
  console.log("missing", missingValue);
  const settledValue = await read(Promise.resolve("ready"));
  console.log("settled", settledValue);
}
main();
`,
    "start name\nbefore\nafter false\npending name\nbefore\nafter true\nmissing (miss)\nbefore\nafter false\nsettled ready\n",
  ],
  [
    "scalars",
    `
async function hop(): Promise<void> {}
async function pending(n: number): Promise<number> { console.log("pending"); await hop(); return n; }
async function readNumber(p: Promise<number> | undefined): Promise<number> {
 const got: number | undefined = await p;
 console.log("number", got === undefined, 1 / (got ?? 1));
 return got ?? 2;
}
async function readBool(p: Promise<boolean> | undefined): Promise<boolean> {
 const got: boolean | undefined = await p;
 console.log("bool", got === undefined, got ?? true);
 return got ?? true;
}
async function main(): Promise<void> {
 const started = readNumber(pending(-0));
 const absent = readNumber(undefined);
 const realFalse = readBool(Promise.resolve(false));
 const missing = readBool(undefined);
 console.log("sync");
 await started; await absent; await realFalse; await missing;
 console.log("done");
}
main();
`,
    "pending\nsync\nnumber true 1\nbool false false\nbool true true\nnumber false -Infinity\ndone\n",
  ],
  [
    "narrowed",
    `
async function hop(): Promise<void> {}
async function fetch(name: string): Promise<string> { await hop(); return name; }
async function readThrough(p: Promise<string> | undefined): Promise<string> {
 const got = await p;
 if (got === undefined) return "(miss)";
 return got;
}
async function main(): Promise<void> {
 const hit = await readThrough(fetch("name"));
 const miss = await readThrough(undefined);
 console.log("both",hit,miss);
}
main();
`,
    "both name (miss)\n",
  ],
  [
    "branches",
    `
async function hop(): Promise<void> {}
async function eager(x: number): Promise<number> {
  if (x < 0) return 3;
  console.log("eager fallthrough");
  return 4;
}
async function late(x: number): Promise<number> {
  if (x > 2) return 5;
  console.log("before");
  await hop();
  if (x > 0) {
    if (x === 1) return 6;
    return 7;
  }
  console.log("later");
  return 8;
}
async function voidEarly(x: boolean): Promise<void> {
  if (x) return;
  await hop();
  console.log("too early?");
}
async function main(): Promise<void> {
  const a = await eager(-1); const b = await eager(1);
  console.log("eager", a, b);
  const p = late(1);
  const susp = late(0);
  const fast = await late(9);
  const q = await p; const z = await susp;
  console.log("late", fast, q, z);
  await voidEarly(true);
  console.log("done");
}
main();
`,
    "eager fallthrough\neager 3 4\nbefore\nbefore\nlater\nlate 5 6 8\ndone\n",
  ],
])(
  "typed optional scalar await and synchronous first returns match Node: %s",
  (name, ts, stdout) => {
    const input = put("typed-optional-and-early-" + name + ".ts", ts);
    const output = join(dir, "typed-optional-and-early-" + name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    const generated = readFileSync(output, "utf8");
    expect(generated).not.toContain("asyncresult");
    expect(runGo(output, input, "typed-optional-and-early-" + name)).toBe(stdout);
  },
);

test.each([
  [
    "mixed-result",
    "async function read(p: Promise<string> | number): Promise<void> { const v = await p; console.log(typeof v); } read(0);",
  ],
  [
    "throwing-return",
    'function boom(): number { throw new Error("x"); } async function main(f: boolean): Promise<number> { if (f) return boom(); return 0; } main(true);',
  ],
  [
    "branch-await",
    "async function hop(): Promise<void> {} async function run(f: boolean): Promise<void> { if (f) { await hop(); return; } } run(true);",
  ],
])("ineligible optional await or early return still leaves output intact: %s", (name, ts) => {
  const input = put("unsupported-typed-optional-and-early-" + name + ".ts", ts);
  const output = put("unsupported-typed-optional-and-early-" + name + ".go", "untouched\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002|SC1090/);
  expect(readFileSync(output, "utf8")).toBe("untouched\n");
});
