import { Circle, area, describeAll } from "./shapes.ts";
import * as text from "./text.ts";
import counter from "./counter.ts";
import { label } from "./reexport.ts";

console.log("main runs after its imports");
const shapes = [new Circle(1), new Circle(2.5)];
console.log(describeAll(shapes), area(shapes[1]!).toFixedLike);
console.log(text.shout("modules"), text.helper(), label);
console.log("count", counter.next(), counter.next());
