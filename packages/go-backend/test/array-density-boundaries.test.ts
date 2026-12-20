import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveDenseArrayReads } from "../../compiler/src/backend/go/dense-array-reads.js";
import { denseFlatMapFlow } from "../../compiler/src/backend/go/dense-flatmap-flow.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  ["503-array-functions", 10, "GetPresent"],
  ["515-array-flatmap", 13, "SetBuilderEnd"],
] as const)(
  "unchanged %s matches Node with proved array ownership and density",
  (stem, lines, method) => {
    const input = join(root, "tests/corpus", stem + ".ts");
    const output = join(dir, stem + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(readFileSync(output, "utf8")).toContain(method);
    expect(runGo(output, input, stem).trimEnd().split("\n")).toHaveLength(lines);
  },
);

test("a sparse direct caller preserves undefined instead of assuming density", () => {
  const input = put(
    "sparse-parameter.ts",
    `
function shout(words: string[]): void {
  for (const word of words) console.log(word + "!");
}
shout(["present"]);
const source = ["one"];
source.length = 2;
shout(source);
`,
  );
  const output = join(dir, "sparse-parameter.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "sparse-parameter")).toBe("present!\none!\nundefined!\n");
});

test("an additional nonliteral caller invalidates the direct-parameter density proof", () => {
  const input = join(root, "tests/corpus", "503-array-functions.ts");
  const output = join(dir, "parameter-original.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(output, "utf8")) as IrModule;
  const fn = mod.functions.find((f) => f.name === "shout");
  const initializer = mod.functions.find((f) => f.name.startsWith("%init."));
  const value = mod.globals?.find((g) => g.id.endsWith(".shouted"));
  if (!fn || !initializer || !value)
    throw new Error("fixture lost the direct borrowed array boundary");
  const close = fn.body.find((s) => s.kind === "block");
  const loop = close?.kind === "block" ? close.body.find((s) => s.kind === "for") : undefined;
  const read = loop?.kind === "for" ? loop.body[0] : undefined;
  if (read?.kind !== "varDecl" || read.init?.kind !== "arrayGet")
    throw new Error("fixture lost the ordinary array iterator");
  expect(proveDenseArrayReads(mod).has(read.init)).toBe(true);
  initializer.body.push({
    kind: "exprStmt",
    loc: fn.loc,
    expr: {
      kind: "call",
      callee: fn.name,
      type: fn.returnType,
      loc: fn.loc,
      args: [{ kind: "varRef", localId: value.id, type: value.type, loc: fn.loc }],
    },
  });
  expect(proveDenseArrayReads(mod).has(read.init)).toBe(false);
});

test("a flatMap builder shortcut refuses an unexpected early return", () => {
  const input = join(root, "tests/corpus", "515-array-flatmap.ts");
  const output = join(dir, "flatmap-original.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(output, "utf8")) as IrModule;
  const before = denseFlatMapFlow(mod);
  const target = mod.functions.find(
    (f) =>
      before.returns.has(f.name) &&
      f.returnType.kind === "array" &&
      f.returnType.elem.kind === "record",
  );
  const loop = target?.body[2];
  const branch = loop?.kind === "for" ? loop.body[0] : undefined;
  if (!target || branch?.kind !== "if" || target.returnType.kind !== "array")
    throw new Error("fixture lost the proved record-returning flatMap shape");
  branch.then.unshift({
    kind: "return",
    value: {
      kind: "arrayLit",
      elems: [],
      type: target.returnType,
      loc: target.loc,
    },
    loc: target.loc,
  });
  const after = denseFlatMapFlow(mod);
  expect(after.returns.has(target.name)).toBe(false);
});
