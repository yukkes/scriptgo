import type { DerivedTag } from "./typecycle_b.ts";
export type { DerivedTag } from "./typecycle_b.ts";

export const BASE_ALIASES: Record<string, string> = { old: "new" };

export function acceptDerived(d: DerivedTag): string {
  return d.label;
}
