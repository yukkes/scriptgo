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
