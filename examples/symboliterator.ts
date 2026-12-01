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
