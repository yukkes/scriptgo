import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const names = `const value = { "2":"two", b:4, a:"A" };
console.log(JSON.stringify(value, ["b",2,"a","b","2","missing"], 2));
console.log(JSON.stringify(value, []));
`;
const holes = `const a:(string|undefined)[]=[];
a[1]="first";
a[3]=undefined;
console.log(JSON.stringify(a, ["0","1"]));
`;
const callback = `const data={ "2": 2, "1": 1, b:4, a:5, skip:3 };
function change(key:string,v:unknown):unknown {
  console.log("visit",key,typeof v);
  if(key==="b") data.a=90;
  if(key==="skip") return undefined;
  return v;
}
console.log(JSON.stringify(data,change));
`;
const callbackArray = `const a:(number|undefined)[]=[];
a[1]=1;
a[3]=undefined;
function cut(key:string,v:unknown):unknown {
  console.log("visit",key,typeof v);
  if (key==="0") { a.length=2; return 7; }
  return v;
}
console.log(JSON.stringify(a,cut));
`;
const throws = `const data={ a:1, b:2, c:3 };
function source():{a:number,b:number,c:number} { console.log("input");return data; }
function check(key:string, value:unknown):unknown {
  console.log("visit",key);
  if (key==="b") throw new TypeError("stop at b");
  return value;
}
try {console.log(JSON.stringify(source(),check));}
catch(e) { if(e instanceof TypeError) console.log("caught",e.message); }
`;
const omitRoot = `function choose(key:string,v:unknown):unknown {
  console.log("visit",key);
  if(key==="") return undefined;
  return v;
}
const n=JSON.stringify({a:1},choose);
console.log("omitted",n===undefined);
`;
const thisReceiver = `const data={ b:2, a:1 };
function filter(this: {b?:number}, key:string, value:unknown):unknown {
  if(key==="a") return this.b;
  return value;
}
console.log(JSON.stringify(data, filter));
`;
const dynamic = `function render(x:unknown): string | undefined { return JSON.stringify(x, ["a"]); }
console.log(render({a:1}));
`;
const cyclic = `interface Link { next: Link | null }
const x:Link={next:null};
x.next=x;
console.log(JSON.stringify(x,["next"]));
`;

function compare(stem: string, ts: string) {
  const input = put(stem + ".ts", ts);
  const output = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("JSONStringifyTyped");
  return runGo(output, input, stem);
}

test("literal property list preserves numeric names, first duplicate, missing names, and the gap", () => {
  expect(compare("json-property-list", names)).toBe(
    '{\n  "b": 4,\n  "2": "two",\n  "a": "A"\n}\n{}\n',
  );
});
test("property lists do not filter array indexes and sparse or undefined slots serialize to null", () => {
  expect(compare("json-property-list-holes", holes)).toBe('[null,"first",null,null]\n');
});
test("a closed function sees the root and canonical numeric keys first and reads later fields live", () => {
  expect(compare("json-closed-replacer", callback)).toBe(
    'visit  object\nvisit 1 number\nvisit 2 number\nvisit b number\nvisit a number\nvisit skip number\n{"1":1,"2":2,"b":4,"a":90}\n',
  );
});
test("a closed function sees a hole and continues to visit indexes through the original length", () => {
  expect(compare("json-replace-sparse-length", callbackArray)).toBe(
    "visit  object\nvisit 0 undefined\nvisit 1 number\nvisit 2 undefined\nvisit 3 undefined\n[7,1,null,null]\n",
  );
});
test("the input is evaluated before visits and a callback exception stops future visits", () => {
  expect(compare("json-replacer-stops", throws)).toBe(
    "input\nvisit \nvisit a\nvisit b\ncaught stop at b\n",
  );
});
test("the root's empty-key replacer may produce actual undefined", () => {
  expect(compare("json-replacer-omit-root", omitRoot)).toBe("visit \nomitted true\n");
});
test.each([
  ["observable-this", thisReceiver],
  ["dynamic-root", dynamic],
  ["cyclic-shape", cyclic],
])("unproved typed JSON remains rejected without touching output: %s", (stem, ts) => {
  const input = put(stem + ".ts", ts);
  const output = put(stem + ".go", "previous output\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status]).toEqual([undefined, 1]);
  expect(result.stderr).toMatch(/SC3002|SC1090/);
  expect(readFileSync(output, "utf8")).toBe("previous output\n");
});

test("a binary without typed JSON does not link the typed traversal", () => {
  const input = put("no-replacer.ts", 'console.log("not JSON");');
  const gen = join(dir, "no-replacer.go");
  const result = cli("build", input, "--emit=go", "-o", gen);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const withInput = put("with-replacer.ts", names);
  const withGen = join(dir, "with-replacer.go");
  const withResult = cli("build", withInput, "--emit=go", "-o", withGen);
  expect([withResult.error, withResult.status, withResult.stderr]).toEqual([undefined, 0, ""]);
  // Reuse the harness's temporary Go module, then require real linked symbols:
  runGo(gen, input, "replacer-dce-control");
  for (const [source, expected] of [
    [gen, false],
    [withGen, true],
  ] as const) {
    const binary = join(dir, expected ? "dce-with-replacer" : "dce-without-replacer");
    const build = spawnSync("go", ["build", "-trimpath", "-o", binary, source], {
      cwd: dir,
      encoding: "utf8",
      timeout: 60_000,
      env: {
        ...process.env,
        GOWORK: "off",
        GOTOOLCHAIN: "local",
        GOPROXY: "off",
        CGO_ENABLED: "0",
      },
    });
    expect([build.error, build.status, build.stderr]).toEqual([undefined, 0, ""]);
    const nm = spawnSync("go", ["tool", "nm", binary], { cwd: dir, encoding: "utf8" });
    expect([nm.error, nm.status, nm.stderr]).toEqual([undefined, 0, ""]);
    expect(nm.stdout.includes("/core.JSONStringifyTyped")).toBe(expected);
  }
}, 90_000);
