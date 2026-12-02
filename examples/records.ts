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

// A typed object read as a record is still the same object (===, Set).
interface IdSchema { type: string; $ref?: string; properties?: Record<string, unknown> }
const idRoot: IdSchema = { type: "object", properties: { self: { $ref: "#" } } };
function resolveSelf(ref: string, r: unknown): Record<string, unknown> | undefined {
	if (ref !== "#") return undefined;
	const current: unknown = r;
	return typeof current === "object" && current !== null ? (current as Record<string, unknown>) : undefined;
}
const idA = resolveSelf("#", idRoot);
const idB = resolveSelf("#", idRoot);
const seenIds = new Set<unknown>();
seenIds.add(idA);
console.log(idA === idB, seenIds.has(idB), seenIds.size, (idA as unknown) === (idRoot as unknown));
let walkDepth = 0;
function walk(s: unknown, visited: Set<unknown>): void {
	if (++walkDepth > 20) throw new Error("cycle not detected");
	const t = resolveSelf("#", s);
	if (t && !visited.has(t)) {
		visited.add(t);
		walk(t, visited);
	}
}
walk(idRoot, new Set());
console.log("depth", walkDepth);
