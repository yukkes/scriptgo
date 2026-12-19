import { mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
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

test("explicit Win32 paths preserve drive, UNC, mixed separator and UTF-16 semantics", () => {
  const paths = [
    "",
    "/",
    "\\",
    "\\\\",
    "C:",
    "c:file.ts",
    "C:/abc.ts",
    "C:\\short\\foo.\\",
    "Z:/one\\two/",
    "/root/relative\\",
    "\\\\server\\share",
    "\\\\server\\share\\",
    "\\\\server\\share\\file.ts",
    "\\\\server\\/share\\folder/",
    "//server//share//",
    "//server",
    "//?/",
    "\\\\?\\C:\\dir\\file.ts",
    "\\\\?\\UNC\\host\\share\\file",
    "é:\\file",
    "0:/file",
    "a\\..\\...\\",
    ".profile",
    "..foo",
    "x/..",
    "😀\\\uD800.ts",
  ];
  const suffixes = ["", ".ts", "foo.", "xfoo.", "file", "\\", ".TS"];
  const code = ['import { win32 } from "node:path";'];
  for (const path of paths) {
    const p = JSON.stringify(path);
    code.push(
      `console.log("parts", win32.isAbsolute(${p}), win32.dirname(${p}), win32.extname(${p}));`,
    );
    for (const suffix of suffixes)
      code.push(`console.log("base", win32.basename(${p}, ${JSON.stringify(suffix)}));`);
  }
  code.push('console.log(win32.basename("C:/x/\\uD800.ts", ".ts") === "\\uD800");');
  const entry = put("path-win32-matrix.ts", code.join("\n"));
  const source = join(dir, "path-win32-matrix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(source, "utf8");
  expect(generated).toContain("node/pathwin32");
  expect(generated).not.toContain("node/pathposix");
  const lines = runGo(source, entry, "path-win32-matrix").split("\n");
  expect(lines).toHaveLength(paths.length * (1 + suffixes.length) + 2);
  expect(lines.at(-2)).toBe("true");
});

test("Win32 path operations are not silently replaced with POSIX operations", () => {
  const entry = put(
    "win32-path.ts",
    'import { win32 } from "node:path"; console.log(win32.resolve("C:/x/y/../z"));',
  );
  const source = put("win32-path.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*path\.win32Resolve/);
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
    "bound-rejection-reason.ts",
    'Promise.reject(7).catch((reason: unknown) => console.log("reason", reason));',
  ],
])("rejection outside the proven immediate catch lane preserves output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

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

test("typed POSIX path.parse preserves UTF-16, layout, and fresh record identity", () => {
  const entry = put(
    "posix-parsed-path.ts",
    `
import { parse } from "node:path/posix";
import * as path from "node:path";
function print(pathname: string): void {
  const p = parse(pathname);
  console.log(p.root + "|" + p.dir + "|" + p.base + "|" + p.ext + "|" + p.name);
}
for (const s of ["", ".", "..", "...", "/", "//", "/..", "//..", "///..", "/./",
   ".hidden", "file.", "dir//sub//", "é/😀.tŝt", "/multi//leaf"]) print(s);
const first = path.posix.parse("orig.ts");
const second = parse("orig.ts");
first.base = "changed";
console.log("identity", first === second, second.base, second.ext);
const unicode = parse("dir/\\ud801.x");
console.log("UTF16", unicode.name.charCodeAt(0), unicode.ext.length);
`,
  );
  const output = join(dir, "posix-parsed-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("pathposix.Parse(path)");
  expect(runGo(output, entry, "posix-parsed-path")).toBe(
    "||||\n||.||.\n||..||..\n||...|.|..\n/|/|||\n/|/|||\n/|/|..|.|.\n/|/|..||..\n/|//|..||..\n/|/|.||.\n||.hidden||.hidden\n||file.|.|file\n|dir/|sub||sub\n|é|😀.tŝt|.tŝt|😀\n/|/multi/|leaf||leaf\nidentity false orig.ts .ts\nUTF16 55297 2\n",
  );
});

test("typed Win32 path.parse and format preserve roots, UNC shares, and UTF-16", () => {
  const entry = put(
    "win-parsed-path.ts",
    `
import { parse, format } from "node:path/win32";
function print(value: string): void {
  const p = parse(value);
  console.log(p.root + "|" + p.dir + "|" + p.base + "|" + p.ext + "|" + p.name + "|" + format(p));
}
for (const s of ["", "C:", "C:/", "C:\\\\a\\\\..", "C:/mix\\\\f.é", "a:b.", "x\\\\a:b.",
   "\\\\\\\\server\\\\share", "\\\\\\\\server\\\\share\\\\a\\\\main.js", "\\\\\\\\server", "\\\\\\\\?\\\\C:\\\\notes.md", "dir/\\ud801.dat"]) {
  print(s);
}
const p = parse("C:/a/file.txt");
const q = parse("C:/a/file.txt");
p.ext = ".ignored";
console.log("independent", p === q, q.ext, format(q));
`,
  );
  const output = join(dir, "win-parsed-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("pathwin32.Parse(path)");
  expect(generated).toContain("pathwin32.Format");
  expect(generated).not.toContain("pathposix.Parse");
  expect(runGo(output, entry, "win-parsed-path")).toBe(
    "|||||\nC:|C:||||C:\nC:/|C:/||||C:/\nC:\\|C:\\a|..||..|C:\\a\\..\nC:/|C:/mix|f.é|.é|f|C:/mix\\f.é\na:|a:|b.|.|b|a:b.\n|x|a:b.|.|a:b|x\\a:b.\n\\\\server\\share|\\\\server\\share||||\\\\server\\share\n\\\\server\\share\\|\\\\server\\share\\a|main.js|.js|main|\\\\server\\share\\a\\main.js\n\\|\\|server||server|\\server\n\\\\?\\C:\\|\\\\?\\C:\\|notes.md|.md|notes|\\\\?\\C:\\notes.md\n|dir|�.dat|.dat|�|dir\\�.dat\nindependent false .txt C:/a\\file.txt\n",
  );
});

test("typed POSIX path.format round-trips ParsedPath and uses plain string defaults", () => {
  const entry = put(
    "posix-format-path.ts",
    `
import { format, parse } from "node:path/posix";
type Fields = {root: string; dir: string; base: string; name: string; ext: string};
function fields(root: string, dir: string, base: string, name: string, ext: string): Fields {
  return {root, dir, base, name, ext};
}
console.log(format(parse("/home//x.y")));
console.log(format(parse("/..")));
console.log(format(fields("/", "", "", "n", "txt")));
console.log(format(fields("/ignored", "kept/", "b", "ignored", "zip")));
console.log(format(fields("", "", "", "n", ".txt")));
console.log(format(fields("", "", "", "", "txt")));
console.log("units", format(fields("", "", "", "\\ud801", "x")).charCodeAt(0));
`,
  );
  const output = join(dir, "posix-format-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "posix-format-path")).toBe(
    "/home//x.y\n/..\n/n.txt\nkept//b\nn.txt\n.txt\nunits 55297\n",
  );
});

test("typed POSIX path.format refuses an unrepresented optional shell", () => {
  const input = put(
    "posix-format-optional.ts",
    'import { format } from "node:path/posix"; console.log(format({ root: "/", name: "n", ext: "txt" }));',
  );
  const output = put("posix-format-optional.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*non-scalar record/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed existsSync agrees with Node on files, directories, and missing paths", () => {
  const file = put("regular file.txt", "unchanged fixture bytes");
  const subdir = join(dir, "exists-subdir");
  mkdirSync(subdir);
  const cases: [string, boolean][] = [
    ["", false],
    [file, true],
    [subdir, true],
    [join(subdir, "missing"), false],
    [file + "\0extra", false],
  ];
  if (process.platform !== "win32") {
    const link = join(dir, "exists-link");
    const dangling = join(dir, "exists-dangling");
    const loop = join(dir, "exists-loop");
    symlinkSync(file, link);
    symlinkSync(join(dir, "absent-for-link"), dangling);
    symlinkSync(loop, loop);
    cases.push(
      [link, true],
      [dangling, false],
      [loop, false],
      [file + "/", false],
      [subdir + "/", true],
    );
  }
  const entry = put(
    "typed-exists.ts",
    [
      'import { existsSync as exists } from "node:fs";',
      ...cases.map(([path]) => `console.log("exists", exists(${JSON.stringify(path)}));`),
    ].join("\n"),
  );
  const output = join(dir, "typed-exists.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "typed-exists")).toBe(
    cases.map(([, expected]) => `exists ${expected}\n`).join(""),
  );
  expect(readFileSync(file, "utf8")).toBe("unchanged fixture bytes");
});

test("an untyped fs.existsSync path is not silently coerced to a string", () => {
  const entry = put(
    "untyped-exists.ts",
    `
import { existsSync } from "node:fs";
function check(p: any): boolean { return existsSync(p); }
console.log(check(123));
`,
  );
  const output = put("untyped-exists.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed Win32 normalize and join preserve lexical roots and argument effects", () => {
  const input = put(
    "win32-lexical-normalize.ts",
    String.raw`
import { win32 } from "node:path";
import { normalize, join } from "node:path/win32";
function show(s: string): void { console.log("norm", normalize(s)); }
for (const path of ["", ".", "..", "a/../", "a/../../b", "a/./b//", "c:", "D:foo/../bar",
  "C:/a/../b", "/a/../b", "//server/share/a/..", "//server/share", "///server/share",
  "//?/C:/alpha/../beta", "//./COM1", "C:/😀/é", "x/\uD800"])
  show(path);
console.log("join", join());
console.log("join", join("//server", "share", "a", "..", "😀"));
console.log("join", win32.join("C:/a", "b", "..", "c/"));
console.log("join", win32.join("//", "server", "share"));
console.log("UTF16", join("root", "\uD801").charCodeAt(5));
let calls = 0;
function get(s: string): string { calls += 1; console.log("arg", s); return s; }
console.log("order", win32.join(get("one"), get("two"), get("three")), calls);
`,
  );
  const output = join(dir, "win32-lexical-normalize.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("pathwin32.Normalize");
  expect(generated).toContain("pathwin32.Join");
  expect(generated).not.toContain("node/pathposix");
  const actual = runGo(output, input, "win32-lexical-normalize");
  expect(actual.split("\n")).toHaveLength(27);
  expect(actual.endsWith("order one\\two\\three 3\n")).toBe(true);
});
