class Point {
  constructor(
    public x: number,
    public y: number,
  ) {}
}

const { x, y } = new Point(3, 4);
const [first, second = "two", , fourth] = ["one", undefined, "three", "four"] as (string | undefined)[];
console.log(x, y, first, second, fourth);

function norm({ x, y }: Point): number {
  return Math.sqrt(x * x + y * y);
}
console.log(norm(new Point(6, 8)));

const options: { name?: string; size?: number } = { size: 3 };
const { name: label = "anon", size: count = 1 } = options;
console.log(label, count);

function pairs(list: number[][]): string {
  const out: string[] = [];
  for (const pair of list) {
    const [a, b] = pair;
    out.push(`${a}+${b}=${a + b}`);
  }
  return out.join(" ");
}
console.log(pairs([[1, 2], [30, 40]]));

{
  const makeSelfRef = (cb: () => void) => ({ runner: { ping: () => "pong" }, trigger: cb });
  const results: string[] = [];
  const { runner, trigger } = makeSelfRef(() => { results.push(runner.ping()); });
  trigger();
  console.log("selfref", results.join(","));

  // Array destructuring of a dynamic-length array preserves undefined when tested.
  const checkArgs = (args: string[]) => {
    const [head, ...rest] = args;
    return `${head === undefined ? "missing" : head}:${rest.length}`;
  };
  console.log("arr-undef", checkArgs([]), checkArgs(["only"]), checkArgs(["a", "b"]));
}

// Top-level array destructuring with optional element type.
const [topOpt]: (string | undefined)[] = [undefined];
const [topMiss] = [] as string[];
console.log("top-arr-undef", topOpt === undefined, topMiss === undefined);
