import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 512 joins bounded fresh fused map and filter results", () => {
  const input = join(root, "tests", "corpus", "512-array-join-chains.ts");
  const output = join(dir, "upstream-512.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(output, "utf8");
  expect(go).toContain("JoinBoundedNumberArray(");
  expect(go).toContain("JoinBoundedTextArray(");
  expect(runGo(output, input, "upstream-512")).toBe(
    "1,2,3\n1.5|0|0.1|1e+21|1e-7\nNaN Infinity -Infinity\na--c\ntrue&false&true\nsolo 42\n<>\nxy\np :: q\n4,16,36\n18\n10+20=30 2\n",
  );
});

test("numeric array join uses Number-to-String for signed zero and non-finite values", () => {
  const input = put(
    "number-edges.ts",
    `
const nums = [-0, 1.5, 0, 1e21, 1e-7];
console.log(nums.map(n => n * 1).join("|"));
const edge = [0, 1, -1];
console.log(edge.map(n => n / 0).join("·"));
`,
  );
  const output = join(dir, "number-edges.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "number-edges")).toBe("0|1.5|0|1e+21|1e-7\nNaN·Infinity·-Infinity\n");
});

test("a bounded join produces a real primitive format string", () => {
  const input = put("join-percent.ts", 'console.log(["%d"].join(""), 91);');
  const output = join(dir, "join-percent.go");
  expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
  expect(runGo(output, input, "join-percent")).toBe("91\n");
});

test("a checked join sees mutation through an escaped typed array alias", () => {
  const input = put(
    "join-alias.ts",
    `
const seeds = [1, 2];
const mapped = seeds.map(n => n * n);
const alias = mapped;
alias[1] = 99;
console.log(alias.join(","));
`,
  );
  const output = join(dir, "join-alias.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinNumberArrayChecked");
  expect(runGo(output, input, "join-alias")).toBe("1,99\n");
});

test("bounded join keeps the real exception and its catch after logging", () => {
  const input = put(
    "caught-join.ts",
    `
const source = [1, 2, 3];
try {
  console.log(source.map(n => n * 2).join("|"));
  throw "real throw";
} catch (e) {
  if (typeof e === "string") console.log(e);
}
`,
  );
  const output = join(dir, "caught-join.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "caught-join")).toBe("2|4|6\nreal throw\n");
});
