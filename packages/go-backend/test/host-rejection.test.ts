import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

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
