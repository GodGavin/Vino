#!/usr/bin/env bash
# Build the WeCronGo crossos + Windows-platform demo images.
#
#   research/proto/build/modwecronplat-win-meta.myx
#       Windows platform module myos/wecronplat: only the OS-specific SQLite
#       database/sql driver + Windows libc and the ffmpeg helper
#       (GOOS=myos go build -myoshost=windows ./cmd/wecronplat). ~27 MB, built
#       from the vendored modernc.org sources; not committed.
#   research/proto/build/modwecron-meta.myx
#       the crossos application myos/wecron: the whole WeCronGo app (HTTP
#       server, scheduler, wxhook, EOS RAM checker, embedded frontend assets,
#       x/image poster rendering, database/sql client), built with
#       GOOS=myos go build -o modwecron-meta.myx ./cmd/wecron (normal Go
#       build; no -ldflags). It imports the compile-time stub of
#       myos/wecronplat (stub/wecronplat), so the image records the module
#       dependency myos/wecronplat; at load time the platform module must be
#       loaded first and the app opens SQLite through database/sql.
#   research/proto/build/wecronx-meta.myx
#       crossos launcher myos/wecronx (kept): depends on myos/wecron and calls
#       its exported Run.
#   research/proto/build/modwecron-win-meta.myx
#       the previous all-in-one Windows module myos/wecron (host=windows),
#       kept as the old generation to verify module hot update. If missing it
#       is rebuilt from the external wecrongo project (WECRON_OLD_SRC).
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
export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64 GOOS=myos
export GOCACHE="$ROOT/research/verify/tmp/gocache" GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"

if [ ! -f "$BUILD/modwecronplat-win-meta.myx" ]; then
  echo "building the WeCronGo host=windows platform module (SQLite driver + libc)..."
  bash "$ROOT/research/verify/build-wecron-module.sh" windows/amd64
fi
(cd "$ROOT/research/proto/progwecron" && "$GO" build -o "$BUILD/modwecron-meta.myx" ./cmd/wecron)
(cd "$ROOT/research/proto/progwecronx" && "$GO" build -o "$BUILD/wecronx-meta.myx" .)
if [ ! -f "$BUILD/modwecron-win-meta.myx" ]; then
  OLD="${WECRON_OLD_SRC:-${WECRON_SRC:-C:/Users/gaowei1-tw/cherrystudioprojects/wecrongo}}"
  if [ -d "$OLD" ]; then
    echo "building the previous all-in-one Windows module (old generation for the update demo)..."
    bash "$ROOT/research/verify/build-wecron-old-module.sh" "$OLD"
  fi
fi
for n in modwecronplat-win modwecron wecronx modwecron-win; do
  [ -f "$BUILD/$n-meta.myx" ] && echo "built $BUILD/$n-meta.myx ($(stat -c%s "$BUILD/$n-meta.myx" 2>/dev/null || echo '?') bytes)"
done
