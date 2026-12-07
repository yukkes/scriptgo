function double(n: number): number {
  return n * 2;
}
function add(a: number, b: number): number {
  return a + b;
}
function upper(m: string): string {
  return m.toUpperCase();
}

const nums = [1, 2, 3, 4];
console.log(nums.map(double), nums.reduce(add, 0));
console.log(["a", "", "b", ""].filter(Boolean), [10, 20].map(String));
console.log("hello world".replace(/[aeiou]/g, upper));

function sum(...xs: number[]): number {
  return xs.reduce(add, 0);
}
console.log(sum(...nums), sum(10, ...nums, 20), Math.max(...nums), Math.min(...nums));

const bag: number[] = [0];
bag.push(...nums);
console.log("bag", ...bag);

function tag(strings: TemplateStringsArray, ...vals: (string | number)[]): string {
  let out = "";
  for (let i = 0; i < strings.length; i++) {
    out += strings[i];
    if (i < vals.length) out += `<${vals[i]}>`;
  }
  return out;
}
console.log(tag`x=${10} and y=${"ok"}!`);

const dyn: any = { a: 1, b: 2 };
console.log("a" in dyn, "c" in dyn, delete dyn.a, "a" in dyn, dyn);

// Spread arguments over fixed parameters (tuples and arrays), then a rest parameter.
{
	function msg(code: number, text?: string, ...rest: string[]): string {
		return code + ":" + (text ?? "-") + ":" + rest.join("|");
	}
	const full: [number, string, ...string[]] = [1, "a", "x", "y"];
	const short: [number] = [2];
	const nums = [3, 4];
	function add(a: number, b: number) { return a + b; }
	console.log("spread-fixed", msg(...full), msg(...short), add(...(nums as [number, number])), msg(0, ...["t", "u"] as [string, string]));
}

// Overloaded constructors: the arguments are converted for the implementation.
{
	class Ver {
		major: number; tags: readonly string[];
		constructor(text: string);
		constructor(major: number, tag?: string | readonly string[]);
		constructor(major: number | string, tag: string | readonly string[] = "") {
			this.major = typeof major === "string" ? parseInt(major) : major;
			this.tags = typeof tag === "string" ? (tag ? tag.split(".") : []) : tag;
		}
	}
	const t = "b.c";
	console.log("ctor-overload", new Ver("7").major, new Ver(1, ["a"]).tags.join(","), new Ver(2, t).tags.length);
}

// Ambient global declarations name the environment's globals.
{
	const timers = { setTimeout, clearTimeout };
	const id = timers.setTimeout(() => console.log("ambient-timer fired"), 1);
	console.log("ambient-timer", typeof timers.clearTimeout, id !== undefined);
}

// Overloaded generic functions: the call's overload instantiates the
// implementation, and the caller's array stays the same object.
function app<T extends {}>(to: T[], value: T | undefined): T[];
function app<T extends {}>(to: T[] | undefined, value: T): T[];
function app<T extends {}>(to: T[] | undefined, value: T | undefined): T[] | undefined {
	if (value === undefined) return to;
	if (to === undefined) return [value];
	to.push(value);
	return to;
}
function anyOf<T>(array: readonly T[] | undefined): boolean;
function anyOf<T>(array: readonly T[] | undefined, pred: (value: T) => boolean): boolean;
function anyOf<T>(array: readonly T[] | undefined, pred?: (value: T) => boolean): boolean {
	return !!array && (pred ? array.some(pred) : array.length > 0);
}
{
	const lists: number[][] = [[1]];
	const same = app(lists, [2, 3]);
	console.log("overload-generic", same === lists, lists.length, anyOf(lists, l => l.length > 1), anyOf([] as string[]));
}

// A named function expression calls itself by its name.
{
	type Tree = { v: number; kids: Tree[] };
	const tree: Tree = { v: 1, kids: [{ v: 2, kids: [] }, { v: 3, kids: [{ v: 4, kids: [] }] }] };
	const visitAll = (t: Tree, f: (t: Tree) => number): number => f(t);
	console.log("named-fn-expr", visitAll(tree, function sum(t: Tree): number {
		return t.kids.reduce((acc, k) => acc + sum(k), t.v);
	}));
}

