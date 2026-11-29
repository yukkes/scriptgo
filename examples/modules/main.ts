import { Circle, area, describeAll } from "./shapes.ts";
import * as shapesNs from "./shapes.ts";
import * as text from "./text.ts";
import counter from "./counter.ts";
import wrap, { label, renamedLocal, textNs, Circle as ReCircle } from "./reexport.ts";
import * as re from "./reexport.ts";

console.log("main runs after its imports");
const shapes = [new Circle(1), new Circle(2.5)];
console.log(describeAll(shapes), area(shapes[1]!).toFixedLike);
console.log(text.shout("modules"), text.helper(), label, renamedLocal);
console.log("count", counter.next(), counter.next());
console.log(wrap("ok"), textNs.shout("ns"), re.textNs.shout("nested"), new shapesNs.Circle(3).radius, new ReCircle(4).radius);
