#!/usr/bin/env bash
# M2: generate the Portable standard-library contract stubs for GOOS=myos.
#
# Reads the real stdlib export data for linux/windows/darwin (fork toolchain),
# emits API-only stubs (bodyless funcs + empty .s, cross-OS-identical types/consts,
# opaque placeholders for host-opaque types, excluded OS-specific items recorded
# in the contract JSON), and assembles a portable GOROOT (tools + stub src) used
# to compile modules with GOOS=myos against the contract.
set -euo pipefail
ROOT=/c/Users/gaowei1-tw/gofork-myos
ROOTW='C:/Users/gaowei1-tw/gofork-myos'
GO="$ROOT/research/toolchain/go"
GOROOT_W="$ROOTW/research/toolchain/go"
PY="${PY:-C:/Users/gaowei1-tw/.dsh/dsh-runtimes/dsh-next-primary-runtime/dependencies/python/python.exe}"
export GOROOT="$GOROOT_W" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64
export GOCACHE="$ROOTW/research/verify/tmp/gocache"
export GOTMPDIR='C:\Users\gaowei1-tw\gofork-myos\.gotmp' TMP='C:\Users\gaowei1-tw\gofork-myos\.gotmp' TEMP='C:\Users\gaowei1-tw\gofork-myos\.gotmp'
WORK="$ROOT/.gotmp/stdlib-work"
STUBROOT="$ROOT/.gotmp/myosroot"
CONTRACT="$ROOT/research/verify/crossos-stdlib-contract.json"
mkdir -p "$WORK" "$STUBROOT"

# Direct stdlib imports of the 60+ Portable corpus (from go list over prog*).
DIRECT="${DIRECT:-fmt os time strings sync reflect bytes io strconv runtime sort sync/atomic context errors crypto/sha256 encoding/hex encoding/json net regexp compress/gzip crypto/rand encoding/base64 log bufio}"

# 1) dependency closure (linux view is enough for the package list baseline).
rm -f "$WORK/exports-"*.txt
for g in linux windows darwin; do
  GOOS="$g" "$GO/bin/go.exe" list -e -deps -export -f '{{.ImportPath}}|{{.Export}}' $DIRECT 2>/dev/null | grep -v '^$' | grep '|.' > "$WORK/exports-$g.txt" || true
done
# package set: present on all three reference OSes (the crossos contract domain);
# unsafe is a compiler builtin (real package copied below), syscall/cgo/plugin
# and vendor paths are OS-specific or not importable as crossos contract stubs.
cut -d'|' -f1 "$WORK/exports-linux.txt" | sort -u > "$WORK/pkgs-linux.txt"
cut -d'|' -f1 "$WORK/exports-windows.txt" | sort -u > "$WORK/pkgs-windows.txt"
cut -d'|' -f1 "$WORK/exports-darwin.txt" | sort -u > "$WORK/pkgs-darwin.txt"
comm -12 "$WORK/pkgs-linux.txt" "$WORK/pkgs-windows.txt" | comm -12 - "$WORK/pkgs-darwin.txt" \
  | grep -v -E '^(unsafe|syscall|runtime/cgo|plugin|C)$' | grep -v '^vendor/' > "$WORK/pkgs.txt"
PKGS="$(paste -sd, "$WORK/pkgs.txt")"
echo "packages: $(wc -l < "$WORK/pkgs.txt")"

# 2) build generator + run
(cd "$ROOT/research/verify/stdgen" && "$GO/bin/go.exe" build -o "$WORK/stdgen.exe" .)
rm -rf "$STUBROOT/src" "$STUBROOT/pkg"
"$WORK/stdgen.exe" -out "$STUBROOT/src" \
  -exports "linux=$ROOTW/.gotmp/stdlib-work/exports-linux.txt,windows=$ROOTW/.gotmp/stdlib-work/exports-windows.txt,darwin=$ROOTW/.gotmp/stdlib-work/exports-darwin.txt" \
  -pkgs "$PKGS" -contract "$ROOTW/research/verify/crossos-stdlib-contract.json" \
  > "$WORK/gen.log" 2> "$WORK/gen.err" || { echo "generator failed:"; tail -20 "$WORK/gen.err"; exit 1; }
tail -3 "$WORK/gen.log"

# 3) assemble the portable GOROOT (go.mod + tools + stub src)
cp "$GO/src/go.mod" "$STUBROOT/src/go.mod"
# unsafe is a compiler builtin; keep the real (tiny) package, it has no stubs.
rm -rf "$STUBROOT/src/unsafe"
cp -r "$GO/src/unsafe" "$STUBROOT/src/unsafe"
mkdir -p "$STUBROOT/pkg/tool/windows_amd64" "$STUBROOT/pkg/include"
cp "$GO/pkg/include/"*.h "$STUBROOT/pkg/include/" 
cp "$GO/pkg/tool/windows_amd64/"*.exe "$STUBROOT/pkg/tool/windows_amd64/"
echo "portable GOROOT ready: $STUBROOT ($(find "$STUBROOT/src" -name stub.go | wc -l) stub packages)"
echo "contract: $CONTRACT"
