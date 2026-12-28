#!/usr/bin/env bash
# M7: build the WeCronGo crossos -> host=windows dependency demo images.
#
#   research/proto/build/modwecron-win-meta.myx
#       the real WeCronGo application as a native host=windows platform module
#       (module name myos/wecron, entry myos/wecron.Run). It is large (~70MB)
#       and is built from the external wecrongo project by
#       build-wecron-module.sh, so it is not committed to the repository.
#   research/proto/build/wecronx-meta.myx
#       the crossos entry module (GOOS=myos, crossos stdlib contract, module
#       link; target=crossos host=crossos abi=canonical goos=myos). It declares
#       the dependency "myos/wecron host=windows" and calls myos/wecron.Run;
#       compiled against the tiny contract stub research/proto/progwecronx/wecron.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
GO="${CROSSOS_GO:-$ROOT/research/toolchain/go/bin/go}"
[ -x "$GO" ] || GO="$GO.exe"
[ -x "$GO" ] || { echo "fork toolchain go not found (set CROSSOS_GO)" >&2; exit 1; }
STUBROOT="${CROSSOS_GOROOT:-$ROOT/.gotmp/myosroot}"
[ -d "$STUBROOT/src/fmt" ] || bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
SIGS="$ROOT/research/verify/crossos-import-sigs.txt"
OBJ="$ROOT/.gotmp/wecron-x/objs"
BUILD="$ROOT/research/proto/build"
mkdir -p "$OBJ" "$BUILD"

if [ ! -f "$BUILD/modwecron-win-meta.myx" ]; then
  echo "building the WeCronGo host=windows platform module (needs the external wecrongo project)..."
  bash "$ROOT/research/verify/build-wecron-module.sh" windows/amd64
fi

src="$ROOT/research/proto/progwecronx"
objrel="../../../.gotmp/wecron-x/objs/wecronx.o"
outrel="../../../research/proto/build/wecronx-meta.myx"
sigsrel="../../../research/verify/crossos-import-sigs.txt"
ld="-buildid=22222222222222222222222222222222 -myosout=$outrel -myosmoduleobjs=$objrel -myosentry=myos/wecronx.Run -myostarget=crossos -myoshost=crossos -myosabi=canonical -myosmodulelink -myosimportsigs=$sigsrel -myosmodname=myos/wecronx -myosdeps=myos/wecron|windows|"
(
  cd "$src"
  export GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64
  export GOCACHE="$ROOT/research/verify/tmp/gocache"
  export GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
  export GOROOT="$STUBROOT" GOOS=myos
  "$GO" build -gcflags=all=-l -o "$ROOT/.gotmp/wecron-x/objs/wecronx.o" myos/wecronx
  "$GO" build -gcflags=all=-l -ldflags="$ld" -o "$ROOT/.gotmp/wecron-x/wecronx-meta" ./main
)
echo "built $BUILD/wecronx-meta.myx"
ls -l "$BUILD/modwecron-win-meta.myx" "$BUILD/wecronx-meta.myx"
