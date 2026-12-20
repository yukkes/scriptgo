import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 510 keeps cached map length, callback order and mutable results", () => {
  const input = join(root, "tests", "corpus", "510-array-map-filter-foreach.ts");
  const output = join(dir, "upstream-510.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).toContain(".PushBounded(");
  expect(go).toContain(".GetPresent(");
  expect(go).not.toContain(".ResizeValid(");
  expect(runGo(output, input, "upstream-510")).toBe(
    "5 2 10\nn1 n5\n2 2 4\n15\n5 true\nabc\n3 6\n2\n2\n2 1\n0 0\n4 99\n",
  );
});

test.each([
  [
    "cached-grow",
    `
const grow = [1, 2, 3];
const mapped = grow.map((x) => {
  grow.push(x * 10);
  return x * 2;
});
console.log("before", mapped.length, mapped[0], mapped[2]);
console.log("after", grow.length);
`,
    "before 3 2 6\nafter 6\n",
  ],
  [
    "shared-empty",
    `
const empty: number[] = [];
console.log("map", empty.map((n) => n * 4).length);
console.log("filter", empty.filter((n) => n === 7).length);
empty.forEach((n) => console.log("never", n));
`,
    "map 0\nfilter 0\n",
  ],
  [
    "filtered-push",
    `
const seeds = [1, 2, 3, 4];
const filtered = seeds.filter((n) => n % 2 === 0);
filtered.push(99);
console.log("filtered", filtered.length, filtered[filtered.length - 1]);
console.log("source", seeds.length);
const none = [2].filter((n) => n < 0);
none.push(5);
console.log("none", none.length, none[0]);
`,
    "filtered 3 99\nsource 4\nnone 1 5\n",
  ],
])("closed array visitor and capacity witnesses match Node: %s", (name, ts, stdout) => {
  const input = put(name + ".ts", ts);
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, name)).toBe(stdout);
});

test.each([
  [
    "aliased-grow",
    `
const grow = [1, 2, 3];
const alias = grow;
const mapped = grow.map((x) => {
  alias.push(x * 10);
  return x * 2;
});
console.log("before", mapped.length, mapped[0], mapped[2]);
console.log("after", grow.length);
`,
    "before 3 2 6\nafter 6\n",
  ],
  [
    "two-growth-sites",
    `
const grow = [1, 2, 3];
const first = grow.map((x) => {
  grow.push(x * 10);
  return x * 2;
});
const second = grow.map((x) => {
  grow.push(x * 11);
  return x * 2;
});
console.log("counts", first.length, second.length, grow.length);
`,
    "counts 3 6 12\n",
  ],
])(
  "a live array map keeps cached length even when callbacks append via aliases: %s",
  (name, ts, stdout) => {
    const input = put(name + ".ts", ts);
    const output = join(dir, name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(runGo(output, input, name)).toBe(stdout);
  },
);

test.each([
  [
    "mutated-empty",
    `
const empty: number[] = [];
empty.push(7);
const alias = empty;
alias[0] = 9;
console.log("count", empty.map((n) => n * 4).length);
empty.forEach((n) => console.log("member", n));
`,
  ],
])("unproved empty-array mutation preserves the previous output: %s", (name, ts) => {
  const input = put("unproved-" + name + ".ts", ts);
  const output = put("unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:dense cursor proof|validated length|bounded fresh scalar|array length assignment)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a checked append keeps a filtered array and its escaped alias shared", () => {
  const input = put(
    "escaped-push.ts",
    `
const seeds = [1, 2, 3, 4];
const filtered = seeds.filter((n) => n % 2 === 0);
const alias = filtered;
alias.push(99);
console.log("filtered", filtered.length);
`,
  );
  const output = join(dir, "escaped-push.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".PushChecked(");
  expect(runGo(output, input, "escaped-push")).toBe("filtered 3\n");
});
