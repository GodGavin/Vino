#!/usr/bin/env bash
# M10: build the assembly demo module image (Go <-> asm calls in a crossos
# module).
#
# research/proto/progasm:
#   asm/asm.go       Go side: bodyless Add/AddBias/CallGo (implemented in asm),
#                    Go helper called from asm, Run() exercises all three paths
#   asm/add_amd64.s  assembly: Add, AddBias (reads the Go var bias), CallGo
#                    (calls the Go helper)
#
# The package archive contains the Go object (_go_.o) and the assembly object
# (add_amd64.o); the image builder takes both, and the ABI0<->ABIInternal
# wrappers emitted by the compiler contain the crossos TLS placeholder that the
# loader patches for the running host.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
if [ -n "${CROSSOS_TOOLCHAIN:-}" ]; then
  TOOLCHAIN="$CROSSOS_TOOLCHAIN"
elif [ -n "${GOROOT:-}" ] && { [ -x "$GOROOT/bin/go" ] || [ -x "$GOROOT/bin/go.exe" ]; } && [ -d "$GOROOT/pkg/tool" ]; then
  TOOLCHAIN="$GOROOT"
else
  TOOLCHAIN="$ROOT/research/toolchain/go"
fi
GO="${CROSSOS_GO:-$TOOLCHAIN/bin/go}"
[ -x "$GO" ] || GO="$GO.exe"
[ -x "$GO" ] || { echo "fork toolchain go not found: $GO (set CROSSOS_GO/CROSSOS_TOOLCHAIN/GOROOT)" >&2; exit 1; }
STUBROOT="${CROSSOS_GOROOT:-$ROOT/.gotmp/myosroot}"
[ -d "$STUBROOT/src/fmt" ] || bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
OBJ="$ROOT/.gotmp/asm-demo"
BUILD="$ROOT/research/proto/build"
mkdir -p "$OBJ" "$BUILD"
src="$ROOT/research/proto/progasm"
(
  cd "$src"
  export GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64
  export GOCACHE="$ROOT/research/verify/tmp/gocache"
  export GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
  export GOROOT="$STUBROOT" GOOS=myos
  "$GO" build -gcflags=all=-l -o "$OBJ/asm.o" myos/asm
  "$GO" build -gcflags=all=-l \
    -ldflags="-buildid=33333333333333333333333333333333 -myosout=../../../research/proto/build/asm-meta.myx -myosmoduleobjs=../../../.gotmp/asm-demo/asm.o -myosentry=myos/asm.Run -myostarget=crossos -myoshost=crossos -myosabi=canonical -myosmodulelink -myosimportsigs=../../../research/verify/crossos-import-sigs.txt -myosmodname=myos/asm" \
    -o "$OBJ/asm-meta" ./main
)
echo "built $BUILD/asm-meta.myx"
ls -l "$BUILD/asm-meta.myx"
