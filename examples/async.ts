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

// An async function's string result through an optional-string promise type.
{
	interface PastePrompt {
		showAuthorizationUrl(url: URL): void;
		promptForRedirectUrl?: (signal: AbortSignal) => Promise<string | undefined>;
	}
	async function runPrompt(p: PastePrompt): Promise<string> {
		p.showAuthorizationUrl(new URL("http://x/a?redirect_uri=http%3A%2F%2F127.0.0.1%3A1%2Fcb&state=s1"));
		const c = new AbortController();
		const fromUser = p.promptForRedirectUrl
			? p.promptForRedirectUrl(c.signal).then((input) => {
					if (!input?.trim()) throw new Error("cancelled");
					return "got " + input;
				})
			: Promise.reject(new Error("none"));
		return await Promise.race([fromUser, new Promise<string>(() => {})]);
	}
	let shownUrl: URL | undefined;
	const paste: PastePrompt = {
		showAuthorizationUrl: (url) => {
			shownUrl = url;
		},
		promptForRedirectUrl: async () => {
			const redirect = new URL(shownUrl?.searchParams.get("redirect_uri") ?? "");
			redirect.pathname = "/callback";
			redirect.search = `?code=code-1&state=${shownUrl?.searchParams.get("state")}`;
			return redirect.href;
		},
	};
	setTimeout(() => runPrompt(paste).then(console.log, (e) => console.log("err", e.message)), 20);
}

// A function typed as returning a promise that returns a plain value (as
// untyped code may): awaiting its result gives the value.
async function firstDecision(handlers: Array<(n: number) => Promise<{ ok: boolean }>>): Promise<string> {
	for (const h of handlers) {
		const r = await h(1);
		if (r.ok) return "decided";
	}
	return "undecided";
}
const plain: unknown = (n: number) => ({ ok: n > 0 });
firstDecision([plain as (n: number) => Promise<{ ok: boolean }>]).then((r) => console.log("plain handler", r));

// Heterogeneous Promise.all attaches handlers to every promise concurrently so
// simultaneous rejections do not trigger unhandled rejections.
(async () => {
	let rejA!: (e: Error) => void;
	let rejB!: (e: Error) => void;
	const pA = new Promise<number>((_, r) => { rejA = r; });
	const pB = new Promise<string>((_, r) => { rejB = r; });
	const all = Promise.all([pA, pB]);
	rejB(new Error("b-fail"));
	rejA(new Error("a-fail"));
	const msg = await all.then(() => "ok", (e: Error) => e.message);
	console.log("hetero-all-rej", msg);
})();

// TS 5.2 explicit resource management: `using` and `await using` dispose in LIFO order.
class SyncRes {
	constructor(private label: string, private out: string[]) {}
	[Symbol.dispose]() { this.out.push("cls:" + this.label); }
}
setTimeout(() => {
	(async () => {
		const out: string[] = [];
		async function run(fail: boolean) {
			using a = new SyncRes("a", out);
			await using b = {
				async [Symbol.asyncDispose]() {
					await Promise.resolve();
					out.push("obj:b");
				},
			};
			out.push("body:" + String(fail) + ":" + String(a !== null) + ":" + String(b !== null));
			if (fail) throw new Error("stop");
		}
		await run(false);
		try { await run(true); } catch (e: any) { out.push("caught:" + e.message); }
		console.log("using-lifo", out.join(","));
	})();
}, 40);
