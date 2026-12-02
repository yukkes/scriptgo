// Writes path.posix/path.win32 results from Node for TestAgainstNode:
//   node rt/node/path/testdata/node-cases.mjs > /tmp/cases.json
//   PATH_CASES=/tmp/cases.json go test ./rt/node/path -run TestAgainstNode
import path from "node:path";
const inputs = ["", ".", "..", "/", "//", "///", "a", "a/", "a//b", "/a/b/", "/a/b/../c", "a/../..", "../a/./b/", "./", "/..", "a/b/c.txt", ".bashrc", "a/.b.c", "file.", "a/b.tar.gz", "..a", "a..", "C:", "C:\\", "C:/", "C:foo", "C:\\foo\\bar\\", "C:/Users/Me/", "c:\\Users\\me", "\\\\server\\share", "\\\\server\\share\\", "\\\\server\\share\\dir\\f.txt", "//server/share/x", "\\\\.\\PHYSICALDRIVE0", "\\\\?\\C:\\x", "\\foo\\..\\..\\bar", "rel\\a\\..\\b", "foo:bar", "a\\b:c", "D:..\\x", "/home/user/proj", "/home/user/proj/src/x.ts", "\\", "/a/b/c/", "x/y/../../.."];
const out = [];
for (const flavor of ["posix", "win32"]) {
  const p = path[flavor];
  for (const a of inputs) {
    out.push([flavor, "normalize", [a], p.normalize(a)]);
    out.push([flavor, "dirname", [a], p.dirname(a)]);
    out.push([flavor, "basename", [a], p.basename(a)]);
    out.push([flavor, "basename", [a, ".txt"], p.basename(a, ".txt")]);
    out.push([flavor, "extname", [a], p.extname(a)]);
    out.push([flavor, "isAbsolute", [a], p.isAbsolute(a)]);
    out.push([flavor, "parse", [a], p.parse(a)]);
    out.push([flavor, "resolve", [a], p.resolve(a)]);
    out.push([flavor, "toNamespacedPath", [a], p.toNamespacedPath(a)]);
    for (const b of ["", "x", "../y", "/abs", "C:\\Users\\Me", "\\\\server\\share\\folder", "c:/users/me/docs", "/a/b"]) {
      out.push([flavor, "join", [a, b], p.join(a, b)]);
      out.push([flavor, "resolve", [a, b], p.resolve(a, b)]);
      out.push([flavor, "relative", [a, b], p.relative(a, b)]);
    }
  }
  out.push([flavor, "join", [], p.join()]);
  out.push([flavor, "resolve", [], p.resolve()]);
}
console.log(JSON.stringify({ cwd: process.cwd(), cases: out }));
