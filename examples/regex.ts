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

// An unmatched optional group is undefined, and stays absent when passed
// on to an optional property or parameter.
{
	function parseSpec(spec: string): { name: string; version?: string } {
		const match = spec.match(/^(@?[^@]+(?:\/[^@]+)?)(?:@(.+))?$/);
		if (!match) return { name: spec };
		const name = match[1] ?? spec;
		const version = match[2];
		return { name, version };
	}
	for (const s of ["example", "example@1.2.3", "@scope/pkg", "@scope/pkg@latest"]) {
		const p = parseSpec(s);
		console.log(JSON.stringify(p), p.version ? "versioned" : "latest");
	}
	function tag(name: string, label?: string) { return label === undefined ? name : `${name}:${label}`; }
	const parts = "a".split(":");
	const label = parts[1];
	console.log(tag("x", label), String(label));
}

// \\s is JavaScript's whitespace; with u, \\d \\w \\b are ASCII.
{
	const reCases: [string, string, string][] = [
		["\\d", "u", "߀"], ["\\d", "", "߀"], ["\\D", "u", "߀"], ["\\w", "u", "é"], ["\\W", "u", "é"], ["\\w", "", "é"],
		["\\s", "u", "﻿"], ["\\s", "", " "], ["\\S", "", " "], ["^[\\s]+$", "u", "　 "], ["[\\d.]", "u", "٤"],
		["\\bé", "u", "aé"], ["\\bfoo\\b", "u", "a foo b"], ["\\Bo", "u", "foo"], ["^\\p{digit}+$", "u", "42"], ["^\\p{digit}+$", "u", "৪"],
	];
	for (const [p, f, s] of reCases) console.log(JSON.stringify(p), f, new RegExp(p, f).test(s));
	console.log("a b c".split(/\s/).length, "x﻿y".replace(/\s/g, "_"));
}
