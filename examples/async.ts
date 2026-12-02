const trace: string[] = [];

async function step(name: string, val: number): Promise<number> {
  trace.push(`enter:${name}`);
  await Promise.resolve();
  trace.push(`after:${name}`);
  return val * 2;
}

async function failing(): Promise<number> {
  await Promise.resolve();
  throw new Error("async-boom");
}

function delay(ms: number, label: string): Promise<string> {
  return new Promise<string>((resolve) => {
    setTimeout(() => resolve(label), ms);
  });
}

async function main(): Promise<void> {
  // Exact microtask vs timer vs sync preamble ordering
  setTimeout(() => trace.push("timeout"), 0);
  const cancelled = setTimeout(() => trace.push("should-not-run"), 0);
  clearTimeout(cancelled);

  queueMicrotask(() => trace.push("microtask-1"));
  const p = step("A", 21);
  trace.push("sync-after-call");

  const res = await p;
  trace.push(`got:${res}`);

  // Promise.all & chaining
  const all = await Promise.all([step("B", 1), step("C", 2)]);
  console.log("all", all);

  const chained = await Promise.resolve(3)
    .then((x) => x + 1)
    .then((x) => step("D", x));
  console.log("chained", chained);

  // Error handling in async/await
  try {
    await failing();
  } catch (e) {
    if (e instanceof Error) {
      console.log("caught", e.message);
    }
  } finally {
    console.log("async-finally");
  }

  // Promise.allSettled & timers
  const settled = await Promise.allSettled([Promise.resolve(10), failing()]);
  console.log("settled", settled.length, settled[0].status, settled[1].status);

  const delayed = await delay(5, "done-timer");
  console.log("timer", delayed);

  // AbortController / AbortSignal
  const ac = new AbortController();
  let abortNotified = false;
  ac.signal.addEventListener("abort", () => {
    abortNotified = true;
  });
  console.log("before-abort", ac.signal.aborted, abortNotified);
  ac.abort("user-cancelled");
  console.log("after-abort", ac.signal.aborted, abortNotified, ac.signal.reason);
  try {
    ac.signal.throwIfAborted();
  } catch (e) {
    console.log("throwIfAborted", e);
  }

  console.log("trace", trace.join(" "));
}

main();

// An async function without a result that returns a promise waits for it.
async function waitMs(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}
const laterMs = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));
async function chained(): Promise<void> {
	return laterMs(5);
}
const arrowChained = async (): Promise<void> => laterMs(5);
(async () => {
	const order: string[] = [];
	setTimeout(() => order.push("t10"), 10);
	await waitMs(20);
	order.push("after wait");
	setTimeout(() => order.push("t2"), 2);
	await chained();
	order.push("after chain");
	setTimeout(() => order.push("t1"), 1);
	await arrowChained();
	order.push("after arrow");
	console.log(order.join(","));
})();

// A catch handler whose result widens the promise's type.
(async () => {
	async function failing(): Promise<void> {
		throw new Error("boom");
	}
	async function fine(): Promise<void> {}
	const caught = await failing().catch((err: Error) => err);
	console.log(caught instanceof Error, (caught as Error).message);
	const none = await fine().catch((err: Error) => err);
	console.log(none === undefined);
	const n = await Promise.resolve(1).catch(() => "fallback");
	console.log(n);
	const s = await Promise.reject<number>(new Error("x")).catch(() => "fallback");
	console.log(s);
})();
