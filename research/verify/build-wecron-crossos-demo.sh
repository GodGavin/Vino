#!/usr/bin/env bash
# M7: build the WeCronGo crossos -> host=windows dependency demo images.
#
#   research/proto/build/modwecron-win-meta.myx
#       the real WeCronGo application as an OS-specific platform module
#       (module name myos/wecron; host=windows, abi=native). It is large
#       (~70MB) and is built from the external wecrongo project by
#       build-wecron-module.sh, so it is not committed to the repository.
#   research/proto/build/wecronx-meta.myx
#       the crossos launcher module myos/wecronx, a normal Go program
#       (GOOS=myos go build): it imports myos/wecron from a portable contract
#       stub module (replace => ./stub/wecron), so the image records myos/wecron
#       as a module dependency automatically; at load time the import binds to
#       the loaded platform module's exported symbol myos/wecron.Run.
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
[ -x "$GO" ] || { echo "fork toolchain go not found (set CROSSOS_GO)" >&2; exit 1; }
[ -d "$TOOLCHAIN/myos/src/fmt" ] || CROSSOS_TOOLCHAIN="$TOOLCHAIN" bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
BUILD="$ROOT/research/proto/build"
mkdir -p "$BUILD"

if [ ! -f "$BUILD/modwecron-win-meta.myx" ]; then
  echo "building the WeCronGo host=windows platform module (needs the external wecrongo project)..."
  bash "$ROOT/research/verify/build-wecron-module.sh" windows/amd64
fi

(
  cd "$ROOT/research/proto/progwecronx"
  export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64 GOOS=myos
  export GOCACHE="$ROOT/research/verify/tmp/gocache"
  export GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
  "$GO" build -o "$BUILD/wecronx-meta.myx" .
)
echo "built $BUILD/wecronx-meta.myx"
ls -l "$BUILD/wecronx-meta.myx"
