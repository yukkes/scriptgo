import { BASE_ALIASES } from "./typecycle_a.ts";

export interface DerivedTag {
  label: string;
}

export const DERIVED_LABELS: string[] = Object.entries(BASE_ALIASES).map(([k, v]) => `${k}->${v}`);
