// Strings & RegExp
console.log("  hi  ".trimStart() + "|", "  hi  ".trimEnd() + "|");
console.log("A😀B".codePointAt(0), "A😀B".codePointAt(1), "A😀B".codePointAt(9), "hello".isWellFormed());
console.log(String.fromCharCode(65, 66, 67), String.fromCodePoint(65, 0x1f600));
console.log("banana".indexOf("na", 3), "banana".lastIndexOf("na"), "banana".includes("na", 5));
console.log("abcdef".startsWith("cd", 2), "abcdef".endsWith("cd", 4));
console.log("a,b,c,d".split(",", 2));
console.log("foo bar foo".replace("foo", (m, off) => `${m}@${off}`));
console.log("foo bar foo".replaceAll("foo", (m, off) => `${m}@${off}`));

const matches: string[] = [];
for (const m of "x1 y22 z333".matchAll(/([a-z])(\d+)/g)) {
  matches.push(`${m[1]}=${m[2]}@${m.index}`);
}
console.log(matches.join(" "));

// Numbers & Math
console.log(Number.isFinite(10), Number.isFinite(Infinity), Number.isNaN(NaN), Number.isSafeInteger(42));
console.log(Number.parseInt("ff", 16), Number.parseFloat("3.5px"), isFinite(1 / 0));
console.log((3.14159).toFixed(2), (255).toString(16), Math.sign(-5), Math.sign(0), Math.sign(7));

// Arrays
const arr = [3, 1, 4, 1, 5];
console.log(Array.isArray(arr), Array.isArray("nope"));
console.log(Array.from("ab😀"), Array.from(new Set([2, 1, 2])), Array.from([1, 2, 3], (x) => x * 10));
console.log([10, 2, 1, 20].sort(), [10, 2, 1, 20].sort((a, b) => a - b));
const mut = ["b", "c"];
console.log(mut.unshift("a"), mut.shift(), mut.splice(0, 1, "x", "y"), mut.reverse(), mut.concat(["z"]));
console.log([0, 0, 0, 0].fill(7, 1, 3));
console.log(arr.find((x) => x > 3), arr.find((x) => x > 9), arr.findIndex((x) => x === 1), arr.findLastIndex((x) => x === 1));
console.log([1, 2, 3].flatMap((x) => [x, x * 10]));

// Map & Set
const scores = new Map<string, number>([["ada", 10], ["bob", 20]]);
console.log(scores.get("ada"), scores.get("nobody"), scores.get("nobody") ?? -1);
console.log([...scores.keys()], [...scores.values()]);

// Object, Symbol, structuredClone
const rec: Record<string, number> = { a: 1, b: 2 };
const pairs: string[] = [];
for (const [k, v] of Object.entries(rec)) {
  pairs.push(`${k}:${v}`);
}
const frozen = Object.freeze({ x: 1 });
const assigned = Object.assign({ a: 1 }, { b: 2, a: 3 });
console.log(pairs.join(","), frozen, assigned);
console.log(Symbol.for("k") === Symbol.for("k"), Symbol("k") === Symbol("k"), typeof Symbol.for("k"));
const orig = [1, 2, 3];
const copy = structuredClone(orig);
copy.push(4);
console.log(orig, copy);

// Intl.Segmenter
const graphemeSeg = new Intl.Segmenter("en", { granularity: "grapheme" });
const graphemes: string[] = [];
for (const { segment, index } of graphemeSeg.segment("a👨‍👩‍👧‍👦b🇯🇵")) {
  graphemes.push(`${segment}@${index}`);
}
console.log(graphemes.join(" "));
const wordSeg = new Intl.Segmenter("en", { granularity: "word" });
const words = [...wordSeg.segment("hello, world! don't stop")].filter((s) => s.isWordLike).map((s) => s.segment);
console.log(words.join("|"));
console.log(graphemeSeg.segment("a😀b").containing(2)?.segment);

// Number.prototype.toPrecision: significant digits, ties round up.
for (const x of [0.000012936, 0.02, 2.5, 1.25, 123.456, 0, -0.000001234, 1e21, 99.99, 9.995, 123456789, 5e-7]) {
	console.log([1, 2, 3, 5, 8].map((p) => x.toPrecision(p)).join(" "));
}

