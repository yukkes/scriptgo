function divide(a: number, b: number): number {
  if (b === 0) throw new Error("division by zero");
  return a / b;
}

function attempt(a: number, b: number): string {
  let result = "";
  try {
    result = `ok ${divide(a, b)}`;
  } catch (e) {
    if (e instanceof Error) result = `failed: ${e.message}`;
    else result = "failed";
  } finally {
    console.log("attempted", a, b);
  }
  return result;
}

console.log(attempt(6, 3));
console.log(attempt(1, 0));

function grade(score: number): string {
  switch (Math.floor(score / 10)) {
    case 10:
    case 9:
      return "A";
    case 8:
      return "B";
    default:
      return "C";
  }
}
console.log([95, 81, 40].map((s) => grade(s)).join(""));

function makeCounter(): () => number {
  let count = 0;
  return () => {
    count += 1;
    return count;
  };
}
const next = makeCounter();
next();
next();
console.log("counter", next());

let i = 0;
do {
  i += 3;
} while (i < 10);
console.log("do-while", i);

function tryReturn(x: number): number {
  let v = x;
  try {
    if (x < 0) throw new Error("neg");
    return v;
  } catch {
    return -1;
  } finally {
    v = 999;
  }
}

function finallyOverrides(doThrow: boolean): string {
  try {
    if (doThrow) throw new Error("ignored");
    return "from-try";
  } finally {
    return "from-finally";
  }
}

function nestedTryReturn(a: boolean): string {
  const trace: string[] = [];
  const res = ((): string => {
    try {
      try {
        if (a) return "inner";
        throw new Error("boom");
      } finally {
        trace.push("inner-fin");
      }
    } catch {
      return "outer-catch";
    } finally {
      trace.push("outer-fin");
    }
  })();
  return `${res}:${trace.join(",")}`;
}

function loopTryJumps(): string {
  const out: string[] = [];
  for (let k = 0; k < 5; k++) {
    try {
      if (k === 1) continue;
      if (k === 3) break;
      out.push(`body:${k}`);
    } finally {
      out.push(`fin:${k}`);
    }
  }
  return out.join(" ");
}

console.log("try-return", tryReturn(42), tryReturn(-5));
console.log("finally-override", finallyOverrides(false), finallyOverrides(true));
console.log("nested-try", nestedTryReturn(true), nestedTryReturn(false));
console.log("loop-try", loopTryJumps());

// Built-in Error subclasses: EvalError, ReferenceError, URIError.
{
  const errs = [new EvalError("no eval"), new ReferenceError("missing ref"), new URIError("bad uri")];
  console.log(
    "err-subclasses",
    errs.map((e) => `${e.name}:${e.message}`).join("|"),
    errs[0] instanceof EvalError,
    errs[1] instanceof ReferenceError,
    errs[2] instanceof URIError,
    errs[0] instanceof Error,
  );
}

// "code" in err only once code is set.
{
	const plain = new Error("x");
	const coded = Object.assign(new Error("y"), { code: "ENOENT" });
	console.log("in-code", "code" in plain, "code" in coded, "cause" in plain, "cause" in new Error("z", { cause: 1 }));
}

// Error subclass with shadowed code field narrowed from Error.
class CodedError extends Error {
	readonly code: string;
	constructor(code: string, message: string) {
		super(message);
		this.code = code;
	}
}
{
	const list: Error[] = [new CodedError("oauth", "stale"), new Error("other")];
	const tags = list.map((e) => (e instanceof CodedError && e.code === "oauth" ? `coded:${e.code}` : `plain:${e.message}`));
	console.log("err-narrow", tags.join("|"));
}
