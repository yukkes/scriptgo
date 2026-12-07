// Arrays written far past their end (id-indexed caches): engines keep them
// sparse. Reads, length, iteration and mutation must all still see one array.

class Item { constructor(public id: number, public name: string) {} }

function cacheDemo() {
  const cache: (Item | undefined)[] = [];
  const ids = [500000, 3, 250000, 999999];
  for (const id of ids) cache[id] = new Item(id, "n" + id);
  console.log("length", cache.length);
  console.log("hit", cache[250000]?.name, cache[3]?.name, "miss", cache[4] === undefined, cache[2000000] === undefined);
  let seen = 0;
  cache.forEach(n => { if (n) seen++; });
  console.log("forEach", seen);
  let count = 0;
  for (const n of cache) if (n !== undefined) count++;
  console.log("for-of", count, cache.filter(n => n !== undefined).map(n => n!.id).join(","));
  cache.push(new Item(-1, "pushed"));
  console.log("push", cache.length, cache[1000000]?.name);
}

// Typed reads on sparse number[] and length truncation/extension.
function numbers() {
  const a: number[] = [1, 2, 3];
  a[5000] = 7;
  console.log("num", a.length, a[5000], a[1], a.indexOf(7), a.lastIndexOf(7), a.includes(7));
  a.length = 3;
  console.log("truncated", a.length, a.join("|"));
  a.length = 3000;
  a[2999] = 9;
  console.log("extended", a.length, a[2999], a.slice(0, 3).join(","), a.indexOf(9), a.reduce((s, x) => s + (x ?? 0), 0));
}

function filling() {
  // Written backwards from far out: sparse at first, dense once filled in.
  const a: string[] = [];
  for (let i = 4000; i >= 0; i--) a[i] = "s" + i;
  console.log("filled", a.length, a[0], a[4000], a.join("").length);
  const b: number[] = [];
  b[10000] = 1;
  b[0] = 2;
  const c = [...b];
  console.log("spread", c.length, c[0], c[10000], b.concat([3]).length);
  const d: any = [];
  d[20000] = "x";
  console.log("dyn", d.length, d[20000], Array.isArray(d), JSON.stringify(d).length);
}

function holes() {
  const a: number[] = [];
  a[3] = 7;
  console.log("hole-log", a);
  console.log("hole-undef", a[1] === undefined, a[1] ?? -1, a[3] === undefined, a[3] ?? -1);
  console.log("hole-join", JSON.stringify(a.join(",")));
  console.log("hole-json", JSON.stringify(a));
  console.log("hole-keys", Object.keys(a), Object.values(a), Object.entries(a));
  console.log("hole-in", 0 in a, 1 in a, 3 in a, 4 in a, Object.hasOwn(a, "1"), Object.hasOwn(a, "3"));
  console.log("hole-indexOf", a.indexOf(0), a.indexOf(7), a.lastIndexOf(0), a.lastIndexOf(7), a.includes(0), a.includes(7));
  const seen: string[] = [];
  a.forEach((v, i) => seen.push(`${i}:${v}`));
  console.log("hole-forEach", seen.join(","));
  console.log("hole-filter", a.filter(() => true));
  console.log("hole-some", a.some(x => x === 0), a.some(x => x === 7));
  console.log("hole-every", a.every(x => x > 0));
  console.log("hole-reduce", a.reduce((s, x, i) => s + x + i, 0));
  const m = a.map(x => x * 2);
  console.log("hole-map", m, Object.keys(m), JSON.stringify(m));
  console.log("hole-slice", a.slice(1, 4), Object.keys(a.slice(1, 4)));

  // String array holes & length extension / truncation
  const s: string[] = [];
  s[2] = "hi";
  s.length = 4;
  console.log("str-holes", s, JSON.stringify(s), JSON.stringify(s.join("-")), s.indexOf(""), s.indexOf("hi"));
  s.length = 3;
  console.log("str-trunc", s, Object.keys(s));

  // Sparse array literal & new Array(n) & delete
  const lit = [1, , , 4, ,];
  console.log("lit", lit, Object.keys(lit), JSON.stringify(lit));
  const alloc: number[] = new Array(3);
  console.log("alloc", alloc, Object.keys(alloc), JSON.stringify(alloc.join("-")));
  const one: number[] = new Array(1);
  console.log("one", one);
  const filled = new Array<number>(3).fill(5);
  console.log("filled-alloc", filled, Object.keys(filled));
  const del: number[] = [10, 20, 30];
  delete (del as any)[1];
  console.log("delete", del, 1 in del, Object.keys(del), JSON.stringify(del));

  // Dynamic (any) array holes
  const dyn: any = [];
  dyn[3] = 7;
  console.log("dyn-hole", dyn, dyn[1], dyn.indexOf(undefined), dyn.includes(undefined), dyn.map((x: any) => x + 1));
  console.log("dyn-flat", [[1, , 2], , [3]].flat());

  // Filling holes back in
  a[0] = 1; a[1] = 2; a[2] = 3;
  console.log("refilled", a, Object.keys(a), 1 in a);
}

cacheDemo();
numbers();
filling();
holes();
