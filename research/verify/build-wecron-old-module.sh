#!/usr/bin/env bash
# Build the previous all-in-one Windows WeCronGo module image myos/wecron
# (host=windows): the whole application plus the vendored modernc.org SQLite
# driver in one OS-specific module. It is kept only as the old generation for
# the module hot-update demo (the same module name myos/wecron is updated to
# the crossos app modwecron-meta.myx, which uses the platform module
# myos/wecronplat for SQLite).
#
#   WECRON_OLD_SRC  path to the wecrongo project (default: external checkout)
#   WECRON_OLD_DIR  optional prepared tree (default: <repo>/.gotmp/wecron-old/prog)
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
ROOTW="$(cd "$ROOT" && pwd -W 2>/dev/null || echo "$ROOT")"
SRC="${1:-${WECRON_OLD_SRC:-C:/Users/gaowei1-tw/cherrystudioprojects/wecrongo}}"
TREE="${WECRON_OLD_DIR:-$ROOT/.gotmp/wecron-old/prog}"
BUILD="$ROOT/research/proto/build"
PY="${PY:-C:/Users/gaowei1-tw/.dsh/dsh-runtimes/dsh-next-primary-runtime/dependencies/python/python.exe}"
if [ -n "${CROSSOS_TOOLCHAIN:-}" ]; then
  TOOLCHAIN="$CROSSOS_TOOLCHAIN"
elif [ -n "${GOROOT:-}" ] && { [ -x "$GOROOT/bin/go" ] || [ -x "$GOROOT/bin/go.exe" ]; } && [ -d "$GOROOT/pkg/tool" ]; then
  TOOLCHAIN="$GOROOT"
else
  TOOLCHAIN="$ROOTW/research/toolchain/go"
fi
GO="${CROSSOS_GO:-$TOOLCHAIN/bin/go}"
[ -x "$GO" ] || GO="$GO.exe"
[ -x "$GO" ] || { echo "fork toolchain go not found" >&2; exit 1; }
[ -d "$TOOLCHAIN/myos/src/fmt" ] || CROSSOS_TOOLCHAIN="$TOOLCHAIN" bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
if [ ! -d "$TREE/cmd/wecron" ] || [ ! -d "$TREE/vendor/modernc.org/sqlite" ]; then
  [ -d "$SRC" ] || { echo "wecrongo source not found: $SRC (set WECRON_OLD_SRC)" >&2; exit 1; }
  echo "preparing old all-in-one tree at $TREE ..."
  rm -rf "$TREE"
  mkdir -p "$(dirname "$TREE")"
  PATH="$TOOLCHAIN/bin:$PATH" "$PY" "$ROOT/research/verify/prep-wecron-module.py" "$SRC" "$TREE"
fi
(
  cd "$TREE"
  export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64 GOOS=myos
  export GOCACHE="$ROOT/research/verify/tmp/gocache" GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
  "$GO" build -myoshost=windows -o "$BUILD/modwecron-win-meta.myx" ./cmd/wecron
)
echo "old all-in-one module built: research/proto/build/modwecron-win-meta.myx"
ls -l "$BUILD/modwecron-win-meta.myx"
