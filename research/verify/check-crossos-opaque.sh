#!/usr/bin/env bash
# M9: crossos opaque-type by-value gate.
#
# The crossos standard-library contract (research/verify/crossos-stdlib/) emits a
# type faithfully only when its layout is identical on linux/windows/darwin and
# expressible without OS-specific types; every other exported type is an opaque
# placeholder recorded in crossos-stdlib-contract.json under "opaque". A module
# may use an opaque type only behind a pointer (*T, obtained from the host API),
# never by value (its real size/layout in the host differs from the placeholder).
#
# This script builds research/verify/crossosopaque and checks the given module
# directories (default: every research/proto/prog* directory) with go/parser.
# It is wired into rebuild-crossos-images.py and the three CI workflows.
#
# Usage: research/verify/check-crossos-opaque.sh [module-dir...]
# The Go toolchain is taken from CROSSOS_TOOLCHAIN, else GOROOT when it contains
# pkg/tool (CI), else research/toolchain/go.
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
if [ -n "${CROSSOS_TOOLCHAIN:-}" ]; then
  TOOLCHAIN="$CROSSOS_TOOLCHAIN"
elif [ -n "${GOROOT:-}" ] && [ -d "$GOROOT/pkg/tool" ]; then
  TOOLCHAIN="$GOROOT"
else
  TOOLCHAIN="$ROOT/research/toolchain/go"
fi
GO="$TOOLCHAIN/bin/go"
[ -x "$GO" ] || GO="$GO.exe"
[ -x "$GO" ] || { echo "crossosopaque: fork toolchain go not found (set CROSSOS_TOOLCHAIN/GOROOT)" >&2; exit 2; }
WORK="${CROSSOS_WORK:-$ROOT/.gotmp}"
mkdir -p "$WORK"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) BIN="$WORK/crossosopaque.exe" ;;
  *) BIN="$WORK/crossosopaque" ;;
esac
(
  cd "$ROOT/research/verify/crossosopaque" || exit 2
  export GOTOOLCHAIN=local GO111MODULE=on GOPROXY=off CGO_ENABLED=0
  export GOCACHE="${GOCACHE:-$ROOT/research/verify/tmp/gocache}"
  export GOTMPDIR="${GOTMPDIR:-$WORK}" TMP="${TMP:-$WORK}" TEMP="${TEMP:-$WORK}"
  "$GO" build -o "$BIN" . || exit 2
) || { echo "crossosopaque: build failed" >&2; exit 2; }
if [ "$#" -gt 0 ]; then
  DIRS=("$@")
else
  DIRS=()
  for d in "$ROOT"/research/proto/prog*; do
    [ -d "$d" ] || continue
    # OS-target modules are not crossos contract consumers: their stdlib comes
    # from the real host stdlib (ABI=native), so opaque crossos placeholders do
    # not apply. Exempt: the WeCronGo Windows platform module and the MinIO
    # host=windows module.
    case "$(basename "$d")" in
      progwecronplat|progminio|progsiloplat|progsilo) continue ;;
    esac
    DIRS+=("$d")
  done
fi
[ "${#DIRS[@]}" -gt 0 ] || { echo "crossosopaque: no module directories" >&2; exit 2; }
"$BIN" -contract "$ROOT/research/verify/crossos-stdlib-contract.json" "${DIRS[@]}"
