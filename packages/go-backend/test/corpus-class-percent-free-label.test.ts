import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("a proven class label keeps the unformatted multi-argument console behavior", () => {
  const input = put(
    "class-percent-free-label.ts",
    `
type Point = { x: number };
class Registry {
  items: Map<string, Point>;
  label: string;
  constructor(label: string) {
    this.items = new Map<string, Point>();
    this.label = label;
  }
  add(key: string, value: Point): void { this.items.set(key, value); }
  sum(): number {
    let out = 0;
    this.items.forEach(p => { out += p.x; });
    return out;
  }
}
const registry = new Registry("menu");
const point = { x: 8 };
registry.add("main", point);
point.x = 11;
console.log(registry.label, registry.items.size, registry.sum());
`,
  );
  const output = join(dir, "class-percent-free-label.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "class-percent-free-label")).toBe("menu 1 11\n");
});

test.each([
  [
    "label-format",
    `
type Point = { x: number };
class Registry {
  items: Map<string, Point>;
  label: string;
  constructor(label: string) {
    this.items = new Map<string, Point>();
    this.label = label;
  }
  add(key: string, value: Point): void { this.items.set(key, value); }
  sum(): number {
    let out = 0;
    this.items.forEach(p => { out += p.x; });
    return out;
  }
}
const registry = new Registry("menu %d");
const point = { x: 8 };
registry.add("main", point);
point.x = 11;
console.log(registry.label, registry.items.size, registry.sum());
`,
  ],
  [
    "label-write",
    `
type Point = { x: number };
class Registry {
  items: Map<string, Point>;
  label: string;
  constructor(label: string) {
    this.items = new Map<string, Point>();
    this.label = label;
  }
  add(key: string, value: Point): void { this.items.set(key, value); }
  sum(): number {
    let out = 0;
    this.items.forEach(p => { out += p.x; });
    return out;
  }
}
const registry = new Registry("menu");
const point = { x: 8 };
registry.add("main", point);
point.x = 11;
registry.label = "%d"; console.log(registry.label, registry.items.size, registry.sum());
`,
  ],
])(
  "a real class label format uses the primitive formatter rather than the percent-free path: %s",
  (name, ts) => {
    const input = put("class-format-" + name + ".ts", ts);
    const output = join(dir, "class-format-" + name + ".go");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    expect(readFileSync(output, "utf8")).toContain("core.ConsoleFormat(");
    expect(runGo(output, input, "class-format-" + name)).toBe(
      name === "label-format" ? "menu 1 11\n" : "1 11\n",
    );
  },
);

test("the complete unchanged upstream 523 fixture matches the Node contract", () => {
  const input = join(root, "tests", "corpus", "523-map-ref-values.ts");
  const output = join(dir, "upstream-523.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "upstream-523")).toBe(
    "9 9\naliased: 100\nmain 2 10\n2,4,6,8\nstored grew too: 4\npresent: here\ntrue true\ntrue false\ntrue 2\nresult: first 42\nresult: second boom\n36 is ada\n30 30 1\n",
  );
});

test("calling the hidden constructor on an existing receiver invalidates its format proof", () => {
  const input = put(
    "guard-adversarial.ts",
    `
type Point = { x: number };
class Registry {
  items: Map<string, Point>;
  label: string;
  constructor(label: string) {
    this.items = new Map<string, Point>();
    this.label = label;
  }
  add(key: string, value: Point): void { this.items.set(key, value); }
  sum(): number {
    let out = 0;
    this.items.forEach(p => { out += p.x; });
    return out;
  }
}
const registry = new Registry("menu");
const point = { x: 8 };
registry.add("main", point);
point.x = 11;
console.log(registry.label, registry.items.size, registry.sum());
`,
  );
  const ir = join(dir, "guard-adversarial.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  expect(() => emitGoModule(mod)).not.toThrow();
  const label = mod.globals!.find((g) => g.name === "registry")!;
  const init = mod.functions.find((f) => f.name.startsWith("%init."))!;
  const i = init.body.findIndex((s) => s.kind === "assign" && s.localId === label.id);
  const assign = init.body[i]!;
  if (assign.kind !== "assign" || assign.value.kind !== "new")
    throw new Error("fixture lost registry allocation");
  const loc = assign.loc;
  const call: IrStmt = {
    kind: "exprStmt",
    loc,
    expr: {
      kind: "call",
      callee: "%Registry.constructor",
      type: { kind: "void" },
      loc,
      args: [
        { kind: "varRef", localId: label.id, type: label.type, loc },
        { kind: "strLit", value: "%d", type: { kind: "string" }, loc },
      ],
    },
  };
  const bad = {
    ...mod,
    functions: mod.functions.map((f) =>
      f === init ? { ...f, body: [...f.body.slice(0, i + 1), call, ...f.body.slice(i + 1)] } : f,
    ),
  };
  expect(emitGoModule(bad)).toContain("core.ConsoleFormat(");
});
