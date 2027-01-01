#!/usr/bin/env bash
# Install the crossos standard-library contract into the fork toolchain GOROOT.
#
#   $TOOLCHAIN/myos/src/            the contract stub tree (346 packages + the
#                                   real unsafe package): GOOS=myos crossos
#                                   builds resolve the standard library here
#                                   (cmd/go: modload.findStandardImportPath)
#   $TOOLCHAIN/myos/import-sigs.txt import ABI signature table for module link
#                                   mode (host manifests' intersection)
#
# The fork toolchain root is taken from CROSSOS_TOOLCHAIN, else GOROOT when it
# contains bin/go and pkg/tool (CI builds the fork in $RUNNER_TEMP/go), else
# <repo>/research/toolchain/go.
#
# For backward compatibility the script also assembles the self-contained stub
# GOROOT $CROSSOS_GOROOT (default <repo>/.gotmp/myosroot: src = stubs + go.mod +
# unsafe, pkg/tool + pkg/include from the toolchain), which older helper scripts
# still use.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
STUBSRC="$ROOT/research/verify/crossos-stdlib"
SIGS="$ROOT/research/verify/crossos-import-sigs.txt"
DEST="${CROSSOS_GOROOT:-$ROOT/.gotmp/myosroot}"

if [ -n "${CROSSOS_TOOLCHAIN:-}" ]; then
  TOOLCHAIN="$CROSSOS_TOOLCHAIN"
elif [ -n "${GOROOT:-}" ] && { [ -x "$GOROOT/bin/go" ] || [ -x "$GOROOT/bin/go.exe" ]; } && [ -d "$GOROOT/pkg/tool" ]; then
  TOOLCHAIN="$GOROOT"
else
  TOOLCHAIN="$ROOT/research/toolchain/go"
fi

[ -d "$STUBSRC" ] || { echo "missing stub tree: $STUBSRC (run gen-crossos-stdlib.sh)" >&2; exit 1; }
[ -f "$SIGS" ] || { echo "missing import signature table: $SIGS" >&2; exit 1; }
[ -d "$TOOLCHAIN/pkg/tool" ] || { echo "missing fork toolchain tools: $TOOLCHAIN/pkg/tool (set CROSSOS_TOOLCHAIN)" >&2; exit 1; }
# Normalize to the shell's path form: GOROOT/CROSSOS_TOOLCHAIN may arrive as a
# Windows path (e.g. D:\_temp\go from a PowerShell or Python parent), which
# bash cp/mkdir cannot use with backslashes.
TOOLCHAIN="$(cd "$TOOLCHAIN" && pwd)"

# 1) Install into the toolchain GOROOT: make `GOOS=myos go build` work directly.
rm -rf "$TOOLCHAIN/myos/src"
mkdir -p "$TOOLCHAIN/myos"
cp -R "$STUBSRC" "$TOOLCHAIN/myos/src"
mkdir -p "$TOOLCHAIN/myos/src/unsafe"
cp "$TOOLCHAIN/src/unsafe/"*.go "$TOOLCHAIN/myos/src/unsafe/"
# No go.mod under $TOOLCHAIN/myos/src: a go.mod there makes Go self-tests
# (cmd/internal/moddeps) treat the contract tree as a module named std.
cp "$SIGS" "$TOOLCHAIN/myos/import-sigs.txt"

# 2) Legacy self-contained stub GOROOT (older helper scripts).
rm -rf "$DEST/src" "$DEST/pkg"
mkdir -p "$DEST/src" "$DEST/pkg/tool" "$DEST/pkg/include"
cp -R "$STUBSRC/." "$DEST/src/"
cp "$TOOLCHAIN/src/go.mod" "$DEST/src/go.mod"
cp -R "$TOOLCHAIN/src/unsafe" "$DEST/src/unsafe"
cp "$TOOLCHAIN/pkg/include/"*.h "$DEST/pkg/include/"
for d in "$TOOLCHAIN/pkg/tool/"*; do
  [ -d "$d" ] || continue
  name="$(basename "$d")"
  mkdir -p "$DEST/pkg/tool/$name"
  cp "$d/"* "$DEST/pkg/tool/$name/"
done
echo "crossos contract installed: $TOOLCHAIN/myos (src + import-sigs.txt); legacy stub GOROOT: $DEST"
