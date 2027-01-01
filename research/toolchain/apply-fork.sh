#!/usr/bin/env bash
# Apply the MyOS Go fork files to a fresh Go 1.26.0 source tree.
# Usage: apply-fork.sh <go-root> <linux|windows|darwin>
set -euo pipefail

if [ "$#" -lt 2 ]; then
  echo "usage: $0 <go-root> <linux|windows|darwin>" >&2
  exit 2
fi

GO_ROOT=$1
MODE=$2
case "$MODE" in
  linux|windows|darwin) ;;
  *) echo "unsupported mode: $MODE" >&2; exit 2 ;;
esac

REPO_ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SRC="$REPO_ROOT/research/toolchain/go/src"
DST="$GO_ROOT/src"

SRC_REAL=$(cd "$SRC" && pwd -P)
if [ -d "$DST" ]; then
  DST_REAL=$(cd "$DST" && pwd -P)
  if [ "$SRC_REAL" = "$DST_REAL" ]; then
    echo "refusing to apply into the fork source tree: $GO_ROOT" >&2
    exit 2
  fi
fi

# Windows checkouts may turn LF into CRLF; normalize text sources so GOROOT sees
# LF regardless of the checkout platform (internal/platform TestGenerated
# compares zosarch.go byte-for-byte with gofmt output).
stripcr() {
  # Strip CR bytes (Windows checkouts may turn LF into CRLF). The pattern is
  # built with printf so this script never embeds a raw CR: a text-mode copy
  # would turn it into a newline and tr would delete every newline instead.
  if LC_ALL=C grep -q "$(printf '\r')" "$1" 2>/dev/null; then
    LC_ALL=C tr -d '\015' < "$1" > "$1.myos-tmp" && mv "$1.myos-tmp" "$1"
  fi
}
copydir() {
  rm -rf "$DST/$1"
  mkdir -p "$DST/$1"
  cp -r "$SRC/$1/." "$DST/$1/"
  while IFS= read -r -d '' f; do
    stripcr "$f"
  done < <(find "$DST/$1" -type f \( -name '*.go' -o -name '*.s' -o -name '*.h' -o -name '*.txt' -o -name '*.json' \) -print0)
}

copyfile() {
  mkdir -p "$(dirname "$DST/$1")"
  cp "$SRC/$1" "$DST/$1"
  case "$1" in
    *.go|*.s|*.h|*.txt|*.json|*.sh|*.md) stripcr "$DST/$1" ;;
  esac
}

for d in \
  cmd/myosmeta \
  cmd/myosmetalinux \
  cmd/myosmetadarwin \
  cmd/myosimage2 \
  cmd/myoscore \
  cmd/myosgencheck \
  cmd/internal/myosimg
do
  copydir "$d"
done

