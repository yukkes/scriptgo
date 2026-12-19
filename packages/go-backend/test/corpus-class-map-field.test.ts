import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "registry",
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
console.log("registry", registry.label, registry.items.size, registry.sum());
`,
    "registry menu 1 11\n",
  ],
  [
    "replace",
    `
class Counter {
  counts: Map<number, number>;
  constructor() {
    this.counts = new Map<number, number>();
  }
}
const counter = new Counter();
const first = counter.counts;
first.set(-0, 18);
counter.counts = new Map<number, number>();
counter.counts.set(NaN, 41);
console.log("previous", first.get(0) ?? -1, first.size);
console.log("current", counter.counts.get(NaN) ?? -1, counter.counts.size);
`,
    "previous 18 1\ncurrent 41 1\n",
  ],
])("plain class Map fields retain identity through methods and assignment: %s", (name, ts, stdout) => {
  const input = put("class-map-" + name + ".ts", ts);
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, name)).toBe(stdout);
});

test.each([
  [
    "borrowed",
    `
class Counter {
  counts: Map<number, number>;
  constructor(arg: Map<number, number>) {
    this.counts = arg;
  }
}
const base = new Map<number, number>();
base.set(2, 5);
console.log(new Counter(base).counts.size);
`,
  ],
  [
    "late",
    `
type Point = { x: number };
class Registry {
  items: Map<string, Point>;
  constructor() {
    console.log("before init");
    this.items = new Map();
  }
}
console.log(new Registry().items.size);
`,
  ],
])("unproved Map class initialization preserves previous output: %s", (name, ts) => {
  const input = put("class-map-unproved-" + name + ".ts", ts);
  const output = put("class-map-unproved-" + name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*Map class field not initialized before other constructor work/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
