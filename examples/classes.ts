class Point {
  constructor(
    public x: number,
    public y: number,
  ) {}

  get norm(): number {
    return Math.sqrt(this.x * this.x + this.y * this.y);
  }

  add(other: Point): Point {
    return new Point(this.x + other.x, this.y + other.y);
  }

  static origin(): Point {
    return new Point(0, 0);
  }
}

class Inventory {
  private counts = new Map<string, number>();
  items: string[] = [];

  addItem(name: string, count: number): void {
    const before = this.counts.has(name) ? this.lookup(name) : 0;
    this.counts.set(name, before + count);
    if (!this.items.includes(name)) this.items.push(name);
  }

  lookup(name: string): number {
    let found = 0;
    for (const [key, value] of this.counts) {
      if (key === name) found = value;
    }
    return found;
  }

  summary(): string {
    const parts: string[] = [];
    for (const [key, value] of this.counts) parts.push(`${key}:${value}`);
    return parts.join(" ");
  }
}

const p = new Point(3, 4).add(Point.origin());
console.log(p, p.norm);
const inv = new Inventory();
inv.addItem("apple", 2);
inv.addItem("pear", 1);
inv.addItem("apple", 5);
console.log(inv.summary(), inv.items, inv.lookup("apple"));
