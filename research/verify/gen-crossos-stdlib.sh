#!/usr/bin/env bash
# Maintainer tool (Windows fork checkout): regenerate the crossos standard-library
# contract stubs and the contract manifest.
#
# The generated stub tree is committed under research/verify/crossos-stdlib/ so
# ordinary builds/CI do not need the three-OS stdlib export data; run
# research/verify/prepare-crossos-toolchain.sh to assemble the portable GOROOT
# used for GOOS=myos module compilation.
#
# Inputs: real stdlib export data for linux/windows/darwin built with the fork
# toolchain. Output: research/verify/crossos-stdlib/<pkg>/stub.go + stub_asm.s,
# research/verify/crossos-stdlib-contract.json (emitted/opaque/omitted + reasons).
set -euo pipefail
ROOT="${CROSSOS_ROOT:-/c/Users/gaowei1-tw/gofork-myos}"
ROOTW="${CROSSOS_ROOT_W:-C:/Users/gaowei1-tw/gofork-myos}"
GO="$ROOT/research/toolchain/go"
GOROOT_W="$ROOTW/research/toolchain/go"
PY="${PY:-C:/Users/gaowei1-tw/.dsh/dsh-runtimes/dsh-next-primary-runtime/dependencies/python/python.exe}"
export GOROOT="$GOROOT_W" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64
export GOCACHE="$ROOTW/research/verify/tmp/gocache"
export GOTMPDIR="$ROOTW/.gotmp" TMP="$ROOTW/.gotmp" TEMP="$ROOTW/.gotmp"
WORK="$ROOT/.gotmp/stdlib-work"
STUBSRC="$ROOT/research/verify/crossos-stdlib"
CONTRACT="$ROOT/research/verify/crossos-stdlib-contract.json"
mkdir -p "$WORK"

# Direct stdlib imports of the crossos corpus.
DIRECT="${DIRECT:-fmt os time strings sync reflect bytes io strconv runtime sort sync/atomic context errors crypto/sha256 encoding/hex encoding/json net regexp compress/gzip crypto/rand encoding/base64 log bufio}"

rm -f "$WORK/exports-"*.txt
for g in linux windows darwin; do
  GOOS="$g" "$GO/bin/go.exe" list -e -deps -export -f '{{.ImportPath}}|{{.Export}}' $DIRECT 2>/dev/null | grep -v '^$' | grep '|.' > "$WORK/exports-$g.txt" || true
done
# Contract domain: packages present on all three reference OSes; unsafe is a
# compiler builtin (real package copied at assembly), syscall/cgo/plugin and
# vendor paths are OS-specific or not importable as contract stubs.
cut -d'|' -f1 "$WORK/exports-linux.txt" | sort -u > "$WORK/pkgs-linux.txt"
cut -d'|' -f1 "$WORK/exports-windows.txt" | sort -u > "$WORK/pkgs-windows.txt"
cut -d'|' -f1 "$WORK/exports-darwin.txt" | sort -u > "$WORK/pkgs-darwin.txt"
comm -12 "$WORK/pkgs-linux.txt" "$WORK/pkgs-windows.txt" | comm -12 - "$WORK/pkgs-darwin.txt" \
  | grep -v -E '^(unsafe|syscall|runtime/cgo|plugin|C)$' | grep -v '^vendor/' > "$WORK/pkgs.txt"
PKGS="$(paste -sd, "$WORK/pkgs.txt")"
echo "packages: $(wc -l < "$WORK/pkgs.txt")"

(cd "$ROOT/research/verify/stdgen" && "$GO/bin/go.exe" build -o "$WORK/stdgen.exe" .)
rm -rf "$STUBSRC"
"$WORK/stdgen.exe" -out "$STUBSRC" \
  -exports "linux=$ROOTW/.gotmp/stdlib-work/exports-linux.txt,windows=$ROOTW/.gotmp/stdlib-work/exports-windows.txt,darwin=$ROOTW/.gotmp/stdlib-work/exports-darwin.txt" \
  -pkgs "$PKGS" -contract "$ROOTW/research/verify/crossos-stdlib-contract.json" \
  > "$WORK/gen.log" 2> "$WORK/gen.err" || { echo "generator failed:"; tail -20 "$WORK/gen.err"; exit 1; }
tail -3 "$WORK/gen.log"
echo "stub tree: $STUBSRC ($(find "$STUBSRC" -name stub.go | wc -l) packages)"
echo "contract: $CONTRACT"
echo "now run research/verify/prepare-crossos-toolchain.sh to assemble .gotmp/myosroot"
