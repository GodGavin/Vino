#!/usr/bin/env bash
# Build the latest community-edition MinIO (github.com/minio/minio, AGPL-3.0)
# as a MyOS native module: the whole MinIO server (S3 API + web console +
# embedded web assets) compiled from upstream source, unchanged except for
# research/verify/minio-mysoentry.go (a tiny main package that supplies the
# `minio server <dir> --address ... --console-address ...` arguments, because a
# MyOS module's main.main runs inside the host process and receives the host's
# argv).
#
# The build uses the ordinary Go build with the OS-target MyOS mode:
#
#   GOOS=myos go build -myoshost=windows -o research/proto/build/minio-win-meta.myx ./myosentry
#
# which selects the real Windows stdlib/OS-specific code (GOOS=myos is only the
# module target; -myoshost=windows selects the Windows build context and
# ABI=native binding to the host's stdlib). Third-party dependencies are
# vendored into the tree (go mod vendor) and compiled into the module image;
# the image records no module dependencies (deps: none).
#
# Network: upstream source and dependencies are fetched through a Go module
# proxy (GOPROXY, default https://goproxy.cn; proxy.golang.org is not reachable
# from this environment). CI does not build MinIO (the image is a local
# verification artifact and is not committed, like the WeCronGo platform
# image).
#
# Environment:
#   MINIO_VERSION   module version to build (default: latest community master
#                   pseudo-version v0.0.0-20260212201848-7aac2a2c5b7c, which is
#                   the head of github.com/minio/minio master; the last tagged
#                   release is RELEASE.2025-10-15T17-29-55Z)
#   MINIO_MODCACHE  module cache used for fetching (default <repo>/.gotmp/modcache;
#                   deleted again after vendoring to keep the workspace small)
#   CROSSOS_TOOLCHAIN / CROSSOS_GO / GOROOT as in the other build scripts
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
ROOTW="$(cd "$ROOT" && pwd -W 2>/dev/null || echo "$ROOT")"
VERSION="${MINIO_VERSION:-v0.0.0-20260212201848-7aac2a2c5b7c}"
PROXY="${GOPROXY:-https://goproxy.cn}"
MODCACHE="${MINIO_MODCACHE:-$ROOT/.gotmp/modcache}"
PROG="$ROOT/research/proto/progminio"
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
[ -x "$GO" ] || { echo "fork toolchain go not found: $GO" >&2; exit 1; }
[ -d "$TOOLCHAIN/myos/src/fmt" ] || CROSSOS_TOOLCHAIN="$TOOLCHAIN" bash "$ROOT/research/verify/prepare-crossos-toolchain.sh"
mkdir -p "$BUILD"

export GOROOT="$TOOLCHAIN" GOTOOLCHAIN=local GO111MODULE=on CGO_ENABLED=0 GOARCH=amd64
export GOCACHE="$ROOT/research/verify/tmp/gocache" GOTMPDIR="$ROOT/.gotmp" TMP="$ROOT/.gotmp" TEMP="$ROOT/.gotmp"
export GOPROXY="$PROXY" GOSUMDB=off GONOSUMDB='*'

if [ ! -f "$PROG/go.mod" ] || [ ! -d "$PROG/cmd" ]; then
  echo "fetching github.com/minio/minio@$VERSION ..."
  FETCH="$ROOT/.gotmp/minio-fetch"
  rm -rf "$FETCH"; mkdir -p "$FETCH"
  printf 'module tmpminiofetch\n\ngo 1.26.0\n' > "$FETCH/go.mod"
  ( cd "$FETCH" && GOMODCACHE="$MODCACHE" GOFLAGS=-mod=mod "$GO" mod download -json "github.com/minio/minio@$VERSION" > "$ROOT/.gotmp/minio-download.json" )
  SRC="$("$PY" -c "import json;print(json.load(open(r'$ROOTW/.gotmp/minio-download.json'))['Dir'])")"
  rm -rf "$PROG"; mkdir -p "$PROG"
  cp -r "$SRC"/. "$PROG"/
  chmod -R u+w "$PROG"; rm -rf "$PROG/.git"
fi
mkdir -p "$PROG/myosentry"
cp "$ROOT/research/verify/minio-mysoentry.go" "$PROG/myosentry/main.go"

if [ "${MINIO_REVENDOR:-1}" = "1" ] || [ ! -d "$PROG/vendor" ]; then
  echo "vendoring MinIO dependencies (GOMODCACHE=$MODCACHE) ..."
  ( cd "$PROG" && GOMODCACHE="$MODCACHE" "$GO" mod vendor )
  rm -rf "$MODCACHE"
fi

echo "building MinIO MyOS module (GOOS=myos, -myoshost=windows; this is a large link) ..."
(
  cd "$PROG"
  export GOOS=myos GOPROXY=off GOFLAGS=
  "$GO" build -myoshost=windows -o "$BUILD/minio-win-meta.myx" ./myosentry
)
echo "MinIO module image built: research/proto/build/minio-win-meta.myx"
ls -l "$BUILD/minio-win-meta.myx"
echo
echo "run it in the host:"
echo "  MYOS_MINIO_DATA=<dir> MINIO_ROOT_USER=minioadmin MINIO_ROOT_PASSWORD=minioadmin \\"
echo "    research/verify/bin/myosmeta.exe ctl  # load minio-win-meta.myx; start 1"
echo "  then test with: research/verify/minio-s3-test.py"