// An overload returning a narrower type than its implementation.
function tokenName(t: 1 | 2): string;
function tokenName(t: number): string | undefined;
function tokenName(t: number): string | undefined {
	return t === 1 ? "one" : t === 2 ? "two" : undefined;
}
console.log("overload-ret", tokenName(1).toUpperCase(), tokenName(5) ?? "none");

// arguments.length: an explicit undefined argument counts.
function reduceL<T>(array: readonly T[], f: (memo: T, value: T) => T, initial?: T): T | undefined {
	let pos = 0;
	let result: T;
	if (arguments.length <= 2) {
		result = array[pos++];
	}
	else {
		result = initial!;
	}
	while (pos < array.length) result = f(result, array[pos++]);
	return result;
}
console.log("arguments-length", reduceL([1, 2, 3], (a, b) => a + b), reduceL([1, 2], (a, b) => a * 10 + b, 5),
	String(reduceL<any>([1], (a, b) => [a, b].join("+"), undefined)));

// A generic function's defaulted callback parameter, given and omitted.
function sameValue<T>(a: T, b: T) { return a === b; }
function includes<T>(array: readonly T[], value: T, eq: (a: T, b: T) => boolean = sameValue): boolean {
	for (const v of array) if (eq(v, value)) return true;
	return false;
}
function filterTo<T, U extends T>(array: readonly T[], f: (x: T) => x is U): U[];
function filterTo<T>(array: readonly T[], f: (x: T) => boolean): T[];
function filterTo<T>(array: readonly T[], f: (x: T) => boolean): T[] {
	return array.filter(f);
}
{
	const words = ["a", "bb", "ccc"];
	const mixed: (string | number)[] = [1, "x", 2];
	const strs: string[] = filterTo(mixed, (x): x is string => typeof x === "string");
	console.log("generic-default", includes(words, "bb"), includes(words, "BB", (a, b) => a.toLowerCase() === b.toLowerCase()), strs.join(","));
}

// A generic function held as a dynamic value.
function ident<T>(x: T): T { return x; }
{
	const rules: any = { first: ident, second: (x: number) => x * 2 };
	console.log("generic-value", rules.first(41), rules.second(2), typeof rules.first);
}

// `this` narrowed by an assertion function to a type the class does not declare.
function assertIs<T>(_value: unknown): asserts _value is T {}
type Mapper = { kind: 0; source: string } | { kind: 1; sources: string[] };
class DebugMapper {
	declare kind: number;
	describe(): string {
		assertIs<Mapper>(this);
		switch (this.kind) {
			case 0: return "simple " + this.source;
			case 1: return "array " + this.sources.join("+");
		}
	}
}
{
	const plain = new DebugMapper();
	(plain as any).kind = 0;
	(plain as any).source = "s";
	console.log("narrowed-this", plain.describe());
}

// A function with a defaulted callback parameter passed as a value.
function visitEach(nodes: number[], fn: (n: number) => void = n => console.log("default", n)): void {
	for (const n of nodes) fn(n);
}
function walk(each: (nodes: number[], fn?: (n: number) => void) => void) {
	each([1], undefined);
	each([2], n => console.log("given", n));
}
walk(visitEach);

// Parameters named _ and __, and an unused defaulted parameter.
function pick(_: number, __: number, ___: number, keep: string, _unused = keep.length): string { return keep; }
console.log("underscores", pick(1, 2, 3, "k"), [10, 20].map((_, i) => i).join(","));

// A combinator's result (an erased generic function) as an array callback;
// a destructured parameter with a default.
function anyOfPreds<T extends unknown[], U>(...fs: ((...args: T) => U)[]): (...args: T) => U {
	return (...args) => {
		let last!: U;
		for (const f of fs) {
			last = f(...args);
			if (last) return last;
		}
		return last;
	};
}
const isEven = (n: number) => n % 2 === 0;
const isBig = (n: number) => n > 10;
const defaultsBox = { lo: 1, hi: 9 };
function clampTo(n: number, { lo, hi }: { lo: number; hi: number } = defaultsBox) { return Math.min(hi, Math.max(lo, n)); }
console.log("combinator", [3, 5, 12, 7].find(anyOfPreds(isEven, isBig)), [1, 3].some(anyOfPreds(isEven, isBig)), clampTo(20), clampTo(20, { lo: 0, hi: 30 }));

