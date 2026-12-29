#!/usr/bin/env bash
# Build the synthetic module-dependency demo images with the normal Go build
# (GOOS=myos; modules are plain Go programs, entry main.main):
#   dep1-meta.myx        crossos module myos/dep1      (go build ./cmd/dep1)
#   dep1v2-meta.myx      crossos module myos/dep1, v2  (hot-update generation)
#   app1-meta.myx        crossos module myos/app1; its import of myos/dep1 is
#                        an external Go module (require + replace), so the
#                        image records myos/dep1 as a module dependency
#   plat1-win-meta.myx   OS-specific module myos/plat1, built with
#                        -myoshost=windows (Windows stdlib/build tags)
#   appwin-meta.myx      crossos module myos/appwin; depends on myos/plat1
#                        (compiled against a portable contract stub)
# At load time the loader binds a module's imports to the loaded dependency
# module's exported symbols (image records 15=module name, 16=deps).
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
[ -x "$GO" ] || { echo "fork toolchain go not found (set CROSSOS_GO / CROSSOS_TOOLCHAIN)" >&2; exit 1; }
[ -d "$TOOLCHAIN/myos/src/fmt" ] || CROSSOS_TOOLCHAIN="$TOOLCHAIN" bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
BUILD="$ROOT/research/proto/build"
mkdir -p "$BUILD"
export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64 GOOS=myos
export GOCACHE="$ROOT/research/verify/tmp/gocache" GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"

(cd "$ROOT/research/proto/progdep1" && "$GO" build -o "$BUILD/dep1-meta.myx" ./cmd/dep1)
(cd "$ROOT/research/proto/progdep1v2" && "$GO" build -o "$BUILD/dep1v2-meta.myx" ./cmd/dep1)
(cd "$ROOT/research/proto/progapp1" && "$GO" build -o "$BUILD/app1-meta.myx" .)
(cd "$ROOT/research/proto/progplat1" && "$GO" build -myoshost=windows -o "$BUILD/plat1-win-meta.myx" ./cmd/plat1)
(cd "$ROOT/research/proto/progappwin" && "$GO" build -o "$BUILD/appwin-meta.myx" .)
for n in dep1 dep1v2 app1 plat1-win appwin; do
  echo "built $BUILD/$n-meta.myx"
done