// Number.prototype.toLocaleString (en-US).
for (const x of [1234, 1234.5678, 0.0005, 999.9995, -1234567.891, 0, -0, 1e21, 0.1 + 0.2, 1.0005, 12]) {
	console.log(x.toLocaleString(), x.toLocaleString("en-US", { minimumFractionDigits: 2 }), x.toLocaleString(undefined, { maximumFractionDigits: 0 }));
}

// A `T | null` result stays null when it becomes a dynamic value.
interface Found { name: string }
function find(name: string): Found | null {
	return name === "x" ? { name } : null;
}
const asAny: unknown = find("y");
console.log(JSON.stringify({ hit: find("x"), miss: find("y") }), asAny === null, String(asAny));

// Object(value) and typeof of boxed primitives and bigints.
for (const value of [undefined, null, 123, "x", true, 10n, {}]) {
	const boxed = Object(value);
	console.log(typeof value, typeof boxed, String(boxed), boxed === value);
}
console.log(Object("x"), Object(5));

// Strings inside logged values: quotes chosen and control characters
// escaped as util.inspect does.
console.log(["y", "\r", "\x03"], ["a\nb", "it's", 'say "hi"'], ["both ' \" `x`", "tab\t", "\x7f"], ["back\\slash", "\x1b[0m"]);
console.log({ k: "\r" }, new Map([["\n", "\x00"]]), ["both ' \""]);

// Word segmentation keeps combining marks with their base (UAX #29 WB4).
{
	const seg = new Intl.Segmenter(undefined, { granularity: "word" });
	for (const t of ["फ़ाइल खोजें", "résumé cafés", "été x", "a ́b"]) {
		console.log(JSON.stringify(Array.from(seg.segment(t.normalize("NFD")), (s) => [s.segment, s.isWordLike])));
	}
}

// Number.isFinite/isInteger/isNaN/isSafeInteger do not convert their argument.
{
	const vals: unknown[] = [1, 1.5, "1", true, null, NaN, "NaN", Infinity, 2 ** 60];
	for (const v of vals) console.log(JSON.stringify(v), Number.isFinite(v), Number.isInteger(v), Number.isNaN(v), Number.isSafeInteger(v));
}

// Bigints compare by value: ===, Set/Map keys, includes.
{
	const a = 100n, b = BigInt("100");
	const s = new Set([a, b, 5n]);
	const m = new Map<bigint, string>([[a, "x"]]);
	console.log(a === b, s.size, m.get(b), [1n, 100n].includes(b), [100n].indexOf(b));
}

// An AbortSignal read as a dynamic value.
{
	const c = new AbortController();
	const anyS: any = c.signal;
	const heard: string[] = [];
	const onAbort = () => heard.push("abort");
	anyS.addEventListener("abort", onAbort);
	console.log(anyS.aborted, anyS.reason);
	c.abort("stop");
	console.log(anyS.aborted, anyS.reason, heard.join(","));
	try {
		anyS.throwIfAborted();
	} catch (e) {
		console.log("threw", e);
	}
}

// BigInt conversion to number, relational and strict-equality comparisons against unknown.
{
	const vals: unknown[] = [null, undefined, 0, 0n, 3n, -1n, 5];
	console.log("num-bigint", Number(0n), Number(42n));
	console.log("eq-0n", vals.map((v) => v === 0n).join(","));
	console.log("rel-0n", vals.map((v) => (typeof v === "number" || typeof v === "bigint") && v >= 0n && v < Infinity).join(","));
}

// Object.hasOwn and dynamic property reads on arrays, Uint8Array, and strings.
{
	const arr: unknown = ["x", "y"];
	const bytes: unknown = new Uint8Array([10, 20, 30]);
	const str: unknown = "hi";
	console.log("hasOwn-arr", Object.hasOwn(arr as object, "0"), Object.hasOwn(arr as object, "2"), (arr as Record<string, unknown>)["1"]);
	console.log("bytes-len", (bytes as any).length, Object.hasOwn(bytes as object, "1"), (bytes as Record<string, unknown>)["1"]);
	console.log("str-idx", Object.hasOwn(str as object, "0"), (str as Record<string, unknown>)["1"]);
}

