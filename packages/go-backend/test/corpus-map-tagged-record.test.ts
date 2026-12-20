import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test("typed tagged record Map iteration keeps discriminants and payload references", () => {
  const input = put(
    "map-tagged-record.ts",
    `
type Ok = { kind: "ok"; value: number };
type Err = { kind: "err"; message: string };
const results = new Map<string, Ok | Err>();
results.set("first", { kind: "ok", value: 42 });
results.set("second", { kind: "err", message: "boom" });
console.log(results.has("first"), results.size);
results.forEach((v, k) => {
  if (v.kind === "ok") {
    v.value += 1;
    console.log("result:", k, v.value);
  } else {
    console.log("result:", k, v.message);
  }
});
results.forEach((v,k) => {
  if (v.kind === "ok") console.log("reread", k, v.value);
});
`,
  );
  const output = join(dir, "map-tagged-record.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "map-tagged-record")).toBe(
    "true 2\nresult: first 43\nresult: second boom\nreread first 43\n",
  );
});

test.each([
  [
    "tag-write",
    `
type Ok = { kind: "ok"; value: number };
type Err = { kind: "err"; message: string };
const results = new Map<string, Ok | Err>();
results.set("first", { kind: "ok", value: 42 });
results.set("second", { kind: "err", message: "boom" });
results.forEach((v) => {
  if (v.kind === "ok") v.kind = "err" as "ok";
});
`,
  ],
  [
    "unchecked",
    `
type Ok = { kind: "ok"; value: number };
type Err = { kind: "err"; message: string };
const results = new Map<string, Ok | Err>();
results.set("first", { kind: "ok", value: 42 });
results.set("second", { kind: "err", message: "boom" });
results.forEach((v) => {
  console.log((v as Ok).value);
});
`,
  ],
])("unproved map-tagged-record leaves the previous output untouched: %s", (name, ts) => {
  const input = put("map-tagged-record-unproved-" + name + ".ts", ts);
  const output = put("map-tagged-record-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(
    name === "unchecked"
      ? /SC3002.*closure of a throwing function/
      : /SC3002.*(?:Map outside|stable discriminator guard|exception that can escape)/,
  );
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("an unguarded occurrence of the same tagged record projection is refused", () => {
  const input = put(
    "guard-adversarial.ts",
    `
type Ok = { kind: "ok"; value: number };
type Err = { kind: "err"; message: string };
const results = new Map<string, Ok | Err>();
results.set("first", { kind: "ok", value: 42 });
results.set("second", { kind: "err", message: "boom" });
console.log(results.has("first"), results.size);
results.forEach((v, k) => {
  if (v.kind === "ok") {
    v.value += 1;
    console.log("result:", k, v.value);
  } else {
    console.log("result:", k, v.message);
  }
});
results.forEach((v,k) => {
  if (v.kind === "ok") console.log("reread", k, v.value);
});
`,
  );
  const ir = join(dir, "guard-adversarial.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  expect(() => emitGoModule(mod)).not.toThrow();
  const id = mod.unions!.find((u) => u.discriminant?.field === "kind")!.id;
  const body = mod.functions.find(
    (f) =>
      f.params.some((p) => p.type.kind === "union" && p.type.unionId === id) &&
      f.body[0]?.kind === "if" &&
      f.body[0].then.length === 2,
  )!;
  const guard = body.body[0]!;
  if (guard.kind !== "if" || !guard.then[1])
    throw new Error("fixture lost guarded record observation");
  const bad = {
    ...mod,
    functions: mod.functions.map((f) =>
      f === body ? { ...f, body: [guard.then[1]!, ...f.body] } : f,
    ),
  };
  expect(() => emitGoModule(bad)).toThrow(/without a stable discriminator guard/);
});
