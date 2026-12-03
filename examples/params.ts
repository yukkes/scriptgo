const DEFAULT_WIDTH = 8;

function pad(text: string, width: number = DEFAULT_WIDTH, fill = "."): string {
  return text.padEnd(width, fill);
}

function greet(name: string, title?: string): string {
  return title === undefined ? `hello ${name}` : `hello ${title} ${name}`;
}

function sum(label: string, ...values: number[]): string {
  let total = 0;
  for (const v of values) total += v;
  return `${label}=${total} (${values.length} values)`;
}

class Box {
  constructor(
    public width: number,
    public height: number = 1,
  ) {}

  scale(by = 2): Box {
    return new Box(this.width * by, this.height * by);
  }
}

console.log(pad("ab"), pad("ab", 4), pad("ab", undefined, "-"), pad("ab", 5, "*"));
console.log(greet("Ada"), greet("Ada", "Dr."));
console.log(sum("none"), sum("three", 1, 2, 3));
console.log(new Box(3), new Box(3).scale(), new Box(2, 5).scale(10));

// A default parameter of an expression-bodied arrow that names a local, and
// an omitted argument passed through a narrower function type.
interface Prompter { show: (s: string) => void }
function makeSignIn(tag: string): (n: number, prompt?: Prompter) => void {
	const fallback: Prompter = { show: (s) => console.log(tag, s) };
	const signIn = (n: number, prompt = fallback) => prompt.show(String(n));
	return signIn;
}
makeSignIn("default")(1);
makeSignIn("unused")(2, { show: (s) => console.log("custom", s) });

// The same with a parameter of unknown type: undefined takes the default.
function makeAnySignIn(tag: string): (n: number, prompt?: unknown) => void {
	const fallback: unknown = tag;
	const signIn = (n: number, prompt: unknown = fallback) => console.log(n, prompt);
	return signIn;
}
makeAnySignIn("default-any")(3);
makeAnySignIn("unused")(4, undefined);
makeAnySignIn("unused")(5, null);
makeAnySignIn("unused")(6, "given");

// A closure with a default parameter, passed where the parameter is optional
// or absent: the default applies when it is omitted.
{
	type Push = (keyword: string, message: string, at?: string) => void;
	function walkStringP(v: string, push: Push): void {
		if (v.length > 1) push("maxLength", "too long");
	}
	function walkNumberP(v: number, push: (k: string, m: string) => void): void {
		if (v <= 0) push("exclusiveMinimum", "expected > 0");
	}
	function walkP(path: string, v: unknown, out: { path: string; keyword: string }[]): void {
		const push = (keyword: string, message: string, at = path) => {
			out.push({ path: at, keyword });
		};
		if (typeof v === "string") walkStringP(v, push);
		if (typeof v === "number") walkNumberP(v, push);
		if (typeof v === "object" && v) for (const [k, x] of Object.entries(v)) walkP(`${path}/${k}`, x, out);
		if (v === null) push("type", "null", "/explicit");
	}
	const out: { path: string; keyword: string }[] = [];
	walkP("", { s: "abc", n: 0, z: null }, out);
	console.log(JSON.stringify(out));
}

// Primitive default parameter preserved when called through a narrower function type,
// and an optional-union defaulted parameter (string | undefined = "def").
{
	function checkStrict(s: string, strict: boolean = true): boolean {
		return strict ? s.endsWith("Z") : true;
	}
	const table: Record<string, (s: string) => boolean> = { t: checkStrict };
	console.log("narrow-default", table.t("12:00"), table.t("12:00Z"), checkStrict("12:00", false));

	function pickPath(p: string | undefined = "default.json"): string {
		return p;
	}
	console.log("opt-union-default", pickPath(), pickPath(undefined), pickPath("custom.json"));
}