// String indexing out of bounds yields undefined; widened empty array literal stays mutable;
// Object.getPrototypeOf and lazy accessor preservation in Object.getOwnPropertyDescriptors.
{
	const s = "ab";
	const ch1 = s[1];
	const ch2 = s[2];
	console.log("str-oob", ch1 === "b", ch2 === undefined);

	const makeContainer = (isArr: boolean): Record<string, unknown> | unknown[] => (isArr ? [] : {});
	const arr = makeContainer(true) as unknown[];
	arr[0] = "x";
	arr[1] = "y";
	console.log("widened-arr", arr.length, arr.join(","));

	console.log(
		"protos",
		Object.getPrototypeOf({}) === Object.prototype,
		Object.getPrototypeOf([]) === Array.prototype,
	);

	let getterCalls = 0;
	const src: any = {
		get lazy() {
			getterCalls++;
			return 42;
		},
		plain: 1,
	};
	const copy: any = Object.defineProperties({}, Object.getOwnPropertyDescriptors(src));
	const before = getterCalls;
	const val = copy.lazy;
	console.log("lazy-desc", before, getterCalls, val, copy.plain);

	// Number.prototype.toFixed uses round-half-away-from-zero on exact IEEE-754 values.
	console.log(
		"toFixed",
		(0.125).toFixed(2),
		(-0.125).toFixed(2),
		(1.005).toFixed(2),
		(-0.004).toFixed(2),
		(-0).toFixed(2),
		(2.5).toFixed(0),
	);
}

// structuredClone preserves circular references.
{
	const cyclic: Record<string, unknown> = { name: "root" };
	cyclic.self = cyclic;
	const cloned = structuredClone(cyclic);
	console.log("clone-cycle", cloned !== cyclic, cloned.name, cloned.self === cloned);
}

// Map/Set forEach (live: entries added during the visit are seen), substr, Math constants.
{
	const m = new Map<string, number>([["a", 1], ["b", 2]]);
	const seen: string[] = [];
	m.forEach((v, k, map) => { seen.push(k + v); if (k === "a") map.set("c", 3); });
	m.forEach((v) => seen.push("v" + v));
	const s = new Set<number>([3, 1]);
	s.forEach((v, v2, set) => seen.push(String(v + v2) + set.size));
	console.log("forEach", seen.join(","));
	const str = "héllo world";
	console.log("substr", str.substr(1, 3), str.substr(-5), str.substr(4), JSON.stringify(str.substr(20, 2)), str.substr(-100, 2));
	console.log("math-consts", Math.LN2.toFixed(6), Math.LOG10E.toFixed(6), Math.SQRT1_2.toFixed(6));
}

// Built-in methods read as values (feature tests like `if (s.repeat)`).
{
	const s = "ab";
	const a = [3, 1, 2];
	const rep = (s as any).repeat as (n: number) => string;
	console.log("method-values", !!s.repeat, typeof s.repeat, !!a.fill, typeof a.fill, typeof rep);
}

// Intl.Collator: locale-aware ordering, numeric option.
{
	const cmp = new Intl.Collator(undefined, { usage: "sort", sensitivity: "variant", numeric: true }).compare;
	const items = ["file10", "file2", "File1", "apple", "Banana", "éclair", "eclair"];
	console.log("collator", [...items].sort(cmp).join(" "), cmp("a", "a"), cmp("a", "B") < 0);
}

// Date.now held as a function value.
{
	const now: () => number = Math.random() > 2 ? () => 0 : Date.now;
	console.log("date-now-value", typeof now, now() > 1e12);
}

// A built-in prototype method held in a variable, called on an object.
const hasOwn = Object.prototype.hasOwnProperty;
const joinAll = Array.prototype.join;
function hasKey(map: object, key: string): boolean { return hasOwn.call(map, key); }
console.log("proto-method-value", hasKey({ a: 1 }, "a"), hasKey({ a: 1 }, "b"), joinAll.call([1, 2], "-"));

