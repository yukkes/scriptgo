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

test.each([
  [
    "101-arithmetic",
    "14\n20\n2.5\nInfinity\n-Infinity\nNaN\n1\n-1\n1.5\n1024\n1.4142135623730951\n0.25\n3\n",
  ],
  ["300-if-else", "big\nexactly ten\npositive\na or b\nboth\n"],
  ["301-while", "4950\n[0][1][2][3]\n"],
  ["2937-bitwise-hot-loop", ""],
])("unmodified upstream corpus input %s agrees with Node", (name, expected) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const output = runGo(source, entry, name);
  if (expected) expect(output).toBe(expected);
  else expect(output).toMatch(/^\d+\n$/);
});

test("unchanged upstream integer-bitwise arithmetic agrees with Node through both dense cursors", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const source = join(dir, "2973.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "2973").split("\n")).toHaveLength(192);
});

test.each([
  ["303-break-continue", 11],
  ["305-truthiness", 51],
])("unchanged upstream %s preserves exact control and scalar values", (name, lines) => {
  const entry = join(root, "tests", "corpus", name + ".ts");
  const source = join(dir, name + ".go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, name).split("\n")).toHaveLength(lines + 1);
});

test("a typed missing-return fence is rejected if loop mutation makes it reachable", () => {
  const input = join(root, "tests", "corpus", "303-break-continue.ts");
  const ir = join(dir, "303.ir.json");
  const result = cli("build", input, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const fn = mod.functions.find((f) => f.sourceName === "firstMultiple");
  const loop = fn?.body.find((s) => s.kind === "while");
  expect(loop?.cond).toMatchObject({ kind: "boolLit", value: true });
  if (loop?.cond.kind !== "boolLit") throw new Error("expected original literal loop");
  loop.cond.value = false;
  expect(() => emitGoModule(mod)).toThrow(/runtime fence SC9002/);
});

test("unchanged upstream closed arithmetic loops preserve rounding and signed zero", () => {
  const entry = join(root, "tests", "corpus", "5321-integer-closed-arithmetic-loops.ts");
  const source = join(dir, "5321.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "5321").split("\n")).toHaveLength(23);
});

test("dense cursor proof refuses the unchanged loop shape when the array becomes mutable", () => {
  const entry = join(root, "tests", "corpus", "2973-integer-bitwise-arithmetic.ts");
  const ir = join(dir, "2973.ir.json");
  const result = cli("build", entry, "--emit=ir", "-o", ir);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const mod = JSON.parse(readFileSync(ir, "utf8")) as IrModule;
  const valid = proveDenseArrayReads(mod);
  expect(valid.size).toBe(2);
  let changed = false;
  const replaceOne = (stmt: IrStmt): boolean => {
    const first = stmt.kind === "for" ? stmt.body[0] : undefined;
    const read = first?.kind === "varDecl" ? first.init : null;
    if (!changed && stmt.kind === "for" && read?.kind === "arrayGet" && valid.has(read)) {
      // Add an otherwise well-typed delete with the same array/cursor as
      // the original read. Future iterations can no longer assume density.
      stmt.body.push({
        kind: "arrayDelete",
        arr: { ...read.arr },
        index: { ...read.index },
        loc: stmt.loc,
      });
      changed = true;
    }
    return everyStmtChild(stmt, () => true, replaceOne);
  };
  for (const fn of mod.functions) fn.body.every(replaceOne);
  expect(changed).toBe(true);
  expect(proveDenseArrayReads(mod).size).toBe(1);
  expect(() => emitGoModule(mod)).toThrow(/an array read without a state-1 or dense cursor proof/);
});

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
  ],
  [
    "dynamic-array-join.ts",
    'function sep(): string { console.log("separator"); return "|"; } console.log([1, 2].join(sep()));',
  ],
  [
    "throwing-array-join.ts",
    `
function stop(): number { throw 7; }
try { console.log([1, stop(), 3].join("|")); } catch { console.log("caught"); }
`,
  ],
])("Array.join outside the proven nonthrowing lane does not replace output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed trim and its legacy aliases use ECMAScript whitespace over UTF-16", () => {
  const input = put(
    "trim-ecmascript.ts",
    `
function sample(s: string): void {
  console.log(s.trim().length, s.trimStart().length, s.trimEnd().length);
}
sample("\\ufeff \\r\\n😀\\u2028\\u2009");
sample("\\ufeff\\u0085\\u0085\\u3000");
sample("\\u200b\\u180e\\u2000");
sample("\\u2028\\ufeff\\u00a0");
console.log("\\ufeff\\uD800\\u2029".trim().charCodeAt(0));
console.log("\\u00a0 x\\u200A".trimLeft().length, "\\u00a0 x\\u200A".trimRight().length);
`,
  );
  const output = join(dir, "trim-ecmascript.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "trim-ecmascript")).toBe("2 4 6\n2 3 3\n2 3 2\n0 0 0\n55296\n2 3\n");
});

test("bounded typed padding preserves UTF-16, default fill and operand evaluation", () => {
  const input = put(
    "bounded-pad.ts",
    `
function source(): string { console.log("source"); return "wide"; }
function fill(): string { console.log("fill"); return "😍"; }
console.log(source().padStart(1, fill()));
console.log("v".padStart(6, "ab"), "v".padEnd(6, "ab"));
console.log("😀".padEnd(4, "!").length);
console.log("x".padStart(2, "😀").charCodeAt(0), "x".padEnd(2, "😀").charCodeAt(1));
console.log("x".padEnd(4.9, "-").length, "m".padStart(-2, "x"), "z".padStart(3));
let held = "a";
function change(): string { held = "after"; return "z"; }
console.log(held.padStart(3, change()));
console.log(held);
`,
  );
  const output = join(dir, "bounded-pad.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "bounded-pad")).toBe(
    "source\nfill\nwide\nababav vababa\n4\n55357 55357\n4 m   z\nzza\nafter\n",
  );
});

test.each([
  [
    "unproven-padding.ts",
    'function pad(width: number): string { return "x".padStart(width, "z"); } console.log(pad(3));',
    /bounded literal target/,
  ],
  ["oversized-padding.ts", 'console.log("x".padEnd(1e9, "z"));', /bounded literal target/],
  [
    "format-padding.ts",
    'console.log("".padStart(2, "%s"), "not literal");',
    /potential format string/,
  ],
])("padding outside the supported lane does not replace output: %s", (name, code, detail) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(result.stderr).toMatch(detail);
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

test("bounded primitive JSON.stringify preserves lone surrogates, controls and numbers", () => {
  const input = put(
    "scalar-json.ts",
    `
function show(value: string): void { console.log(JSON.stringify(value.slice(0, 1024))); }
show("");
show("\\u0000\\b\\t\\n\\f\\r\\u001f\\"\\\\<> &");
show("甲😀\\u2028\\u2029\\ud800Z\\udfff");
console.log(JSON.stringify("\\uD800"));
console.log(JSON.stringify(-0));
console.log(JSON.stringify(0/0));
console.log(JSON.stringify(1/0));
console.log(JSON.stringify(true));
console.log(JSON.stringify(null));
console.log(JSON.stringify(0 / 0), "still null");
`,
  );
  const output = join(dir, "scalar-json.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "scalar-json");
  expect(stdout.split("\n")).toHaveLength(11);
  expect(stdout).toContain("\\u0000\\b\\t\\n\\f\\r\\u001f");
  expect(stdout).toContain("<> &");
  expect(stdout).toContain("\\ud800Z\\udfff");
  expect(stdout).toContain('"\\ud800"\n');
  expect(stdout.endsWith("0\nnull\nnull\ntrue\nnull\nnull still null\n")).toBe(true);
});

test.each([
  [
    "unbounded-json-input.ts",
    'function show(s: string): string { return JSON.stringify(s); } console.log(show("hi"));',
    /outside bounded primitive/,
  ],
  ["non-scalar-json.ts", "console.log(JSON.stringify({ a: 1 }));", /outside bounded primitive/],
  [
    "format-json.ts",
    'console.log(JSON.stringify("%s"), "not literal");',
    /potential format string/,
  ],
])(
  "JSON.stringify outside the supported lane does not replace output: %s",
  (name, code, detail) => {
    const input = put(name, code);
    const output = put(name + ".go", "unchanged\n");
    const result = cli("build", input, "--emit=go", "-o", output);
    expect(result.status).not.toBe(0);
    expect(result.stderr).toMatch(/SC3002/);
    expect(result.stderr).toMatch(detail);
    expect(readFileSync(output, "utf8")).toBe("unchanged\n");
  },
);

test("unchanged upstream 2997 verifies integer and float32 Math semantics", () => {
  const input = join(root, "tests", "corpus", "2997-math-integer-float.ts");
  const output = join(dir, "2997-math-integer-float.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "2997-math-integer-float");
  expect(stdout.split("\n")).toHaveLength(11);
  expect(stdout.endsWith("31 6 1.5 cabf\n")).toBe(true);
});

test("typed Math round, sign, floor, ceil and abs preserve midpoint direction and signed zeros", () => {
  const input = put(
    "math-midpoints.ts",
    `
function show(x: number): void {
  console.log(Math.round(x), Math.floor(x), Math.ceil(x), Math.sign(x), Math.abs(x));
}
show(0.49999999999999994);
show(-0.5);
show(-0.5000000000000001);
show(-0);
show(Infinity);
show(0 / 0);
`,
  );
  const output = join(dir, "math-midpoints.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "math-midpoints")).toBe(
    "0 0 1 1 0.49999999999999994\n-0 -1 -0 -1 0.5\n-1 -1 -0 -1 0.5000000000000001\n-0 -0 -0 -0 0\nInfinity Infinity Infinity 1 Infinity\nNaN NaN NaN NaN NaN\n",
  );
});

test("a missing transcendental is not silently replaced by different rounding", () => {
  const input = put(
    "unsupported-log.ts",
    "function log(x: number): number { return Math.log(x); } console.log(log(2));",
  );
  const output = put("unsupported-log.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*math\.log/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("unchanged upstream 3020 keeps lastIndexOf positions and optional undefined", () => {
  const input = join(root, "tests", "corpus", "3020-string-last-index-position.ts");
  const output = join(dir, "3020-string-last-index-position.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const stdout = runGo(output, input, "3020-string-last-index-position");
  expect(stdout.split("\n")).toHaveLength(25);
  expect(stdout.endsWith("4 4\n2 4\n")).toBe(true);
});

test("UTF-16 repair preserves valid pairs and reverse search rejects odd byte offsets", () => {
  const input = put(
    "utf16-wellformed.ts",
    `
function sample(s: string): void {
  console.log(s.isWellFormed(), s.toWellFormed().isWellFormed(), s.length, s.toWellFormed().length);
}
sample("");
sample("abc");
sample("漢😀");
sample("\\uD800");
sample("\\uDC00");
sample("x\\uD800\\uD83D\\uDE00\\uDC00y");
const s = "\\uD800\\uD83D\\uDE00\\uDC00";
console.log(s.toWellFormed().charCodeAt(0), s.toWellFormed().charCodeAt(1), s.toWellFormed().charCodeAt(2), s.toWellFormed().charCodeAt(3));
console.log("a\\u0100\\u6100".lastIndexOf("a"), "\\u0100\\u6100".lastIndexOf("a"), "a\\u0100\\u6100".lastIndexOf("", 0/0));
console.log("😀x😀y".lastIndexOf("\\ud83d"), "😀x😀y".lastIndexOf("\\ude00", 2), "😀x😀y".lastIndexOf("\\ude00", Infinity));
`,
  );
  const output = join(dir, "utf16-wellformed.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "utf16-wellformed")).toBe(
    "true true 0 0\ntrue true 3 3\ntrue true 3 3\nfalse true 1 1\nfalse true 1 1\nfalse true 6 6\n65533 55357 56832 65533\n0 -1 3\n3 1 4\n",
  );
});

test("typed optional nullish fallback evaluates each operand at most once and retains falsy values", () => {
  const input = put(
    "optional-nullish-order.ts",
    `
let count = 0;
function pick(value: boolean): number | undefined { count += 1; return value ? 0 : undefined; }
function fallback(): number { count += 10; return 7; }
console.log(pick(true) ?? fallback(), count, pick(false) ?? fallback(), count);
function text(value: boolean): string | null { return value ? "" : null; }
console.log((text(true) ?? "fallback").length, (text(false) ?? "fallback").length);
`,
  );
  const output = join(dir, "optional-nullish-order.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "optional-nullish-order")).toBe("0 1 7 12\n0 8\n");
});

test("a mixed-result nullish union stays explicitly unsupported", () => {
  const input = put(
    "mixed-nullish.ts",
    `
function value(key: number): number | string | undefined { return key === 1 ? 1 : key === 2 ? "two" : undefined; }
function get(key: number): number | string { return value(key) ?? "fallback"; }
console.log(get(1) === 1);
`,
  );
  const output = put("mixed-nullish.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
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

test("typed numeric inspection preserves signed zero unlike string conversion", () => {
  const entry = put(
    "number-inspect-text.ts",
    `
function observe(x: number | boolean): void { console.log("inspect", x); }
observe(-0); observe(0); observe(0 / 0); observe(1 / 0); observe(-1 / 0);
observe(1e-7); observe(1e21); observe(true);
console.log("coerce", String(-0), String(0));
`,
  );
  const source = join(dir, "number-inspect-text.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(source, "utf8")).toContain("core.InspectNumberText");
  expect(runGo(source, entry, "number-inspect-text")).toBe(
    "inspect -0\ninspect 0\ninspect NaN\ninspect Infinity\ninspect -Infinity\ninspect 1e-7\ninspect 1e+21\ninspect true\ncoerce 0 0\n",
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
  [
    "unproved-push-after-call.ts",
    `
const a = [1];
function grow(): number { a.length = 4294967295; return 1; }
function fresh(): number[] { return [grow()]; }
const other = new Set(fresh());
a.push(2);
`,
    /SC3002:.*Array.push without a bounded fresh scalar receiver/,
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

test("bounded numeric spread preserves empty, signed zero, NaN and operand effects", () => {
  const input = put(
    "dense-minmax.ts",
    `
const empty: number[] = [];
const finite: number[] = [1, 7, -3, 0];
const signed: number[] = [-0, 0];
const negative: number[] = [NaN, -Infinity];
console.log("empty", Math.max(...empty), Math.min(...empty));
console.log("finite", Math.min(...finite), Math.max(...finite));
console.log("signed zero", 1 / Math.min(...signed), 1 / Math.max(...signed));
console.log("poison", Math.min(...negative), Math.max(...negative));
function fresh(): number[] { return [1e300, 3, -Infinity]; }
console.log(Math.min(...fresh()), Math.max(...fresh()));
function side(n: number): number { console.log("argument", n); return n; }
function effects(): number[] { return [side(NaN), side(-0), side(5)]; }
console.log("end", Math.max(...effects()));
`,
  );
  const output = join(dir, "dense-minmax.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "dense-minmax")).toBe(
    "empty -Infinity Infinity\nfinite -3 7\nsigned zero -Infinity Infinity\npoison NaN NaN\n-Infinity 1e+300\nargument NaN\nargument -0\nargument 5\nend NaN\n",
  );
});

test.each([
  ["sparse-minmax.ts", "const a: number[] = [1, 2]; a.length = 4; console.log(Math.min(...a));"],
  [
    "borrowed-minmax.ts",
    "function f(a: number[]): number { return Math.max(...a); } console.log(f([1]));",
  ],
  [
    "large-minmax.ts",
    `const a: number[] = [${Array.from({ length: 257 }, (_, i) => i).join(",")}]; console.log(Math.max(...a));`,
  ],
])("unproved numeric spread preserves output: %s", (name, code) => {
  const input = put(name, code);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*without a bounded dense numeric source/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed f16round trunc and sqrt preserve binary64 observations", () => {
  const input = put(
    "half-rounding.ts",
    `
const scalars = [
  0, -0, Infinity, -Infinity, NaN, 5e-324, -5e-324, -0.9, 7.9,
  2 ** -25, -(2 ** -25), 2 ** -24, -(2 ** -24), 2 ** -14 - 2 ** -25,
  1 + 2 ** -11, 1 + 2 ** -11 + 2 ** -52, 1 + 3 * 2 ** -11,
  65504, 65519.99999, 65520, -65520, -9, 9, 1e300,
];
for (const n of scalars) console.log("typed", Math.f16round(n), Math.trunc(n), Math.sqrt(n));
`,
  );
  const output = join(dir, "half-rounding.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.RoundFloat16");
  expect(generated).toContain("core.SquareRoot");
  expect(generated).toContain("core.Truncate");
  expect(runGo(output, input, "half-rounding")).toBe(
    "typed 0 0 0\ntyped -0 -0 -0\ntyped Infinity Infinity Infinity\ntyped -Infinity -Infinity NaN\ntyped NaN NaN NaN\ntyped 0 0 2.2227587494850775e-162\ntyped -0 -0 NaN\ntyped -0.89990234375 -0 NaN\ntyped 7.8984375 7 2.8106938645110393\ntyped 0 0 0.00017263349150062197\ntyped -0 -0 NaN\ntyped 5.960464477539063e-8 0 0.000244140625\ntyped -5.960464477539063e-8 -0 NaN\ntyped 0.00006103515625 0 0.007810592418479683\ntyped 1 1 1.0002441108299513\ntyped 1.0009765625 1 1.0002441108299516\ntyped 1.001953125 1 1.0007321538503697\ntyped 65504 65504 255.93749236874226\ntyped 65504 65519 255.96874807288486\ntyped Infinity 65520 255.9687480924185\ntyped -Infinity -65520 NaN\ntyped -9 -9 NaN\ntyped 9 9 3\ntyped Infinity 1e+300 1e+150\n",
  );
});

test("pure nested bitwise expressions preserve signed shifts, overflow and effectful fallback", () => {
  const input = put(
    "pure-bitwise-effects.ts",
    `
let n = 0;
function lhs(): number { n = 7; return n; }
function rhs(): number { n = 2; return n; }
let x = 1;
const possibilities = [0, -0, -1.2, 0xffff_ffff, 2 ** 63, -(2 ** 63), NaN, Infinity, 2 ** 64 + 4096];
for (const y of possibilities) {
  console.log((y ^ (y << 13)) >>> 0, (~(y | (y >>> 7))) >> x);
  console.log((y << (y >> 3)) | (y & ((0xffffffff << 2) >> x)));
  console.log(~((0xffffffff << 31) >> (x & 31)), ((0xffffffff << 31) >>> 31) >>> 0);
  x += 1;
}
console.log((lhs() ^ (n << 4)) >>> rhs(), n);
console.log((n ^ (lhs() << 4)) >>> rhs(), n);
`,
  );
  const output = join(dir, "pure-bitwise-effects.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.Uint32Bits");
  expect(generated).toContain("core.Uint32Literal(4294967295)");
  expect(generated).toContain("core.ShiftRightUnsigned");
  const actual = runGo(output, input, "pure-bitwise-effects");
  expect(actual.split("\n")).toHaveLength(30);
  expect(actual.endsWith("29 2\n28 2\n")).toBe(true);
});

test("bounded number character codes preserve UTF-16, wrapping, and evaluation order", () => {
  const entry = put(
    "character-codes.ts",
    `
console.log(String.fromCharCode().length);
console.log(String.fromCharCode(65, 66, 67));
console.log("pair", String.fromCharCode(0xd83d, 0xde00), String.fromCharCode(0xd83d, 0xde00).length);
console.log("point", String.fromCodePoint(69, 0x1f9ea, 0xd800).length);
console.log("literal-unit", String.fromCodePoint(0xd800).charCodeAt(0));
function code(n: number): string { return String.fromCharCode(n); }
for (const n of [0, -0, -1, -1.9, 65.9, 65536+66, NaN, Infinity, -Infinity, 549755813952, 9007199254740991])
  console.log("code", n, code(n).charCodeAt(0));
const mixed = String.fromCharCode(65, 0, 0xd800, 0xdc01);
console.log("layout", mixed.length, mixed.charCodeAt(1), mixed.charCodeAt(2), mixed.charCodeAt(3));
let count = 64;
function next(): number { count += 1; console.log("arg", count); return count; }
console.log("order", String.fromCharCode(next(), next(), next()), count);
`,
  );
  const output = join(dir, "character-codes.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("core.FromCharCodes");
  expect(generated).not.toContain("core.FromCodePoints");
  const actual = runGo(output, entry, "character-codes");
  expect(actual.split("\n")).toHaveLength(22);
  expect(actual.endsWith("arg 65\narg 66\narg 67\norder ABC 67\n")).toBe(true);
});

test.each([
  [
    "dynamic-character-pack.ts",
    "function print(codes: number[]): void { console.log(String.fromCharCode(...codes)); } print([65]);",
  ],
  [
    "dynamic-code-point.ts",
    "function print(n: number): void { console.log(String.fromCodePoint(n)); } print(65);",
  ],
  ["invalid-literal-code-point.ts", "console.log(String.fromCodePoint(0x110000));"],
])("unproved character codes preserve existing output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("scalar optional chains short-circuit and snapshot original UTF-16 receivers", () => {
  const entry = put(
    "scalar-optional-chain.ts",
    String.raw`
function inspect(s: string, i: number): void {
 const a = s.at(i);
 const c = s.codePointAt(i);
 console.log("at", i, a?.charCodeAt(0) ?? -1, c ?? -1);
}
for (const p of [-10, -5, -4, -3, -2, -1.9, -1, -0.6, -0, 0, 0.8, 1, 2, 3, 4, 5, NaN, Infinity, -Infinity])
  inspect("A😀\ud800Z", p);
inspect("", 0);
inspect("\udc00\ud800", 0);
inspect("\udc00\ud800", 1);
let receivers = 0;
let indexes = 0;
function receiver(which: number): string | null | undefined {
 receivers += 1;
 if (which === 0) return null;
 if (which === 1) return undefined;
 if (which === 2) return "";
 return "ABC";
}
function index(): number { indexes += 1; return 0; }
function run(which: number): number { return receiver(which)?.slice(1)?.charCodeAt(index()) ?? -1; }
for (const mode of [0, 1, 2, 3]) console.log("optional", run(mode), receivers, indexes);
let watched = "A";
function readWatched(flag: boolean): string | undefined { return flag ? watched : undefined; }
function overwrite(): number { watched = "Z"; return 0; }
console.log("snapshot", readWatched(true)?.charCodeAt(overwrite()) ?? -1, watched);
`,
  );
  const output = join(dir, "scalar-optional-chain.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("switch sgChain");
  const actual = runGo(output, entry, "scalar-optional-chain");
  expect(actual.split("\n")).toHaveLength(28);
  expect(
    actual.endsWith(
      "optional -1 1 0\noptional -1 2 0\noptional NaN 3 1\noptional 66 4 2\nsnapshot 65 Z\n",
    ),
  ).toBe(true);
});

test("mixed scalar optional-chain receivers still preserve existing output", () => {
  const entry = put(
    "mixed-optional-chain.ts",
    'function render(x: string | number | undefined): string { return x?.toString() ?? "-"; } console.log(render(12), render("x"), render(undefined));',
  );
  const output = put("mixed-optional-chain.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("bounded typed repetition preserves UTF-16 and zero-count receiver effects", () => {
  const entry = put(
    "bounded-text-repeat.ts",
    String.raw`
console.log("simple", "ab".repeat(3), "ab".repeat(0), "".repeat(7), "z".repeat(3.9));
console.log("special", "ab".repeat(NaN).length, "x".repeat(-0).length);
console.log("pair", "😀".repeat(3), "😀".repeat(3).length, "\uD800".repeat(2).charCodeAt(1));
let hits = 0;
function next(s: string): string { hits += 1; return s; }
function zero(s: string): string { return next(s).repeat(0); }
function once(s: string): string { return next(s).repeat(1); }
function cut(s: string): string { return next(s).slice(0, 2).repeat(2); }
console.log("zero", zero("ignored"), hits);
console.log("once", once("kept"), hits);
console.log("slices", cut("🍋abc"), cut("x"), hits);
function round(n: number): string { return ("" + n).repeat(2); }
console.log("numbers", round(10), round(-0), round(NaN), round(Infinity));
try {
  console.log("caught-lane", cut("abcd"));
} catch {
  console.log("unexpected catch");
}
`,
  );
  const output = join(dir, "bounded-text-repeat.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain(".Repeat(");
  const actual = runGo(output, entry, "bounded-text-repeat");
  expect(actual.split("\n")).toHaveLength(9);
  expect(actual).toContain("zero  1\nonce kept 2\n");
});

test.each([
  [
    "dynamic-repeat-count.ts",
    'function rep(n: number): string { return "ab".repeat(n); } console.log(rep(2));',
  ],
  [
    "repeat-unbounded-source.ts",
    'function rep(s: string): string { return s.repeat(2); } console.log(rep("ab"));',
  ],
  ["repeat-infinite-count.ts", 'console.log("ab".repeat(Infinity));'],
])("unproved bounded repetition preserves output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*String.repeat without a bounded count/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("unchanged upstream 1427 matches Node with a proven dense character-code spread", () => {
  const entry = join(root, "tests", "corpus", "1427-fromcharcode-lastindexof.ts");
  const output = join(dir, "1427.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.FromDenseCharCodes");
  expect(runGo(output, entry, "1427").split("\n")).toHaveLength(14);
});

test("closed numeric arrays share the same proof across Math and character-code spreads", () => {
  const input = put(
    "shared-number-spread.ts",
    `
const plain = [65, 66];
console.log("shared", Math.max(...plain), String.fromCharCode(...plain), Math.min(...plain));
let evaluations = 0;
function checked(n: number): number { evaluations += 1; return n; }
function fresh(n: number): number[] { return [n, n + 1]; }
console.log("fresh", String.fromCharCode(...fresh(checked(67))), evaluations);
const empty: number[] = [];
console.log("empty", String.fromCharCode(...empty).length, Math.max(...empty));
`,
  );
  const output = join(dir, "shared-number-spread.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, "shared-number-spread")).toBe(
    "shared 66 AB 65\nfresh CD 1\nempty 0 -Infinity\n",
  );
});

test.each([
  ["mutated-codes-spread.ts", "const a = [65]; a[0] = 66; console.log(String.fromCharCode(...a));"],
  [
    "aliased-codes-spread.ts",
    "const a = [65]; const alias = a; alias[0] = 66; console.log(String.fromCharCode(...a));",
  ],
])("unproved dense character-code spreads preserve existing output: %s", (name, text) => {
  const input = put(name, text);
  const output = put(name + ".go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("shared integer ranges prove valid code points without constant arguments", () => {
  const input = put(
    "proven-code-points.ts",
    `
function text(n: number): string {
 return String.fromCodePoint(65 + (n & 31), 0x1f600 + (n & 15), 0x100000 + (n & 65535), 0xd800 + (n & 15));
}
for (const n of [0, 1, 15, 31, 65535, -1, NaN, Infinity]) {
 const s = text(n);
 console.log("units", s.length, s.codePointAt(0) ?? -1, s.codePointAt(1) ?? -1,
   s.codePointAt(3) ?? -1, s.charCodeAt(5));
}
let seen = 0;
function tap(n: number): number { seen = seen * 10 + n; return n; }
const value = String.fromCodePoint(65 + (tap(3) & 7), 0x1F600 + (tap(2) & 7));
console.log("ordered", value, seen);
try {
 console.log("known", String.fromCodePoint(0x10ff00 + (tap(1) & 255)).codePointAt(0) ?? -1);
} catch {
 console.log("unexpected range error");
}
`,
  );
  const output = join(dir, "proven-code-points.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("core.FromValidCodePoints");
  const actual = runGo(output, input, "proven-code-points");
  expect(actual.split("\n")).toHaveLength(11);
  expect(actual.endsWith("ordered D😂 32\nknown 1113857\n")).toBe(true);
});

test("a mask with a potentially invalid code point preserves existing output", () => {
  const input = put(
    "possible-code-point-error.ts",
    "function f(n: number): string { return String.fromCodePoint(n & 0x7fffffff); } console.log(f(65));",
  );
  const output = put("possible-code-point-error.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*proven valid code points/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
