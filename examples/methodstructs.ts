// Interfaces with methods become structs of function fields; values read
// dynamically (any), through getters, spreads and overloads keep working.
interface UI {
	notify(msg: string): void;
	select(t: string): Promise<string | undefined>;
	confirm(t: string): Promise<boolean>;
	label?: string;
}
interface Api {
	on(ev: "a", h: (x: number) => void): void;
	on(ev: "b", h: (x: string) => void): void;
	reg(p: string): void;
	reg(n: string, c: number): void;
	run(): void;
}
interface Out {
	write(s: string): void;
	error(s: string): void;
	flag: boolean;
}
const noop: UI = {
	notify: (m) => console.log("notify", m),
	select: async () => undefined,
	confirm: async () => false,
};
function wrap(ui: UI): UI {
	return { ...ui, select: (t) => ui.select(t) };
}
interface Ctx {
	ui: UI;
	isIdle(): boolean;
	extra(): string;
}
let current = noop;
function makeCtx() {
	return { get ui() { return wrap(current); }, isIdle: () => true };
}
const ctx: Ctx = { ...makeCtx(), extra: () => "x" };
const dyn: any = ctx.ui;
console.log(typeof dyn.notify, typeof dyn.select, "notify" in dyn, Object.keys(dyn).join(","));
dyn.notify("dyn");
const anyCtx: any = ctx;
console.log(typeof anyCtx.ui.notify, anyCtx.isIdle(), anyCtx.extra());

function useOut(o: Out) { o.write("w"); o.error("e"); }
useOut({ write: (s) => console.log("write", s), error: (s) => console.log("error", s), flag: true });
const handlers: any[] = [];
function ext(api: Api) {
	api.on("a", (x) => console.log("a", x));
	api.reg("p");
	api.reg("n", 2);
	api.run();
}
ext({
	on(ev: string, h: any) { handlers.push(h); console.log("on", ev); },
	reg(...a: any[]) { console.log("reg", a.length); },
	run() { console.log("run"); handlers[0](1); },
});
