import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  [
    "extra-own-key",
    `type Entry = { host: string; port?: number };
    const value = JSON.parse('{"host":"x","extra":1}') as Entry;
    console.log(JSON.stringify(value));
    value.port = 9;
    console.log(JSON.stringify(value));`,
    '{"host":"x","extra":1}\n{"host":"x","extra":1,"port":9}\n',
  ],
  [
    "order-and-presence",
    `type Entry = { host: string; port?: number };
    const value = JSON.parse('{"port":7,"host":"x","extra":{"3":[null,true],"y":1.5},"2":"two"}') as Entry;
    const alias = value;
    console.log(JSON.stringify(value));
    delete alias.port;
    console.log("port" in value, JSON.stringify(value));
    alias.port = undefined;
    console.log("port" in value, JSON.stringify(value));
    alias.port = 9;
    console.log(JSON.stringify(value));`,
    '{"2":"two","port":7,"host":"x","extra":{"3":[null,true],"y":1.5}}\n' +
      'false {"2":"two","host":"x","extra":{"3":[null,true],"y":1.5}}\n' +
      'true {"2":"two","host":"x","extra":{"3":[null,true],"y":1.5}}\n' +
      '{"2":"two","host":"x","extra":{"3":[null,true],"y":1.5},"port":9}\n',
  ],
])("preserves a parsed record's actual own layout: %s", (stem, input, expected) => {
  const entry = put(stem + ".ts", input);
  const output = join(dir, stem + ".go");
  const generated = cli("build", entry, "--emit=go", "-o", output);
  expect([generated.error, generated.status, generated.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, stem)).toBe(expected);
});

test("runtime typed JSON preserves live data and throws the pinned ScriptC diagnostics", () => {
  const source = String.raw`type Entry = { host: string; port?: number; enabled?: boolean | null };
function row(label: string, text: string): void {
  try {
    const data = JSON.parse(text) as Entry;
    console.log(label, data.host, data.port === undefined, data.enabled === null, JSON.stringify(data));
  } catch (error) {
    const e = error as Error;
    console.log(label, e.name, e.message);
  }
}
row("ordinary", '{"host":"first","port":9}');
row("reordered",'{"enabled":null,"port":4,"host":"second"}');
row("extra", '{"host":"third","untyped":true}');
row("wrong", '{"host":4,"port":"wrong"}');
row("missing", '{"port":1}');
row("syntax", '{"host": }');
row("multi", '{\r\n"host": "x",\r\n}');
row("wrong-port", '{"host":"x","port":"nine"}');
row("wrong-enabled", '{"host":"x","enabled":2}');
row("array", '[]');
row("null", 'null');
row("leading-zero", '{"host":"x","port":01}');
row("trailing", '{"host":"x"} true');
row("non-ascii", '{"host":"😀", "port": }');
`;
  const expected = [
    "ordinary first false false {\"host\":\"first\",\"port\":9}",
    "reordered second false true {\"enabled\":null,\"port\":4,\"host\":\"second\"}",
    "extra third true false {\"host\":\"third\",\"untyped\":true}",
    "wrong TypeError expected string at $.host, got number",
    "missing TypeError expected string at $.host, got undefined",
    "syntax SyntaxError Unexpected token '}', \"{\"host\": }\" is not valid JSON",
    "multi SyntaxError Expected double-quoted property name in JSON at position 17 (line 3 column 1)",
    "wrong-port TypeError expected number | undefined at $.port, got string",
    "wrong-enabled TypeError expected boolean | null | undefined at $.enabled, got number",
    "array TypeError expected object at $, got array",
    "null TypeError expected object at $, got null",
    "leading-zero SyntaxError Unexpected number in JSON at position 20 (line 1 column 21)",
    "trailing SyntaxError Unexpected non-whitespace character after JSON at position 13 (line 1 column 14)",
    "non-ascii SyntaxError Unexpected token '}', ...\", \"port\": }\" is not valid JSON",
    "",
  ].join("\n");
  const input = put("runtime-checked-json.ts", source);
  const output = join(dir, "runtime-checked-json.go");
  const emitted = cli("build", input, "--emit=go", "-o", output);
  expect([emitted.error, emitted.status, emitted.stderr]).toEqual([undefined, 0, ""]);
  const runtime = join(root, "packages", "go-runtime");
  put("go.mod", `module runtime-checked-json\n\ngo 1.24\n\nrequire github.com/yukkes/scriptgo/packages/go-runtime v0.0.0\nreplace github.com/yukkes/scriptgo/packages/go-runtime => ${JSON.stringify(runtime)}\n`);
  const bin = join(dir, process.platform === "win32" ? "runtime-checked-json.exe" : "runtime-checked-json");
  const build = spawnSync("go", ["build", "-trimpath", "-o", bin, output], {
    cwd: dir, encoding: "utf8", timeout: 90000,
    env: { ...process.env, CGO_ENABLED: "0", GOWORK: "off", GOTOOLCHAIN: "local", GOPROXY: "off" },
  });
  expect([build.error, build.status, build.stderr]).toEqual([undefined, 0, ""]);
  const ran = spawnSync(bin, [], { cwd: dir, encoding: "utf8", timeout: 15000 });
  expect([ran.error, ran.status, ran.stdout, ran.stderr]).toEqual([undefined, 0, expected, ""]);
});

test.each([
  ["reviver", `type Entry = { host: string; port?: number };
    function text(): string { return '{"host":"x"}'; }
    const e=JSON.parse(text(),(_key: string, value: unknown) => value) as Entry; console.log(e.host);`],
  ["index-object", `type Entry = { host: string; port?: number; [key: string]: string | number | undefined };
    function text(): string { return '{"host":"x"}'; }
    const e=JSON.parse(text()) as Entry; console.log(e.host);`],
])("keeps unproved runtime JSON boundaries non-destructive: %s", (stem, input) => {
  const source = put(stem + ".ts", input);
  const output = put(stem + ".go", "previous output\n");
  const emitted = cli("build", source, "--emit=go", "-o", output);
  expect(emitted.error).toBeUndefined();
  expect(emitted.status).toBe(1);
  expect(emitted.stderr).toContain("SC3002");
  expect(readFileSync(output, "utf8")).toBe("previous output\n");
});
