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
