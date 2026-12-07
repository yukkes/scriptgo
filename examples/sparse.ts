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

// (Holes in a number[] read as 0 here, not undefined: not exercised.)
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

cacheDemo();
numbers();
filling();
