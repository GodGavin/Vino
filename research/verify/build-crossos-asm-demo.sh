#!/usr/bin/env bash
# M10: build the assembly demo module image (Go <-> asm calls in a crossos
# module) with the normal Go build.
#
# research/proto/progasm is a normal Go module (module myos/asm, package main):
#   asm.go           Go side: bodyless Add/AddBias/CallGo (implemented in asm),
#                    Go helper called from asm, Run() exercises all three paths;
#                    main() prints Run()
#   add_amd64.s      assembly: Add, AddBias (reads the Go var bias), CallGo
#                    (calls the Go helper)
#
# `GOOS=myos go build -o asm-meta.myx .` archives the Go object (_go_.o) and the
# assembly object (add_amd64.o); the image builder takes both, and the
# ABI0<->ABIInternal wrappers emitted by the compiler contain the crossos TLS
# placeholder that the loader patches for the running host.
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
[ -d "$TOOLCHAIN/myos/src/fmt" ] || CROSSOS_TOOLCHAIN="$TOOLCHAIN" bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
BUILD="$ROOT/research/proto/build"
mkdir -p "$BUILD"
(
  cd "$ROOT/research/proto/progasm"
  export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64 GOOS=myos
  export GOCACHE="$ROOT/research/verify/tmp/gocache"
  export GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
  "$GO" build -o "$BUILD/asm-meta.myx" .
)
echo "built $BUILD/asm-meta.myx"
ls -l "$BUILD/asm-meta.myx"
