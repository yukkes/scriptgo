import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 104 keeps conditional spreads, record cursors and scalar union slots", () => {
  const input = join(root, "tests", "corpus", "104-ternary-empty-arrays.ts");
  const output = join(dir, "upstream-104.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("JoinBoundedTextArray");
  expect(generated).toContain(".GetPresent(");
  expect(runGo(output, input, "upstream-104")).toBe(
    "2 x,tail\n1 tail\nfallback\n0\n1 3\n0\n2 0\n1\n2\n1\n2 1\ntrue false\n",
  );
});

test("a closed dense local seed executes its initializer before conditional spreading", () => {
  const input = put(
    "seed-order.ts",
    `
type Ref = number | string;
function mark(): number { console.log("seed initialized"); return 7; }
function build(s: string | undefined): Ref[] {
  const seed: Ref[] = [mark()];
  return [...(s ? [s] : []), ...seed];
}
console.log("checks", build("yes")[0] === "yes", build(undefined)[0] === 7);
`,
  );
  const output = join(dir, "seed-order.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "seed-order")).toBe(
    "seed initialized\nseed initialized\nchecks true true\n",
  );
});

test("an aliased local seed copies the updated value, not its initializer", () => {
  const ts = `
function build(): number[] {
  const seed: number[] = [1];
  const alias = seed;
  alias[0] = 5;
  return [...seed];
}
console.log(build().length);
`;
  const original = put("aliased-seed.ts", ts);
  const visible = put(
    "aliased-seed-value.ts",
    ts.replace(
      "console.log(build().length);",
      "const out = build();\nconsole.log(out.length, out[0]);",
    ),
  );
  for (const [stem, input, stdout] of [
    ["aliased-seed", original, "1\n"],
    ["aliased-seed-value", visible, "1 5\n"],
  ] as const) {
    const output = join(dir, stem + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(readFileSync(output, "utf8")).toContain(".AppendOrdinarySpread(");
    expect(runGo(output, input, stem)).toBe(stdout);
  }
});

test.each([
  [
    "unguarded-retag",
    `
type Ref = number | string;
function build(s: string | undefined): Ref[] {
  const asserted: Ref = s as string;
  return [asserted];
}
console.log("unsafe", build(undefined).length);
`,
  ],
])("unproved array/union lowering leaves the previous output intact: %s", (name, ts) => {
  const input = put("unsupported-" + name + ".ts", ts);
  const output = put("unsupported-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002|SC1090/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
