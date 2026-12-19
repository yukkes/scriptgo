import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("unchanged upstream 526 keeps native Set fields and object identity", () => {
  const input = join(root, "tests", "corpus", "526-set-basics.ts");
  const output = join(dir, "upstream-526.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "upstream-526")).toBe(
    "0 false\n3\n3 true false\ntrue false 2\ntrue 3\ntrue\ntrue true 5\n0 false\n0\ntrue 1\ntrue true 2\n2\ntrue true false 4\ntrue false true 2\n3 true\nfalse\n2 true 3\n",
  );
});

test("replacing a Set record field does not overwrite its original alias", () => {
  const input = put(
    "native-set-field.ts",
    `
type Registry = { seen: Set<number>; mode: number };
const old = new Set<number>();
const state: Registry = { seen: old, mode: 1 };
state.seen.add(-0);
const alias = state.seen;
state.seen = new Set<number>();
state.seen.add(NaN);
console.log("old", old.has(0), alias === old, old.size, state.mode);
console.log("new", state.seen === old, state.seen.has(NaN), state.seen.size);
`,
  );
  const output = join(dir, "native-set-field.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "native-set-field")).toBe("old true true 1 1\nnew false true 1\n");
});

test.each([
  [
    "field-missing",
    `
type Registry = { seen: Set<number>; mode: number };
const state = { mode: 1 } as Registry;
console.log(state.seen.size);
`,
  ],
  [
    "field-object",
    `
type Registry = { seen: Set<{ id: number }>; mode: number };
const state: Registry = { seen: new Set(), mode: 1 };
state.seen.add({ id: 3 });
console.log(state.seen.size);
`,
  ],
])("unsupported Set fields leave existing output unchanged: %s", (name, ts) => {
  const input = put("unproved-" + name + ".ts", ts);
  const output = put("unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    /SC3002.*(?:dynCheck|non-scalar record|missing required native Set field)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a native Set field cannot be missing from a typed record initializer", () => {
  const input = put(
    "set-field-initializer.ts",
    `
type Holder = { seen: Set<number>; count: number };
const holder: Holder = { seen: new Set(), count: 1 };
console.log(holder.count, holder.seen.size);
`,
  );
  const path = join(dir, "set-field-initializer.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", path);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(path, "utf8")) as IrModule;
  const init = mod.functions
    .flatMap((f) => f.body)
    .find(
      (s) =>
        s.kind === "assign" &&
        s.value.kind === "recordLit" &&
        s.value.fields.some((field) => field.name === "seen"),
    );
  expect(init?.kind).toBe("assign");
  if (init?.kind !== "assign" || init.value.kind !== "recordLit")
    throw new Error("Set initializer not found");
  expect(() => emitGoModule(mod)).not.toThrow();
  init.value.fields = init.value.fields.filter((f) => f.name !== "seen");
  expect(() => emitGoModule(mod)).toThrow(/missing required native Set field/);
});
