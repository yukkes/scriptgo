export { shout } from "./text.ts";
export * from "./shapes.ts";
export * as textNs from "./text.ts";
export const label = "re-exported";
const localVal = "local-renamed";
export { localVal as renamedLocal };
export default function (s: string): string {
  return `[${s}]`;
}
