#!/usr/bin/env bash
# Build the module-management demo images from source:
#   mod79a (Run=1), mod79b (Run=2), mod85a/mod85b (cross-generation Type/Itab),
#   mod95 (module output), mod96 (module os.Exit), mod97 (module panic).
# Portable images: module objects and the metadata exe are built for
# linux/amd64, then the fork linker emits the .myx in the same link
# (-myosout). Rebuilding module images does NOT require rebuilding the host.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
GO="${GO:-$ROOT/research/toolchain/go/bin/go}"
if [ ! -x "$GO" ] && [ -x "$GO.exe" ]; then
  GO="$GO.exe"
fi
if [ ! -x "$GO" ]; then
  echo "fork toolchain not found: $GO (build it per section 3.1, or set GO=...)" >&2
  exit 1
fi
export GOTOOLCHAIN=local GOPROXY=off GO111MODULE=on GOOS=linux GOARCH=amd64 CGO_ENABLED=0
mkdir -p "$ROOT/research/proto/build" "$ROOT/research/verify/bin" "$ROOT/research/verify/tmp/direct"
export GOTMPDIR="${GOTMPDIR:-$ROOT/research/verify/.tmp}"
export GOCACHE="${GOCACHE:-$ROOT/research/verify/.cache}"
mkdir -p "$GOTMPDIR" "$GOCACHE"

PY="${PY:-python3}"
build() {
  local name=$1 prog=$2 pkg=$3 entry=$4
  # Portable demo modules must be OS-neutral source (spec section 0); the gate
  # refuses OS-specific source (use an OS-targeted target for those).
  "$PY" "$ROOT/research/verify/check-portable-source.py" "$ROOT/research/proto/$prog" >/dev/null || {
    echo "portable source gate failed for $prog (OS-specific source; use an OS-targeted target)" >&2
    return 1
  }
  echo "=== $name ($prog: $pkg -> $entry)"
  (
    cd "$ROOT/research/proto/$prog"
    "$GO" build -trimpath -gcflags=all=-l -o "../build/$name-linux.o" "$pkg"
    "$GO" build -trimpath -gcflags=all=-l \
      -ldflags="-myosout=../build/$name-meta.myx -myosmoduleobjs=../build/$name-linux.o -myosentry=$entry -myostarget=portable" \
      -o "$ROOT/research/verify/tmp/direct/$name-meta" ./main
  )
  ls -l "$ROOT/research/proto/build/$name-meta.myx"
}

build mod79a prog79a myos/mod79 myos/mod79.Run
build mod79b prog79b myos/mod79 myos/mod79.Run
build mod85a prog85a myos/mod85 myos/mod85.Run
build mod85b prog85b myos/mod85 myos/mod85.Run

# Module-management demo modules:
#   mod95 prints to stdout/stderr/log (module output capture)
#   mod96 calls os.Exit(7) (the host must intercept it and stay alive)
#   mod97 panics (the host must contain it and stay alive)
#   mod98 reads its own stdin (keyboard/console input) and echoes lines
build mod95 prog95 myos/mod95 myos/mod95.Run
build mod96 prog96 myos/mod96 myos/mod96.Run
build mod97 prog97 myos/mod97 myos/mod97.Run
build mod98 prog98 myos/mod98 myos/mod98.Run

echo "done: research/proto/build/{mod79a,mod79b,mod85a,mod85b,mod95,mod96,mod97,mod98}-meta.myx"
echo "verify with: MYOS_TEST=1 research/verify/bin/myosmeta.exe research/proto/build/mod79a-meta.myx"
