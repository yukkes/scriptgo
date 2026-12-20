import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { proveDenseForEach } from "../../compiler/src/backend/go/array-foreach-proof.js";
import { proveDenseArrayReads } from "../../compiler/src/backend/go/dense-array-reads.js";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { everyStmtChild } from "../../compiler/src/ir/traverse.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("plain classes preserve direct methods, constructor effects and instance identity", () => {
  const entry = put(
    "plain-class.ts",
    `
class Counter {
  value: number;
  constructor(n: number) { this.value = n; }
  add(n: number): number {
    this.value = this.value + n;
    return this.value;
  }
}
function arg(n: number): number { console.log(n); return n; }
const first = new Counter(arg(1));
const alias = first;
const other = new Counter(arg(10));
console.log(alias.add(2));
console.log(first.value);
console.log(other.add(2));
if (first === alias) console.log(100);
if (first !== other) console.log(200);
if (first instanceof Counter) console.log(300);
class Empty {}
const empty1 = new Empty();
const empty2 = new Empty();
if (empty1 !== empty2) console.log(400);
`,
  );
  const source = join(dir, "plain-class.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "plain-class")).toBe("1\n10\n3\n3\n12\n100\n200\n300\n400\n");
});

test("class inheritance is refused rather than laid out as an unrelated object", () => {
  const entry = put(
    "class-inheritance.ts",
    `
class Base { value = 1; }
class Derived extends Base {}
const x = new Derived();
console.log(x.value);
`,
  );
  const source = put("class-inheritance.go", "keep\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("keep\n");
});

test("numeric Map and Set operations normalize NaN and the signed zeros", () => {
  const entry = put(
    "numeric-map-set.ts",
    `
const m = new Map<number, number>();
m.set(NaN, 7);
m.set(-0, 9);
m.set(0, 10);
const ref = m;
console.log(ref.size);
const n = ref.get(NaN);
if (n !== undefined) console.log(n + 0);
if (ref.has(-0)) console.log(100);
if (m.delete(0)) console.log(200);
if (!ref.has(-0)) console.log(300);
if (ref.get(0) === undefined) console.log(350);
const s = new Set<number>();
s.add(NaN);
s.add(-0);
s.add(0);
console.log(s.size);
if (s.has(0 / 0)) console.log(400);
if (s.delete(0)) console.log(500);
s.clear();
console.log(s.size);
function probe(n: number): number { console.log(n); return n; }
const seeded = new Map<number, number>([[probe(1), probe(2)], [probe(1), probe(3)]]);
const value = seeded.get(1);
if (value !== undefined) console.log(value + 0);
seeded.clear();
console.log(seeded.size);
`,
  );
  const source = join(dir, "numeric-map-set.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "numeric-map-set")).toBe(
    "2\n7\n100\n200\n300\n350\n2\n400\n500\n0\n1\n2\n1\n3\n3\n0\n",
  );
});

test("Map/Set live cursors preserve forward order across deletion, reinsertion and clear", () => {
  const entry = put(
    "numeric-map-iter.ts",
    `
const m = new Map<number, number>([[1, 10], [2, 20], [3, 30]]);
for (const key of m.keys()) {
  console.log(key);
  if (key === 1) { m.delete(2); m.set(4, 40); m.set(2, 22); }
}
for (const value of m.values()) {
  console.log(value);
  if (value === 30) break;
}
const s = new Set<number>();
s.add(-0); s.add(2);
for (const key of s.values()) {
  console.log(key);
  if (key === 0) { s.clear(); s.add(3); }
}
`,
  );
  const source = join(dir, "numeric-map-iter.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "numeric-map-iter")).toBe("1\n3\n4\n2\n10\n30\n0\n3\n");
});

test("typed UTF-16 Map, Set and arrays preserve keys, aliases and live order", () => {
  const entry = put(
    "text-collections.ts",
    `
function check(): void {
  const map = new Map<string, string>([["é", "a"], ["\\uD800", "high"]]);
  const alias = map;
  alias.set("\\uDC00", "low");
  alias.set("\\uD800", "updated");
  const hit = map.get("\\uD800");
  if (hit !== undefined) console.log("hit", hit);
  console.log("missing", map.get("absent") === undefined);
  for (const k of map.keys()) {
    if (k === "é") { map.delete("\\uDC00"); map.set("\\uDC00", "tail"); }
    console.log("key", k === "\\uD800", k === "\\uDC00");
  }
  function seed(label: string, value: string): string { console.log("seed", label); return value; }
  const set = new Set<string>([seed("first", "a"), seed("duplicate", "a"), seed("last", "\\uD800")]);
  set.add("\\uDC00");
  for (const k of set) console.log("set", k === "\\uD800", k === "\\uDC00");
  const words = ["A", "😀", "Z"];
  for (const word of words) console.log("word", word);
}
check();
`,
  );
  const source = join(dir, "text-collections.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "text-collections")).toBe(
    "hit updated\nmissing true\nkey false false\nkey true false\nkey false true\nseed first\nseed duplicate\nseed last\nset false false\nset true false\nset false true\nword A\nword 😀\nword Z\n",
  );
});

test("finally runs across loop jumps and may replace either break or continue", () => {
  const entry = put(
    "finally-loop.ts",
    `
let i = 0;
let sum = 0;
while (i < 6) {
  i = i + 1;
  try {
    try {
      if (i === 1) continue;
      if (i === 2) break;
      if (i === 4) continue;
    } finally {
      sum = sum + 10;
    }
  } finally {
    sum = sum + 1;
    if (i === 2) continue;
    if (i === 4) break;
  }
  sum = sum + 100;
}
console.log(i);
console.log(sum);
let j = 0;
while (j < 3) {
  j = j + 1;
  switch (j) {
    case 1:
      try { break; } finally { console.log(21); }
    case 2:
      try { continue; } finally { console.log(22); }
  }
  console.log(j);
}
`,
  );
  const source = join(dir, "finally-loop.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "finally-loop")).toBe("4\n144\n21\n1\n22\n3\n");
});

test("source labels target the correct loop, switch and block across finally", () => {
  const entry = put(
    "labels.ts",
    `
let total = 0;
outer: for (let i = 0; i < 3; i++) {
  inner: for (let j = 0; j < 3; j++) {
    try { if (j === 1) continue outer; }
    finally { total = total + 1; }
    total = total + 100;
  }
}
console.log(total);
blockName: {
  try { break blockName; } finally { total = total + 2; }
  total = total + 999;
}
console.log(total);
while (total < 315) {
  innerBlock: { total = total + 3; break; }
  total = total + 99;
}
console.log(total);
let n = 0;
stop: switch (1) {
  case 1:
    try { break stop; } finally { n = n + 1; }
    n = n + 99;
  default: n = n + 5;
}
console.log(n);
`,
  );
  const source = join(dir, "labels.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "labels")).toBe("306\n308\n311\n1\n");
});

test("validated array cursors support repeated reads, fresh results, and unaliased nested rows", () => {
  const entry = put(
    "dense-nested.ts",
    `
const nums: number[] = [1, 2, 3];
let sum = 0;
for (const n of nums) sum += n;
for (const n of nums) sum += n * 10;
console.log(sum);
const grid: number[][] = [[1, 2], [3, 4, 5], [6], []];
for (const row of grid) {
  let subtotal = 0;
  for (const cell of row) {
    if (cell === 4) break;
    subtotal += cell;
  }
  console.log(subtotal, row.length);
}
function fresh(): number[] {
  console.log("fresh");
  return [9, 10];
}
for (const n of fresh()) console.log(n);
`,
  );
  const source = join(dir, "dense-nested.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "dense-nested")).toBe("66\n3 2\n3 3\n6 1\n0 0\nfresh\n9\n10\n");
  const ir = join(dir, "dense-nested.ir.json");
  const emitIr = cli("build", entry, "--emit=ir", "-o", ir);
  expect([emitIr.error, emitIr.status, emitIr.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const valid = proveDenseArrayReads(mod);
  expect(valid.size).toBe(5);
  let introducedHole = false;
  function alterRow(s: IrStmt): boolean {
    const row = s.kind === "for" ? s.body[0] : undefined;
    if (
      !introducedHole &&
      s.kind === "for" &&
      row?.kind === "varDecl" &&
      row.init?.kind === "arrayGet" &&
      row.init.type.kind === "array"
    ) {
      s.body.splice(1, 0, {
        kind: "arraySetLength",
        arr: { kind: "varRef", localId: row.localId, type: row.init.type, loc: row.loc },
        length: { kind: "numLit", value: 10, type: { kind: "f64" }, loc: row.loc },
        loc: row.loc,
      });
      introducedHole = true;
    }
    return everyStmtChild(s, () => true, alterRow);
  }
  for (const fn of mod.functions) fn.body.every(alterRow);
  expect(introducedHole).toBe(true);
  expect(proveDenseArrayReads(mod).size).toBe(4);
  expect(() => emitGoModule(mod)).toThrow(/an array read without a state-1 or dense cursor proof/);
});

test("mutating a row during an earlier traversal never proves a later row dense", () => {
  const entry = put(
    "mutated-grid.ts",
    `
const grid: number[][] = [[1]];
for (const row of grid) row.length = 2;
for (const row of grid) for (const value of row) console.log(value);
`,
  );
  const ir = join(dir, "mutated-grid.ir.json");
  const result = cli("build", entry, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  expect([...proveDenseArrayReads(mod)].map((read) => read.type.kind)).toEqual(["array", "array"]);
});

test("upstream bitwise operators and record compound statements have exact output", () => {
  const entry = join(root, "tests", "corpus", "140-bitwise-operators.ts");
  const source = join(dir, "bitwise-record-140.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "bitwise-record-140").split("\n").length).toBe(3049);
});

test("record compound statements snapshot before the RHS and do not store if it throws", () => {
  const entry = put(
    "record-compound-order.ts",
    `
type Flags = { bits: number };
function change(target: Flags): number {
  target.bits = 2;
  return 6;
}
function stop(target: Flags): number {
  target.bits = 3;
  throw 1;
}
const f: Flags = { bits: 15 };
f.bits &= change(f);
console.log(f.bits);
try { f.bits <<= stop(f); } catch { console.log("caught", f.bits); }
console.log(f.bits);
`,
  );
  const source = join(dir, "record-compound-order.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "record-compound-order")).toBe("6\ncaught 3\n3\n");
});

test("dense arrays of plain records preserve UTF-16 fields, aliases and identity", () => {
  const input = put(
    "reference-element-arrays.ts",
    `
type Book = { id: number; label: string; read: boolean };
const a: Book = { id: 1, label: "😀", read: false };
const b: Book = { id: 2, label: "二", read: false };
const rows: Book[][] = [[a, b], [b], []];
for (const row of rows) for (const book of row) {
  if (book === a) book.read = true;
  if (book === b) book.label = book.label + "!";
  console.log(book.id, book.label, book.read);
}
console.log(a.id, a.label, a.read);
console.log(b.label);
`,
  );
  const source = join(dir, "reference-element-arrays.go");
  const result = cli("build", input, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, input, "reference-element-arrays")).toBe(
    "1 😀 true\n2 二! false\n2 二!! false\n1 😀 true\n二!!\n",
  );
});

test("optional fields cannot enter the plain record storage layout", () => {
  const input = put(
    "optional-record-field.ts",
    `
interface Item { id: number; label?: string }
function show(item: Item): void { console.log(item.id); }
const items: Item[] = [{ id: 1 }, { id: 2, label: "two" }];
for (const item of items) show(item);
`,
  );
  const source = put("optional-record-field.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("upstream array indexOf and includes distinguish NaN and reference identity", () => {
  const entry = join(root, "tests", "corpus", "511-array-indexof-includes.ts");
  const output = join(dir, "511-array-indexof-includes.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "511-array-indexof-includes")).toBe(
    "-1 true\n2 false\n0 0 true\n0 -1 true false\n0 0 false\n1 false\n0 -1 true\n-1 false\nbeta at 1\n",
  );
});

test("sparse typed array search preserves the first canonical match and receiver order", () => {
  const entry = put(
    "array-search-order.ts",
    `
const a: number[] = [1];
a[5] = 5;
a[3] = 5;
const b: number[] = [5];
let current = a;
function change(): number { current = b; return 5; }
console.log(current.indexOf(change()));
console.log(current.indexOf(5), a.includes(0), a.includes(5));
`,
  );
  const output = join(dir, "array-search-order.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "array-search-order")).toBe("3\n0 false true\n");
});

test("dynamic array presence preserves holes, invalid numeric keys and operand order", () => {
  const entry = put(
    "array-presence.ts",
    `
const a: (number | undefined)[] = [1, , undefined, 9];
function probe(a: (number | undefined)[], index: number): void {
  console.log(index in a);
}
probe(a, -0);
probe(a, 1);
probe(a, 2);
probe(a, 3);
probe(a, 3.5);
probe(a, -1);
probe(a, 0 / 0);
probe(a, 1 / 0);
probe(a, 4294967295);
const first: (number | undefined)[] = [1, , ,];
const second: (number | undefined)[] = [1, , undefined];
let selected = first;
function left(): number { console.log(1); selected = second; return 2; }
function right(): (number | undefined)[] { console.log(2); return selected; }
console.log(left() in right());
`,
  );
  const output = join(dir, "array-presence.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "array-presence")).toBe(
    "true\nfalse\ntrue\ntrue\nfalse\nfalse\nfalse\nfalse\nfalse\n1\n2\ntrue\n",
  );
});

test("typed array search respects start positions, reverse search, holes and present undefined", () => {
  const entry = put(
    "array-search-start.ts",
    `
const a: number[] = [1, 2, 1, 3];
function search(a: number[], i: number): void {
  console.log(a.indexOf(1, i), a.includes(1, i), a.lastIndexOf(1, i));
}
search(a, 2.9);
search(a, -2.9);
search(a, 0 / 0);
search(a, 1 / 0);
search(a, -1 / 0);
search(a, -0);
console.log(a.lastIndexOf(1));
const b: (number | undefined)[] = [1, , undefined, NaN, -0];
console.log(b.indexOf(undefined, 0), b.lastIndexOf(undefined), b.includes(undefined, 1), b.includes(undefined, 3));
console.log(b.indexOf(NaN, 0), b.includes(NaN, 2), b.includes(0, 4));
const holes: (number | undefined)[] = [1, , 3];
console.log(holes.indexOf(undefined, 0), holes.lastIndexOf(undefined), holes.includes(undefined, 1));
const words = ["猫", "dog", "猫"];
console.log(words.lastIndexOf("猫", -1), words.includes("犬", 0));
`,
  );
  const output = join(dir, "array-search-start.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "array-search-start")).toBe(
    "2 true 2\n2 true 2\n0 true 0\n-1 false 2\n0 true -1\n0 true 0\n2\n2 2 true false\n-1 true true\n-1 -1 true\n2 false\n",
  );

  const ir = join(dir, "array-search-start.ir.json");
  const lowered = cli("build", entry, "--emit=ir", "-o", ir);
  expect([lowered.error, lowered.status, lowered.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const loop = mod.functions
    .find((f) => f.name.startsWith("%arr.indexOf."))
    ?.body.find((stmt) => stmt.kind === "while");
  const state = loop?.body[0];
  if (
    loop === undefined ||
    state?.kind !== "varDecl" ||
    state.init?.kind !== "arrayState" ||
    state.init.index.kind !== "varRef"
  )
    throw new Error("expected upstream indexOf shape");
  loop.body.splice(1, 0, {
    kind: "assign",
    localId: state.init.index.localId,
    value: { kind: "numLit", value: 999, type: { kind: "f64" }, loc: state.loc },
    loc: state.loc,
  });
  expect(() => emitGoModule(mod)).toThrow(/an array read without a state-1 or dense cursor proof/);
});

test("bounded fresh Array.join preserves holes, undefined, UTF-16 and element effects", () => {
  const input = put(
    "literal-join.ts",
    `
let x = 1;
function bump(): number { x = 2; console.log("bump", x); return x; }
console.log([x,,bump(),undefined,x].join("|"));
console.log([1,,3].join());
console.log([1.5, -0, 0.1, 1e21, 1e-7].join("|"));
console.log([0 / 0, 1 / 0, -1 / 0].join(" "));
console.log([true, false].join());
console.log(["", "x", ""].join("-"));
console.log(["p", "q"].join(undefined));
console.log(["😀", "\\uD800"].join("💡").length);
`,
  );
  const output = join(dir, "literal-join.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const source = readFileSync(output, "utf8");
  expect(source).toContain("core.JoinText");
  expect(source).not.toContain("core.NewArray");
  expect(runGo(output, input, "literal-join")).toBe(
    "bump 2\n1||2||2\n1,,3\n1.5|0|0.1|1e+21|1e-7\nNaN Infinity -Infinity\ntrue,false\n-x-\np,q\n5\n",
  );
});

test.each([
  [
    "live-array-join.ts",
    'function joinLive(a: number[]): string { return a.join(","); } console.log(joinLive([1, 2]));',
    "1,2\n",
  ],
  [
    "dynamic-array-join.ts",
    'function sep(): string { console.log("separator"); return "|"; } console.log([1, 2].join(sep()));',
    "separator\n1|2\n",
  ],
])("checked Array.join keeps live values and evaluated separators: %s", (name, code, expected) => {
  const input = put(name, code);
  const output = join(dir, name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinNumberArrayChecked");
  expect(runGo(output, input, name.slice(0, -3))).toBe(expected);
});

test("Array.join with an unsupported nested throwing initializer preserves the output", () => {
  const input = put(
    "throwing-array-join.ts",
    `
function stop(): number { throw 7; }
try { console.log([1, stop(), 3].join("|")); } catch { console.log("caught"); }
`,
  );
  const output = put("throwing-array-join.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("unchanged upstream 1521 includes dense paired indexed reads without weakening bounds", () => {
  const input = join(root, "tests", "corpus", "1521-string-trim-pad-static.ts");
  const output = join(dir, "1521-string-trim-pad-static.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "1521-string-trim-pad-static");
  expect(stdout.split("\n")).toHaveLength(18);
  expect(stdout.endsWith("Input         0003\nCache write   0030\n")).toBe(true);
});

test.each([
  [
    "short-companion-array.ts",
    `
const counters = [1, 2];
const names = ["first"];
for (let i = 0; i < counters.length; i++) console.log(names[i].padEnd(6));
`,
  ],
  [
    "mutated-indexed-array.ts",
    `
const names = ["first", "second"];
for (let i = 0; i < names.length; i++) {
  names[0] = "changed";
  console.log(names[i].padEnd(8));
}
`,
  ],
  [
    "mutated-cursor-array.ts",
    `
const names = ["first", "second"];
for (let i = 0; i < names.length; i++) {
  i = i + 2;
  console.log(names[i].padEnd(8));
}
`,
  ],
])("unproved dense paired indexed reads do not replace output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("known dense indexed reads keep unrelated caught effects and local literal lifetimes", () => {
  const input = put(
    "local-indexed-effect.ts",
    `
function rows(): void {
  const numbers = [1.5, 2.5];
  const names = ["x", "y"];
  for (let i = 0; i < numbers.length; i++)
    console.log(names[i].padEnd(2, "-") + String(numbers[i]));
}
try { rows(); throw 7; } catch { console.log("caught"); }
`,
  );
  const output = join(dir, "local-indexed-effect.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "local-indexed-effect")).toBe("x-1.5\ny-2.5\ncaught\n");
});

test("unchanged upstream numeric Map keys preserve SameValueZero and scalar inspection", () => {
  const entry = join(root, "tests", "corpus", "521-map-number-keys.ts");
  const source = join(dir, "typed-map-numkeys.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "typed-map-numkeys")).toContain(
    "stored zero key prints as: 0 true\n",
  );
});

test("unchanged upstream Set seeding snapshots dense arrays and preserves order", () => {
  const entry = join(root, "tests", "corpus", "528-set-seeded.ts");
  const source = join(dir, "set-seed-from-array.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(source, "utf8")).toMatch(/NumberSetFromDense/);
  expect(runGo(source, entry, "set-seed-from-array").split("\n")).toHaveLength(12);
});

test("bounded push saves correct length across several statement uses", () => {
  const entry = put(
    "bounded-array-push.ts",
    `
const values = [1];
values.push(2);
values.push(3);
console.log("len", values.length);
`,
  );
  const source = join(dir, "bounded-array-push.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "bounded-array-push")).toBe("len 3\n");
});

test.each([
  [
    "hole-seed.ts",
    "const a = [1, 2]; const alias = a; alias.length = 3; console.log(new Set(a).size);",
    /SC3002:.*outside a proven dense scalar seed/,
  ],
])("unproved array alias or reentry preserves output: %s", (name, code, diagnostic) => {
  const entry = put(name, code);
  const source = put(name + ".go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(diagnostic);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("closed dense forEach keeps the source order, index and scalar callback effects", () => {
  const input = put(
    "dense-foreach.ts",
    `
const values = [1, 2, 3];
let sum = 0;
values.forEach((value, index) => { sum += value + index; });
console.log(sum);
["one", "two"].forEach((value, index) => console.log("direct", index, value));
`,
  );
  const output = join(dir, "dense-foreach.go");
  const built = cli("build", input, "--emit=go", "-o", output);
  expect([built.error, built.status, built.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "dense-foreach")).toBe("9\ndirect 0 one\ndirect 1 two\n");
});

test.each([
  [
    "aliased-foreach.ts",
    "const values = [1, 2]; const alias = values; alias.length = 3; values.forEach((x) => console.log(x));",
  ],
  [
    "reassigned-foreach.ts",
    "let values = [1, 2]; values.forEach((x) => console.log(x)); values = [3, 4];",
  ],
  [
    "argument-foreach.ts",
    "function f(a: number[]): void { a.forEach((x) => console.log(x)); } f([1, 2]);",
  ],
])("unproved dense forEach does not replace output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*array read without a state-1 or dense cursor proof/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("a forEach read loses its proof when the immediate presence guard is removed", () => {
  const input = put(
    "dense-foreach-control.ts",
    "const values = [1, 2]; values.forEach((x) => console.log(x));",
  );
  const ir = join(dir, "dense-foreach-control.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  expect(emitGoModule(mod)).toContain(".GetPresent(");
  const rebound = structuredClone(mod);
  const entry = rebound.functions.find((f) => f.name.startsWith("%init."));
  const use = entry?.body.find(
    (s) =>
      s.kind === "exprStmt" && s.expr.kind === "call" && s.expr.callee.startsWith("%arr.forEach."),
  );
  const binding =
    use?.kind === "exprStmt" && use.expr.kind === "call" ? use.expr.args[0] : undefined;
  if (entry === undefined || binding?.kind !== "varRef")
    throw new Error("expected pinned seed use");
  entry.body.push({
    kind: "exprStmt",
    expr: {
      kind: "assignExpr",
      localId: binding.localId,
      value: { kind: "arrayLit", elems: [], type: binding.type, loc: binding.loc },
      type: binding.type,
      loc: binding.loc,
    },
    loc: binding.loc,
  });
  expect(proveDenseForEach(mod).size).toBe(1);
  expect(proveDenseForEach(rebound).size).toBe(0);
  const helper = mod.functions.find((f) => f.name.startsWith("%arr.forEach."));
  const loop = helper?.body[1];
  const check = loop?.kind === "for" ? loop.body[0] : undefined;
  if (check?.kind !== "if" || check.cond.kind !== "arrayHas")
    throw new Error("expected pinned forEach presence guard");
  check.cond = { kind: "boolLit", value: true, type: { kind: "bool" }, loc: check.loc };
  expect(() => emitGoModule(mod)).toThrow(/array read without a state-1 or dense cursor proof/);
});

test("typed scalar reverse mutates aliases and mirrors holes rather than inserting undefined", () => {
  const input = put(
    "native-array-reverse.ts",
    `
const a: (number | undefined)[] = [10, , undefined, , 50, 60];
const alias = a;
function recv(): (number | undefined)[] { console.log("recv", a.length); return a; }
const first = recv().reverse();
console.log("lengths", first.length, a.length, alias.length);
console.log("first flags", 0 in a, 1 in a, 2 in a, 3 in a, 4 in a, 5 in a);
console.log("present", first.indexOf(60), alias.indexOf(50), alias.indexOf(undefined), alias.indexOf(10));
alias.reverse();
console.log("second flags", 0 in a, 1 in a, 2 in a, 3 in a, 4 in a, 5 in a);
console.log("present", first.indexOf(60), alias.indexOf(50), alias.indexOf(undefined), alias.indexOf(10));
const x: string[] = [];
const r = x.reverse();
console.log("empty", x.length, r.length);
`,
  );
  const output = join(dir, "native-array-reverse.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".Reverse()");
  expect(runGo(output, input, "native-array-reverse")).toBe(
    "recv 6\nlengths 6 6 6\nfirst flags true true false true false true\npresent 0 1 3 5\nsecond flags true false true false true true\npresent 5 4 2 0\nempty 0 0\n",
  );
});

test("reverse of an unsupported record array leaves the existing output alone", () => {
  const input = put(
    "record-array-reverse.ts",
    "const values = [{ item: 1 }, { item: 2 }]; values.reverse(); console.log(values.length);",
  );
  const output = put("record-array-reverse.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*Array.reverse outside the native scalar array lane/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("bounded fresh conditional spreads keep truthy branch, append order and array lengths", () => {
  const input = put(
    "fresh-conditional-spread.ts",
    `
function mark(label: string): string { console.log(label); return label; }
function stringBits(s: string | undefined): string[] {
  return [mark("first"), ...(s ? [mark(s)] : []), mark("last")];
}
function numberBits(v: number | undefined): number[] {
  return [...(v ? [] : [1,2]), 3];
}
function nested(flag: boolean): number[] {
  return [0, ...(flag ? [1, ...[2,3]] : [4]), 5];
}
console.log("strings", stringBits("é").length, stringBits("").length, stringBits(undefined).length);
console.log("counts", numberBits(-0).length, numberBits(0/0).length, numberBits(1).length,
  nested(true).length, nested(false).length);
`,
  );
  const go = join(dir, "fresh-conditional-spread.go");
  const result = cli("build", input, "--emit=go", "-o", go);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(go, "utf8")).toContain(".Set(sgArray.Length(),");
  expect(runGo(go, input, "fresh-conditional-spread")).toBe(
    "first\n\u00e9\nlast\nfirst\nlast\nfirst\nlast\nstrings 3 2 2\ncounts 3 3 1 5 3\n",
  );
});

test("live arrays use ordinary spread without claiming the fresh dense path", () => {
  const original = put(
    "ordinary-live-spread.ts",
    "function copy(arr: number[]): number[] { return [...arr]; } console.log(copy([1]).length);",
  );
  const visible = put(
    "ordinary-live-sparse-spread.ts",
    `
function copy(arr: number[]): number[] { return [...arr]; }
const arr: number[] = [1];
arr[3] = 2;
const copied = copy(arr);
arr[0] = 9;
console.log(copied.length, 1 in arr, 1 in copied, copied.join('|'));
`,
  );
  for (const [stem, input, stdout] of [
    ["ordinary-live-spread", original, "1\n"],
    ["ordinary-live-sparse-spread", visible, "4 false true 1|||2\n"],
  ] as const) {
    const go = join(dir, stem + ".go");
    const result = cli("build", input, "--emit=go", "-o", go);
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    const generated = readFileSync(go, "utf8");
    expect(generated).toContain(".AppendOrdinarySpread(");
    expect(generated).not.toContain(".AppendDenseSpread(");
    expect(runGo(go, input, stem)).toBe(stdout);
  }
});

test("native scalar union truthiness preserves numeric, text, boolean and nullish inputs", () => {
  const input = put(
    "scalar-union-truthiness.ts",
    `
let input: string | number | boolean | null | undefined;
function pick(v: string | number | boolean | null | undefined): boolean {
  if (v) return true;
  return false;
}
console.log("text", pick(""), pick("0"));
console.log("number", pick(-0), pick(0), pick(0/0), pick(1/0), pick(-1));
console.log("bool", pick(false), pick(true));
console.log("nullish", pick(null), pick(input));
`,
  );
  const go = join(dir, "scalar-union-truthiness.go");
  const result = cli("build", input, "--emit=go", "-o", go);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(go, input, "scalar-union-truthiness")).toBe(
    "text false true\nnumber false false false true true\nbool false true\nnullish false false\n",
  );
});

test("closed arrays returned from bounded string producers can join without dynamic coercion", () => {
  const input = put(
    "bounded-closed-join.ts",
    `
function build(value: string | undefined): string[] {
  return [...(value ? [value] : []), "last"];
}
const text = build("😀");
const miss = build(undefined);
console.log("joined", text.length, text.join("|"));
console.log("empty", miss.length, miss.join("|"));
console.log("direct", build("x").join());
`,
  );
  const output = join(dir, "bounded-closed-join.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinBoundedTextArray");
  expect(runGo(output, input, "bounded-closed-join")).toBe(
    "joined 2 \ud83d\ude00|last\nempty 1 last\ndirect x,last\n",
  );
});

test("a checked push propagates the real RangeError after an intervening call changes its length", () => {
  const entry = put(
    "unproved-push-after-call.ts",
    `// @exit: 1
const a = [1];
function grow(): number { a.length = 4294967295; return 1; }
function fresh(): number[] { return [grow()]; }
const other = new Set(fresh());
console.log(other.size);
a.push(2);
`,
  );
  const output = join(dir, "unproved-push-after-call.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "unproved-push-after-call", 1)).toBe("1\n");
});

test.each([
  [
    "condition",
    `
function make(s: string): string[] { return [...((s = "changed") ? [s] : [])]; }
console.log(make("a").join(","));
`,
  ],
  [
    "mutation",
    `
function make(s: string): string[] { return [s]; }
const made=make("x");
made[0]="changed";
console.log(made.join(","));
`,
  ],
])("a text join with invalidated static bounds uses the checked path: %s", (name, ts) => {
  const input = put("invalid-bounded-join-" + name + ".ts", ts);
  const output = join(dir, "invalid-bounded-join-" + name + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JoinTextArrayChecked");
  expect(runGo(output, input, "invalid-bounded-join-" + name)).toBe("changed\n");
});
