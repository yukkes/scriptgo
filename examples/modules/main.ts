import { Circle, area, describeAll } from "./shapes.ts";
import * as shapesNs from "./shapes.ts";
import * as text from "./text.ts";
import counter from "./counter.ts";
import wrap, { label, renamedLocal, textNs, Circle as ReCircle } from "./reexport.ts";
import * as re from "./reexport.ts";
import { acceptDerived } from "./typecycle_a.ts";
import { DERIVED_LABELS } from "./typecycle_b.ts";

console.log("main runs after its imports");
const shapes = [new Circle(1), new Circle(2.5)];
console.log(describeAll(shapes), area(shapes[1]!).toFixedLike);
console.log(text.shout("modules"), text.helper(), label, renamedLocal);
console.log("count", counter.next(), counter.next());
console.log(wrap("ok"), textNs.shout("ns"), re.textNs.shout("nested"), new shapesNs.Circle(3).radius, new ReCircle(4).radius);

// A namespace import used as a value: one object per module, its exports as
// members.
const registry: Record<string, unknown> = { text, again: text };
const ns = registry.text as Record<string, unknown>;
console.log(
  registry.text === registry.again,
  Object.keys(ns).sort().join(","),
  (ns.shout as (s: string) => string)("dyn"),
  (ns.identity as (x: number) => number)(7),
  (ns.tagValue as (x: string) => { value: string })("ok").value,
);
console.log("type-only-cycle", DERIVED_LABELS.join(","), acceptDerived({ label: "ok" }));

// A local function named like an imported one it calls through an alias.
import { shout as outerShout } from "./text.ts";
function loud(s: string) {
	function shout(x: string) { return "<" + outerShout(x) + ">"; }
	return shout(s);
}
console.log("local-shadow", loud("hey"));
console.log("ns-erased-generic", text.firstHit([1, 2, 3], n => (n < 2 ? "skip" : n > 2 ? "big" + n : undefined)));
