class Item {
  constructor(
    public name: string,
    public next: Item | undefined,
  ) {}

  label(): string {
    return `<${this.name}>`;
  }

  get padded(): string {
    return `  ${this.name}  `;
  }
}

function describe(item: Item | undefined): string {
  const name = item?.name ?? "none";
  const nextName = item?.next?.name ?? "-";
  const label = item?.label() ?? "no label";
  const trimmed = item?.padded.trim() ?? "empty";
  return `${name} ${nextName} ${label} ${trimmed}`;
}

const tail = new Item("tail", undefined);
const head = new Item("head", tail);
console.log(describe(head));
console.log(describe(tail));
console.log(describe(undefined));

function first(xs: number[] | undefined): number {
  return xs?.[0] ?? -1;
}
console.log(first([7, 8]), first(undefined), first([]));

let callback: ((n: number) => number) | undefined;
console.log(callback?.(2) ?? "no callback");
callback = (n) => n * 10;
console.log(callback?.(2));

const config: { title?: string } = { title: "pi" };
console.log(config.title?.toUpperCase(), ({} as { title?: string }).title?.length);

// Optional chains and conditional assignments written as if statements:
// the object is evaluated once and the rest only when it is there.
{
	interface Node2 { name: string; next?: Node2; visit?: () => void }
	let calls = 0;
	const get = (n: Node2 | undefined) => {
		calls++;
		return n;
	};
	const tail: Node2 = { name: "tail", visit: () => console.log("visited tail") };
	const head: Node2 = { name: "head", next: tail };
	const n1 = get(head)?.next?.name;
	const n2 = get(tail)?.next?.name;
	get(tail)?.visit?.();
	get(head)?.visit?.();
	function nextName(n?: Node2): string | undefined {
		return get(n)?.next?.name;
	}
	let label = "none";
	label = get(undefined)?.name ?? "fallback";
	let count = 0;
	count = calls > 3 ? calls : -1;
	console.log(n1, n2, nextName(head), nextName(undefined), label, count, calls);

	// Side-effecting optional chain / numeric expression in a boolean condition is evaluated once.
	const bag = new Map<string, number>([["a", 1]]);
	const deleted = !bag?.delete("a");
	let numCalls = 0;
	const nextNum = (): number => { numCalls++; return 3; };
	const numOk = nextNum() ? "yes" : "no";
	console.log("once-truthy", deleted, bag.size, numOk, numCalls);
}