# Runtime, standard library and linker fork files. The 1.27 fork keeps Go's
# own Windows poll files (1.27 already fixes the readWriteLock leak), ports
# only the os.Open FILE_FLAG_OVERLAPPED change, and adds the io_uring backend
# plus the MyOS runtime hooks and host loader support.
# Go issue #81238 / CL 828724: size the Windows exception stack reserve
# from the host (AMX/AVX-512 CONTEXT size + dispatch overhead), so recovered
# faults cannot write below stack.lo and corrupt the Go heap.
for f in \
  runtime/myos_register.go \
  runtime/myos_callbacks_windows.go \
  runtime/myos_callbacks_other.go \
  database/sql/myos_drivers.go \
  runtime/runtime2.go \
  runtime/sizeof_test.go \
  runtime/debug/stack.go \
  runtime/debug/stack_windows.go \
  runtime/debug/stack_other.go \
  runtime/iface.go \
  internal/runtime/syscall/windows/defs_windows.go \
  internal/syscall/windows/myos_126_compat.go \
  internal/runtime/syscall/windows/defs_windows_386.go \
  internal/runtime/syscall/windows/defs_windows_amd64.go \
  internal/runtime/syscall/windows/defs_windows_arm64.go \
  runtime/asm_386.s \
  runtime/asm_amd64.s \
  runtime/asm_arm.s \
  runtime/asm_arm64.s \
  runtime/asm_loong64.s \
  runtime/asm_mips64x.s \
  runtime/asm_mipsx.s \
  runtime/asm_ppc64x.s \
  runtime/asm_riscv64.s \
  runtime/asm_s390x.s \
  runtime/export_windows_test.go \
  runtime/os_windows.go \
  runtime/proc.go \
  runtime/runtime1.go \
  runtime/signal_windows_test.go \
  runtime/stack.go \
  runtime/sys_aix_ppc64.s \
  runtime/sys_solaris_amd64.s \
  runtime/sys_windows_386.s \
  runtime/sys_windows_amd64.s \
  runtime/traceallocfree.go \
  os/file_windows.go \
  os/file_posix.go \
  os/proc.go \
  os/myos_alias.go \
  internal/poll/myos_async.go \
  internal/poll/export_test.go \
  internal/poll/fd_windows.go \
  internal/poll/fd_mutex.go \
  internal/poll/fd_unix.go \
  internal/poll/uring_linux.go \
  internal/poll/uring_stub.go \
  reflect/myos_alias.go \
  sync/atomic/myos_alias.go \
  cmd/link/internal/ld/deadcode.go \
  cmd/link/internal/ld/main.go \
  cmd/link/internal/ld/errors.go \
  cmd/link/internal/ld/data.go \
  cmd/link/internal/ld/dwarf.go \
  cmd/link/internal/ld/lib.go \
  cmd/link/internal/ld/pcln.go \
  cmd/link/internal/loader/loader.go \
  cmd/internal/obj/x86/obj6.go \
  cmd/internal/obj/x86/asm6.go \
  cmd/go/main.go \
  cmd/go/internal/cfg/cfg.go \
  cmd/go/internal/load/pkg.go \
  cmd/go/internal/modload/build.go \
  cmd/go/internal/modload/import.go \
  cmd/go/internal/modload/search.go \
  cmd/go/internal/search/search.go \
  cmd/go/internal/work/build.go \
  cmd/go/internal/work/gc.go \
  cmd/go/internal/work/shell.go \
  internal/syslist/syslist.go \
  internal/goos/zgoos_myos.go \
  internal/platform/zosarch.go \
  cmd/dist/build.go \
  cmd/internal/objabi/head.go \
  cmd/link/internal/ld/myosmanifest.go \
  cmd/link/internal/ld/myosimage.go \
  encoding/json/myos_cache.go \
  encoding/json/myos_cache_v2.go \
  encoding/json/v2/myos_cache.go \
  reflect/myos_cache.go \
  log/slog/json_handler.go \
  log/slog/json_handler_test.go \
  time/time_test.go \
  net/smtp/smtp_test.go
do
  copyfile "$f"
done

# -myoskeepall / -myosmanifest / -myosout linker flags and their call sites.
LINK_MAIN="$DST/cmd/link/internal/ld/main.go"
if ! grep -q 'flagMyOSKeepAll' "$LINK_MAIN"; then
  # Portable insertion (BSD awk on macOS; no GNU-only sed -i).
  awk '
    /flagPruneWeakMap  = flag\.Bool/ {
      print
      print "    flagMyOSKeepAll = flag.Bool(\"myoskeepall\", false, \"keep all defined symbols for MyOS host export\")"
      print "    flagMyOSManifest = flag.String(\"myosmanifest\", \"\", \"write MyOS host export manifest to `file`\")"
      next
    }
    /ctxt\.Out\.Close\(\)/ {
      print
      print "    myosWriteManifest(ctxt)"
      print "    myosWriteImage(ctxt)"
      next
    }
    { print }
  ' "$LINK_MAIN" > "$LINK_MAIN.tmp"
  mv "$LINK_MAIN.tmp" "$LINK_MAIN"
fi

# Record each compiled function's Go signature type in the object file so the
# linker manifest can expose a full type-signature ABI identity.
if ! grep -q 'Record the function.s Go signature type for MyOS ABI manifests' "$GO_ROOT/src/cmd/compile/internal/gc/compile.go"; then
  (cd "$GO_ROOT" && patch -p1 < "$REPO_ROOT/research/proto/runtime_patch/compile_gotype.patch")
fi

echo "applied MyOS Go fork files to $GO_ROOT ($MODE)"
