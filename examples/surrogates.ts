// Lone UTF-16 surrogates: strings built one code unit at a time, joined
// back into characters, and what leaves the program.

function copyUnits(s: string): string {
	let out = "";
	for (let i = 0; i < s.length; i++) {
		out += s[i];
	}
	return out;
}

function parseArgs(input: string): string[] {
	const args: string[] = [];
	let current = "";
	for (let i = 0; i < input.length; i++) {
		const char = input[i];
		if (char === " ") {
			if (current) args.push(current);
			current = "";
		} else {
			current += char;
		}
	}
	if (current) args.push(current);
	return args;
}

const s = "a🎉b 😀 x";
const copy = copyUnits(s);
console.log(copy, copy === s, copy.length);
console.log(JSON.stringify(parseArgs("go 🎉 now")), parseArgs("🎉")[0] === "🎉");

const hi = "🎉"[0];
const lo = "🎉".charAt(1);
console.log(hi.length, hi.charCodeAt(0).toString(16), lo.charCodeAt(0).toString(16));
console.log(hi + lo === "🎉", `${hi}${lo}` === "🎉", [hi, lo].join("") === "🎉");
console.log(String.fromCharCode(0xd83d) + String.fromCharCode(0xde00));
console.log("🎉".split("").length, "🎉".split("").join(""));
console.log([..."a🎉"].length, "x🎉".slice(1, 2).length, "x🎉".indexOf("🎉"));
console.log(hi.isWellFormed(), "🎉".isWellFormed());

// JSON keeps a lone surrogate as an escape.
console.log(JSON.stringify(hi), JSON.stringify({ k: lo + "!" }));
const back = JSON.parse('"\\ud83c"');
console.log(back === hi, JSON.parse('"\\ud83c\\udf89"') === "🎉", (JSON.parse('"\\ud83c"') + lo) === "🎉");

// Output turns a lone surrogate into U+FFFD.
console.log("[" + hi + "]");
console.log(Array.from(new TextEncoder().encode(hi)).join(","), new TextEncoder().encode(lo).length);

// Hangul shares the lead byte with surrogates in UTF-8 and is not one.
const k = "한국어";
console.log(copyUnits(k) === k, k.length, k.split("").join("-"));

// A one-character pattern without the u flag replaces each surrogate half.
const astral = "a\u{1F622}b\u{10FFFF}";
console.log("per-unit-replace", astral.replace(/[^\u0000-\u007F]/g, ch => "\\u" + ch.charCodeAt(0).toString(16).toUpperCase()));
