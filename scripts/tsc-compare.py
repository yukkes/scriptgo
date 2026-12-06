#!/usr/bin/env python3
"""Compare the converted tsc (tscgo) with Node running the same tsc source.

    scripts/tsc-compare.py [--limit N] [--jobs J] [--filter SUBSTR] [--show N] [--no-cache]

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
import argparse, concurrent.futures as cf, hashlib, json, os, re, shutil, sqlite3, subprocess, sys, tempfile, zlib

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TS = os.path.join(ROOT, "third_party/typescript-go/_submodules/TypeScript")
WORK = os.path.join(ROOT, ".work/tsc")
TSCGO = os.path.join(WORK, "tscgo")
NODETSC = os.path.join(WORK, "src/compiler/_nodetsc.js")
OUT = os.path.join(WORK, "compare")
NODE_CACHE_DB = os.path.join(WORK, "node-cache.sqlite")
NODE_COMPILE_CACHE = os.path.join(WORK, "node-compile-cache")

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


def run(cmd, cwd, timeout, env=None):
    try:
        p = subprocess.run(cmd, cwd=cwd, capture_output=True, timeout=timeout, env=env)
        return p.returncode, p.stdout.decode("utf-8", "replace") + p.stderr.decode("utf-8", "replace")
    except subprocess.TimeoutExpired:
        return "timeout", ""


def snapshot(d):
    od = os.path.join(d, "out")
    if not os.path.isdir(od):
        return {}
    out = {}
    for dp, _, fs in os.walk(od):
        for f in fs:
            p = os.path.join(dp, f)
            out[os.path.relpath(p, od)] = open(p, encoding="utf-8", errors="replace").read()
    return out


def run_side(cmd, args, files, timeout, env):
    d = tempfile.mkdtemp(prefix="tscmp")
    try:
        for name, content in files:
            p = os.path.join(d, name.lstrip("/"))
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w", encoding="utf-8", errors="surrogateescape") as w:
                w.write(content)
        code, text = run(cmd + args, d, timeout, env=env)
        return (code, text.replace(d, "<dir>"), snapshot(d))
    finally:
        shutil.rmtree(d, ignore_errors=True)


def node_fingerprint():
    h = hashlib.sha256()
    with open(NODETSC, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    ver = subprocess.run(["node", "--version"], capture_output=True, text=True).stdout.strip()
    h.update(ver.encode("utf-8"))
    # Include lib.*.d.ts metadata next to _nodetsc.js so lib edits invalidate cache.
    lib_dir = os.path.dirname(NODETSC)
    for name in sorted(os.listdir(lib_dir)):
        if name.startswith("lib.") and name.endswith(".d.ts"):
            st = os.stat(os.path.join(lib_dir, name))
            h.update(f"{name}:{st.st_size}:{st.st_mtime_ns}\0".encode("utf-8"))
    return h.hexdigest()


def case_key(fp, args, files):
    h = hashlib.sha256()
    h.update(fp.encode("ascii"))
    h.update(b"\0")
    for a in args:
        h.update(a.encode("utf-8", "surrogateescape"))
        h.update(b"\0")
    h.update(b"\1")
    for name, content in files:
        h.update(name.encode("utf-8", "surrogateescape"))
        h.update(b"\0")
        h.update(content.encode("utf-8", "surrogateescape"))
        h.update(b"\0")
    return h.hexdigest()


class NodeCache:
    """SQLite-backed cache of Node reference outputs, auto-invalidated by fingerprint."""

    def __init__(self, db_path, fp):
        self.fp = fp
        self.db_path = db_path
        self.conn = sqlite3.connect(db_path)
        self.conn.execute("PRAGMA journal_mode=WAL")
        self.conn.execute("PRAGMA synchronous=NORMAL")
        self.conn.execute("CREATE TABLE IF NOT EXISTS cache (k TEXT PRIMARY KEY, fp TEXT NOT NULL, v BLOB NOT NULL)")
        self.conn.execute("DELETE FROM cache WHERE fp != ?", (fp,))
        self.conn.commit()
        self.mem = dict(self.conn.execute("SELECT k, v FROM cache WHERE fp = ?", (fp,)))
        self.pending = []

    def get(self, key):
        raw = self.mem.get(key)
        if raw is None:
            return None
        code, text, files = json.loads(zlib.decompress(raw).decode("utf-8", "surrogatepass"))
        return (code, text, files)

    def put(self, key, val):
        raw = zlib.compress(json.dumps(val, separators=(",", ":")).encode("utf-8", "surrogatepass"), 1)
        self.pending.append((key, self.fp, raw))
        if len(self.pending) >= 200:
            self.flush()

    def flush(self):
        if not self.pending:
            return
        self.conn.executemany("INSERT OR REPLACE INTO cache (k, fp, v) VALUES (?, ?, ?)", self.pending)
        self.conn.commit()
        self.pending.clear()

    def close(self):
        self.flush()
        self.conn.close()


def compare(path, timeout, go_env, node_env, cache_get, fp):
    opts, files = parse_case(path)
    args = args_for(opts, files)
    g = run_side([TSCGO], args, files, timeout, go_env)
    key = case_key(fp, args, files) if cache_get is not None else None
    n = cache_get(key) if cache_get is not None else None
    from_cache = n is not None
    new_cache = None
    if not from_cache:
        n = run_side(["node", NODETSC], args, files, timeout, node_env)
        if key is not None and n[0] != "timeout":
            new_cache = (key, n)
    elif n != g:
        # Verify any mismatch against a fresh Node invocation (zero false positives).
        n = run_side(["node", NODETSC], args, files, timeout, node_env)
        if key is not None and n[0] != "timeout":
            new_cache = (key, n)
    res = {"node": n, "go": g}
    if g[0] == "timeout" and n[0] != "timeout":
        return "timeout", res, args, new_cache
    if n == g:
        return "same", res, args, new_cache
    if g[0] != n[0] and isinstance(g[0], int) and g[0] not in (0, 1, 2):
        return "crash", res, args, new_cache
    if "Uncaught" in g[1] and "Uncaught" not in n[1]:
        return "crash", res, args, new_cache
    return "diff", res, args, new_cache


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--limit", type=int, default=200)
    ap.add_argument("--jobs", type=int, default=max(1, os.cpu_count() or 4))
    ap.add_argument("--filter", default="")
    ap.add_argument("--timeout", type=int, default=60)
    ap.add_argument("--show", type=int, default=15)
    ap.add_argument("--no-cache", action="store_true", help="bypass cached Node reference outputs")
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

    go_env = os.environ.copy()
    if a.jobs > 1:
        go_env.setdefault("GOMAXPROCS", "1")
    go_env.setdefault("GOGC", "400")
    go_env.setdefault("GOMEMLIMIT", "512MiB")

    node_env = os.environ.copy()
    if "NODE_COMPILE_CACHE" not in node_env:
        os.makedirs(NODE_COMPILE_CACHE, exist_ok=True)
        node_env["NODE_COMPILE_CACHE"] = NODE_COMPILE_CACHE
        if not os.listdir(NODE_COMPILE_CACHE):
            subprocess.run(["node", NODETSC, "--version"], capture_output=True, env=node_env)

    cache = None
    fp = ""
    if not a.no_cache:
        fp = node_fingerprint()
        cache = NodeCache(NODE_CACHE_DB, fp)
    cache_get = cache.get if cache is not None else None

    summary = {}
    try:
        with cf.ThreadPoolExecutor(a.jobs) as ex:
            futs = {ex.submit(compare, c, a.timeout, go_env, node_env, cache_get, fp): c for c in cases}
            for f in cf.as_completed(futs):
                c = os.path.relpath(futs[f], os.path.join(TS, "tests/cases/conformance"))
                new_cache = None
                try:
                    kind, res, args, new_cache = f.result()
                except Exception as e:  # harness trouble, not a compiler result
                    kind, res, args = "error", None, [repr(e)]
                if cache is not None and new_cache is not None:
                    cache.put(new_cache[0], new_cache[1])
                summary[c] = kind
                if kind != "same" and res:
                    base = os.path.join(OUT, c.replace("/", "__"))
                    for side in ("node", "go"):
                        code, text, files = res[side]
                        with open(base + "." + side + ".txt", "w") as w:
                            w.write("args: %s\nexit: %s\n%s\n" % (" ".join(args), code, text))
                            for name in sorted(files):
                                w.write("==== %s\n%s\n" % (name, files[name]))
    finally:
        if cache is not None:
            cache.close()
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
