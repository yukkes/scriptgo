console.log("text evaluated");

export function shout(s: string): string {
  return s.toUpperCase() + "!";
}

export function helper(): string {
  return "text-helper";
}
