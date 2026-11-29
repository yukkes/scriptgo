import { helper } from "./text.ts";

console.log("shapes evaluated");

export class Circle {
  constructor(public radius: number) {}
}

export interface Area {
  value: number;
  toFixedLike: string;
}

export function area(c: Circle): Area {
  const value = Math.PI * c.radius * c.radius;
  return { value, toFixedLike: String(Math.round(value * 100) / 100) };
}

export function describeAll(cs: Circle[]): string {
  return cs.map((c) => `r=${c.radius}`).join(", ") + " " + helper();
}
