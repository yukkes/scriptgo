import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { dir, cli, put, runGo } = makeHarness();
const shape = "type Config = { host: string; port?: number };\n";

test.each([
  ["local-alias", `function run() {
    const raw = '{"host":"local"}'; const alias = raw;
    const cfg = JSON.parse(alias) as Config;
    console.log(cfg.host, cfg.port === undefined, JSON.stringify(cfg));
  }
  run();`, 'local true {"host":"local"}\n'],
  ["module-alias", `const raw = '{"host":"module","port":2}'; const alias = raw;
    const cfg = JSON.parse(alias) as Config;
    console.log(cfg.host, cfg.port === undefined, JSON.stringify(cfg));`, 'module false {"host":"module","port":2}\n'],
  ["branch-locals", `function run(flag:boolean) {
    if (flag) { const raw='{"host":"first"}'; const cfg=JSON.parse(raw) as Config;
      console.log(cfg.host, cfg.port === undefined); }
    else { const raw='{"host":"second","port":4}'; const cfg=JSON.parse(raw) as Config;
      console.log(cfg.host, cfg.port === undefined); }
  }
  run(true); run(false);`, "first true\nsecond false\n"],
])("projects an immutable initialized string: %s", (stem, body, expected) => {
  const input = put(stem + ".ts", shape + body);
  const output = join(dir, stem + ".go");
  const emitted = cli("build", input, "--emit=go", "-o", output);
  expect([emitted.error, emitted.status, emitted.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, stem)).toBe(expected);
});

test.each([
  ["runtime-input", `function text():string { console.log("evaluated"); return '{"host":"value"}'; }
    const raw=text(); const cfg=JSON.parse(raw) as Config; console.log(cfg.host);`, "evaluated\nvalue\n"],
  ["mutable-text", `let raw='{"host":"first"}'; raw='{"host":"second"}';
    const cfg=JSON.parse(raw) as Config; console.log(cfg.host);`, "second\n"],
  ["other-activation", `const raw='{"host":"outside"}';
    function parse():void { const cfg=JSON.parse(raw) as Config; console.log(cfg.host); }
    parse();`, "outside\n"],
])("projects runtime strings with the same checked record contract: %s", (stem, body, expected) => {
  const input = put(stem + ".ts", shape + body);
  const output = join(dir, stem + ".go");
  const emitted = cli("build", input, "--emit=go", "-o", output);
  expect([emitted.error, emitted.status, emitted.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, input, stem)).toBe(expected);
});

test.each([
  ["invalid-literal", `const raw='{"host":'; const alias=raw;
    const cfg=JSON.parse(alias) as Config; console.log(cfg.host);`],
])("keeps an unproved or invalid string refusal non-destructive: %s", (stem, body) => {
  const input = put(stem + ".ts", shape + body);
  const output = put(stem + ".go", "previous output\n");
  const emitted = cli("build", input, "--emit=go", "-o", output);
  expect(emitted.error).toBeUndefined();
  expect(emitted.status).toBe(1);
  expect(emitted.stderr).toContain("SC3002");
  expect(readFileSync(output, "utf8")).toBe("previous output\n");
});
