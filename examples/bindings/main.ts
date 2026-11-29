import { match, filterMatch, Matcher, VERSION } from "mini-glob";
import * as glob from "mini-glob";

console.log("version", VERSION, glob.VERSION);
console.log("match", match("*.ts", "main.ts"), match("*.ts", "main.go"), glob.match("a?c", "abc"));
console.log("filter", filterMatch("*.ts", ["a.ts", "b.go", "c.ts"]));

const m = new Matcher("src/*.ts");
console.log("matcher", m.pattern, m.test("src/index.ts"), m.test("lib/index.ts"));
