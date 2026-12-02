#!/usr/bin/env python3
"""Keep Go's build cache under a size cap.

scriptgo regenerates large Go packages on every build, so each build adds
new cache entries, and Go itself only drops entries unused for five days:
during a day of work the cache can grow by 100 GB or more. This deletes the
least recently used entries (Go refreshes an entry's mtime when it uses it)
until the cache is under the cap.

The cap is GOCACHE_MAX_GB (default 30). Build scripts run this first.
"""
import os
import subprocess
import sys


def main() -> None:
    cap = float(os.environ.get("GOCACHE_MAX_GB", "30")) * 1e9
    cache = subprocess.run(["go", "env", "GOCACHE"], capture_output=True, text=True).stdout.strip()
    if not cache or cache == "off" or not os.path.isdir(cache):
        return
    entries = []
    total = 0
    for sub in os.scandir(cache):
        if not sub.is_dir():
            continue  # README, trim.txt
        for f in os.scandir(sub.path):
            try:
                st = f.stat()
            except OSError:
                continue
            entries.append((st.st_mtime, st.st_size, f.path))
            total += st.st_size
    if total <= cap:
        return
    entries.sort()
    target = cap * 0.75  # trim well below the cap, so this runs rarely
    freed = 0
    for _, size, path in entries:
        if total - freed <= target:
            break
        try:
            os.remove(path)
            freed += size
        except OSError:
            pass
    print(f"trim-go-cache: {total / 1e9:.1f} GB -> {(total - freed) / 1e9:.1f} GB ({cache})", file=sys.stderr)


if __name__ == "__main__":
    main()
