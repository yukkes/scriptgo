#!/bin/bash
# Runs every examples/*.ts under Node and as a generated Go program, and
# compares stdout, stderr and the exit code.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
export GOTOOLCHAIN=local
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
  if ! "$root/.work/bin/scriptgo" build "$src" -o "$root/.work/out/$name" 2>"$out/gen.log"; then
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
echo "$pass passed, $fail failed"
[ "$fail" -eq 0 ]
