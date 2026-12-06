// An object keeps its identity when it is passed as another type of the same
// shape: the callee's writes are seen by the caller.
interface Counter {
	count: number;
	label: string;
	done: boolean;
}

function bump(c: Counter, by: number): Counter {
	c.count += by;
	c.label += "+";
	return c;
}

function finish(c: Counter): void {
	c.done = true;
}

const local = { count: 1, label: "a", done: false };
const back = bump(local, 2);
finish(local);
console.log(local.count, local.label, local.done, back === (local as Counter));

// Repeated string growth through += stays correct when a prefix is reused.
let s = "";
const parts: string[] = [];
for (let i = 0; i < 2000; i++) {
	s += "chunk " + i + " é😀 ";
	if (i % 500 === 0) parts.push(s);
}
const branch = parts[1] + "branch";
console.log(s.length, parts.map((p) => p.length).join(","), branch.slice(-12), parts[1].slice(-8));

// -0 survives JSON.parse and Number.
console.log(Object.is(JSON.parse("[-0]")[0], -0), Object.is(Number("-0"), -0));

// A value typed as a record that is an array at run time prints and compares
// as the array.
function parseAny<T = Record<string, unknown>>(text: string): T {
	return JSON.parse(text) as T;
}
const rec = parseAny("[1,[2]]");
console.log(rec, Array.isArray(rec), JSON.stringify(rec));
const isDeepEqual = (x: unknown, y: unknown): boolean => JSON.stringify(x) === JSON.stringify(y);
console.log(isDeepEqual(rec, [1, [2]]));
const num = parseAny("2");
console.log(num, JSON.stringify(num), isDeepEqual(num, 2));

// An array passed through an erased generic helper that returns it unchanged
// is still the same array.
function sameMapAll<T, U = T>(array: readonly T[], f: (x: T) => U): T[] | U[] {
    for (let i = 0; i < array.length; i++) {
        const mapped = f(array[i]);
        if (mapped !== array[i] as unknown) {
            const result = array.slice(0, i) as (T | U)[];
            result.push(mapped);
            for (i++; i < array.length; i++) result.push(f(array[i]));
            return result as U[];
        }
    }
    return array as T[];
}
interface Cell { v: number }
const cells: Cell[] = [{ v: 1 }, { v: 2 }];
const kept = sameMapAll(cells, c => c) as Cell[];
const bumped = sameMapAll(cells, c => c.v > 1 ? { v: 9 } : c) as Cell[];
console.log("view-identity", kept === cells, bumped === cells, bumped[1].v);
const rawCells: unknown[] = [cells[0], cells[1]];
const asCells1 = rawCells as Cell[];
const asCells2 = rawCells as Cell[];
console.log("view-compare", asCells1 === asCells2, asCells1 === (rawCells as Cell[]), asCells1 === cells);

// A generic helper that pushes into an array of a wider element type,
// called with an optional parameter omitted, adds to the caller's array.
function pushUnique<T>(array: T[], toAdd: T, same?: (a: T, b: T) => boolean): boolean {
    for (const x of array) if (same ? same(x, toAdd) : x === toAdd) return false;
    array.push(toAdd);
    return true;
}
type Shape = Cell | string;
const shapes: Shape[] = [];
pushUnique(shapes, cells[0]);
pushUnique(shapes, cells[0]);
pushUnique(shapes, "s");
console.log("push-into-wider", shapes.length);