// A generic function whose callback returns T | undefined (erased in Go).
function changed<K, V>(names: readonly K[], fresh: readonly V[], old: (name: K) => V | undefined, same: (a: V, b: V) => boolean): boolean {
	for (let i = 0; i < names.length; i++) {
		const prev = old(names[i]);
		if (prev === undefined || !same(prev, fresh[i])) return true;
	}
	return false;
}
{
	const cache = new Map<string, { v: number }>([["a", { v: 1 }]]);
	console.log("generic-erased-cb", changed(["a"], [{ v: 1 }], n => cache.get(n), (x, y) => x.v === y.v), changed(["b"], [{ v: 1 }], n => cache.get(n), (x, y) => x.v === y.v));
}

// Type arguments Go cannot infer: none given, or only in an omitted argument.
function makeQueue<T>(items?: readonly T[]): { push(x: T): void; size(): number } {
	const q: T[] = items ? [...items] : [];
	return { push: x => { q.push(x); }, size: () => q.length };
}
function pollAll<T extends { name: string }>(queue: (T | undefined)[], onEach?: (item: T, i: number) => void): number {
	let n = 0;
	queue.forEach((it, i) => { if (it) { n++; onEach?.(it, i); } });
	return n;
}
{
	const q = makeQueue<string>();
	q.push("a");
	console.log("explicit-targs", q.size(), pollAll([{ name: "x" }, undefined]), pollAll([{ name: "y" }], (it, i) => console.log("each", it.name, i)));
}

// A generic function with a defaulted callback passed where a narrower
// function type is expected.
function sameArrays<T>(a: readonly T[], b: readonly T[], eq: (x: T, y: T, i: number) => boolean = (x, y) => x === y): boolean {
	return a.length === b.length && a.every((x, i) => eq(x, b[i], i));
}
function compareWith(cmp: (a: string[], b: string[]) => boolean) { return cmp(["a"], ["a"]) && !cmp(["a"], ["b"]); }
console.log("generic-fn-value", compareWith(sameArrays));

// Local function declarations are hoisted whole: callable before the line
// they are written on, also through another local function.
function makeSystem(name: string) {
	const suffix = "!";
	const sensitive = isCaseSensitive();
	const greeting = greet();
	function helperLate(): string { return name.toUpperCase() + suffix; }
	function greet(): string { return "hi " + helperLate(); }
	function isCaseSensitive(): boolean { return probe(swap(name)) !== name; }
	function swap(s: string): string { return s.replace(/\w/g, ch => ch === ch.toUpperCase() ? ch.toLowerCase() : ch.toUpperCase()); }
	function probe(s: string): string { return s; }
	return { sensitive, greeting, later: greet() };
}
console.log("hoisted-funcs", JSON.stringify(makeSystem("Ab")));

// A callback with an extra optional parameter, passed where the callback type
// declares fewer: callers that pass more arguments still reach it.
function reduceRanges<T, U>(items: number[], cb: (n: number, state: T) => U, state: T, initial: U): U {
	return iterate(items, cb, state, initial);
}
function iterate<T, U>(items: number[], cb: (n: number, state: T, memo: U) => U, state: T, initial: U): U {
	let memo = initial;
	for (const n of items) memo = cb(n, state, memo);
	return memo;
}
function appendRange(n: number, _state: unknown, list: number[] = []): number[] {
	list.push(n);
	return list;
}
console.log("extra-args", JSON.stringify(reduceRanges([1, 2, 3], appendRange, undefined, undefined as unknown as number[])));

// A condition chaining an object-or-undefined with comparisons.
interface Tok { kind: number }
function optTok(k: number): Tok | undefined { return k === 42 ? { kind: 42 } : undefined; }
function isMethod(star: number, next: number) {
	const asterisk = optTok(star);
	if (asterisk || next === 21 || next === 30) return "method";
	return "property";
}
console.log("cond-chain", isMethod(0, 64), isMethod(42, 64), isMethod(0, 21), isMethod(0, 30));

