import { mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { makeHarness } from "./harness.js";

const { root, dir, cli, put, runGo } = makeHarness();

test("Node POSIX path lexical operations preserve root, suffix and UTF-16 edges", () => {
  const entry = put(
    "path-posix.ts",
    `
import { posix } from "node:path";
console.log("base", posix.basename("/x/y.ts", ".ts"), posix.basename("/x/y", "y"), posix.basename("y", "y"));
console.log("dirs", posix.dirname("//name"), posix.dirname("name"), posix.dirname("/a//b/"), posix.extname(".profile"), posix.extname("..."));
console.log("norm", posix.normalize("/x//./y/../"), posix.normalize("x/../"), posix.join("", "/x/", "./y"), posix.join());
console.log("roots", posix.isAbsolute("/a"), posix.isAbsolute("a"), posix.basename("/\\uD800.txt", ".txt") === "\\uD800");
`,
  );
  const source = join(dir, "path-posix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "path-posix")).toBe(
    "base y y \ndirs // . /a/  .\nnorm /x/ ./ /x/y .\nroots true false true\n",
  );
});

test("Node POSIX path scalar matrix matches the fixed Node path oracle", () => {
  const paths = [
    "",
    "/",
    "//",
    "///",
    ".",
    "..",
    "...",
    "/.x",
    "/a/../",
    "a//b///",
    "////a",
    "/a//b/",
    "a..",
    ".a.b",
    "a.b.",
    "a/../../b",
    "../a/../../",
    "C:\\dir\\file.txt",
    "a\x00b.txt",
    "😀/file😀.txt",
    "/\uD800.txt",
  ];
  const suffixes = ["", "b", ".txt", "file😀.txt", "/", "///", "."];
  const code = ['import { posix } from "node:path";'];
  for (const path of paths) {
    const p = JSON.stringify(path);
    code.push(
      `console.log("lex", posix.dirname(${p}), posix.extname(${p}), posix.normalize(${p}), posix.join("/x", ${p}, "../z/"), posix.isAbsolute(${p}));`,
    );
    for (const suffix of suffixes)
      code.push(`console.log("base", posix.basename(${p}, ${JSON.stringify(suffix)}));`);
  }
  const entry = put("path-posix-matrix.ts", code.join("\n"));
  const source = join(dir, "path-posix-matrix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "path-posix-matrix").split("\n")).toHaveLength(
    paths.length * (1 + suffixes.length) + 1,
  );
});

test("explicit Win32 paths preserve drive, UNC, mixed separator and UTF-16 semantics", () => {
  const paths = [
    "",
    "/",
    "\\",
    "\\\\",
    "C:",
    "c:file.ts",
    "C:/abc.ts",
    "C:\\short\\foo.\\",
    "Z:/one\\two/",
    "/root/relative\\",
    "\\\\server\\share",
    "\\\\server\\share\\",
    "\\\\server\\share\\file.ts",
    "\\\\server\\/share\\folder/",
    "//server//share//",
    "//server",
    "//?/",
    "\\\\?\\C:\\dir\\file.ts",
    "\\\\?\\UNC\\host\\share\\file",
    "é:\\file",
    "0:/file",
    "a\\..\\...\\",
    ".profile",
    "..foo",
    "x/..",
    "😀\\\uD800.ts",
  ];
  const suffixes = ["", ".ts", "foo.", "xfoo.", "file", "\\", ".TS"];
  const code = ['import { win32 } from "node:path";'];
  for (const path of paths) {
    const p = JSON.stringify(path);
    code.push(
      `console.log("parts", win32.isAbsolute(${p}), win32.dirname(${p}), win32.extname(${p}));`,
    );
    for (const suffix of suffixes)
      code.push(`console.log("base", win32.basename(${p}, ${JSON.stringify(suffix)}));`);
  }
  code.push('console.log(win32.basename("C:/x/\\uD800.ts", ".ts") === "\\uD800");');
  const entry = put("path-win32-matrix.ts", code.join("\n"));
  const source = join(dir, "path-win32-matrix.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(source, "utf8");
  expect(generated).toContain("node/pathwin32");
  expect(generated).not.toContain("node/pathposix");
  const lines = runGo(source, entry, "path-win32-matrix").split("\n");
  expect(lines).toHaveLength(paths.length * (1 + suffixes.length) + 2);
  expect(lines.at(-2)).toBe("true");
});

test("Win32 path operations are not silently replaced with POSIX operations", () => {
  const entry = put(
    "win32-path.ts",
    'import { win32 } from "node:path"; console.log(win32.resolve("C:/x/y/../z"));',
  );
  const source = put("win32-path.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*path\.win32Resolve/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("Node UTF-8 file reads match bytes and use a local bindingless catch for failed reads", () => {
  put("filesystem-input.txt", "漢字😀");
  writeFileSync(
    join(dir, "filesystem-invalid.txt"),
    Buffer.from([0xe2, 0x82, 0x21, 0xed, 0xa0, 0x80, 0xf0, 0x9f, 0xa6]),
  );
  const entry = put(
    "file-read.ts",
    `
import { readFileSync } from "node:fs";
try {
  console.log(readFileSync("./filesystem-input.txt", "utf8"));
  const invalid = readFileSync("./filesystem-invalid.txt", "utf8");
  console.log(invalid);
  readFileSync("./filesystem-always-missing.txt", "utf8");
  console.log("not reached");
} catch {
  console.log("caught");
} finally {
  console.log("finally");
}
`,
  );
  const source = join(dir, "file-read.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(source, entry, "file-read")).toBe("漢字😀\n�!����\ncaught\nfinally\n");
});

test("Node file errors cannot be exposed as placeholder values through a bound catch", () => {
  const entry = put(
    "bound-file-error.ts",
    `import { readFileSync } from "node:fs";
try { console.log(readFileSync("missing", "utf8")); }
catch (err) { if (err instanceof Error) console.log(err.message); }`,
  );
  const source = put("bound-file-error.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*readFileSync without a local catch/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("an unhandled file read is not lowered to an invented Node system error", () => {
  const entry = put(
    "unhandled-file-error.ts",
    'import { readFileSync } from "node:fs"; console.log(readFileSync("missing", "utf8"));',
  );
  const source = put("unhandled-file-error.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*readFileSync without a local catch/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("typed POSIX path.parse preserves UTF-16, layout, and fresh record identity", () => {
  const entry = put(
    "posix-parsed-path.ts",
    `
import { parse } from "node:path/posix";
import * as path from "node:path";
function print(pathname: string): void {
  const p = parse(pathname);
  console.log(p.root + "|" + p.dir + "|" + p.base + "|" + p.ext + "|" + p.name);
}
for (const s of ["", ".", "..", "...", "/", "//", "/..", "//..", "///..", "/./",
   ".hidden", "file.", "dir//sub//", "é/😀.tŝt", "/multi//leaf"]) print(s);
const first = path.posix.parse("orig.ts");
const second = parse("orig.ts");
first.base = "changed";
console.log("identity", first === second, second.base, second.ext);
const unicode = parse("dir/\\ud801.x");
console.log("UTF16", unicode.name.charCodeAt(0), unicode.ext.length);
`,
  );
  const output = join(dir, "posix-parsed-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(readFileSync(output, "utf8")).toContain("pathposix.Parse(path)");
  expect(runGo(output, entry, "posix-parsed-path")).toBe(
    "||||\n||.||.\n||..||..\n||...|.|..\n/|/|||\n/|/|||\n/|/|..|.|.\n/|/|..||..\n/|//|..||..\n/|/|.||.\n||.hidden||.hidden\n||file.|.|file\n|dir/|sub||sub\n|é|😀.tŝt|.tŝt|😀\n/|/multi/|leaf||leaf\nidentity false orig.ts .ts\nUTF16 55297 2\n",
  );
});

test("typed Win32 path.parse and format preserve roots, UNC shares, and UTF-16", () => {
  const entry = put(
    "win-parsed-path.ts",
    `
import { parse, format } from "node:path/win32";
function print(value: string): void {
  const p = parse(value);
  console.log(p.root + "|" + p.dir + "|" + p.base + "|" + p.ext + "|" + p.name + "|" + format(p));
}
for (const s of ["", "C:", "C:/", "C:\\\\a\\\\..", "C:/mix\\\\f.é", "a:b.", "x\\\\a:b.",
   "\\\\\\\\server\\\\share", "\\\\\\\\server\\\\share\\\\a\\\\main.js", "\\\\\\\\server", "\\\\\\\\?\\\\C:\\\\notes.md", "dir/\\ud801.dat"]) {
  print(s);
}
const p = parse("C:/a/file.txt");
const q = parse("C:/a/file.txt");
p.ext = ".ignored";
console.log("independent", p === q, q.ext, format(q));
`,
  );
  const output = join(dir, "win-parsed-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("pathwin32.Parse(path)");
  expect(generated).toContain("pathwin32.Format");
  expect(generated).not.toContain("pathposix.Parse");
  expect(runGo(output, entry, "win-parsed-path")).toBe(
    "|||||\nC:|C:||||C:\nC:/|C:/||||C:/\nC:\\|C:\\a|..||..|C:\\a\\..\nC:/|C:/mix|f.é|.é|f|C:/mix\\f.é\na:|a:|b.|.|b|a:b.\n|x|a:b.|.|a:b|x\\a:b.\n\\\\server\\share|\\\\server\\share||||\\\\server\\share\n\\\\server\\share\\|\\\\server\\share\\a|main.js|.js|main|\\\\server\\share\\a\\main.js\n\\|\\|server||server|\\server\n\\\\?\\C:\\|\\\\?\\C:\\|notes.md|.md|notes|\\\\?\\C:\\notes.md\n|dir|�.dat|.dat|�|dir\\�.dat\nindependent false .txt C:/a\\file.txt\n",
  );
});

test("typed POSIX path.format round-trips ParsedPath and uses plain string defaults", () => {
  const entry = put(
    "posix-format-path.ts",
    `
import { format, parse } from "node:path/posix";
type Fields = {root: string; dir: string; base: string; name: string; ext: string};
function fields(root: string, dir: string, base: string, name: string, ext: string): Fields {
  return {root, dir, base, name, ext};
}
console.log(format(parse("/home//x.y")));
console.log(format(parse("/..")));
console.log(format(fields("/", "", "", "n", "txt")));
console.log(format(fields("/ignored", "kept/", "b", "ignored", "zip")));
console.log(format(fields("", "", "", "n", ".txt")));
console.log(format(fields("", "", "", "", "txt")));
console.log("units", format(fields("", "", "", "\\ud801", "x")).charCodeAt(0));
`,
  );
  const output = join(dir, "posix-format-path.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "posix-format-path")).toBe(
    "/home//x.y\n/..\n/n.txt\nkept//b\nn.txt\n.txt\nunits 55297\n",
  );
});

test("typed POSIX path.format refuses an unrepresented optional shell", () => {
  const input = put(
    "posix-format-optional.ts",
    'import { format } from "node:path/posix"; console.log(format({ root: "/", name: "n", ext: "txt" }));',
  );
  const output = put("posix-format-optional.go", "unchanged\n");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002:.*non-scalar record/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed existsSync agrees with Node on files, directories, and missing paths", () => {
  const file = put("regular file.txt", "unchanged fixture bytes");
  const subdir = join(dir, "exists-subdir");
  mkdirSync(subdir);
  const cases: [string, boolean][] = [
    ["", false],
    [file, true],
    [subdir, true],
    [join(subdir, "missing"), false],
    [file + "\0extra", false],
  ];
  if (process.platform !== "win32") {
    const link = join(dir, "exists-link");
    const dangling = join(dir, "exists-dangling");
    const loop = join(dir, "exists-loop");
    symlinkSync(file, link);
    symlinkSync(join(dir, "absent-for-link"), dangling);
    symlinkSync(loop, loop);
    cases.push(
      [link, true],
      [dangling, false],
      [loop, false],
      [file + "/", false],
      [subdir + "/", true],
    );
  }
  const entry = put(
    "typed-exists.ts",
    [
      'import { existsSync as exists } from "node:fs";',
      ...cases.map(([path]) => `console.log("exists", exists(${JSON.stringify(path)}));`),
    ].join("\n"),
  );
  const output = join(dir, "typed-exists.go");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  expect(runGo(output, entry, "typed-exists")).toBe(
    cases.map(([, expected]) => `exists ${expected}\n`).join(""),
  );
  expect(readFileSync(file, "utf8")).toBe("unchanged fixture bytes");
});

test("an untyped fs.existsSync path is not silently coerced to a string", () => {
  const entry = put(
    "untyped-exists.ts",
    `
import { existsSync } from "node:fs";
function check(p: any): boolean { return existsSync(p); }
console.log(check(123));
`,
  );
  const output = put("untyped-exists.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", output);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002/);
  expect(readFileSync(output, "utf8")).toBe("unchanged\n");
});

test("typed Win32 normalize and join preserve lexical roots and argument effects", () => {
  const input = put(
    "win32-lexical-normalize.ts",
    String.raw`
import { win32 } from "node:path";
import { normalize, join } from "node:path/win32";
function show(s: string): void { console.log("norm", normalize(s)); }
for (const path of ["", ".", "..", "a/../", "a/../../b", "a/./b//", "c:", "D:foo/../bar",
  "C:/a/../b", "/a/../b", "//server/share/a/..", "//server/share", "///server/share",
  "//?/C:/alpha/../beta", "//./COM1", "C:/😀/é", "x/\uD800"])
  show(path);
console.log("join", join());
console.log("join", join("//server", "share", "a", "..", "😀"));
console.log("join", win32.join("C:/a", "b", "..", "c/"));
console.log("join", win32.join("//", "server", "share"));
console.log("UTF16", join("root", "\uD801").charCodeAt(5));
let calls = 0;
function get(s: string): string { calls += 1; console.log("arg", s); return s; }
console.log("order", win32.join(get("one"), get("two"), get("three")), calls);
`,
  );
  const output = join(dir, "win32-lexical-normalize.go");
  const result = cli("build", input, "--emit=go", "-o", output);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const generated = readFileSync(output, "utf8");
  expect(generated).toContain("pathwin32.Normalize");
  expect(generated).toContain("pathwin32.Join");
  expect(generated).not.toContain("node/pathposix");
  const actual = runGo(output, input, "win32-lexical-normalize");
  expect(actual.split("\n")).toHaveLength(27);
  expect(actual.endsWith("order one\\two\\three 3\n")).toBe(true);
});

test("typed file text reads preserve ASCII masking, Latin-1 and UTF-16LE units", () => {
  writeFileSync(join(dir, "bytes.bin"), Buffer.from(Array.from({ length: 256 }, (_, i) => i)));
  writeFileSync(
    join(dir, "wide.bin"),
    Buffer.from([
      0xff, 0xfe, 0, 0, 0x41, 0, 0, 0xd8, 0x21, 0, 0, 0xdc, 0x3e, 0xd8, 0xa6, 0xdd, 0xff, 0xff,
      0xee,
    ]),
  );
  const input = put(
    "file-encodings.ts",
    `
import { readFileSync } from "node:fs";
function name(path: string): string { console.log("name", path); return path; }
try {
 const a = readFileSync(name("./bytes.bin"),"ascii");
 const l = readFileSync("./bytes.bin","latin1");
 const b = readFileSync("./bytes.bin","binary");
 const u = readFileSync("./wide.bin","utf16le");
 const k = readFileSync("./wide.bin","utf-16le");
 const s = readFileSync("./wide.bin","ucs2");
 const c = readFileSync("./wide.bin","ucs-2");
 console.log("byte widths",a.length,l.length,a.charCodeAt(128),a.charCodeAt(255),l.charCodeAt(128),l.charCodeAt(255),l===b);
 console.log("wide widths",u.length,u===k,u===s,u===c);
 console.log("wide units",u.charCodeAt(0),u.charCodeAt(1),u.charCodeAt(2),u.charCodeAt(3),u.charCodeAt(4),u.charCodeAt(5),u.charCodeAt(6),u.charCodeAt(7),u.charCodeAt(8));
 readFileSync("./missing.bin", "latin1");
 console.log("not reached");
} catch { console.log("caught"); } finally { console.log("finally"); }
`,
  );
  const source = join(dir, "file-encodings.go");
  const result = cli("build", input, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(source, "utf8");
  expect(go).toContain("fsread.ASCII");
  expect(go).toContain("fsread.Latin1");
  expect(go).toContain("fsread.UTF16LE");
  expect(runGo(source, input, "file-encodings")).toBe(
    "name ./bytes.bin\nbyte widths 256 256 0 127 128 255 true\nwide widths 9 true true true\nwide units 65279 0 65 55296 33 56320 55358 56742 65535\ncaught\nfinally\n",
  );
});

test("dynamic text encoding is not silently coerced and preserves output", () => {
  const entry = put(
    "file-encoding-refused.ts",
    `import { readFileSync } from "node:fs";
function read(encoding: "utf8" | "hex"): void {
  try { console.log(readFileSync("missing", encoding)); } catch { console.log("caught"); }
}
read("hex");`,
  );
  const source = put("file-encoding-refused.go", "unchanged\n");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect(result.status).not.toBe(0);
  expect(result.stderr).toMatch(/SC3002.*supported literal text encoding/);
  expect(readFileSync(source, "utf8")).toBe("unchanged\n");
});

test("typed hex and base64 file encoding match Node without affecting binary reads", () => {
  writeFileSync(join(dir, "two.bin"), Buffer.from([0xff, 0xee]));
  writeFileSync(join(dir, "all.bin"), Buffer.from(Array.from({ length: 256 }, (_, i) => i)));
  writeFileSync(join(dir, "empty.bin"), Buffer.alloc(0));
  const entry = put(
    "encoded-file.ts",
    `
import { readFileSync } from "node:fs";
try {
 const hex = readFileSync("./two.bin", "hex");
 const base64 = readFileSync("./two.bin", "base64");
 const url = readFileSync("./two.bin", "base64url");
 console.log("short",hex,base64,url);
 const whole = readFileSync("./all.bin", "hex");
 const all64 = readFileSync("./all.bin","base64");
 const allurl = readFileSync("./all.bin","base64url");
 console.log("whole", whole.length, all64.length, allurl.length);
 console.log("suffix", whole.slice(-8), all64.slice(-8), allurl.slice(-8));
 const eh = readFileSync("./empty.bin","hex");
 const eu = readFileSync("./empty.bin","base64url");
 console.log("empty",eh.length,eu.length);
 readFileSync("./missing.bin","base64");
 console.log("unexpected");
} catch { console.log("caught"); } finally { console.log("finally"); }
`,
  );
  const source = join(dir, "encoded-file.go");
  const result = cli("build", entry, "--emit=go", "-o", source);
  expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
  const go = readFileSync(source, "utf8");
  expect(go).toContain("fshex.Read");
  expect(go).toContain("fsbase64.Read");
  expect(go).toContain("fsbase64.ReadURL");
  expect(runGo(source, entry, "encoded-file")).toBe(
    "short ffee /+4= _-4\nwhole 512 344 342\nsuffix fcfdfeff /P3+/w== r7_P3-_w\nempty 0 0\ncaught\nfinally\n",
  );
});
