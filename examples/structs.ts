interface Point2D {
  x: number;
  y: number;
}

interface Point3D {
  x: number;
  y: number;
  z: number;
}

interface Config {
  host: string;
  port?: number;
  debug?: boolean;
}

interface ListNode {
  val: number;
  next?: ListNode;
}

function distSq(p: Point2D): number {
  return p.x * p.x + p.y * p.y;
}

function formatConfig(c: Config): string {
  const port = c.port ?? 8080;
  const dbg = c.debug === undefined ? "off" : c.debug ? "on" : "false";
  return `${c.host}:${port} (${dbg})`;
}

// Named interfaces, structural typing, optional primitive fields
const p2: Point2D = { x: 3, y: 4 };
const p3: Point3D = { x: 5, y: 12, z: 99 };
console.log(distSq(p2), distSq(p3), p2);

// Anonymous inline object type
function scaleInline(v: { x: number; y: number }, k: number): { x: number; y: number } {
  return { x: v.x * k, y: v.y * k };
}
console.log(scaleInline(p2, 2));

// Optional fields & rt.Opt
const c1: Config = { host: "localhost" };
const c2: Config = { host: "example.com", port: 443, debug: true };
console.log(formatConfig(c1), "|", formatConfig(c2));
console.log(c1, c2);

// Object spread on structs & records
const c3: Config = { ...c1, port: 9000 };
const c4: Config = { ...c2, debug: false };
console.log(formatConfig(c3), "|", formatConfig(c4));

const r1: Record<string, number> = { a: 1, b: 2 };
const r2: Record<string, number> = { ...r1, b: 20, c: 3 };
console.log(r2);

// Object and array rest destructuring
const { x, ...yz } = p3;
console.log("rest-struct", x, yz.y, yz.z, yz);
const { a, ...restRec } = r2;
console.log("rest-rec", a, restRec);
const [head, ...tail] = [10, 20, 30, 40];
console.log("rest-arr", head, tail);

// Recursive interface
const list: ListNode = { val: 1, next: { val: 2, next: { val: 3 } } };
const vals: number[] = [];
let cur: ListNode | undefined = list;
while (cur !== undefined) {
  vals.push(cur.val);
  cur = cur.next;
}
console.log("list", vals.join("->"));

// A static field initialized from module state defined before the class.
const versionPattern = /^(\d+)\.(\d+)$/;
class Ver {
	static readonly zero = Ver.parse("0.0");
	static count = 0;
	constructor(readonly major: number, readonly minor: number) { Ver.count++; }
	static parse(s: string): Ver {
		const m = versionPattern.exec(s)!;
		return new Ver(+m[1], +m[2]);
	}
}
console.log("static-init-order", Ver.zero.major, Ver.zero.minor, Ver.count);

// A type alias naming a generic interface's instantiation is that interface:
// a value passed between the two names stays one object.
interface PrivEnv<TData, TEntry> { data: TData; identifiers?: Map<string, TEntry> }
interface PrivInfo { kind: string }
type ClassPrivEnv = PrivEnv<{ className: string }, PrivInfo>;
let currentEnv: PrivEnv<{ className: string }, PrivInfo> | undefined;
function getEnv(): ClassPrivEnv { currentEnv ??= { data: { className: "C" } }; return currentEnv; }
function setPriv<D, E>(env: PrivEnv<D, E>, name: string, entry: E) { env.identifiers ??= new Map(); env.identifiers.set(name, entry); }
setPriv(getEnv(), "#x", { kind: "field" });
console.log("alias-of-interface", currentEnv?.identifiers?.get("#x")?.kind, getEnv() === currentEnv);

// A variable typed with an object type literal, initialized from a named
// object with more fields: the same object, so writes reach the caller.
interface ErrorBox { errors?: string[]; skipLogging?: boolean }
function check(ok: boolean, box?: ErrorBox): boolean {
	const out: { errors?: string[] } = box || {};
	if (!ok) (out.errors ||= []).push("not ok");
	return ok;
}
const errBox: ErrorBox = { skipLogging: true };
check(false, errBox);
check(true);
console.log("literal-typed-view", JSON.stringify(errBox));

// { ...ctx, member: v } copies ctx with its added properties.
interface BuildCtx { depth: number; scope?: string }
let buildCtx: BuildCtx = { depth: 1 };
(buildCtx as any).remapped = new Map<number, string>([[1, "a"]]);
function inScope(scope: string) {
	const old = buildCtx;
	const sub = { ...buildCtx, scope };
	buildCtx = sub;
	const seen = ((buildCtx as any).remapped as Map<number, string>).get(1);
	buildCtx = old;
	return [seen, sub.scope, sub.depth];
}
console.log("spread-copy", JSON.stringify(inScope("ns")), buildCtx.scope);

// An all-optional parameter type literal is a view of the interface callers
// pass: what the callee writes into it reaches the caller's object.
interface OutputSink { notes?: string[]; quiet?: boolean }
function reportInto(msg: string, out?: { notes?: string[] }) {
    if (out) (out.notes || (out.notes = [])).push(msg);
}
const sink: OutputSink = { quiet: true };
reportInto("first", sink);
reportInto("second", sink);
console.log("out-param", sink.notes?.join(","), sink.quiet);
