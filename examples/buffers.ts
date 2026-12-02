// Buffer / Uint8Array / TextEncoder / TextDecoder / JSON
const enc = new TextEncoder();
const dec = new TextDecoder();

const u8 = enc.encode("Hello, 世界!");
console.log("u8", u8.length, u8.byteLength, u8[0], dec.decode(u8));

const sub = u8.subarray(0, 5);
console.log("sub", sub.length, dec.decode(sub));

const a = new Uint8Array([65, 66, 67]);
a[1] = 90;
const bytesOut: number[] = [];
for (const b of a) {
  bytesOut.push(b);
}
console.log("mut", a, bytesOut.join(","));

// JSON.parse & JSON.stringify
interface Payload {
  name: string;
  nums: number[];
  ok: boolean;
  opt?: string;
}

const payload: Payload = { name: "pi", nums: [1, 2, 3], ok: true };
const jsonStr = JSON.stringify(payload);
console.log("json", jsonStr);
console.log("pretty", JSON.stringify({ a: 1, b: [2, 3] }, null, 2));

const parsed = JSON.parse(jsonStr);
console.log("parsed", parsed.name, parsed.nums[1], parsed.ok);

// Invalid UTF-8 decodes to U+FFFD, one per maximal invalid subpart.
{
	const cases: number[][] = [[0xe2], [0xe2, 0x82], [0xe2, 0x82, 0x41], [0xf0, 0x9f, 0x98], [0xc0, 0x80], [0xed, 0xa0, 0x80], [0xff, 0x41], [0xf4, 0x90, 0x80, 0x80], [0xe6, 0x97, 0xa5]];
	for (const c of cases) {
		const s = new TextDecoder().decode(new Uint8Array(c));
		console.log(JSON.stringify(s), s.length);
	}
	const streaming = new TextDecoder();
	console.log(JSON.stringify(streaming.decode(new Uint8Array([0xe6, 0x97]), { stream: true }) + streaming.decode(new Uint8Array([0xa5]))));
}

// Typed array fill with start and end (negative counts from the end).
{
	const f = new Float32Array(6);
	const showF = () => {
		const out: number[] = [];
		for (let i = 0; i < f.length; i++) out.push(f[i]);
		return out.join(",");
	};
	f.fill(1.5, 1, 3);
	console.log(showF());
	f.fill(2, -2);
	console.log(showF());
	const u = new Uint8Array(5);
	u.fill(7, 2, -1);
	const out: number[] = [];
	for (let i = 0; i < u.length; i++) out.push(u[i]);
	console.log(out.join(","));
}
