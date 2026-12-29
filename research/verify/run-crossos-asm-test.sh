#!/usr/bin/env bash
# M10: assembly support test (Go <-> asm in a crossos module), host-agnostic.
#
# research/proto/progasm is a normal Go program (module myos/asm, entry
# main.main): Go calls asm (Add, AddBias, CallGo), asm calls Go (helper), asm
# reads a Go data symbol (bias); the compiler's ABI0<->ABIInternal wrappers
# carry the crossos TLS placeholder that the loader patches for the running
# host. main() prints Run() = Add(20,22)*1000 + AddBias(1)*10 + CallGo(5) = 42096.
#
# The image is committed (research/proto/build/asm-meta.myx); set
# CROSSOS_REBUILD_ASM=1 to rebuild it from source with the fork toolchain first
# (CI does this: the toolchain is in GOROOT / $RUNNER_TEMP/go).
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) HOST="$ROOT/research/verify/bin/myosmeta.exe" ;;
  Darwin) HOST="$ROOT/research/verify/bin/myosmetadarwin" ;;
  Linux) HOST="$ROOT/research/verify/bin/myosmetalinux" ;;
  *) echo "unsupported host: $(uname -s)" >&2; exit 2 ;;
esac
[ -x "$HOST" ] || { echo "missing host binary: $HOST" >&2; exit 2; }
IMG="$ROOT/research/proto/build/asm-meta.myx"
if [ "${CROSSOS_REBUILD_ASM:-0}" = 1 ] || [ ! -f "$IMG" ]; then
  echo "=== building asm demo image from source (Go <-> asm, GOOS=myos)"
  bash "$ROOT/research/verify/build-crossos-asm-demo.sh" || { echo "FAIL asm: build failed" >&2; exit 1; }
fi
WORK="$ROOT/.gotmp/asm-demo"
mkdir -p "$WORK"
cat > "$WORK/ci-asm.ctl" <<'EOF'
load research/proto/build/asm-meta.myx
deps 1
run 1
sleep 1200
list
quit
EOF
( cd "$ROOT" && "$HOST" ctl "$WORK/ci-asm.ctl" ) > "$WORK/ci-asm.out" 2>&1 || true
ok=1
for w in \
  'gen 1 loaded: main.main' \
  'deps gen 1 (main.main): none (host imports only)' \
  'gen 1 (main.main) finished' \
  '[gen 1] 42096'; do
  if ! grep -qF -- "$w" "$WORK/ci-asm.out"; then echo "FAIL asm: missing: $w"; ok=0; fi
done
if [ "$ok" = 1 ]; then
  echo "PASS asm (Go->asm, asm->Go, asm->Go data, crossos TLS patch on $(uname -s))"
else
  sed -n '1,40p' "$WORK/ci-asm.out" | sed 's/^/    /'
fi
[ "$ok" = 1 ]
