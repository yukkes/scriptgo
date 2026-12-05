#!/usr/bin/env python3
"""Benchmark scriptgo against upstream TypeScript compiler sources and conformance tests.

Usage:
  scripts/conformance-check.py [--compiler] [--conformance] [--go-build] [--jobs 8] [--json out.json]

Defaults to running both --compiler and --conformance (with --go-build).
Requires the scriptgo binary at .work/bin/scriptgo (or --scriptgo PATH) and the
upstream TypeScript submodule at third_party/typescript-go/_submodules/TypeScript.
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

ANSI_RE = re.compile(r"\x1b\[[0-9;]*m")
DIR_RE = re.compile(r"^\s*//\s*@([A-Za-z0-9_]+)\s*:\s*(.*)$", re.IGNORECASE)


def find_repo_root() -> Path:
    return Path(__file__).resolve().parent.parent


def run_scan_one(scriptgo: str, path: Path, base: Path):
    rel = str(path.relative_to(base))
    try:
        r = subprocess.run([scriptgo, "scan", str(path)], capture_output=True, text=True, timeout=30)
    except subprocess.TimeoutExpired:
        return (rel, None, "timeout")
    if r.returncode != 0:
        err = (r.stderr or r.stdout).strip().splitlines()[:3]
        return (rel, None, " | ".join(err))
    try:
        return (rel, json.loads(r.stdout), None)
    except Exception as e:
        return (rel, None, f"json: {e}")


def bench_compiler(scriptgo: str, ts_root: Path, jobs: int) -> dict:
    files = sorted(
        p for sub in ("src/compiler", "src/tsc")
        for p in (ts_root / sub).rglob("*.ts")
        if not p.name.endswith(".d.ts")
    )
    t0 = time.time()
    with ThreadPoolExecutor(max_workers=jobs) as ex:
        results = list(ex.map(lambda p: run_scan_one(scriptgo, p, ts_root), files))
    dt = time.time() - t0

    crashes = []
    clean = 0
    total_typed = 0
    total_dyn = 0
    total_blocked = 0
    reasons = Counter()

    for rel, data, err in results:
        if err:
            crashes.append({"file": rel, "error": err})
            continue
        bu = data.get("blockedUnits", 0)
        if bu == 0:
            clean += 1
        total_blocked += bu
        total_typed += data.get("typedExprs", 0)
        total_dyn += data.get("dynamicExprs", 0)
        for b in (data.get("byKind") or []):
            reasons[b["kind"]] += b["count"]

    tot_expr = total_typed + total_dyn
    typed_pct = round(100.0 * total_typed / tot_expr, 1) if tot_expr else 0.0
    summary = {
        "files": len(files),
        "scannedOk": len(files) - len(crashes),
        "crashes": crashes,
        "cleanFiles": clean,
        "typedExprs": total_typed,
        "dynamicExprs": total_dyn,
        "typedPercent": typed_pct,
        "blockedUnits": total_blocked,
        "topBlockers": reasons.most_common(25),
        "seconds": round(dt, 2),
    }
    print(f"=== TypeScript src/compiler + src/tsc ({len(files)} files in {dt:.1f}s) ===")
    print(f"  Scanned OK: {summary['scannedOk']}/{len(files)}, Crashes: {len(crashes)}")
    print(f"  Clean (0 blockers): {clean}/{summary['scannedOk']} ({100.0*clean/max(1,summary['scannedOk']):.1f}%)")
    print(f"  Typed exprs: {total_typed:,}/{tot_expr:,} ({typed_pct}%), Total blockedUnits: {total_blocked}")
    for c in crashes[:10]:
        print(f"  CRASH: {c['file']}: {c['error'][:140]}")
    print("  Top 10 blockers:")
    for k, v in reasons.most_common(10):
        print(f"    {v:4d}  {k}")
    return summary


def collect_valid_conformance(ts_root: Path):
    conf_dir = ts_root / "tests/cases/conformance"
    base_dir = ts_root / "tests/baselines/reference"
    err_stems = {
        p.name[:-len(".errors.txt")].split("(")[0].lower()
        for p in base_dir.glob("*.errors.txt")
    }
    valid = []
    for p in sorted(conf_dir.rglob("*.ts")):
        if p.name.endswith(".d.ts") or p.stem.lower() in err_stems:
            continue
        txt = p.read_text(encoding="utf-8", errors="replace")
        fnames = []
        skip = False
        for line in txt.splitlines():
            m = DIR_RE.match(line)
            if m:
                k, v = m.group(1).lower(), m.group(2).strip().lower()
                if k == "filename":
                    fnames.append(v)
                elif k == "jsx":
                    skip = True
                elif k in ("allowjs", "checkjs") and v == "true":
                    skip = True
        if skip or len(fnames) >= 2:
            continue
        if len(fnames) == 1 and not fnames[0].endswith((".ts", ".mts", ".cts")):
            continue
        valid.append(p)
    return conf_dir, valid


def normalize_go_err(line: str) -> str:
    msg = re.sub(r"^[^:]+:\d+:\d+:\s*", "", line).strip()
    if msg.startswith("undefined: "):
        return f"undefined: {msg[len('undefined: '):].split()[0]}"
    for pat, label in (
        ("cannot use ", "cannot use X as Y (type mismatch)"),
        ("declared and not used", "declared and not used"),
        ("redeclared in this block", "redeclared in this block"),
        ("no new variables on left side of :=", "no new variables on left side of :="),
        ("invalid operation:", "invalid operation"),
        ("has no field or method", "has no field or method"),
        ("not enough arguments in call", "wrong argument count in call"),
        ("too many arguments in call", "wrong argument count in call"),
        ("cannot call non-function", "cannot call non-function"),
        ("assignment mismatch:", "assignment mismatch"),
        ("missing return", "missing return"),
        ("syntax error:", "syntax error"),
        ("imported and not used:", "imported and not used"),
        ("cannot assign to", "cannot assign to"),
        ("cannot infer", "cannot infer type arg"),
        ("does not satisfy", "type constraint mismatch"),
        ("cannot convert", "cannot convert"),
        ("invalid recursive type", "invalid recursive type"),
        ("invalid character U+0023", "invalid character U+0023 '#'"),
    ):
        if pat in msg:
            return label
    return msg[:70]


def bench_conformance(scriptgo: str, repo_root: Path, ts_root: Path, jobs: int, do_go_build: bool) -> dict:
    conf_dir, valid = collect_valid_conformance(ts_root)
    t0 = time.time()
    with ThreadPoolExecutor(max_workers=jobs) as ex:
        results = list(ex.map(lambda p: run_scan_one(scriptgo, p, conf_dir), valid))
    scan_dt = time.time() - t0

    crashes = []
    clean_files = []
    blocked_files = 0
    reasons = Counter()
    total_typed = 0
    total_dyn = 0
    total_blocked = 0

    for rel, data, err in results:
        if err:
            crashes.append({"file": rel, "error": err})
            continue
        bu = data.get("blockedUnits", 0)
        total_typed += data.get("typedExprs", 0)
        total_dyn += data.get("dynamicExprs", 0)
        total_blocked += bu
        if bu == 0:
            clean_files.append(rel)
        else:
            blocked_files += 1
            for b in (data.get("byKind") or []):
                reasons[b["kind"]] += b["count"]

    tot_expr = total_typed + total_dyn
    typed_pct = round(100.0 * total_typed / tot_expr, 1) if tot_expr else 0.0
    print(f"\n=== Conformance Valid Single-File Scan ({len(valid)} files in {scan_dt:.1f}s) ===")
    print(f"  Clean (0 blockers): {len(clean_files)}/{len(valid)} ({100.0*len(clean_files)/len(valid):.1f}%)")
    print(f"  Blocked: {blocked_files}/{len(valid)}, Crashes: {len(crashes)}/{len(valid)}")
    print(f"  Typed exprs: {total_typed:,}/{tot_expr:,} ({typed_pct}%), Total blockedUnits: {total_blocked}")
    for c in crashes[:10]:
        print(f"  CRASH: {c['file']}: {c['error'][:140]}")
    print("  Top 10 scan blockers:")
    for k, v in reasons.most_common(10):
        print(f"    {v:4d}  {k}")

    summary = {
        "validSingleFiles": len(valid),
        "cleanScan": len(clean_files),
        "blockedScan": blocked_files,
        "crashes": crashes,
        "typedExprs": total_typed,
        "dynamicExprs": total_dyn,
        "typedPercent": typed_pct,
        "blockedUnits": total_blocked,
        "topBlockers": reasons.most_common(30),
        "scanSeconds": round(scan_dt, 2),
    }

    if not do_go_build:
        return summary

    # Emit clean-scan files into a temporary Go module, convert package main -> package p,
    # and run a single batched `go build` (compile-only, no linker overhead).
    with tempfile.TemporaryDirectory(prefix="sg_conf_") as td:
        mod_dir = Path(td)
        sg_gomod = (repo_root / "go.mod").read_text()
        m_go = re.search(r"^go\s+(\S+)", sg_gomod, re.M)
        go_ver = m_go.group(1) if m_go else "1.24"
        reqs = re.findall(r"^\s*(github\.com/\S+\s+\S+|golang\.org/\S+\s+\S+)", sg_gomod, re.M)
        req_block = "\n".join(f"\t{r}" for r in reqs)
        (mod_dir / "go.mod").write_text(
            f"module confcheck\n\ngo {go_ver}\n\nrequire (\n\tscriptgo v0.0.0\n{req_block}\n)\n\nreplace scriptgo => {repo_root}\n"
        )
        shutil.copy(repo_root / "go.sum", mod_dir / "go.sum")

        t1 = time.time()

        def emit_one(idx_rel):
            idx, rel = idx_rel
            pkg_dir = mod_dir / f"c{idx:04d}"
            pkg_dir.mkdir()
            src = conf_dir / rel
            try:
                r = subprocess.run([scriptgo, "build", str(src), "-o", str(pkg_dir)], capture_output=True, text=True, timeout=30)
            except subprocess.TimeoutExpired:
                return (idx, rel, False, "timeout")
            if r.returncode != 0:
                first = ANSI_RE.sub("", (r.stderr or r.stdout).strip().splitlines()[0]) if (r.stderr or r.stdout).strip() else "unknown"
                return (idx, rel, False, first)
            # Rewrite package main -> package p so `go build` compiles without linking binaries.
            for g in pkg_dir.glob("*.go"):
                txt = g.read_text()
                txt = re.sub(r"^package main\b", "package p", txt, count=1, flags=re.M)
                g.write_text(txt)
            return (idx, rel, True, "")

        with ThreadPoolExecutor(max_workers=jobs) as ex:
            emit_res = list(ex.map(emit_one, enumerate(clean_files)))
        emit_dt = time.time() - t1

        emitted = {f"c{idx:04d}": rel for idx, rel, ok, _ in emit_res if ok}
        emit_fails = [(rel, err) for _, rel, ok, err in emit_res if not ok]
        tsc_diag_fails = sum(1 for _, e in emit_fails if re.search(r"error TS\d+:", e))
        emitter_fails = len(emit_fails) - tsc_diag_fails

        # Single-process batched `go build` compiles all non-main packages in parallel.
        t2 = time.time()
        pkgs = [f"./{k}" for k in sorted(emitted)]
        fail_map: dict[str, list[str]] = {}
        batch_size = 250
        for i in range(0, len(pkgs), batch_size):
            batch = pkgs[i : i + batch_size]
            r = subprocess.run(["go", "build"] + batch, cwd=mod_dir, capture_output=True, text=True)
            cur = None
            for ln in (r.stderr or "").splitlines():
                m = re.match(r"^#\s+confcheck/(c\d{4})\b", ln)
                if m:
                    cur = m.group(1)
                    fail_map.setdefault(cur, [])
                elif cur and ln.strip():
                    fail_map[cur].append(ln)
        go_dt = time.time() - t2

        go_fail_cnt = len(fail_map)
        go_pass_cnt = len(emitted) - go_fail_cnt

        err_buckets = Counter()
        undef_syms = Counter()
        for pkg, lines in fail_map.items():
            seen = set()
            for ln in lines[:5]:
                b = normalize_go_err(ln)
                if b.startswith("undefined: "):
                    undef_syms[b] += 1
                    cat = "undefined identifier"
                else:
                    cat = b
                if cat not in seen:
                    err_buckets[cat] += 1
                    seen.add(cat)

        print(f"\n=== Conformance Emit + Go Compile ({len(clean_files)} clean-scan files) ===")
        print(f"  Emit OK: {len(emitted)}/{len(clean_files)} in {emit_dt:.1f}s (tsc diag={tsc_diag_fails}, emitter err={emitter_fails})")
        print(f"  Go compile OK: {go_pass_cnt}/{len(emitted)} ({100.0*go_pass_cnt/max(1,len(emitted)):.1f}%) in {go_dt:.1f}s")
        print(f"  End-to-end (of {len(valid)}): {go_pass_cnt}/{len(valid)} ({100.0*go_pass_cnt/len(valid):.1f}%)")
        print("  Top 10 Go compile error categories:")
        for k, v in err_buckets.most_common(10):
            print(f"    {v:4d}  {k}")

        summary.update({
            "emitOk": len(emitted),
            "emitTscDiagFails": tsc_diag_fails,
            "emitOtherFails": emitter_fails,
            "emitSeconds": round(emit_dt, 2),
            "goCompileOk": go_pass_cnt,
            "goCompileFail": go_fail_cnt,
            "goCompilePercent": round(100.0 * go_pass_cnt / max(1, len(emitted)), 1),
            "goCompileSeconds": round(go_dt, 2),
            "goErrorBuckets": err_buckets.most_common(25),
            "goUndefSyms": undef_syms.most_common(20),
        })

    return summary


def main():
    repo_root = find_repo_root()
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--scriptgo", default=str(repo_root / ".work/bin/scriptgo"))
    ap.add_argument("--ts-root", default=str(repo_root / "third_party/typescript-go/_submodules/TypeScript"))
    ap.add_argument("--compiler", action="store_true", help="Scan TypeScript src/compiler + src/tsc")
    ap.add_argument("--conformance", action="store_true", help="Scan TypeScript conformance tests")
    ap.add_argument("--go-build", action="store_true", help="Also emit & go-compile clean conformance tests")
    ap.add_argument("--no-go-build", action="store_true", help="Skip emit & go-compile phase")
    ap.add_argument("--jobs", type=int, default=min(8, os.cpu_count() or 4))
    ap.add_argument("--json", dest="json_out", help="Write full JSON summary to path")
    args = ap.parse_args()

    run_compiler = args.compiler or not args.conformance
    run_conformance = args.conformance or not args.compiler
    do_go_build = (args.go_build or not args.no_go_build) and run_conformance

    if not Path(args.scriptgo).exists():
        print(f"error: scriptgo binary not found at {args.scriptgo}", file=sys.stderr)
        sys.exit(1)
    ts_root = Path(args.ts_root)
    if not (ts_root / "src/compiler").exists():
        print(f"error: TypeScript submodule not found at {ts_root}", file=sys.stderr)
        sys.exit(1)

    report = {}
    if run_compiler:
        report["compiler"] = bench_compiler(args.scriptgo, ts_root, args.jobs)
    if run_conformance:
        report["conformance"] = bench_conformance(args.scriptgo, repo_root, ts_root, args.jobs, do_go_build)

    if args.json_out:
        Path(args.json_out).write_text(json.dumps(report, indent=2) + "\n")

    # Exit non-zero if any crashes occurred so CI/hooks can gate on zero crashes.
    total_crashes = len(report.get("compiler", {}).get("crashes", [])) + len(report.get("conformance", {}).get("crashes", []))
    if total_crashes > 0:
        sys.exit(2)


if __name__ == "__main__":
    main()
