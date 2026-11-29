const date = /(?<year>\d{4})-(?<month>\d{2})-(\d{2})/;

console.log(date.test("on 2026-11-29"), date.test("no date"));
const m = "release 2026-11-29 done".match(date);
if (m) console.log(m[0], m[3], m.index, m.length);

const words = "one two  three".split(/\s+/);
console.log(words, "a1b22c333".split(/\d+/), "a,b;c".split(/([,;])/));

console.log("2026-11-29".replace(/(\d+)-(\d+)-(\d+)/, "$3/$2/$1"), "aaa".replace(/a/g, "b"));
console.log("hello world".replace(/o/g, (s) => s.toUpperCase()));
console.log("x=1, y=22".replace(/(\w)=(\d+)/g, (all: string, name: string, value: string) => `${name}:${value.length}`));

const all = "cat bat rat".match(/[a-z]at/g);
console.log(all);

const re = /\d+/g;
const text = "a1 b22 c333";
let found = re.exec(text);
const seen: string[] = [];
while (found !== null) {
  seen.push(String(found[0]) + "@" + String(re.lastIndex));
  found = re.exec(text);
}
console.log(seen.join(" "));

console.log("héllo wörld".search(/w/), "日本語テキスト".replace(/テ/, "[te]"));
console.log(new RegExp("^b", "i").test("Banana"), /x/i.source);
