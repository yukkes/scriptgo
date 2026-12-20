import { createHash } from "node:crypto";
let state = 0x31415926;
function draw(max = 97) {
  state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
  return state % max;
}
function hash(items) {
  return createHash("sha256")
    .update(items.map((v) => String(v) + "\n").join(""))
    .digest("hex");
}
function prep(n, mode) {
  return Array.from({ length: n }, (_, i) => {
    const key = {
      mixed: () => draw(),
      descending: () => n - i,
      zigzag: () => (i % 2 === 0 ? i : n - i),
      structured: () => (Math.floor(i / 80) % 2 ? 97 - (i % 80) : i % 80) + draw(3),
      nan: () => (draw(5) === 0 ? NaN : draw()),
      inconsistent: () => draw(9),
    }[mode]();
    return { key, id: i };
  });
}
for (const [n, mode] of [
  [0, "mixed"],
  [1, "mixed"],
  [2, "mixed"],
  [63, "mixed"],
  [64, "mixed"],
  [65, "mixed"],
  [129, "mixed"],
  [1000, "mixed"],
  [256, "descending"],
  [1025, "zigzag"],
  [900, "structured"],
  [128, "nan"],
  [289, "inconsistent"],
]) {
  const input = prep(n, mode);
  const trace = [];
  const result = [...input].sort((a, b) => {
    trace.push(a.id + ":" + b.id);
    if (mode === "inconsistent") {
      const v = (a.key + 7 * b.key) % 5;
      return v === 2 ? 0 : v < 2 ? -1 : 1;
    }
    return a.key - b.key;
  });
  console.log(
    JSON.stringify({
      n,
      mode,
      input: input.map((v) => (Number.isNaN(v.key) ? null : v.key)),
      nCalls: trace.length,
      trace: hash(trace),
      order: hash(result.map((v) => v.id)),
    }),
  );
}
