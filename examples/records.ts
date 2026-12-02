type Vec3 = [number, number, number];

function scale([x, y, z]: Vec3, k: number): Vec3 {
  return [x * k, y * k, z * k];
}
const MODIFIERS = ["shift", "alt", "ctrl"] as const;
console.log(scale([1, 2, 3], 2), MODIFIERS, MODIFIERS.length);

const codes: Record<string, number> = { up: 65, down: 66, "page-up": 53 };
codes["right"] = 67;
codes.left = 68;
delete codes["page-up"];
console.log(codes, codes.up, codes["down"], "up" in codes, "home" in codes);
console.log(Object.keys(codes).join(","), Object.values(codes).reduce((a, b) => a + b, 0));
console.log(codes["missing"] ?? "none");

const byLength: Record<string, string[]> = {};
for (const w of ["a", "bb", "cc", "d"]) {
  const key = String(w.length);
  const list = byLength[key] ?? [];
  list.push(w);
  byLength[key] = list;
}
console.log(byLength, { 10: "ten", 2: "two", b: "b", 1: "one" } as Record<string, string>);

// A spread of a wide record into a literal with declared fields, read back
// as a record: every property, in the record's order.
const wide: Record<string, unknown> = JSON.parse('{"type":"chat","id":"a","api":"x"}');
console.log(JSON.stringify({ list: [wide, { ...wide, id: "b", api: "y" }] }));
