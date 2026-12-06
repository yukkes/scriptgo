// ES5-style constructor functions: `this`-typed function declarations used
// as values, constructed with new through a variable.
interface Point { x: number; y: number; tag?: string }
function PointCtor(this: Point, x: number, y: number) {
	this.x = x;
	this.y = y;
}
function Tagged(this: Point, tag: string) {
	this.tag = tag;
	this.x = 0;
	this.y = 0;
}
const allocator = {
	getPoint: () => PointCtor as any as new (x: number, y: number) => Point,
	getTagged: () => Tagged as any as new (tag: string) => Point,
};
let Ctor: (new (x: number, y: number) => Point) | undefined;
function make(x: number, y: number): Point {
	return new (Ctor || (Ctor = allocator.getPoint()))(x, y);
}
const a = make(1, 2), b = make(3, 4);
const T = allocator.getTagged();
const t = new T("hi");
a.x += 10;
console.log(a.x, a.y, b.x, b.y, t.tag, t.x, a !== b, JSON.stringify(a));

// A constructor function assigns properties in its own order, whatever
// order the interface declares them in.
interface Rec { readonly a: number; b?: number; c?: string; d?: boolean }
type Writable<T> = { -readonly [K in keyof T]: T[K] };
function RecCtor(this: Writable<Rec>, a: number) {
	this.d = true;
	this.a = a;
	this.c = "c";
	this.b = 2;
}
const R = RecCtor as any as new (a: number) => Rec;
const r = new R(1);
const w: Writable<Rec> = r;
w.a = 7;
console.log("ctor-order", JSON.stringify(r), Object.keys(r).join(","), r.a);

// Clone, delete, and throw inside a constructor function.
const leaked: Rec[] = [];
function CtorEdge(this: Writable<Rec>, fail: boolean) {
	this.b = 1;
	const snap = { ...this };
	delete this.b;
	this.c = "x";
	this.a = 9;
	leaked.push(snap);
	if (fail) {
		leaked.push(this);
		throw new Error("boom");
	}
	this.b = 3;
}
const RE = CtorEdge as any as new (fail: boolean) => Rec;
const okObj = new RE(false);
let threw = false;
try { new RE(true); } catch { threw = true; }
const escaped = leaked[leaked.length - 1] as Writable<Rec>;
escaped.d = false;
console.log("ctor-edge", Object.keys(okObj).join(","), threw, Object.keys(escaped).join(","));
