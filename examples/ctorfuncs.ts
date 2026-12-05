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
