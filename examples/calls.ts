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
