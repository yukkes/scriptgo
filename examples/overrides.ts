// Members replaced at run time: a method assigned on an instance through a
// cast, and a plain object standing in for an instance of a class.

class Client {
	private count = 0;
	send(command: string): string {
		this.count++;
		return `sent ${command} (${this.count})`;
	}
	clear(): string {
		return this.send("clear");
	}
}

type ClientPrivate = { send: (command: string) => string };

const client = new Client();
console.log(client.clear());
const priv = client as unknown as ClientPrivate;
const original = priv.send;
priv.send = (command: string) => `stubbed ${command}`;
console.log(client.clear());
priv.send = original;
console.log(typeof original, client.clear());

class Session {
	private files: string[] = [];
	constructor(readonly name: string) {}
	get title(): string {
		return `session ${this.name} (${this.files.length} files)`;
	}
	get model(): string | undefined {
		return this.files[0];
	}
	describe(): string {
		return this.title;
	}
}

function label(session: Session): string {
	return `${session.title} / ${session.model ?? "no model"}`;
}

console.log(label(new Session("real")));
const fake = { name: "fake", title: "a stand-in" } as unknown as Session;
console.log(label(fake));
try {
	fake.describe();
} catch (error) {
	console.log((error as Error).name);
}

// A typed instance's method replaced by one that calls the original.
class Stream {
	readonly events: string[] = [];
	push(event: string): void {
		this.events.push(event);
	}
	pushAll(events: string[]): void {
		for (const e of events) this.push(e);
	}
}

function capture(stream: Stream): string[] {
	const seen: string[] = [];
	const originalPush = stream.push.bind(stream);
	stream.push = (event) => {
		seen.push(event.toUpperCase());
		originalPush(event);
	};
	return seen;
}

const stream = new Stream();
const seen = capture(stream);
stream.pushAll(["a", "b"]);
console.log(seen.join(","), stream.events.join(","));

// A fake stand-in for a subclass of a generic base class overrides inherited methods.
class GenericBase<T> {
	result(): T {
		throw new Error("base");
	}
}
class StringSub extends GenericBase<string> {
	tag(): string {
		return "sub";
	}
}
const fakeSub = { result: () => "overridden" } as unknown as StringSub;
console.log("generic-fake", fakeSub.result());

// Overriding a subclass method that calls super.m() does not recurse when the base method is also hooked.
class GenericStream<T> {
	private items: T[] = [];
	push(item: T): void {
		this.items.push(item);
	}
	values(): T[] {
		return this.items;
	}
}
class TaggedStream extends GenericStream<string> {
	override push(item: string): void {
		super.push(`tag:${item}`);
	}
}
{
	const ts = new TaggedStream();
	const logged: string[] = [];
	const orig = ts.push.bind(ts);
	ts.push = (item: string) => {
		logged.push(item);
		orig(item);
	};
	ts.push("x");
	ts.push("y");
	console.log("super-override", logged.join(","), ts.values().join(","));
}
