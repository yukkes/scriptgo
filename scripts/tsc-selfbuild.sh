#!/bin/bash
# Convert TypeScript's own compiler (src/tsc) to Go with scriptgo and go build
# it, then summarize the Go compile errors by kind.
#
#   scripts/tsc-selfbuild.sh [N]      N: how many error kinds to list (25)
#
# Work dir: $TSC_WORK (default .work/tsc). The submodule stays untouched: its
# src/ is copied there and diagnosticInformationMap.generated.ts generated
# with TypeScript's own script. @types/node comes from $TYPES_NODE (default:
# the Pi checkout's), since the TypeScript checkout has no node_modules.
set -u
root=$(cd "$(dirname "$0")/.." && pwd)
ts=$root/third_party/typescript-go/_submodules/TypeScript
work=${TSC_WORK:-$root/.work/tsc}
types_node=${TYPES_NODE:-$root/../pi-scriptgo/.work/pi-1.8.0/node_modules/@types/node}
mkdir -p "$work/types"
if [ ! -f "$work/src/compiler/diagnosticInformationMap.generated.ts" ]; then
	rm -rf "$work/src" && cp -r "$ts/src" "$work/src"
	node "$ts/scripts/processDiagnosticMessages.mjs" "$work/src/compiler/diagnosticMessages.json" >/dev/null
fi
ln -sfn "$types_node" "$work/types/node"
mkdir -p "$work/types/source-map-support"
echo 'export function install(options?: any): void;' >"$work/types/source-map-support/index.d.ts"
# tsconfig-base.json's options that matter for checking, plus scriptgo's.
cat >"$work/scriptgo.json" <<EOF
{"compilerOptions": {"lib": ["es2020"], "target": "es2020", "strict": true, "strictBindCallApply": false,
 "useUnknownInCatchVariables": false, "noImplicitOverride": true, "preserveConstEnums": true,
 "types": ["node", "source-map-support"], "typeRoots": ["$work/types"]},
 "interfaceFamilies": true}
EOF
gov=$(awk '/^go /{print $2; exit}' "$root/go.mod")
{
	printf 'module tscgo\n\ngo %s\n\nrequire scriptgo v0.0.0\n' "$gov"
	grep -E '^\s+(github|golang)\S+ v' "$root/go.mod" | sed 's/^\s*/require /'
	printf '\nreplace scriptgo => %s\n' "$root"
} >"$work/go.mod"
cp "$root/go.sum" "$work/go.sum"

(cd "$root" && go build -o .work/bin/scriptgo ./gen/cmd/scriptgo) || exit 1
rm -rf "$work/out"
"$root/.work/bin/scriptgo" build -c "$work/scriptgo.json" "$work/src/tsc/tsc.ts" -o "$work/out" >"$work/gen.log" 2>&1
echo "scriptgo rc=$?"
sed 's/\x1b\[[0-9;]*m//g' "$work/gen.log" | grep -E "unsupported|does not parse|panic|error TS" | sed "s|$work/src/||" | head -20
(cd "$work" && GOFLAGS=-mod=mod GOWORK=off go build -gcflags=-e -o tscgo ./out >build.log 2>&1)
echo "go build rc=$? errors=$(grep -c '\.go:[0-9]*:[0-9]*:' "$work/build.log")"
grep '\.go:[0-9]*:[0-9]*:' "$work/build.log" | sed 's/^[^:]*:[0-9]*:[0-9]*: //' |
	sed -E 's/\(variable of type ([^)]*)\)/(var \1)/; s/[a-z][A-Za-z0-9_]*\(/F(/g; s/^cannot use [^ ]+ /cannot use X /' |
	cut -c1-110 | sort | uniq -c | sort -rn | head -"${1:-25}"
