#!/usr/bin/env bash
# Builds the silo (pgsty/silo) crossos application module and its Windows-only
# platform module myos/siloplat, then (optionally) runs the hosted S3/console
# verification.
#
# Layout:
#   research/proto/progsilo      crossos application module (module path
#                                github.com/minio/minio, GOOS=myos); upstream
#                                silo sources with the Windows-only
#                                implementations removed and OS constants /
#                                Win32 code routed through myos/siloplat.
#   research/proto/progsiloplat  Windows platform module myos/siloplat
#                                (-myoshost=windows): the Win32 / x/sys/windows
#                                code moved out of silo and its vendor tree, the
#                                gopsutil Windows implementation and the notify
#                                Windows watcher (bound through generated API
#                                stubs in progsilo/stub/siloplat).
#
# Entry points:
#   progsiloplat/cmd/siloplat  -> build/modsiloplat-win-meta.myx  (module myos/siloplat)
#   progsilo/myosentry         -> build/modsilo-meta.myx          (crossos app; sets
#                                 server args from MYOS_SILO_* and calls cmd.Main)
#
# Prerequisites:
#   * patched toolchain at research/toolchain/go (research/verify/apply-fork.sh)
#     with the crossos contract installed (research/verify/prepare-crossos-toolchain.sh)
#   * research/verify/silo-s3-test.py runs the images in the MyOS host
#
# Usage:
#   bash research/verify/build-silo-module.sh            # build both images
#   bash research/verify/build-silo-module.sh --test     # build + S3/console test
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
export GOROOT="${GOROOT:-$ROOT/research/toolchain/go}"
GO="${GO:-$GOROOT/bin/go}"
export GOTOOLCHAIN=local
export GOPROXY=off
export CGO_ENABLED=0
export GOARCH=amd64
export GOCACHE="${GOCACHE:-$ROOT/research/verify/tmp/gocache}"
export GOTMPDIR="${GOTMPDIR:-$ROOT/.gotmp}"
export TMP="${TMP:-$ROOT/.gotmp}"
export TEMP="${TEMP:-$ROOT/.gotmp}"
mkdir -p "$GOCACHE" "$GOTMPDIR" "$ROOT/research/proto/build"

PLAT="$ROOT/research/proto/progsiloplat"
APP="$ROOT/research/proto/progsilo"

echo "== build platform module myos/siloplat (host=windows)"
(cd "$PLAT" && GOOS=myos "$GO" build -myoshost=windows -o ../build/modsiloplat-win-meta.myx ./cmd/siloplat)

echo "== build crossos application module github.com/minio/minio (GOOS=myos)"
(cd "$APP" && GOOS=myos GO111MODULE=on "$GO" build -o ../build/modsilo-meta.myx ./myosentry)

ls -l "$ROOT/research/proto/build/modsiloplat-win-meta.myx" "$ROOT/research/proto/build/modsilo-meta.myx"

if [ "${1:-}" = "--test" ]; then
  echo "== S3 + console verification in the MyOS host"
  PY="${PY:-python3}"
  command -v "$PY" >/dev/null 2>&1 || PY=python
  "$PY" "$ROOT/research/verify/silo-s3-test.py"
fi
