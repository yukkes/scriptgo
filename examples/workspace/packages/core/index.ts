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

// An interface with methods (a struct of function fields), used from
// another package: a method named like a Go-reserved field and an
// overloaded method.
export interface Terminal {
  write(s: string): void;
  error(s: string): void;
  interactive: boolean;
}
export interface Api {
  on(ev: "start", h: (n: number) => void): void;
  on(ev: "stop", h: (s: string) => void): void;
  emit(n: number): void;
}
export function makeTerminal(): Terminal {
  return { write: (s) => console.log("out:", s), error: (s) => console.log("err:", s), interactive: false };
}
export function makeApi(): Api {
  const hs: ((n: number) => void)[] = [];
  return {
    on(_ev: string, h: any) { hs.push(h); },
    emit(n: number) { for (const h of hs) h(n); },
  };
}