// arguments.length tells an explicit undefined from an omitted argument.
function reduceFrom<T>(items: T[], f: (acc: any, x: T) => any, initial?: any): any {
	let i = 0, acc = initial;
	if (arguments.length <= 2) { acc = items[0]; i = 1; }
	for (; i < items.length; i++) acc = f(acc, items[i]);
	return acc;
}
const collect = (acc: number[] | undefined, x: number) => [...(acc || []), x * 10];
console.log("argc-undefined", JSON.stringify(reduceFrom([1, 2, 3], collect, undefined)), JSON.stringify(reduceFrom([1, 2, 3], (a: number, x: number) => a + x)));

// Assigning a variable from an optional chain on itself.
interface LexEnv { previous?: LexEnv; depth: number }
let lexEnv: LexEnv | undefined;
function enter() { lexEnv = { previous: lexEnv, depth: (lexEnv?.depth ?? 0) + 1 }; }
function leave() { lexEnv = lexEnv?.previous; }
enter(); enter(); leave();
console.log("self-opt-chain", lexEnv?.depth, lexEnv?.previous === undefined);

// A union of function types (cond ? f : g) stored where one member's type is
// expected: the other member still gets its own argument types.
interface Ident { text: string }
interface Factory { access(obj: string, name: string | Ident): string }
function accessImpl(obj: string, name: string | Ident): string { return obj + "." + (typeof name === "string" ? name : name.text); }
function makeFactory(indent: boolean): Factory {
	return { access: indent ? (obj: string, name: string) => "  " + accessImpl(obj, name) : accessImpl };
}
console.log("func-union", makeFactory(false).access("o", { text: "b" }), makeFactory(true).access("o", "c"));

// A generic helper writing into an array of arrays: the caller's array is
// passed as itself even when the scalar argument is wider.
interface IdNode { text: string }
type ExportName = IdNode | { literal: string };
function addSparse<V>(map: V[][], key: number, value: V): V[] {
	let values = map[key];
	if (values) values.push(value); else map[key] = values = [value];
	return values;
}
const bindings: IdNode[][] = [];
const exportName: ExportName = { text: "C" };
addSparse(bindings, 3, exportName as IdNode);
addSparse<ExportName>(bindings, 3, { text: "D" });
console.log("array-arg-binding", bindings.length, bindings[3]?.map(b => b.text).join(","));

// A named function adapted to a wider callback type stays one function value
// across calls, so keys compared by identity group as in JavaScript.
function spanKeys(xs: number[], keyOf: (x: number) => (a: number[], b: boolean) => string): string[] {
    const out: string[] = [];
    let prev: unknown;
    for (const x of xs) {
        const k = keyOf(x);
        out.push(k === prev ? "same" : "new");
        prev = k;
    }
    return out;
}
function oddSpan(a: number[]) { return "odd" + a.length; }
function evenSpan(a: number[], b: boolean) { return "even" + a.length + b; }
console.log("adapt-identity", spanKeys([1, 3, 2, 4, 5], x => x % 2 ? oddSpan : evenSpan).join(","));

// An overloaded local function passed as a callback: its implementation's
// signature, whatever its first overload says.
function mapWith(xs: (string | number)[]) {
	function norm<T extends string | number>(x: T): T;
	function norm(x: string | number): string | number {
		return typeof x === "string" ? x.toUpperCase() : x * 2;
	}
	return xs.map(norm);
}
console.log("overload-callback", mapWith(["a", 1, "b", 2]).join(","));

// Overloaded local function whose overloads differ in arity from its implementation.
function arityOverload(xs: number[]) {
	function scale(x: number): number;
	function scale(x: number, factor: number): number;
	function scale(x: number, factor = 10): number {
		return x * factor;
	}
	const fn: (x: number) => number = scale;
	return xs.map(x => fn(x));
}
console.log("overload-arity", arityOverload([1, 2, 3]).join(","));

