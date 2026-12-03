interface TextChunk {
  type: "text";
  text: string;
}

interface ToolCallEvent {
  type: "tool_call";
  id: string;
  name: string;
}

interface DoneEvent {
  type: "done";
  tokens: number;
}

type AgentEvent = TextChunk | ToolCallEvent | DoneEvent;

function formatTool(t: ToolCallEvent): string {
  return `tool:${t.name}#${t.id}`;
}

function describeEvent(ev: AgentEvent): string {
  switch (ev.type) {
    case "text":
      return `text:${ev.text}`;
    case "tool_call":
      return formatTool(ev);
    case "done":
      return `done:${ev.tokens}`;
  }
}

const events: AgentEvent[] = [
  { type: "text", text: "thinking" },
  { type: "tool_call", id: "c1", name: "read_file" },
  { type: "done", tokens: 128 },
];

for (const ev of events) {
  const tag = ev.type === "tool_call" ? `[CALL ${ev.name}]` : ev.type;
  console.log(tag, "->", describeEvent(ev));
}

// Round-trip through dynamic value
const raw: any = { type: "text", text: "from-dyn" };
const parsed: AgentEvent = raw;
console.log("dyn", describeEvent(parsed));

// Class entering rt.Value gets GetField/SetField dynamically
class Counter {
  constructor(public count: number) {}
}
const c = new Counter(5);
const dynObj: any = c;
dynObj.count = 42;
console.log("dyn-class", dynObj.count, c.count);

// `obj && obj.list`: an absent object gives undefined, not a converted value.
interface Holder { list: string[] }
function listOf(h: Holder | undefined): string[] | undefined {
	const out = h && h.list;
	return out;
}
console.log(listOf(undefined) === undefined, listOf({ list: ["a"] })?.length);
const holders: Record<string, Holder> = {};
const found = holders["x"] && holders["x"].list;
console.log(found !== undefined && !found.some((s) => s === "a"));

// An assertion against an empty array narrows the list to never[]; its
// elements are still the declared ones.
function assertSameJSON<T>(actual: unknown, expected: T): asserts actual is T {
	if (JSON.stringify(actual) !== JSON.stringify(expected)) throw new Error("not equal");
}
const seenEvents: string[] = [];
const recordEvent = (s: string) => seenEvents.push(s);
assertSameJSON(seenEvents, []);
recordEvent("a");
recordEvent("b");
recordEvent("c");
console.log(seenEvents.slice(-2).join(","), seenEvents.length, seenEvents[0]);

// Discriminated object literal in a mixed union keeps its struct identity on mutation.
interface UserMsg {
	role: "user";
	text: string;
}
interface BotMsg {
	role: "bot";
	text: string;
}
type MixedMsg = UserMsg | BotMsg | string;
{
	const seen = new WeakSet<object>();
	const msg: MixedMsg = { role: "user", text: "before" };
	seen.add(msg);
	function mutateUser(u: UserMsg): void {
		u.text = "after";
	}
	if (typeof msg !== "string" && msg.role === "user") {
		mutateUser(msg);
	}
	console.log("mixed-union-id", seen.has(msg), typeof msg !== "string" ? msg.text : "");
}
