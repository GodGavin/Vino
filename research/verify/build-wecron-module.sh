#!/usr/bin/env bash
# Build the WHOLE WeCronGo application (a real Go web service: net/http server,
# scheduler, wxhook, EOS RAM checker, embedded frontend assets, modernc SQLite,
# x/image poster rendering, ~77 Go files / 47 packages) as ONE MyOS native
# module image, then run it inside the host.
#
#   WECRON_SRC  path to the wecrongo project (default below)
#   WECRON_TARGET  windows/amd64 (the Windows host loads it)
#
# Why a Windows-targeted (native) image: WeCronGo's third-party dependencies
# (modernc SQLite's libc, x/sys, go-isatty) contain OS-specific code, so the
# application is an OS-targeted module (host=windows, abi=native, goos=windows)
# and is not rebuilt with the GOOS=linux alias. The crossos variant
# (crossos main module + host=windows platform module dependency) is the M7
# case of the module dependency mechanism; this script is not it.
#
# Loader capabilities this real application needed (see report 1.180):
#   * multi-package modules: -myosmoduleobjs takes a comma-separated list of
#     package archives; stdlib symbols resolve against the host manifest
#   * assembly-free module images: assembly objects in third-party packages are
#     replaced in the vendored copy (prep-wecron-module.py patches
#     x/image/vector and removes x/sys/cpu)
#   * loader: asm-stub function sizes, dynamic trampoline/type-slot scratch
#     area, R_KEEP/R_USEFIELD/R_USETYPE marker relocations, findfunc bucket
#     table sized for megabytes of text
set -euo pipefail
ROOT=/c/Users/gaowei1-tw/gofork-myos
ROOTW='C:/Users/gaowei1-tw/gofork-myos'
GO='C:/Users/gaowei1-tw/gofork-myos/research/toolchain/go/bin/go.exe'
PY="${PY:-C:/Users/gaowei1-tw/.dsh/dsh-runtimes/dsh-next-primary-runtime/dependencies/python/python.exe}"
WECRON_SRC="${WECRON_SRC:-C:/Users/gaowei1-tw/cherrystudioprojects/wecrongo}"
TARGET="${WECRON_TARGET:-windows/amd64}"
PROG="$ROOT/research/proto/progwecron"
BUILD="$ROOT/research/proto/build"
case "$TARGET" in
  windows/amd64) GOOS_T=windows; OBJDIR="$BUILD/wecron-win-objs"; OUT="$BUILD/modwecron-win-meta.myx" ;;
  *) echo "unsupported WECRON_TARGET: $TARGET (crossos WeCronGo is the M7 dependency-mechanism case; no Linux alias)" >&2; exit 2 ;;
esac
export GOROOT="$ROOTW/research/toolchain/go"
export GOTOOLCHAIN=local GO111MODULE=on GOOS="$GOOS_T" GOARCH=amd64 CGO_ENABLED=0
export GOCACHE="$ROOTW/research/verify/tmp/gocache"
export GOTMPDIR='C:\Users\gaowei1-tw\gofork-myos\.gotmp' TMP='C:\Users\gaowei1-tw\gofork-myos\.gotmp' TEMP='C:\Users\gaowei1-tw\gofork-myos\.gotmp'
export GOMODCACHE="$ROOTW/.gotmp/modcache"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
mkdir -p "$OBJDIR" "$ROOT/research/verify/tmp/direct"

if [ ! -d "$PROG/wecron" ]; then
  "$PY" "$ROOT/research/verify/prep-wecron-module.py" "$WECRON_SRC" "$ROOTW/research/proto/progwecron"
fi

cd "$PROG"
deps=$("$GO" list -deps -f '{{if not .Standard}}{{.ImportPath}}{{end}}' myos/wecron | grep -v '^$')
objs=""
n=0
for pkg in $deps; do
  name=$(echo "$pkg" | sed 's#[/.]#_#g')
  out="$OBJDIR/$name.o"
  if [ ! -f "$out" ] || [ -n "${FORCE:-}" ]; then
    "$GO" build -trimpath -gcflags=all=-l -o "$out" "$pkg"
  fi
  rel="../build/$(basename "$OBJDIR")/$name.o"
  if [ -z "$objs" ]; then objs="$rel"; else objs="$objs,$rel"; fi
  n=$((n+1))
done
echo "objects: $n ($TARGET)"
"$GO" build -trimpath -gcflags=all=-l \
  -ldflags="-myosout=../build/$(basename "$OUT") -myosmoduleobjs=$objs -myosentry=myos/wecron.Run -myostarget=$TARGET -myosmodname=myos/wecron" \
  -o "$ROOT/research/verify/tmp/direct/wecron-meta" ./meta
ls -l "$OUT"
echo "module image built: ${OUT#$ROOT/}"
echo
echo "run it:  WECRON_ADDR=127.0.0.1:18080 WECRON_DB_PATH=C:/tmp/wecron.db \\"
echo "         research/verify/bin/myosmeta.exe research/proto/build/$(basename "$OUT")"
echo "         (or in the full-screen console: ctl -> load $(basename "$OUT") -> start 1)"
