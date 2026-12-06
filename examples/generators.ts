function* range(n: number): Generator<number> {
  for (let i = 0; i < n; i++) {
    yield i;
  }
}

function* delegated(): Generator<number> {
  yield 100;
  yield* range(3);
  yield 200;
}

const syncLog: string[] = [];
function* withCleanup(): Generator<number> {
  try {
    yield 1;
    yield 2;
    yield 3;
  } finally {
    syncLog.push("sync-finally");
  }
}

console.log("spread", [...range(4)], Array.from(delegated()));

const g = range(2);
const r1 = g.next();
const r2 = g.next();
const r3 = g.next();
console.log("next", r1.value, r1.done, r2.value, r2.done, r3.done);

for (const x of withCleanup()) {
  syncLog.push(`got:${x}`);
  if (x === 2) break;
}
syncLog.push("after-break");
console.log("sync-cleanup", syncLog.join(" "));

// Async generators & LLM-style event stream
interface TokenChunk {
  type: "token";
  text: string;
}
interface StreamDone {
  type: "done";
  total: number;
}
type StreamEvent = TokenChunk | StreamDone;

async function* subTokens(): AsyncGenerator<StreamEvent> {
  for (const w of ["hello", " ", "world"]) {
    await Promise.resolve();
    yield { type: "token", text: w };
  }
}

async function* llmStream(): AsyncGenerator<StreamEvent> {
  yield* subTokens();
  await Promise.resolve();
  yield { type: "done", total: 3 };
}

const asyncLog: string[] = [];
async function* asyncWithCleanup(): AsyncGenerator<number> {
  try {
    await Promise.resolve();
    yield 10;
    await Promise.resolve();
    yield 20;
    await Promise.resolve();
    yield 30;
  } finally {
    asyncLog.push("async-finally");
  }
}

async function* failingStream(): AsyncGenerator<string> {
  await Promise.resolve();
  yield "ok-1";
  await Promise.resolve();
  throw new Error("stream-err");
}

async function main(): Promise<void> {
  let text = "";
  let total = 0;
  for await (const ev of llmStream()) {
    switch (ev.type) {
      case "token":
        text += ev.text;
        break;
      case "done":
        total = ev.total;
        break;
    }
  }
  console.log("stream", text, total);

  for await (const n of asyncWithCleanup()) {
    asyncLog.push(`n:${n}`);
    if (n === 20) break;
  }
  asyncLog.push("after-async-break");
  console.log("async-cleanup", asyncLog.join(" "));

  const seen: string[] = [];
  try {
    for await (const s of failingStream()) {
      seen.push(s);
    }
  } catch (e) {
    if (e instanceof Error) {
      seen.push(`err:${e.message}`);
    }
  }
  console.log("failing-stream", seen.join(" "));
}

main();

// A Map's keys() iterator typed as an IterableIterator and walked by for-of.
interface ReadonlyColl<K> { keys(): IterableIterator<K>; readonly size: number }
function firstKeyOver<K>(coll: ReadonlyColl<K>, pred: (k: K) => boolean): K | undefined {
	const it = coll.keys();
	for (const k of it) { if (pred(k)) return k; }
	return undefined;
}
console.log("map-keys-iter", firstKeyOver(new Map([["a", 1], ["bb", 2], ["ccc", 3]]), k => k.length > 1), firstKeyOver(new Set([1, 2]), k => k > 5));
