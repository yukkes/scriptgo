#!/usr/bin/env python3
"""Extract the pinned ScriptC upstream scalar case tables to compact Go constants."""

import argparse
from hashlib import sha256
from pathlib import Path
import os
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
VENDOR = ROOT / "packages/runtime/vendor/quickjs-ng"
OUT = ROOT / "packages/go-runtime/core"
INPUT_SHA = {
    "libunicode.c": "d88f53190ad772dd09b2beb93ffb8fc3097852f4987485aac8663a00189c43eb",
    "libunicode.h": "ad13f66aaea3fab1616e84b9c048f2a315e1bdbab628b966617a7a3e55bcba2b",
    "libunicode-table.h": "2ec1c935e1268c1bd76ac10cad63e6e0f1f4bb3f125e69ddcfc2b9123582b8db",
    "cutils.h": "810709e35fe0ece09321ad4c207dba9973aa19f91fa909e00754896b39cc3201",
}
ROW_SHA = "0a7e9f5be62ec89152cc98d0d7c912c758eb20a2607ca02f80390025d2fec590"

# Emit exact scalar default mappings and Final_Sigma properties. Surrogates
# are preserved without a Unicode lookup by the Go UTF-16 decoder.
PROBE = r'''
#include <inttypes.h>
#include <stdio.h>
#include "libunicode.h"
int main(void) {
  uint32_t m[LRE_CC_RES_LEN_MAX];
  for (uint32_t c = 0; c <= 0x10ffff; ++c) {
    if (c >= 0xd800 && c <= 0xdfff) continue;
    for (int lower = 0; lower < 2; ++lower) {
      int n = lre_case_conv(m, c, lower);
      if (n == 1 && m[0] == c) continue;
      printf("%c\t%06" PRIX32, lower ? 'L' : 'U', c);
      for (int i = 0; i < n; ++i) printf("\t%06" PRIX32, m[i]);
      puts("");
    }
    if (lre_is_cased(c)) printf("C\t%06" PRIX32 "\n", c);
    if (lre_is_case_ignorable(c)) printf("I\t%06" PRIX32 "\n", c);
  }
  return ferror(stdout) != 0;
}
'''

NODE_CHECK = r'''
import {readFileSync} from "node:fs";
if (process.versions.node !== "24.22.1" || process.versions.unicode !== "17.0")
  throw Error("expected Node 24.22.1 with Unicode 17.0");
const rows = new Set(readFileSync(process.argv[1], "utf8").trimEnd().split("\n"));
const count = rows.size;
const h = c => c.toString(16).toUpperCase().padStart(6, "0");
function take(...chunks) {
  const line = chunks.join("\t");
  if (!rows.delete(line)) throw Error("pinned Node and vendored ScriptC disagree: " + line);
}
for (let c = 0; c <= 0x10ffff; c++) {
  if (c >= 0xd800 && c <= 0xdfff) continue;
  const x = String.fromCodePoint(c);
  const u = x.toUpperCase(), l = x.toLowerCase();
  if (u !== x) take("U", h(c), ...Array.from(u, y => h(y.codePointAt(0))));
  if (l !== x) take("L", h(c), ...Array.from(l, y => h(y.codePointAt(0))));
  if (/\p{Cased}/u.test(x)) take("C", h(c));
  if (/\p{Case_Ignorable}/u.test(x)) take("I", h(c));
}
if (rows.size) throw Error("vendored ScriptC has additional rows: " + rows.size);
console.log(count + " mappings and property rows match pinned Node");
'''


def code(n):
    return n.to_bytes(3, "big")


def mapping(rows):
    single = [(src, dest[0] - src) for src, dest in rows if len(dest) == 1 and src >= 128]
    # Combining equal-delta neighbors at stride one/two produces disjoint
    # searchable intervals; the low bit distinguishes alternating cased pairs.
    spans = bytearray()
    i = 0
    while i < len(single):
        src, delta = single[i]
        end = src
        step = 1
        if i + 1 < len(single):
            nxt, nxt_delta = single[i+1]
            if nxt_delta == delta and nxt - src in (1, 2):
                step = nxt - src
        i += 1
        while i < len(single) and single[i] == (end + step, delta):
            end += step
            i += 1
        spans += code(src) + code(end) + bytes([step]) + delta.to_bytes(3, "big", signed=True)
    expand = bytearray()
    for src, dest in rows:
        if len(dest) > 1:
            assert 2 <= len(dest) <= 3
            expand += code(src) + bytes([len(dest)]) + b"".join(map(code, dest + [0]*(3-len(dest))))
    return spans, expand


