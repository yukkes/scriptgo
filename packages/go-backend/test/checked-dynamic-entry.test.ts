import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { emitGoModule } from "../../compiler/src/backend/go/emitter.js";
import type { IrExpr, IrModule, IrStmt } from "../../compiler/src/ir/ir.js";
import { everyStmtList } from "../../compiler/src/ir/traverse.js";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();
const positive = `function hold(v:unknown):unknown {return v;}
function getN(v:unknown):number {return v as number;}
function getB(v:unknown):boolean {return v as boolean;}
function getS(v:unknown):string {return v as string;}
function seen(k:string,v:unknown):unknown {console.log("read",k);return v;}
const n=getN(seen("number",12));
const b=getB(seen("boolean",false));
const s=getS(seen("string","AB"));
console.log(typeof hold(n),typeof hold(b),typeof hold(s),typeof hold(null),typeof hold(undefined));
console.log(n+4,b,s);
`;
const tagged = `type Item = number | string | null | undefined;
function hold(v: unknown): unknown { return v; }
function check(v: unknown): Item { return v as Item; }
function display(v: unknown): void {
  const x = check(v);
  console.log("kind",typeof hold(x));
  if (x === null) console.log("nil");
  else if (x === undefined) console.log("missing");
  else if (typeof x === "string") console.log("text", x.toUpperCase());
  else console.log("number", x + 1);
}
display(hold(null)); display(hold(undefined)); display(hold("hello")); display(hold(8));
`;
const rethrow = `function hold(v:unknown):unknown { console.log("operand"); return v; }
function checked(v:unknown):number { return v as number; }
function chain():void {
  try { console.log(checked(hold(false))); }
  catch(e) { console.log("rethrow"); throw e; }
  finally { console.log("finally"); }
}
chain();
`;
const caught = `function hold(v:unknown):unknown { console.log("operand"); return v; }
function checked(v:unknown):number { return v as number; }
function sink(a:string, v:number, z:number):void { console.log(a,v,z); }
function later():number { console.log("unexpected later operand"); return 99; }
try {
  sink("entry", checked(hold("bad")), later());
} catch(e) {
  if(e instanceof TypeError) console.log("caught",e.name,e.message);
  else throw e;
} finally { console.log("finally"); }
`;
const standardError = `function hold(v:unknown):unknown {return v;}
function check(v:unknown):Error {return v as Error;}
function run(): void {
  try {throw new TypeError("original");} catch(e) {
    const obj=check(hold(e)); console.log("error",obj.name,obj.message);
    try {const n=hold(e) as number; console.log("unexpected",n);}
    catch(err) {if(err instanceof TypeError) console.log(err.message);}
  }
}
run();
`;

function emit(stem: string, program: string, kind: "go" | "ir" = "go") {
  const input = put(stem + ".ts", program);
  const out = join(dir, stem + (kind === "ir" ? ".json" : ".go"));
  const result = cli("build", input, "--emit=" + kind, "-o", out);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return { input, out };
}
function runExtension(stem: string, program: string) {
  const { out } = emit(stem, program);
  const modulePath = join(root, "packages/go-runtime");
  put(
    "go.mod",
    `module scriptgo-checked-dynamic\n\ngo 1.24\n\nrequire github.com/yukkes/scriptgo/packages/go-runtime v0.0.0\nreplace github.com/yukkes/scriptgo/packages/go-runtime => ${JSON.stringify(modulePath)}\n`,
  );
  const bin = join(dir, stem + (process.platform === "win32" ? ".exe" : ""));
  const built = spawnSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", bin, out], {
    cwd: dir,
    encoding: "utf8",
    timeout: 90_000,
    env: { ...process.env, CGO_ENABLED: "0", GOWORK: "off", GOTOOLCHAIN: "local", GOPROXY: "off" },
  });
  expect([built.error, built.status, built.stderr]).toEqual([undefined, 0, ""]);
  const r = spawnSync(bin, [], { cwd: dir, encoding: "utf8", timeout: 15_000 });
  expect(r.error).toBeUndefined();
  return [r.status, r.stdout, r.stderr];
}

test("typed dynamic scalar checks and typeof match Node for values that have the asserted type", () => {
  const { input, out } = emit("checked-primitive", positive);
  expect(runGo(out, input, "checked-primitive")).toBe(
    "read number\nread boolean\nread string\nnumber boolean string object undefined\n16 false AB\n",
  );
});

test("closed scalar unions preserve their JS tags and boxing across typed dynamic boundaries", () => {
  const { input, out } = emit("checked-union", tagged);
  expect(runGo(out, input, "checked-union")).toBe(
    "kind object\nnil\nkind undefined\nmissing\nkind string\ntext HELLO\nkind number\nnumber 9\n",
  );
});

