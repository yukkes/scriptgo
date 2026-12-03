// Leaving a for-of / for await loop early (return, throw, break) closes the
// iterator: a generator's finally runs before the loop's function goes on.
// Error subclass instances keep their class when held as a plain Error.

function* numbers(tag: string): Generator<number> {
	try {
		yield 1;
		yield 2;
		yield 3;
	} finally {
		console.log("sync finally", tag);
	}
}

async function* ticks(tag: string): AsyncGenerator<number> {
	try {
		for (let i = 1; ; i++) {
			await Promise.resolve();
			yield i;
		}
	} finally {
		console.log("async finally start", tag);
		await Promise.resolve();
		console.log("async finally end", tag);
	}
}

function firstEven(): number {
	for (const x of numbers("return")) {
		if (x % 2 === 0) return x * 10;
	}
	return -1;
}

async function nested(): Promise<number> {
	for await (const x of ticks("outer")) {
		for await (const y of ticks("inner")) {
			try {
				if (y === 2) return x + y;
			} finally {
				console.log("try finally", y);
			}
		}
	}
	return -1;
}

async function throwing(): Promise<void> {
	for await (const x of ticks("throw")) {
		if (x === 2) throw new Error("boom");
	}
}

async function breaking(): Promise<string> {
	for await (const x of ticks("break")) {
		if (x === 1) break;
	}
	return "after break";
}

class RetryDelayExceededError extends Error {}
class BaseError extends Error {
	constructor(message: string) {
		super(message);
		this.name = "BaseError";
	}
}
class DerivedError extends BaseError {}

function check(delay: number): number {
	if (delay > 1000) throw new RetryDelayExceededError(`delay ${delay}`);
	return delay;
}

async function main(): Promise<void> {
	console.log(firstEven());
	console.log(await nested());
	try {
		await throwing();
	} catch (e) {
		console.log("caught", (e as Error).message);
	}
	console.log(await breaking());

	let last: Error | undefined;
	try {
		check(2000);
	} catch (e) {
		last = e instanceof Error ? e : new Error(String(e));
	}
	console.log(last instanceof RetryDelayExceededError, last?.message);
	try {
		throw last;
	} catch (e) {
		console.log("rethrown keeps class", e instanceof RetryDelayExceededError);
	}
	const errors: Error[] = [new DerivedError("d"), new BaseError("b"), new Error("e")];
	for (const err of errors) {
		console.log(err.name, err instanceof DerivedError, err instanceof BaseError, err instanceof Error);
	}
}

main();

// An object passed as an AsyncIterable is still the object: its other
// members are reachable from the parameter.
class Feed {
	private items = [1, 2, 3];
	async *[Symbol.asyncIterator](): AsyncIterator<number> {
		for (const i of this.items) yield i;
	}
	total(): number {
		return 6;
	}
}
async function drain(source: AsyncIterable<number>): Promise<string> {
	let sum = 0;
	for await (const n of source) sum += n;
	const withTotal = source as { total?: () => number };
	return `${sum} ${typeof withTotal.total === "function" ? withTotal.total() : "none"}`;
}
drain(new Feed()).then((r) => console.log("iterable members", r));
