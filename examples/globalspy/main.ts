/// <reference path="./node.d.ts" />
// Members of built-in globals replaced at run time (as test code does with
// vi.spyOn(Math, "random") or mock.method).
import { mock } from "node:test";

function roll(): number {
	return Math.floor(Math.random() * 6) + 1;
}

mock.method(Math, "random", () => 0.999);
console.log(roll());
mock.restoreAll();
const r = roll();
console.log(r >= 1 && r <= 6);

mock.method(JSON, "parse", (text: string) => ({ replaced: text }));
console.log(JSON.stringify(JSON.parse("{}")));
mock.restoreAll();
console.log(JSON.stringify(JSON.parse('{"a":1}')));

mock.method(Date, "now", () => 42);
console.log(Date.now(), new Date(0).getTime(), new Date(0) instanceof Date);
mock.restoreAll();
console.log(Date.now() > 42);

// mock.timers: only setTimeout faked, on a clock the code advances.
const fired: string[] = [];
mock.timers.enable({ apis: ["setTimeout"] });
setTimeout(() => fired.push("a"), 50);
setTimeout(() => fired.push("b"), 100);
mock.timers.tick(60);
console.log(fired.join(","), Date.now() > 1_000_000);
mock.timers.tick(40);
console.log(fired.join(","));
mock.timers.reset();
setTimeout(() => console.log("real timer"), 1);

// A member of an imported module object, replaced: calls through the
// module see the replacement.
import fs from "node:fs";
function hasConfig(path: string): boolean {
	return fs.existsSync(path);
}
console.log(hasConfig("/definitely/not/here"));
mock.method(fs, "existsSync", (p: string) => p.endsWith("here"));
console.log(hasConfig("/definitely/not/here"), hasConfig("/x"));
mock.restoreAll();
console.log(hasConfig("/definitely/not/here"));

// A static method of a built-in class (AbortSignal.timeout), replaced.
{
	const made: AbortController[] = [];
	mock.method(AbortSignal, "timeout", () => {
		const c = new AbortController();
		made.push(c);
		return c.signal;
	});
	const s = AbortSignal.timeout(1000);
	made[0].abort();
	console.log(made.length, s.aborted);
	mock.restoreAll();
	console.log(AbortSignal.timeout(1000).aborted, made.length);
}
console.log(AbortSignal.name, new AbortController().signal instanceof AbortSignal);

// A global function replaced on globalThis (vi.spyOn(globalThis,
// "setTimeout")): calls anywhere in the program go through the replacement,
// which here records the delay and calls the original.
{
	const delays: number[] = [];
	const realSetTimeout = globalThis.setTimeout;
	mock.method(globalThis, "setTimeout", (fn: () => void, ms?: number) => {
		delays.push(ms ?? 0);
		return realSetTimeout(fn, ms);
	});
	setTimeout(() => console.log("spied timer fired", delays.join(",")), 5);
	setTimeout(() => {}, 1);
	mock.restoreAll();
	setTimeout(() => console.log("after restore", delays.join(",")), 10);
}

// process members replaced on the process object.
{
	const exits: number[] = [];
	mock.method(process, "exit", (code?: number) => {
		exits.push(code ?? 0);
	});
	const events: string[] = [];
	mock.method(process, "once", (event: string) => {
		events.push(event);
		return process;
	});
	process.exit(3);
	process.once("SIGCONT", () => {});
	mock.restoreAll();
	console.log("process spies", exits.join(","), events.join(","));
}

// A mock function held in a typed field is still the mock.
{
	const fn = mock.fn(() => 7);
	const holder: { cb: () => number } = { cb: fn };
	holder.cb();
	holder.cb();
	console.log("mock in field", fn.mock.callCount(), holder.cb === fn);
}

// Each console method replaced on the console object is the one its calls
// use (warn, info and debug included).
const seen: string[] = [];
const con: Record<string, unknown> = console as unknown as Record<string, unknown>;
const saved = { warn: con.warn, info: con.info, debug: con.debug, error: con.error };
for (const m of ["warn", "info", "debug", "error"]) {
	con[m] = (...args: unknown[]) => seen.push(m + ":" + args.join(" "));
}
console.warn("w", 1);
console.info("i");
console.debug("d");
console.error("e");
Object.assign(con, saved);
console.log(seen.join("|"));

// Static class method replaced via mock.method, and spying through a loose cast.
class Factory {
	static create(tag: string): string {
		return `real:${tag}`;
	}
	private secret(): string {
		return "real-secret";
	}
	run(): string {
		return this.secret();
	}
}
console.log("static-before", Factory.create("a"));
mock.method(Factory, "create", (tag: string) => `mock:${tag}`);
console.log("static-mocked", Factory.create("a"));
mock.restoreAll();
console.log("static-restored", Factory.create("a"));

const f = new Factory();
mock.method(f as unknown as { secret: () => string }, "secret", () => "mock-secret");
console.log("cast-spy", f.run());
mock.restoreAll();
console.log("cast-restored", f.run());
