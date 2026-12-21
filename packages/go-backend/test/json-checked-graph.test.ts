import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const shape = `type Item = boolean | number | string | null | undefined | bigint | symbol | Item[] | Index;
type Index = { [name: string]: Item };`;

test("a checked recursive graph preserves own keys, Symbol omission and BigInt exceptions", () => {
  const input = put("graph-positive.ts", shape + `
function print(entry: Item): string | undefined { return JSON.stringify(entry); }
const item:Index={label:"entry", flags:[1,undefined,Symbol("hidden")], next:{active:true}};
console.log(print(item));
const back=JSON.parse(JSON.stringify(item)) as Index;
console.log(Object.keys(back).join(","), print(back)===print(item));
const marked:Index={"2":Symbol("skip"),b:Symbol("skip"),"1":4,keep:[Symbol("null"),7]};
console.log(JSON.stringify(marked,null,2));
try { console.log(print({nested:[{forbidden:8n}]})); }
catch (error) { const e=error as Error; console.log(e.name,e.message); }
`);
  const output = join(dir,"graph-positive.go");
  const emitted = cli("build",input,"--emit=go","-o",output);
  expect([emitted.error,emitted.status,emitted.stderr]).toEqual([undefined,0,""]);
  expect(runGo(output,input,"graph-positive")).toBe(
    '{"label":"entry","flags":[1,null,null],"next":{"active":true}}\n' +
    'label,flags,next true\n' +
    '{\n  "1": 4,\n  "keep": [\n    null,\n    7\n  ]\n}\n' +
    'TypeError Do not know how to serialize a BigInt\n',
  );
});

test.each([
  ["recursive-replacer", `const v:Index={a:1}; console.log(JSON.stringify(v,["a"]));`],
  ["recursive-dynamic-escape", `const v:Index={a:1}; console.log(JSON.stringify(v)); const u:unknown=v; console.log(typeof u);`],
])("refuses unsupported recursive operations without replacing the output: %s",(name,body)=>{
  const input=put(name+".ts",shape+body);
  const output=put(name+".go","unchanged\n");
  const emitted=cli("build",input,"--emit=go","-o",output);
  expect(emitted.error).toBeUndefined();
  expect(emitted.status).toBe(1);
  expect(emitted.stderr).toContain("SC3002");
  expect(readFileSync(output,"utf8")).toBe("unchanged\n");
});
