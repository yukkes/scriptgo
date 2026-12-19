import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 519 observes the caught Error after its optional awaits", () => {
  const entry = join(root, "tests", "corpus", "519-promise-union-await-values.ts");
  const output = join(dir, "upstream-519.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).toContain("Pending[*core.Thrown]");
  expect(go).not.toContain("asyncresult");
  expect(runGo(output, entry, "upstream-519")).toBe(
    "a 0\nfetch start 1\na 1\nfetch end 1\na 2\nhit: name-1\nb 0\nb 1\nb 2\nmiss: (miss)\nfetch start 2\nfetch end 2\nternary hit: name-2\nternary miss: (miss)\nfetch start 3\nfetch end 3\ndirect: name-3\nfetch start 4\nfetch end 4\nc 0\nc 1\nsettled: name-4\nc 2\ncaught: boom\n",
  );
});

test("closed producer rejection schedules the catch after the producer hop", () => {
  const entry = put(
    "ordered-async-catch.ts",
    `
async function hop(): Promise<void> {}
async function run(): Promise<void> {
  const fail = async (): Promise<string> => {
    await hop();
    throw new Error("test reason");
  };
  const waiting = fail();
  try {
    console.log("never: " + await waiting);
  } catch (err) {
    if (err instanceof Error) console.log("caught", err.message);
  }
}
async function other(): Promise<void> {
  console.log("other sync");
  await hop(); console.log("other hop one");
  await hop(); console.log("other hop two");
}
run();
other();
console.log("sync end");
`,
  );
  const output = join(dir, "ordered-async-catch.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "ordered-async-catch")).toBe(
    "other sync\nsync end\nother hop one\ncaught test reason\nother hop two\n",
  );
});

test.each([
  [
    "escaping",
    'const alias = waiting; console.log("shared", alias === waiting);',
    "",
    'new Error("x")',
  ],
  ["finally", "", 'finally { console.log("finally"); }', 'new Error("x")'],
  ["primitive", "", "", '"raw throw"'],
])(
  "an unproved async rejection preserves the existing output: %s",
  (name, between, finally_, reason) => {
    const entry = put(
      "unproved-async-rejection-" + name + ".ts",
      `
async function hop(): Promise<void> {}
async function run(): Promise<void> {
  const fail = async (): Promise<string> => { await hop(); throw ${reason}; };
  const waiting = fail();
  ${between}
  try { console.log("never: " + await waiting); }
  catch (err) { if (err instanceof Error) console.log("caught", err.message); }
  ${finally_}
}
run();
`,
    );
    const output = put("unproved-async-rejection-" + name + ".go", "unchanged\n");
    const result = cli("build", entry, "--emit=go", "-o", output);
    expect(result.status).not.toBe(0);
    expect(result.stderr).toMatch(/SC3002|SC1090/);
    expect(readFileSync(output, "utf8")).toBe("unchanged\n");
  },
);

test("a single awaited scalar is resumed within a typed string or union expression", () => {
  const entry = put(
    "nested-scalar-await.ts",
    `
async function hop(): Promise<void> {}
async function fetch(name: string): Promise<string> {
  console.log("start", name); await hop(); console.log("ready", name); return name;
}
function suffix(): string { console.log("suffix"); return "done"; }
async function run(): Promise<void> {
  console.log("left: " + await fetch("a"));
  console.log(await fetch("b") + suffix());
  const p: Promise<string> | undefined = fetch("c");
  const got: string | undefined = await p;
  console.log("result", got ?? "missing");
}
run();
console.log("outside");
`,
  );
  const output = join(dir, "nested-scalar-await.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "nested-scalar-await")).toBe(
    "start a\noutside\nready a\nleft: a\nstart b\nready b\nsuffix\nbdone\nstart c\nready c\nresult c\n",
  );
});

test.each([
  ["effect-to-snapshot", 'left() + await fetch("right")'],
  ["two-awaits", 'await fetch("left") + await fetch("right")'],
])(
  "unsupported evaluation across a nested await refuses without replacing output: %s",
  (name, input) => {
    const entry = put(
      "unsupported-nested-await-" + name + ".ts",
      `
function left(): string { console.log("left"); return "prefix"; }
async function fetch(label: string): Promise<string> { return label; }
async function main(): Promise<void> { console.log(${input}); }
main();
`,
    );
    const output = put("unsupported-nested-await-" + name + ".go", "unchanged\n");
    const result = cli("build", entry, "--emit=go", "-o", output);
    expect(result.status).not.toBe(0);
    expect(result.stderr).toMatch(/SC3002|SC1090/);
    expect(readFileSync(output, "utf8")).toBe("unchanged\n");
  },
);