// Overloaded local functions called by name (direct Go calls), and one
// with optional and rest parameters passed as a one-parameter callback.
interface MergeSym { name: string; mergeId?: number }
function mergedLookup(syms: MergeSym[]) {
	const merged: MergeSym[] = [{ name: "zero" }, { name: "merged-one" }];
	function getMerged(s: MergeSym): MergeSym;
	function getMerged(s: MergeSym | undefined): MergeSym | undefined;
	function getMerged(s: MergeSym | undefined): MergeSym | undefined {
		return s && s.mergeId ? merged[s.mergeId] : s;
	}
	function describe(s: MergeSym, prefix?: string, ...tags: string[]): string {
		return (prefix ?? "") + s.name + (tags.length ? "#" + tags.join("#") : "");
	}
	function mapSyms(f: (s: MergeSym) => string): string[] {
		return syms.map(s => f(getMerged(s)));
	}
	const viaCallback = mapSyms(describe);
	const direct = syms.map(s => describe(getMerged(s), ">", "t"));
	return viaCallback.concat(direct, [String(getMerged(undefined))]);
}
console.log("overload-local-direct", mergedLookup([{ name: "a" }, { name: "b", mergeId: 1 }]).join(","));

// Values of a generic function type and of an overloaded function type are
// held dynamically; calls through them assert the stored function's erased
// (widest) signature, and still work when it is some other function.
type Step = <T>(stack: T[], index: number, label: string, steps: Step[], log: string[]) => number;
function stepDown<T>(stack: T[], index: number, label: string, steps: Step[], log: string[]): number {
	log.push(label + ":" + String(stack[index]) + "/" + steps.length);
	return index - 1;
}
function stepByTwo<T>(stack: T[], index: number, label: string, steps: Step[], log: string[]): number {
	log.push(label + "!" + String(stack[index]));
	return index - 2;
}
function runSteps(): string {
	const steps: Step[] = [stepDown, stepByTwo, (_s, i, l, _sc, log) => { log.push("arrow-" + l); return i - 1; }];
	const log: string[] = [];
	const stack = ["a", "b", "c", "d", "e"];
	let i = stack.length - 1;
	let k = 0;
	while (i >= 0) {
		i = steps[k % steps.length](stack, i, "s" + k, steps, log);
		k++;
	}
	return log.join(" ");
}
console.log("generic-fn-values", runSteps());

interface Maker {
	make(text: string): string;
	make(text: string, times?: number, upper?: boolean): string;
}
function makeImpl(text: string, times?: number, upper?: boolean): string {
	const s = text.repeat(times ?? 1);
	return upper ? s.toUpperCase() : s;
}
function useMakers(): string {
	const makers: Maker[] = [{ make: makeImpl }, { make: (t: string) => "[" + t + "]" }];
	const out: string[] = [];
	for (const m of makers) {
		const make = m.make;
		out.push(make("ab"), make("x", 3), make("y", 2, true));
	}
	return out.join(",");
}
console.log("overloaded-fn-values", useMakers());

// Local functions of one block share a struct: each run of the block (each
// loop iteration, each call) still gets its own functions and captures.
function localFuncEnv(): string {
	const made: (() => string)[] = [];
	const same: boolean[] = [];
	for (let i = 0; i < 3; i++) {
		function isEven(n: number): boolean { return n === 0 ? true : isOdd(n - 1); }
		function isOdd(n: number): boolean { return n === 0 ? false : isEven(n - 1); }
		function show(): string { return i + (isEven(i) ? "e" : "o") + label(); }
		function label(): string { return "#" + made.length; }
		made.push(show);
		same.push(made[made.length - 1] === show);
	}
	const shown = made.map(f => f());
	return shown.join(",") + " " + same.join(",") + " " + String(made[0] === made[1]);
}
console.log("local-func-env", localFuncEnv());

// Local functions made at first use: reading block variables declared after
// them, assigned before and after the first call, passed as callbacks.
function lazyLocals(n: number): string {
	if (n < 0) return "none";
	function bump(): number { return ++count; }
	function describe(): string { return prefix + ":" + count + ":" + twice(count); }
	function twice(x: number): number { return x * 2; }
	function unused(): string { return prefix.repeat(3); }
	let count = n;
	let prefix = "p";
	bump();
	prefix = "q";
	const doubled = [1, 2, 3].map(twice);
	const again = [4].map(twice);
	bump();
	return describe() + " " + doubled.join("|") + " " + again.join("|") + " " + typeof unused;
}
console.log("lazy-locals", lazyLocals(-1), lazyLocals(5));