// Arrays with added properties (a NodeArray-like list): keys, hasOwnProperty
// and a typed view of the array keep them.
interface NaNode { kind: number; pos: number }
interface NaMapLike<T> { [index: string]: T }
const hasOwnP = Object.prototype.hasOwnProperty;
function naHasProperty(map: NaMapLike<any>, key: string): boolean { return hasOwnP.call(map, key); }
interface NaNodeArray<T extends NaNode> extends ReadonlyArray<T> { pos: number; end: number }
function naIsNodeArray<T extends NaNode>(array: readonly T[]): array is NaNodeArray<T> { return naHasProperty(array, "pos") && naHasProperty(array, "end"); }
function naCast<T, U extends T>(value: T | undefined, test: (value: T) => value is U): U {
	if (value !== undefined && test(value)) return value;
	throw new Error("Invalid naCast");
}
function naCreateNodeArray<T extends NaNode>(elements: readonly T[]): NaNodeArray<T> {
	const array = elements.slice() as unknown as NaNodeArray<T> & { pos: number; end: number };
	(array as any).pos = -1;
	(array as any).end = -1;
	return array;
}
const naRules = { commaList: (nodes: readonly NaNode[]) => naCast(nodes, naIsNodeArray) };
function naCallExpr(args: readonly NaNode[]) { return naRules.commaList(naCreateNodeArray(args)); }
const naR = naCallExpr([{ kind: 1, pos: 0 }, { kind: 2, pos: 3 }]);
const naA: any = [5, 6]; naA.pos = 1;
console.log("array-expando", Object.keys(naA), Object.keys([7, 8]), hasOwnP.call(naA, "pos"), naHasProperty(naA, "pos"));

// A Map typed with narrower values, seen through a wider Map type: the
// same object.
const narrowMap = new Map<string, string>([["es5", "lib.es5.d.ts"]]);
interface OptionOfMap { type: Map<string, number | string> }
const optOfMap: OptionOfMap = { type: narrowMap };
function lookupOpt(o: { type: unknown }, k: string) { return (o as OptionOfMap).type.get(k); }
optOfMap.type.set("es6", 6);
console.log("map-view", lookupOpt(optOfMap, "es5"), narrowMap.get("es6" as string), (optOfMap.type as unknown) === narrowMap, narrowMap.size);

// An undefined trailing argument to a built-in is an absent one.
function pathFrom(parts: readonly string[], length?: number) { return parts[0] + parts.slice(1, length).join("/"); }
function cut(s: string, end?: number) { return [s.slice(1, end), s.substring(1, end), s.substr(1, end), s.lastIndexOf("a", end)]; }
console.log("opt-tail", pathFrom(["/", "a", "b", "c"]), pathFrom(["/", "a", "b", "c"], 2), JSON.stringify(cut("banana")), JSON.stringify(cut("banana", 3)));

// Built-in static methods as values (apply/call, passed as callbacks).
const charCodes = [72, 105];
const fromCodes = String.fromCharCode;
const maxOf = Math.max;
console.log("lib-static-values", String.fromCharCode.apply(undefined, charCodes), Math.max.apply(null, [1, 5, 3]), maxOf(4, 2),
	JSON.stringify([-3, 9, -1].map(Math.abs)), fromCodes(65, 66), Math.min.call(null, 7, 2));

// String methods called on a dynamically typed value.
const dynStr: any = "Hello, world";
console.log("dyn-string-methods", dynStr.charCodeAt(1), dynStr.codePointAt(0), dynStr.at(-1), dynStr.padStart(14, "*"), dynStr.substring(7),
	dynStr.lastIndexOf("o"), dynStr.startsWith("world", 7), dynStr.concat("!", 1), dynStr.repeat(2).length, dynStr.search(/w/));

// An absent object passed where an object-or-array is accepted.
interface Chain { text: string; next?: Chain[] }
function chainOf(details: Chain | Chain[] | undefined, text: string): Chain {
	return { text, next: details === undefined || Array.isArray(details) ? details : [details] };
}
let noChain: Chain | undefined;
console.log("nil-array-of", JSON.stringify(chainOf(noChain, "a")), JSON.stringify(chainOf(chainOf(undefined, "b"), "c")));

// A missing value asserted to be a string stays falsy.
const looseOpts: { [k: string]: unknown } = {};
function nsOr(ns: string) { return ns || "Default"; }
console.log("asserted-missing", nsOr(looseOpts.ns as string));
