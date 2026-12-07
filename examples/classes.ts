class Point {
  constructor(
    public x: number,
    public y: number,
  ) {}

  get norm(): number {
    return Math.sqrt(this.x * this.x + this.y * this.y);
  }

  add(other: Point): Point {
    return new Point(this.x + other.x, this.y + other.y);
  }

  static origin(): Point {
    return new Point(0, 0);
  }
}

class Inventory {
  private counts = new Map<string, number>();
  items: string[] = [];

  addItem(name: string, count: number): void {
    const before = this.counts.has(name) ? this.lookup(name) : 0;
    this.counts.set(name, before + count);
    if (!this.items.includes(name)) this.items.push(name);
  }

  lookup(name: string): number {
    let found = 0;
    for (const [key, value] of this.counts) {
      if (key === name) found = value;
    }
    return found;
  }

  summary(): string {
    const parts: string[] = [];
    for (const [key, value] of this.counts) parts.push(`${key}:${value}`);
    return parts.join(" ");
  }
}

const p = new Point(3, 4).add(Point.origin());
console.log(p, p.norm);
const inv = new Inventory();
inv.addItem("apple", 2);
inv.addItem("pear", 1);
inv.addItem("apple", 5);
console.log(inv.summary(), inv.items, inv.lookup("apple"));

// Methods of a generic class called on a value of unknown type.
class GBox<T> {
	items: T[];
	constructor(items: T[]) {
		this.items = items;
	}
	first(): T | undefined { return this.items[0]; }
	count(extra?: number): number { return this.items.length + (extra ?? 0); }
	add(...more: T[]): void { this.items.push(...more); }
}
class GPlain { hello(): string { return "hi"; } }
function makeG(kind: string): GBox<string> | GPlain {
	return kind === "box" ? new GBox(["a", "b"]) : new GPlain();
}
const b = makeG("box") as GBox<string>;
const anyB: any = makeG("box");
console.log(anyB.first(), anyB.count(), anyB.count(3), b.count());
anyB.add("c", "d");
console.log(anyB.count(), (makeG("plain") as any).hello());

// A property an object's class does not declare.
class ExpandoBox {
	items: string[] = [];
	add(s: string) { this.items.push(s); }
}
interface ExpandoExtended extends ExpandoBox { pending?: boolean; key?: string }
const eb = new ExpandoBox() as ExpandoExtended;
console.log(eb.pending, "pending" in b);
eb.pending = true;
eb.key = "k1";
const anyEB: any = eb;
anyEB.extra = 5;
console.log(eb.pending, eb.key, anyEB.extra, "pending" in eb, anyEB.missing);
const otherBox = new ExpandoBox() as ExpandoExtended;
console.log(otherBox.pending);

// Phantom generic class hierarchy: instances convert freely across type arguments.
class PhantomValidator<T = unknown> {
	readonly check: (v: unknown) => v is T;
	constructor(check: (v: unknown) => boolean) {
		this.check = check as (v: unknown) => v is T;
	}
	describe(v: unknown): string { return this.check(v) ? "ok" : "bad"; }
}
class CoercingPhantomValidator<T = unknown> extends PhantomValidator<T> {
	coerce(v: unknown): unknown { return typeof v === "string" ? Number(v) : v; }
}
function makePhantomValidator<T>(coerce: boolean): PhantomValidator<T> {
	const fn = (v: unknown) => typeof v === "number";
	return coerce ? new CoercingPhantomValidator(fn) : new PhantomValidator(fn);
}
const pv: PhantomValidator<{ id: number }> = makePhantomValidator<{ id: number }>(false);
const cpv: PhantomValidator<bigint> = makePhantomValidator<bigint>(true);
console.log("phantom-generic", pv.check(1), pv.describe("x"), cpv.check(2), cpv instanceof CoercingPhantomValidator);

function testLocalClasses() {
	let created = 0;
	class Counter {
		static STEP = 10;
		private value = 0;
		constructor(start: number) {
			created++;
			this.value = start;
		}
		bump(): number {
			this.value += Counter.STEP;
			return this.value;
		}
	}
	const c = new Counter(5);
	console.log("local-cls", created, Counter.STEP, c.bump(), c.bump());

	class EmitterBox extends EventTarget {
		readonly id = ++created;
		constructor() {
			super();
		}
		fire(msg: string) {
			this.dispatchEvent(Object.assign(new Event("ping"), { detail: msg }));
		}
	}
	const seen: string[] = [];
	const box = new EmitterBox();
	box.addEventListener("ping", (ev: any) => seen.push(`${box.id}:${ev.type}:${ev.detail}`));
	box.fire("hi");
	console.log("local-et", seen.join(","));
}
testLocalClasses();

class PrivateStaticCounter {
	static #count = 10;
	static bump(delta: number): number {
		PrivateStaticCounter.#count += delta;
		return PrivateStaticCounter.#count;
	}
}
console.log("priv-static", PrivateStaticCounter.bump(5), PrivateStaticCounter.bump(2));

// A class expression's declared-only fields (declare, abstract) define no
// property; a field without an initializer is defined as undefined.
interface BrandLinks { flags?: number }
const BrandLinksCtor = class implements BrandLinks {
	declare _brand: any;
	flags?: number;
};
const brandLinks = new BrandLinksCtor();
console.log("class-expr-declare", Object.keys(brandLinks).join(","), "_brand" in brandLinks, "flags" in brandLinks);
