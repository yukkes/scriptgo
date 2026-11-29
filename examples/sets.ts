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
