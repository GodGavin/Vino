#!/usr/bin/env bash
# Build the synthetic module-dependency demo images (M6):
#   dep1-meta.myx            crossos module myos/dep1 (exports Version/Add/Calls)
#   app1-meta.myx            crossos module myos/app1, depends myos/dep1 (host=crossos)
#   app1-linuxdep-meta.myx   same app but declares dep host=linux (negative test)
#   plat1-win-meta.myx       native host=windows module myos/plat1 (exports Who)
#   appwin-meta.myx          crossos module myos/appwin, depends myos/plat1 (host=windows)
#
# The app compiles against a contract stub package for its dependency; only the
# app's own package object goes into the image (-myosmoduleobjs). At load time
# the loader resolves the app's imports to the loaded dependency module's
# exported symbols (image records 15=module name, 16=deps).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
GO="${CROSSOS_GO:-$ROOT/research/toolchain/go/bin/go}"
[ -x "$GO" ] || GO="$GO.exe"
[ -x "$GO" ] || { echo "fork toolchain go not found (set CROSSOS_GO)" >&2; exit 1; }
STUBROOT="${CROSSOS_GOROOT:-$ROOT/.gotmp/myosroot}"
[ -d "$STUBROOT/src/fmt" ] || bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
SIGS="$ROOT/research/verify/crossos-import-sigs.txt"
OBJ="$ROOT/.gotmp/deps-demo/objs"
BUILD="$ROOT/research/proto/build"
mkdir -p "$OBJ" "$BUILD"

env_common() {
  export GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0 GOARCH=amd64
  export GOCACHE="$ROOT/research/verify/tmp/gocache"
  export GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
}

# build_crossos <name> <prog> <pkg> <entry> <modname> <deps or empty>
build_crossos() {
  local name=$1 prog=$2 pkg=$3 entry=$4 modname=$5 deps=$6
  local src="$ROOT/research/proto/$prog"
  local objrel="../../../.gotmp/deps-demo/objs/$name.o"
  local outrel="../../../research/proto/build/$name-meta.myx"
  local sigsrel="../../../research/verify/crossos-import-sigs.txt"
  local ld="-buildid=11111111111111111111111111111111 -myosout=$outrel -myosmoduleobjs=$objrel -myosentry=$entry -myostarget=crossos -myoshost=crossos -myosabi=canonical -myosmodulelink -myosimportsigs=$sigsrel -myosmodname=$modname"
  if [ -n "$deps" ]; then ld="$ld -myosdeps=$deps"; fi
  (
    cd "$src"
    env_common
    export GOROOT="$STUBROOT" GOOS=myos
    "$GO" build -gcflags=all=-l -o "$ROOT/.gotmp/deps-demo/objs/$name.o" "$pkg"
    "$GO" build -gcflags=all=-l -ldflags="$ld" -o "$ROOT/.gotmp/deps-demo/$name-meta" ./main
  )
  echo "built $BUILD/$name-meta.myx"
}

# build_native <name> <prog> <pkg> <entry> <modname> <target> <goos>
build_native() {
  local name=$1 prog=$2 pkg=$3 entry=$4 modname=$5 target=$6 goos=$7
  local src="$ROOT/research/proto/$prog"
  local objrel="../../../.gotmp/deps-demo/objs/$name.o"
  local outrel="../../../research/proto/build/$name-meta.myx"
  local ld="-buildid=11111111111111111111111111111111 -myosout=$outrel -myosmoduleobjs=$objrel -myosentry=$entry -myostarget=$target -myosmodname=$modname"
  (
    cd "$src"
    env_common
    export GOROOT="$ROOT/research/toolchain/go" GOOS="$goos"
    "$GO" build -gcflags=all=-l -o "$ROOT/.gotmp/deps-demo/objs/$name.o" "$pkg"
    "$GO" build -gcflags=all=-l -ldflags="$ld" -o "$ROOT/.gotmp/deps-demo/$name-meta" ./main
  )
  echo "built $BUILD/$name-meta.myx"
}

build_crossos dep1 progdep1 myos/dep1 myos/dep1.Run myos/dep1 ""
build_crossos app1 progapp1 myos/app1 myos/app1.Run myos/app1 "myos/dep1|crossos|"
build_crossos app1-linuxdep progapp1 myos/app1 myos/app1.Run myos/app1 "myos/dep1|linux|"
build_native plat1-win progplat1 myos/plat1 myos/plat1.Run myos/plat1 windows/amd64 windows
build_crossos appwin progappwin myos/appwin myos/appwin.Run myos/appwin "myos/plat1|windows|"
# M8: hot-update (second generation of the same module myos/dep1) and sha256 pinning.
build_crossos dep1v2 progdep1v2 myos/dep1 myos/dep1.Run myos/dep1 ""
dep1sha=$(sha256sum "$BUILD/dep1-meta.myx" | cut -d' ' -f1)
build_crossos app1pin progapp1 myos/app1 myos/app1.Run myos/app1 "myos/dep1|crossos|$dep1sha"
build_crossos app1badpin progapp1 myos/app1 myos/app1.Run myos/app1 "myos/dep1|crossos|0000000000000000000000000000000000000000000000000000000000000000"