def ranges(values):
    output = bytearray()
    i = 0
    while i < len(values):
        start = end = values[i]
        i += 1
        while i < len(values) and values[i] == end + 1:
            end += 1
            i += 1
        output += code(start) + code(end)
    return output


def constant(name, content, width):
    # Group only whole records; gofmt has nothing to infer about binary data.
    assert content
    return "const " + name + " = " + " +\n\t".join(
        '"' + "".join(f"\\x{b:02x}" for b in content[i:i+width]) + '"'
        for i in range(0, len(content), width)
    ) + "\n\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="verify tracked generated files")
    parser.add_argument("--node", help="optionally compare every nontrivial row with pinned Node")
    args = parser.parse_args()
    for name, expect in INPUT_SHA.items():
        actual = sha256((VENDOR / name).read_bytes()).hexdigest()
        if actual != expect:
            raise SystemExit(f"upstream input changed: {name}: {actual}")
    with tempfile.TemporaryDirectory(prefix="scriptgo-casegen-") as d:
        d = Path(d)
        src, exe = d / "extract.c", d / "extract"
        src.write_text(PROBE, encoding="utf8")
        subprocess.run([os.getenv("CC", "cc"), "-std=c11", "-D_GNU_SOURCE", "-O2",
                        "-I", str(VENDOR), str(src), str(VENDOR/"libunicode.c"),
                        "-o", str(exe)], check=True)
        data = subprocess.check_output([str(exe)])
        if sha256(data).hexdigest() != ROW_SHA:
            raise SystemExit("extracted Unicode mappings differ from the pinned upstream")
        if args.node:
            records = d / "case.tsv"
            records.write_bytes(data)
            subprocess.run([args.node, "--input-type=module", "-e", NODE_CHECK, str(records)],
                           check=True)
    maps = {"U": [], "L": []}
    flags = {"C": [], "I": []}
    for line in data.decode("ascii").splitlines():
        tag, cp, *dest = line.split("\t")
        c = int(cp, 16)
        if tag in maps:
            mapped = [int(v, 16) for v in dest]
            if c < 128:
                start = 97 if tag == "U" else 65
                assert start <= c < start + 26 and mapped == [c + (-32 if tag == "U" else 32)]
            maps[tag].append((c, mapped))
        else:
            assert not dest
            flags[tag].append(c)
    # Each direction has private constants, and only lower needs context data.
    upper, upper_multi = mapping(maps["U"])
    lower, lower_multi = mapping(maps["L"])
    generated = "// Code generated by scripts/gen-scriptgo-default-case.py; DO NOT EDIT.\n"
    generated += "// Unicode 17.0 from vendored QuickJS, see text_case_data.LICENSE.\n\npackage core\n\n"
    generated += constant("uppercaseCaseRanges", upper, 20)
    generated += constant("uppercaseCaseExpansions", upper_multi, 26)
    generated += constant("lowercaseCaseRanges", lower, 20)
    generated += constant("lowercaseCaseExpansions", lower_multi, 26)
    generated += constant("lowercaseCasedRanges", ranges(flags["C"]), 24)
    generated += constant("lowercaseIgnorableRanges", ranges(flags["I"]), 24)
    notice = (VENDOR / "libunicode-table.h").read_text(encoding="utf8").split("/*", 3)[3]
    notice = notice.split("*/", 1)[0].strip()
    assert notice.startswith("UNICODE LICENSE V3")
    notice = "Derived from the vendored QuickJS Unicode tables; data notice follows.\n\n" + notice + "\n"
    for name, content in {"text_case_data.go": generated.rstrip() + "\n",
                          "text_case_data.LICENSE": notice}.items():
        p = OUT / name
        if args.check:
            if p.read_bytes() != content.encode("utf8"):
                raise SystemExit(f"generated file differs: {p}")
        else:
            p.write_bytes(content.encode("utf8"))
    print("10494 extracted rows, sha256 " + ROW_SHA)


if __name__ == "__main__":
    main()
