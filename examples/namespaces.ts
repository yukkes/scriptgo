// Namespaces with runtime values: functions, mutable exported state, nested
// and dotted namespaces, merged declarations, private members, init order.
export namespace Debug {
	export let level = 1;
	const prefix = "dbg:";
	export function log(msg: string): string {
		return level > 0 ? prefix + msg : "";
	}
	export function setLevel(l: number) { level = l; }
	export namespace inner {
		export const tag = "in" + level;
		export function both() { return log(tag); }
	}
}
namespace Counter {
	let n = 0;
	export function next() { return ++n; }
	export interface Shape { size: number }
	export function area(s: Shape) { return s.size * s.size; }
}
namespace Counter {
	export function twice() { return Counter.next() + Counter.next(); }
}
namespace A.B.C {
	export const deep = "abc";
}
const order: string[] = [];
order.push("before");
namespace Init {
	order.push("ns-body");
	export const ready = order.length;
}
order.push("after");
console.log(Debug.log("hi"), Debug.inner.both(), Debug.level);
Debug.setLevel(0);
console.log(JSON.stringify(Debug.log("x")), Debug.level);
Debug.level = 5;
console.log(Debug.level, Debug.log("y"));
console.log(Counter.next(), Counter.twice(), Counter.area({ size: 3 }));
console.log(A.B.C.deep, Init.ready, order.join(","));

// Destructuring in a namespace binds its members.
namespace Destr {
	const { a: first, b: second } = { a: 1, b: "two" };
	export function both() { return first + ":" + second; }
}
console.log("ns-destructure", Destr.both());

// A namespace used as a value is one object: the same on every read, with
// its members read live.
namespace Live {
	export let count = 0;
	export const label = "live";
	export function bump() { return ++count; }
}
const nsA = Live as any, nsB = Live as any;
Live.bump();
nsA.count = 10;
console.log("ns-object", nsA === nsB, nsA.count, nsB.count, Live.count, nsA.label, Object.keys(nsA).join(","));
