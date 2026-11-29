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
