console.log("text evaluated");

export function shout(s: string): string {
  return s.toUpperCase() + "!";
}

export function helper(): string {
  return "text-helper";
}

export function identity<T>(x: T): T {
  return x;
}

export function tagValue<T, _Meta = unknown>(x: T): { value: T } {
  return { value: x };
}

// A generic function Go cannot keep generic (T only in a callback's result).
export function firstHit<T>(items: number[], cb: (n: number) => T | "skip" | undefined): T | undefined {
	for (const n of items) {
		const r = cb(n);
		if (r !== undefined && r !== "skip") return r;
	}
	return undefined;
}
