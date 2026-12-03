// A class method taken from the prototype runs on whatever object it is
// called with, as in JavaScript.
class Greeter {
	private greeting = "hello";
	private count = 0;

	constructor(private name: string) {}

	greet(punct: string): string {
		this.count++;
		return `${this.greeting}, ${this.name}${punct} (${this.helper()})`;
	}

	helper(): number {
		return this.count;
	}
}

const real = new Greeter("real");
console.log(real.greet("!"));

const greet = Reflect.get(Greeter.prototype, "greet") as (this: unknown, punct: string) => string;
const fake = { greeting: "hi", name: "fake", count: 10, helper: () => 42 };
console.log(greet.call(fake, "?"), fake.count);
console.log(greet.apply(fake, ["."]), fake.count);
const bound = greet.bind(real);
console.log(bound("~"));

const proto = Greeter.prototype as unknown as { helper(this: { count: number }): number };
console.log(proto.helper.call({ count: 7 }));
console.log(real.greet("!"));

// ++ and -- on dynamic values.
const bag: Record<string, unknown> = { n: 1 };
const dyn = bag as any;
const before = dyn.n++;
const after = ++dyn["n"];
let loose: any = "5";
loose--;
console.log(before, after, dyn.n, loose);

// (C as any).prototype, and a prototype read by computed keys.
console.log((Greeter as any).prototype.helper.call({ count: 99 }));
const table = Greeter.prototype as unknown as Record<string, unknown>;
const viaKey = table["helper"];
console.log(typeof viaKey, typeof viaKey === "function" ? (viaKey as Function).bind({ count: 5 })() : viaKey);

// A prototype method stored in a typed field still gets the object it is
// called on as this.
class Scope {
	label = "own";
	notice(): string {
		return `<${this.label}>`;
	}
	show(): string {
		return `[${this.notice()}]`;
	}
}
type ScopeCtx = { label: string; notice: () => string };
type ScopePrivate = { notice(this: ScopeCtx): string; show(this: ScopeCtx): string };
const scopeProto = Scope.prototype as unknown as ScopePrivate;
const ctx: ScopeCtx = { label: "ctx", notice: scopeProto.notice };
console.log(scopeProto.show.call(ctx), new Scope().show());
