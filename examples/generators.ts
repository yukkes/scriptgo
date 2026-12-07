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

// A throw inside a generator reaches the caller of next(); the generator is
// done afterwards. Leaving a for-of early runs finally blocks; a throw from
// one reaches the loop. Generators driving generators.
function* failing(): Generator<number> {
	yield 1;
	throw new Error("gen-boom");
}
const fg = failing();
const fgLog: string[] = [String(fg.next().value)];
try { fg.next(); } catch (e) { fgLog.push((e as Error).message); }
fgLog.push(String(fg.next().done));
console.log("gen-throw", fgLog.join(","));

function* finallyThrows(): Generator<number> {
	try { yield 1; yield 2; } finally { throw new Error("finally-boom"); }
}
try {
	for (const v of finallyThrows()) { if (v === 1) break; }
	console.log("gen-finally no throw");
} catch (e) { console.log("gen-finally", (e as Error).message); }

function* inner(n: number): Generator<number> { for (let i = 0; i < n; i++) yield i; }
function* outer(): Generator<string> {
	for (const a of inner(3)) {
		for (const b of inner(a)) yield a + ":" + b;
	}
}
console.log("gen-nested", [...outer()].join(" "));
let early = "";
for (const v of outer()) { early += v; if (v === "2:0") break; }
console.log("gen-nested-break", early);

// Generator .return() and .throw()
function makeFinGen(): Generator<number, any> {
	return (function* () {
		try {
			yield 1;
			yield 2;
		} finally {
			console.log("fin");
		}
	})();
}
const itRet = makeFinGen();
console.log("ret-1", JSON.stringify(itRet.next()));
console.log("ret-2", JSON.stringify(itRet.return(9)));
console.log("ret-3", JSON.stringify(itRet.next()));
console.log("ret-4", JSON.stringify(itRet.return(5)));
console.log("ret-5", JSON.stringify(itRet.return(undefined)));
const itVoid: Generator<number, void> = range(3);
itVoid.next();
console.log("ret-void", JSON.stringify(itVoid.return()));

const itUnstarted = makeFinGen();
console.log("ret-unstarted", JSON.stringify(itUnstarted.return(42)), JSON.stringify(itUnstarted.next()));

function* finallyYields(): Generator<number, any> {
	try {
		yield 1;
		yield 2;
	} finally {
		try {
			yield 99;
		} catch (e) {
			console.log("fin-caught", e);
			yield 100;
		}
	}
}
const itFY = finallyYields();
console.log("fy-1", JSON.stringify(itFY.next()));
console.log("fy-2", JSON.stringify(itFY.return(7)));
console.log("fy-3", JSON.stringify(itFY.throw("boom")));
console.log("fy-4", JSON.stringify(itFY.next()));

function* catchable(): Generator<number, string | void> {
	try {
		yield 1;
		yield 2;
	} catch (e) {
		console.log("gen-caught", e);
		yield 3;
	} finally {
		console.log("gen-catch-fin");
	}
}
const itCatch = catchable();
console.log("throw-1", JSON.stringify(itCatch.next()));
console.log("throw-2", JSON.stringify(itCatch.throw("err1")));
console.log("throw-3", JSON.stringify(itCatch.next()));

const itEarlyThrow = catchable();
try {
	itEarlyThrow.throw("early-err");
} catch (e) {
	console.log("throw-early", e);
}
console.log("throw-early-after", JSON.stringify(itEarlyThrow.next()));

const itRetStr = catchable();
itRetStr.next();
const rStr = itRetStr.return("bye");
console.log("ret-str", rStr.value, rStr.done, JSON.stringify(rStr));

const itOpt: Iterator<number> = makeFinGen();
itOpt.next();
console.log("ret-opt", JSON.stringify(itOpt.return?.(11)));

async function testAsyncReturnThrow(): Promise<void> {
	async function* agFin(): AsyncGenerator<number, any> {
		try {
			yield 1;
			yield 2;
		} finally {
			console.log("afin");
		}
	}
	const a1 = agFin();
	console.log("aret-1", JSON.stringify(await a1.next()));
	console.log("aret-2", JSON.stringify(await a1.return(9)));
	console.log("aret-3", JSON.stringify(await a1.next()));
	console.log("aret-4", JSON.stringify(await a1.return(5)));

	async function* agCatch(): AsyncGenerator<number, any> {
		try {
			yield 1;
			yield 2;
		} catch (e) {
			console.log("acaught", e);
			yield 3;
		} finally {
			console.log("acatch-fin");
		}
	}
	const a2 = agCatch();
	console.log("athrow-1", JSON.stringify(await a2.next()));
	console.log("athrow-2", JSON.stringify(await a2.throw("aerr")));
	console.log("athrow-3", JSON.stringify(await a2.next()));

	const a3 = agCatch();
	try {
		await a3.throw("aearly");
	} catch (e) {
		console.log("athrow-early", e);
	}
	console.log("athrow-early-after", JSON.stringify(await a3.next()));
}
testAsyncReturnThrow();
