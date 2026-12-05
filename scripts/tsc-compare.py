#!/usr/bin/env python3
"""Compare the converted tsc (tscgo) with Node running the same tsc source.

    scripts/tsc-compare.py [--limit N] [--jobs J] [--filter SUBSTR] [--show N]

Runs TypeScript conformance cases (tests/cases/conformance) through both
compilers with the same flags and compares exit code, stdout (diagnostics)
and every emitted file. Any difference is a scriptgo bug, since both run the
same compiler source. The Node reference is .work/tsc/src/compiler/_nodetsc.js, bundled
from .work/tsc/src with esbuild (scripts/tsc-selfbuild.sh makes both).

Cases: `// @filename: x` splits a case into files; other `// @name: value`
directives are passed as --name value. Without @lib, --lib es2020 is added on
both sides (the DOM lib makes tscgo slow, and the comparison does not need it).
Results go to .work/tsc/compare/: summary.json and, per differing case, the
two outputs.
"""
import argparse, concurrent.futures as cf, json, os, re, shutil, subprocess, sys, tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TS = os.path.join(ROOT, "third_party/typescript-go/_submodules/TypeScript")
WORK = os.path.join(ROOT, ".work/tsc")
TSCGO = os.path.join(WORK, "tscgo")
NODETSC = os.path.join(WORK, "src/compiler/_nodetsc.js")
OUT = os.path.join(WORK, "compare")

# Harness-only directives (not compiler options).
HARNESS = {"filename", "currentdirectory", "notypesandsymbols", "noimplicitreferences", "link", "symlink",
           "fullemitpaths", "reportdiagnostics", "capturesuggestions", "baselinefile", "includebuiltfile",
           "libfiles", "noerrortruncation", "suppressoutputpathcheck", "nocheck", "typescriptversion"}
DIRECTIVE = re.compile(r"^\s*//\s*@(\w+)\s*:\s*(.*?)\s*$")


def parse_case(path):
    text = open(path, encoding="utf-8", errors="surrogateescape").read()
    opts, files, cur, buf = [], [], os.path.basename(path), []
    for line in text.splitlines(keepends=True):
        m = DIRECTIVE.match(line)
        if m:
            name, value = m.group(1), m.group(2)
            if name.lower() == "filename":
                if buf or files:
                    files.append((cur, "".join(buf)))
                cur, buf = value, []
                continue
            if name.lower() not in HARNESS:
                opts.append((name, value))
            continue
        buf.append(line)
    files.append((cur, "".join(buf)))
    return opts, files


def args_for(opts, files):
    args, has_lib = [], False
    for name, value in opts:
        if "," in value and name.lower() not in ("lib", "types", "rootdirs", "typeroots"):
            value = value.split(",")[0].strip()  # a harness matrix: take the first
        if name.lower() == "lib":
            has_lib = True
        args += ["--" + name, value]
    if not has_lib:
        args += ["--lib", "es2020"]
    roots = [f for f, _ in files if re.search(r"\.(ts|tsx|mts|cts|js|jsx)$", f) and not f.endswith("tsconfig.json")]
    return args + ["--outDir", "out"] + roots


def run(cmd, cwd, timeout):
    try:
        p = subprocess.run(cmd, cwd=cwd, capture_output=True, timeout=timeout)
        return p.returncode, p.stdout.decode("utf-8", "replace") + p.stderr.decode("utf-8", "replace")
    except subprocess.TimeoutExpired:
        return "timeout", ""


def snapshot(d):
    out = {}
    od = os.path.join(d, "out")
    for dp, _, fs in os.walk(od):
        for f in fs:
            p = os.path.join(dp, f)
            out[os.path.relpath(p, od)] = open(p, encoding="utf-8", errors="replace").read()
    return out


def compare(path, timeout):
    opts, files = parse_case(path)
    args = args_for(opts, files)
    res = {}
    for side, cmd in (("node", ["node", NODETSC]), ("go", [TSCGO])):
        d = tempfile.mkdtemp(prefix="tscmp")
        try:
            for name, content in files:
                p = os.path.join(d, name.lstrip("/"))
                os.makedirs(os.path.dirname(p), exist_ok=True)
                open(p, "w", encoding="utf-8", errors="surrogateescape").write(content)
            code, text = run(cmd + args, d, timeout)
            res[side] = (code, text.replace(d, "<dir>"), snapshot(d))
        finally:
            shutil.rmtree(d, ignore_errors=True)
    n, g = res["node"], res["go"]
    if g[0] == "timeout" and n[0] != "timeout":
        return "timeout", res, args
    if n == g:
        return "same", res, args
    if g[0] != n[0] and isinstance(g[0], int) and g[0] not in (0, 1, 2):
        return "crash", res, args
    if "Uncaught" in g[1] and "Uncaught" not in n[1]:
        return "crash", res, args
    return "diff", res, args


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--limit", type=int, default=200)
    ap.add_argument("--jobs", type=int, default=max(1, (os.cpu_count() or 4) // 2))
    ap.add_argument("--filter", default="")
    ap.add_argument("--timeout", type=int, default=60)
    ap.add_argument("--show", type=int, default=15)
    a = ap.parse_args()
    cases = []
    for dp, _, fs in os.walk(os.path.join(TS, "tests/cases/conformance")):
        cases += [os.path.join(dp, f) for f in fs if f.endswith((".ts", ".tsx")) and a.filter in os.path.join(dp, f)]
    cases.sort()
    if a.limit and len(cases) > a.limit:
        step = len(cases) / a.limit  # spread the sample over all areas
        cases = [cases[int(i * step)] for i in range(a.limit)]
    shutil.rmtree(OUT, ignore_errors=True)
    os.makedirs(OUT)
    summary = {}
    with cf.ThreadPoolExecutor(a.jobs) as ex:
        futs = {ex.submit(compare, c, a.timeout): c for c in cases}
        for f in cf.as_completed(futs):
            c = os.path.relpath(futs[f], os.path.join(TS, "tests/cases/conformance"))
            try:
                kind, res, args = f.result()
            except Exception as e:  # harness trouble, not a compiler result
                kind, res, args = "error", None, [repr(e)]
            summary[c] = kind
            if kind != "same" and res:
                base = os.path.join(OUT, c.replace("/", "__"))
                for side in ("node", "go"):
                    code, text, files = res[side]
                    with open(base + "." + side + ".txt", "w") as w:
                        w.write("args: %s\nexit: %s\n%s\n" % (" ".join(args), code, text))
                        for name in sorted(files):
                            w.write("==== %s\n%s\n" % (name, files[name]))
    json.dump(summary, open(os.path.join(OUT, "summary.json"), "w"), indent=1, sort_keys=True)
    counts = {}
    for k in summary.values():
        counts[k] = counts.get(k, 0) + 1
    print("cases %d: %s" % (len(summary), ", ".join("%s %d" % kv for kv in sorted(counts.items()))))
    shown = 0
    for c, k in sorted(summary.items()):
        if k != "same" and shown < a.show:
            print("  %-8s %s" % (k, c))
            shown += 1


if __name__ == "__main__":
    main()