// TypeScript's as assertion is erased by Node. ScriptC's checked narrowing
// is a documented language extension; these negative cases use observed
// upstream ScriptC outputs, not an invented Node rejection.
test("a failed dynamic check is a catchable TypeError, skips later operands and runs finally", () => {
  expect(runExtension("caught-dynamic-check", caught)).toEqual([
    0,
    "operand\ncaught TypeError expected number at $, got string\nfinally\n",
    "",
  ]);
});

test("a lexical rethrow preserves its payload through finally to the entry without launching later work", () => {
  expect(runExtension("checked-entry-rethrow", rethrow)).toEqual([
    1,
    "operand\nrethrow\nfinally\n",
    "Uncaught TypeError: expected number at $, got boolean\n",
  ]);
});

test("boxing and rechecking a standard Error preserves its standard name/type and message", () => {
  expect(runExtension("checked-error", standardError)).toEqual([
    0,
    "error TypeError original\nexpected number at $, got object\n",
    "",
  ]);
});

test("a checked pad receiver consumes no dead width snapshot and throws before its fill operand", () => {
  const valid = `function hold(v:unknown):unknown {console.log("receiver");return v;}
function fill():string {console.log("fill");return "-";}
console.log((hold("x") as string).padEnd(3, fill()));`;
  const { input, out } = emit("checked-pad", valid);
  expect(runGo(out, input, "checked-pad")).toBe("receiver\nfill\nx--\n");
  expect(runExtension("checked-pad-failure", valid.replace('hold("x")', "hold(false)"))).toEqual([
    1,
    "receiver\n",
    "Uncaught TypeError: expected string at $, got boolean\n",
  ]);
});

test("the entry compiles a terminal try/catch and renders an uncaught boxed standard Error", () => {
  expect(
    runExtension(
      "checked-terminal-try",
      'function hold(v:unknown):unknown {return v;}\ntry {throw new TypeError("from caught");} catch(e) {throw hold(e);}',
    ),
  ).toEqual([1, "", "Uncaught TypeError: from caught\n"]);
});

test("a structural dynamic cast is still explicitly unsupported and leaves existing Go output intact", () => {
  const input = put(
    "checked-unsupported-reference.ts",
    "function f(v:unknown): {n:number} {return v as {n:number};} console.log(f({n:2}).n);",
  );
  const output = put("checked-unsupported-reference.go", "old build\n");
  const r = cli("build", input, "--emit=go", "-o", output);
  expect([r.error, r.status]).toEqual([undefined, 1]);
  expect(r.stderr).toContain("SC3002");
  expect(readFileSync(output, "utf8")).toBe("old build\n");
});

test("the proof refuses checked-origin/view metadata, lost catch identity, and residual foreign operations", () => {
  const ir = JSON.parse(
    readFileSync(emit("checked-dynamic-proof", rethrow, "ir").out, "utf8"),
  ) as IrModule;
  function find(m: IrModule) {
    let checked: Extract<IrExpr, { kind: "dynCheck" }> | undefined;
    let sameThrow: Extract<IrStmt, { kind: "rethrow" }> | undefined;
    for (const f of m.functions) {
      everyStmtList(f.body, {
        expr(e) {
          if (e.kind === "dynCheck") checked ??= e;
          return true;
        },
        stmt(s) {
          if (s.kind === "rethrow") sameThrow ??= s;
          return true;
        },
      });
    }
    if (checked === undefined || sameThrow === undefined)
      throw new Error("expected fixed checked/rethrow IR");
    return { checked, sameThrow };
  }
  for (const modify of [
    (x: ReturnType<typeof find>) => {
      x.checked.origin = 0;
    },
    (x: ReturnType<typeof find>) => {
      x.checked.inferredSite = "test site";
    },
    (x: ReturnType<typeof find>) => {
      x.checked.adopt = true;
    },
    (x: ReturnType<typeof find>) => {
      x.sameThrow.localId = "%unboundCatch";
    },
  ]) {
    const changed = structuredClone(ir);
    modify(find(changed));
    expect(() => emitGoModule(changed)).toThrow(/checked cast of a dynamic value|rethrow|dynCheck/);
  }
  const p = put(
    "checked-residual-with-rethrow.ts",
    "try {console.log((2).toString(2));} catch(e) {throw e;}",
  );
  const out = put("checked-residual-with-rethrow.go", "old build\n");
  const r = cli("build", p, "--emit=go", "-o", out);
  expect([r.error, r.status]).toEqual([undefined, 1]);
  expect(r.stderr).toMatch(/SC3002: .*library call num\.toStringRadixF64/);
  expect(readFileSync(out, "utf8")).toBe("old build\n");
});
