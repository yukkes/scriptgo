import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test.each([
  ["520-map-basics", 17, 148],
  ["529-map-seeded", 12, 66],
])(
  "the unchanged upstream collection program matches actual Node output: %s",
  (name, lines, bytes) => {
    const input = join(root, "tests", "corpus", name + ".ts");
    const output = join(dir, name + ".go");
    expect(cli("build", input, "--emit=go", "-o", output)).toMatchObject({ status: 0, stderr: "" });
    const result = runGo(output, input, name);
    expect(result.split("\n")).toHaveLength(lines + 1);
    expect(Buffer.byteLength(result)).toBe(bytes);
  },
);

test("genuinely optional string formatting does not confuse undefined with inspected text", () => {
  const input = put(
    "optional-format.ts",
    'const strings = ["%j"]; console.log(strings[0], strings[1]);',
  );
  const output = put("optional-format.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*potential format string/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});
