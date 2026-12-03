console.log("core package init");

export const CORE_VERSION = "2.0";

export function formatTag(name: string, n: number): string {
  return `[${name}:${n}]`;
}

export class Bucket {
  private items: string[] = [];
  constructor(public title: string) {}
  add(s: string): number {
    return this.items.push(s);
  }
  header(): string {
    return this.title;
  }
  summary(): string {
    return `${this.header()}(${this.items.join(",")})`;
  }
}
