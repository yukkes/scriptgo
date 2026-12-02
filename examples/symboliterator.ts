const seg = new Intl.Segmenter(undefined, { granularity: "word" });
const segments = seg.segment("hello world.");
const it = segments[Symbol.iterator]();
let n = it.next();
const out: string[] = [];
while (!n.done) {
	out.push(`${n.value.segment}:${n.value.isWordLike}`);
	n = it.next();
}
console.log(out.join("|"));
const arr = [1, 2, 3];
const ai = arr[Symbol.iterator]();
console.log(ai.next().value, ai.next().value);

// Symbol-keyed properties: not in Object.keys or JSON, distinct per symbol.
const tagA = Symbol("tag");
const tagB = Symbol("tag");
const tagged: Record<string | symbol, unknown> = { plain: 1, [tagA]: "a" };
const parsed: any = JSON.parse('{"b":2}');
parsed[tagA] = "pa";
parsed[tagB] = "pb";
console.log(Object.keys(tagged), Object.keys(parsed), JSON.stringify(parsed), tagged[tagA], parsed[tagA], parsed[tagB]);
console.log(Object.getOwnPropertySymbols(tagged).length, Object.getOwnPropertySymbols(parsed).map(String), Object.getOwnPropertySymbols({}).length);
console.log(tagA in parsed, tagB in tagged, { ...parsed }[tagB]);
console.log(tagged);
