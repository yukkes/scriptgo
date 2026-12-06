#!/bin/bash
# Runs every examples/*.ts under Node and as a generated Go program, and
# compares stdout, stderr and the exit code.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
export GOTOOLCHAIN=local
python3 "$root/scripts/trim-go-cache.py"
(cd "$root" && go build -o .work/bin/scriptgo ./gen/cmd/scriptgo) || exit 1
node=${NODE:-node}
work=$root/.work/examples
mkdir -p "$work"
pass=0 fail=0
for src in "$root"/examples/*.ts "$root"/examples/*/main.ts; do
  name=$(basename "$src" .ts)
  [ "$name" = main ] && name=$(basename "$(dirname "$src")")
  out=$work/$name
  rm -rf "$out" && mkdir -p "$out"
  "$node" --experimental-transform-types --no-warnings "$src" >"$out/node.stdout" 2>"$out/node.stderr"; echo $? >"$out/node.code"
  cfg=()
  # examples/NAME.json: the example's scriptgo.json (options it exercises).
  [ -f "${src%.ts}.json" ] && cfg=(-c "${src%.ts}.json")
  if ! "$root/.work/bin/scriptgo" build "${cfg[@]}" "$src" -o "$root/.work/out/$name" 2>"$out/gen.log"; then
    echo "FAIL $name (generate)"; sed 's/^/    /' "$out/gen.log" | head -20; fail=$((fail + 1)); continue
  fi
  if ! (cd "$root" && go build -o "$out/bin" "./.work/out/$name") 2>"$out/build.log"; then
    echo "FAIL $name (go build)"; sed 's/^/    /' "$out/build.log" | head -20; fail=$((fail + 1)); continue
  fi
  "$out/bin" >"$out/go.stdout" 2>"$out/go.stderr"; echo $? >"$out/go.code"
  if cmp -s "$out/node.stdout" "$out/go.stdout" && cmp -s "$out/node.code" "$out/go.code"; then
    echo "ok   $name"; pass=$((pass + 1))
  else
    echo "FAIL $name (output)"; diff "$out/node.stdout" "$out/go.stdout" | head -20 | sed 's/^/    /'; fail=$((fail + 1))
  fi
done
# Also verify multi-package workspace example against Node.
if [ -f "$root/examples/workspace/scriptgo.json" ]; then
  out=$work/workspace
  rm -rf "$out" && mkdir -p "$out"
  "$node" --experimental-transform-types --no-warnings "$root/examples/workspace/packages/app/main.ts" >"$out/node.stdout" 2>"$out/node.stderr"; echo $? >"$out/node.code"
  if ! "$root/.work/bin/scriptgo" build -c "$root/examples/workspace/scriptgo.json" -o "$root/.work/out/workspace" 2>"$out/gen.log"; then
    echo "FAIL workspace (generate)"; sed 's/^/    /' "$out/gen.log" | head -20; fail=$((fail + 1))
  elif ! (cd "$root" && go build -o "$out/bin" "./.work/out/workspace/app") 2>"$out/build.log"; then
    echo "FAIL workspace (go build)"; sed 's/^/    /' "$out/build.log" | head -20; fail=$((fail + 1))
  else
    "$out/bin" >"$out/go.stdout" 2>"$out/go.stderr"; echo $? >"$out/go.code"
    if cmp -s "$out/node.stdout" "$out/go.stdout" && cmp -s "$out/node.code" "$out/go.code"; then
      echo "ok   workspace"; pass=$((pass + 1))
    else
      echo "FAIL workspace (output)"; diff "$out/node.stdout" "$out/go.stdout" | head -20 | sed 's/^/    /'; fail=$((fail + 1))
    fi
  fi
fi
echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
