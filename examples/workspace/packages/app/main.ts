import { CORE_VERSION, formatTag, Bucket } from "../core/index.ts";

console.log("app start", CORE_VERSION);
console.log(formatTag("pi", 42));
const b = new Bucket("tasks");
b.add("parse");
b.add("emit");
console.log(b.title, b.summary());

class FancyBucket extends Bucket {
  override header(): string {
    return `[${super.header()}]`;
  }
}
const fb = new FancyBucket("sub");
fb.add("x");
console.log("ws-override", fb.summary());
