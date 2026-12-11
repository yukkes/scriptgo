// Spreading objects of one type into each other: only the properties the
// later object has replace the earlier ones.
interface Opts {
	apiKey?: string;
	sessionId?: string;
	toolChoice?: string;
	retries?: number;
}
const base: Opts = { apiKey: "k", sessionId: "s", retries: 2 };
function merge(a: Opts, b?: Opts): Opts {
	return { ...a, ...b };
}
console.log(JSON.stringify(merge(base, { toolChoice: "any" })));
console.log(JSON.stringify(merge(base, undefined)));
console.log(JSON.stringify(merge(base, { retries: 0 })));
const first: Opts = { ...{ toolChoice: "auto" } as Opts, ...base };
console.log(JSON.stringify(first));
