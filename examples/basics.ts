function fib(n: number): number {
  return n < 2 ? n : fib(n - 1) + fib(n - 2);
}

function describe(xs: number[]): string {
  const doubled = xs.map((x) => x * 2);
  const even = doubled.filter((x, i) => i % 2 === 0);
  const total = xs.reduce((acc, x) => acc + x, 0);
  return `doubled=${doubled.join(",")} even=${even.length} total=${total}`;
}

const values: number[] = [1, 2, 3, 4, 5];
console.log(describe(values));
console.log("fib(20) =", fib(20));
console.log(0.1 + 0.2, 1e21, 123456789012, 1 / 3, -1.5e-7, 2 ** 53);
console.log(values, [], ["a", "b"]);

let s = "";
for (let i = 0; i < 5; i++) {
  if (i === 2) continue;
  s += String(i);
}
console.log(s, s.length, "héllo".length, "abc".toUpperCase(), "  pad ".trim().padStart(6, "*"));

let n = 10;
let steps = 0;
while (n !== 1) {
  n = n % 2 === 0 ? n / 2 : 3 * n + 1;
  steps++;
}
console.log("collatz steps", steps);

const words = "the quick brown fox".split(" ");
for (const w of words) {
  if (w.startsWith("q")) console.log("q-word:", w, w.slice(1, 3), w.indexOf("i"));
}
console.log((7 & 3) | (1 << 4), -7 >> 1, -7 >>> 28, ~5);

// Conditionals and &&, || and ?? as declarations and returns: each operand
// is evaluated once, in order, and only when reached.
{
	const seen: string[] = [];
	const val = <T>(tag: string, v: T): T => {
		seen.push(tag);
		return v;
	};
	const pick = (n: number): string => (n > 1 ? val("big", "many") : n === 1 ? val("one", "one") : val("none", "none"));
	function grade(n: number): string {
		return n >= 90 ? "A" : n >= 70 ? "B" : "C";
	}
	function firstName(name: string | undefined): string {
		return val("left", name) ?? val("right", "anonymous");
	}
	const a = val("a", 0) || val("b", 2);
	const b = val("c", "") && val("d", "never");
	const c = val("e", null as number | null) ?? val("f", 7);
	const d = val("g", 3) ?? val("h", 9);
	console.log(pick(5), pick(1), pick(0), grade(95), grade(75), grade(10), firstName(undefined), firstName("Ada"));
	console.log(a, JSON.stringify(b), c, d, seen.join(","));
}

// Arguments computed before the call keep their order and short-circuits:
// a conditional on the right of && runs only when the left holds.
{
	const order: string[] = [];
	const note = (s: string) => {
		order.push(s);
		return s;
	};
	const describe = (label: string, kind: string, extra?: string) => `${label}/${kind}/${extra ?? "-"}`;
	const flag = order.length === 0;
	console.log(describe(flag ? "first" : "later", note("k") === "k" ? note("yes") : note("no"), order.length > 1 ? note("x") : undefined));
	console.log(order.join(","));
	const values: (string | null | string[])[] = [null, "", "abc", [], ["a"]];
	for (const content of values) {
		const hasContent = content !== null && content !== undefined && (typeof content === "string" ? content.length > 0 : content.length > 0);
		console.log(JSON.stringify(content), hasContent);
	}
	const calls: number[] = [];
	const at = (i: number) => (calls.push(i), i);
	console.log([at(1), at(2) > 1 ? at(3) : at(4), at(5)].join(","), calls.join(","));
}

// A compound assignment applies its operator to the whole right side.
{
	let w = 3;
	w *= 10 - 4;
	let d = 100;
	d /= 2 + 3;
	let m = 17;
	m %= 4 + 1;
	let s = "a";
	s += "b" + "c";
	let b = 1;
	b <<= 1 + 2;
	console.log(w, d, m, s, b);
}

// Dynamic strict equality unwraps optional elements, and compound assignments
// evaluate receiver and index subexpressions exactly once.
{
	const aa: any = ["q", undefined] as (string | undefined)[];
	const am: any = new Map<string, boolean | undefined>([["k", true]]).get("k");
	const an: any = new Map<string, boolean | undefined>([["k", undefined]]).get("k");
	console.log("opt-eq:", aa[0] === "q", aa[1] === "", am === true, an === false);

	const arr = [10, 20, 30];
	let k = 0;
	arr[k++] += 1;
	let idxCalls = 0;
	const idx = () => {
		idxCalls++;
		return 1;
	};
	arr[idx()] *= 2;
	const box = { n: 5 };
	let objCalls = 0;
	const getO = () => {
		objCalls++;
		return box;
	};
	getO().n += 7;
	console.log("eval-once:", arr.join(","), k, idxCalls, box.n, objCalls);
}
