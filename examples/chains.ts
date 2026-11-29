class Item {
  constructor(
    public name: string,
    public next: Item | undefined,
  ) {}

  label(): string {
    return `<${this.name}>`;
  }
}

function describe(item: Item | undefined): string {
  const name = item?.name ?? "none";
  const nextName = item?.next?.name ?? "-";
  const label = item?.label() ?? "no label";
  return `${name} ${nextName} ${label}`;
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
