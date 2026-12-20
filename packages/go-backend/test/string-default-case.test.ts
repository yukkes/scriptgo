import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();
const mapping = `function show(s: string): void {
  console.log(s.toUpperCase(), s.toLowerCase(), s.toUpperCase().length);
}
show("Straße ﬃ ὖ 𐐨");
show("İ I ẞ 𐐀");
show("AΣ AΣΑ AΣ. AΣ.a Σ A'Σ: B");
show("AΣǅ AΣͅ AΣͅA AΣʼ AΣʼA");
`;
const evaluation = `function receiver(s: string): string {
  console.log("receiver", s);
  return s;
}
const a=receiver("ß").toUpperCase();
const b=receiver("ΟΣ").toLowerCase();
console.log("result",a,b);
`;
const surrogates = `function show(s: string): void {
  const upper=s.toUpperCase();
  console.log(upper.length,upper.charCodeAt(0),upper.charCodeAt(1),upper.charCodeAt(2),upper.charCodeAt(3),upper.charCodeAt(4),upper.charCodeAt(5));
  const lower=s.toLowerCase();
  console.log(lower.length,lower.charCodeAt(0),lower.charCodeAt(1),lower.charCodeAt(2),lower.charCodeAt(3),lower.charCodeAt(4),lower.charCodeAt(5));
}
show(String.fromCharCode(0xd800,97,0xdc00,0xd801,0xdc28,0));
`;

function emit(stem: string, program: string) {
  const input = put(stem + ".ts", program);
  const gen = join(dir, stem + ".go");
  const result = cli("build", input, "--emit=go", "-o", gen);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  return { input, gen };
}
function compare(stem: string, program: string) {
  const { input, gen } = emit(stem, program);
  return runGo(gen, input, stem);
}

test("default Unicode case conversions match Node for expansions, Final_Sigma, and supplementary letters", () => {
  expect(compare("unicode-default-case", mapping)).toBe(
    "STRASSE FFI Υ̓͂ 𐐀 straße ﬃ ὖ 𐐨 18\n" +
      "İ I ẞ 𐐀 i̇ i ß 𐐨 8\n" +
      "AΣ AΣΑ AΣ. AΣ.A Σ A'Σ: B aς aσα aς. aσ.a σ a'ς: b 24\n" +
      "AΣǄ AΣΙ AΣΙA AΣʼ AΣʼA aσǆ aςͅ aσͅa aςʼ aσʼa 21\n",
  );
});

test("case conversion evaluates the typed receiver once in source order", () => {
  expect(compare("case-evaluate-receiver", evaluation)).toBe(
    "receiver ß\nreceiver ΟΣ\nresult SS ος\n",
  );
});

test("typed casing preserves isolated UTF-16 units and NUL directly, not via UTF-8", () => {
  expect(compare("case-surrogate-units", surrogates)).toBe(
    "6 55296 65 56320 55297 56320 0\n6 55296 97 56320 55297 56360 0\n",
  );
});

test("locale-specific casing stays fenced and does not clobber a requested output", () => {
  const p = put(
    "locale-casing.ts",
    'const s: string = "i"; console.log(s.toLocaleUpperCase("tr"));',
  );
  const output = put("unsupported-locale.go", "old build\n");
  const r = cli("build", p, "--emit=go", "-o", output);
  expect([r.error, r.status]).toEqual([undefined, 1]);
  expect(r.stderr).toContain("SC3002");
  expect(readFileSync(output, "utf8")).toBe("old build\n");
});

test("Go linker omits default case data when unused and omits the opposite direction", () => {
  const source = readFileSync(join(root, "packages/go-runtime/core/text_case_data.go"), "utf8");
  const names = [
    "uppercaseCaseRanges",
    "uppercaseCaseExpansions",
    "lowercaseCaseRanges",
    "lowercaseCaseExpansions",
    "lowercaseCasedRanges",
    "lowercaseIgnorableRanges",
  ];
  const markers = names.map((name) => {
    const constant = source.split(`const ${name} = `)[1]?.split("\n\n")[0] ?? "";
    const bytes = [...constant.matchAll(/\\x([0-9a-f]{2})/g)].slice(0, 36).map((m) => m[1]);
    expect(bytes.length).toBeGreaterThanOrEqual(13);
    return Buffer.from(bytes.join(""), "hex");
  });
  for (const [stem, suffix, expected] of [
    ["no-casing", "", [false, false, false, false, false, false]],
    ["upper-only", ".toUpperCase()", [true, true, false, false, false, false]],
    ["lower-only", ".toLowerCase()", [false, false, true, true, true, true]],
  ] as const) {
    const { input, gen } = emit(
      stem,
      `function print(s: string): void { console.log(s${suffix}); } print("Straße ΟΣ");`,
    );
    runGo(gen, input, stem);
    const binary = join(dir, stem + (process.platform === "win32" ? ".exe" : ""));
    const bytes = readFileSync(binary);
    expect(markers.map((needle) => bytes.includes(needle))).toEqual(expected);
    const n = spawnSync("go", ["build", "-trimpath", "-o", binary + ".unstripped", gen], {
      cwd: dir,
      encoding: "utf8",
      timeout: 90_000,
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOWORK: "off",
        GOTOOLCHAIN: "local",
        GOPROXY: "off",
      },
    });
    expect([n.error, n.status, n.stderr]).toEqual([undefined, 0, ""]);
    const nm = spawnSync("go", ["tool", "nm", binary + ".unstripped"], {
      cwd: dir,
      encoding: "utf8",
    });
    expect([nm.error, nm.status, nm.stderr]).toEqual([undefined, 0, ""]);
    expect(nm.stdout.includes("/core.Text.defaultCase")).toBe(stem !== "no-casing");
    expect(nm.stdout.includes("/core.lowerCaseFinalSigma")).toBe(stem === "lower-only");
  }
}, 120_000);
