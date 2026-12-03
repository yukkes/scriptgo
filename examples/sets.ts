const seen = new Set<string>();
for (const w of "the cat saw the dog and the cat".split(" ")) seen.add(w);
console.log(seen.size, seen.has("dog"), seen.has("cow"), seen);

const unique = [...new Set([3, 1, 3, 2, 1])];
console.log(unique, [0, ...unique, 9], [...unique, ...unique].length);

seen.delete("the");
const order: string[] = [];
for (const w of seen) order.push(w);
console.log(order.join(","));

const counts = new Map<string, number>();
counts.set("a", 1);
counts.clear();
seen.clear();
console.log(counts.size, seen.size);

// A set of an open string union ("a" | "b" | (string & {})), from literals.
type KnownApi = "responses" | "completions";
type OpenApi = KnownApi | (string & {});
const apis = new Set<OpenApi>(["responses", "completions", "custom"]);
console.log(apis.has("custom"), apis.has("other"), apis.size);

// Truthiness of a value of a type parameter (a missing record entry).
interface Keyed { id: string }
function byId<T extends Keyed>(items: readonly T[]): Record<string, T> {
	const out: Record<string, T> = {};
	for (const item of items) {
		if (out[item.id]) throw new Error(`duplicate ${item.id}`);
		out[item.id] = item;
	}
	return out;
}
console.log(Object.keys(byId([{ id: "x" }, { id: "y" }])).join(","));
try {
	byId([{ id: "x" }, { id: "x" }]);
} catch (err) {
	console.log((err as Error).message);
}

// A map from spreads of entries and an entry held in a variable.
interface Space { name: string; description?: string }
const toolsA = [{ name: "a" }, { name: "b" }];
const toolsB = [{ name: "c" }];
const extraEntry: [string, Space] = ["d", { name: "space-d" }];
const spaces = new Map<string, Space>([
	...toolsA.map((t) => [t.name, { name: "space-a", description: "first" }] as const),
	...toolsB.map((t) => [t.name, { name: "space-b" }] as const),
	extraEntry,
]);
console.log([...spaces.keys()].join(","), spaces.get("b")?.description, spaces.get("c")?.name, spaces.get("d")?.name);

// WeakMap / Map keyed by distinct closures created from the same function literal.
{
	const makeCheck = (limit: number) => (x: number) => x <= limit;
	const a = makeCheck(5);
	const b = makeCheck(10);
	const wm = new WeakMap<(x: number) => boolean, number>();
	wm.set(a, 5);
	console.log("closure-wm", wm.get(a), wm.get(b), wm.has(a), wm.has(b));
}
