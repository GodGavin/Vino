#!/usr/bin/env bash
# Module-dependency mechanism test (M6 + M8 cases) for CI on all three hosts.
#
# Drives the console with ctl scripts against the committed dependency demo
# images (built by research/verify/build-crossos-deps-demo.sh):
#   crossos -> crossos (myos/dep1): import binding to the loaded dep module's
#     exported function, data variable and type (method call, interface boxing,
#     type assertion), dependency-in-use refusal on unload/retire, clean unload
#     after the dependent is unloaded;
#   hot update: dep1 v1 + app1 -> v1; dep1 v2 + new app1 -> newest compatible
#     generation (v2); an older generation cannot unload while a newer
#     same-family generation is loaded;
#   sha256 pinning: a dep pinned to the loaded image's sha resolves; a wrong
#     pin or a different loaded generation fails with a clear mismatch error;
#   missing dependency and standalone "deps: none" cases (all hosts);
#   crossos -> host=windows native platform module (Windows host only);
#   a dependency declared for another host is rejected with a clear error
#     (Windows host here; Linux checks a linux-declared dep resolves to the
#     crossos dep module); non-Windows hosts reject wecronx (host=windows dep).
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) HOST="$ROOT/research/verify/bin/myosmeta.exe"; HOSTOS=windows ;;
  Darwin) HOST="$ROOT/research/verify/bin/myosmetadarwin"; HOSTOS=darwin ;;
  Linux) HOST="$ROOT/research/verify/bin/myosmetalinux"; HOSTOS=linux ;;
  *) echo "unsupported host: $(uname -s)" >&2; exit 2 ;;
esac
[ -x "$HOST" ] || { echo "missing host binary: $HOST" >&2; exit 2; }
for img in dep1 app1 app1-linuxdep plat1-win appwin dep1v2 app1pin app1badpin wecronx; do
  [ -f "$ROOT/research/proto/build/$img-meta.myx" ] || { echo "missing dependency demo image: $img-meta.myx (run build-crossos-deps-demo.sh)" >&2; exit 2; }
done
WORK="$ROOT/.gotmp/deps-demo"
mkdir -p "$WORK"
pass=0; fail=0; total=0

run_case() {
  local name=$1; shift
  local ctl="$WORK/ci-$name.ctl" out="$WORK/ci-$name.out"
  cat > "$ctl"
  ( cd "$ROOT" && "$HOST" ctl "$ctl" ) > "$out" 2>&1 || true
  total=$((total + 1))
  local ok=1
  for w in "$@"; do
    if ! grep -qF -- "$w" "$out"; then echo "FAIL $name: missing: $w"; ok=0; fi
  done
  if [ "$ok" = 1 ]; then pass=$((pass + 1)); echo "PASS $name"; else fail=$((fail + 1)); sed -n '1,40p' "$out" | sed 's/^/    /'; fi
}

run_case crossos_to_crossos \
  'gen 1 loaded: myos/dep1.Run' \
  'gen 2 loaded: myos/app1.Run' \
  'deps gen 2 (myos/app1.Run):' \
  'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)' \
  '[gen 2] app1: dep1-v1 add= 42' \
  '[gen 2] app1: data 42' \
  '[gen 2] app1: counter 6 Counter(6)' \
  '[gen 2] app1: boxed Counter(6)' \
  '[gen 2] app1: assert 6' \
  'unload refused: generation 1 (myos/dep1.Run) is still required by loaded module(s) myos/app1; unload them first' \
  'retire gen 1: still required by loaded module(s) myos/app1; unload them first' \
  'unload gen 2: ok (mapping released)' \
  'unload gen 1: ok (mapping released)' <<'EOF'
load research/proto/build/dep1-meta.myx
load research/proto/build/app1-meta.myx
deps 2
start 2
sleep 1500
unload 1
retire 1
unload 2
unload 1
quit
EOF

run_case missing_dependency \
  'dependency: missing dependency: myos/dep1 (host=crossos); load it first' <<'EOF'
load research/proto/build/app1-meta.myx
quit
EOF

run_case standalone_deps_none \
  'deps gen 1 (myos/dep1.Run): none (host imports only)' <<'EOF'
load research/proto/build/dep1-meta.myx
deps 1
quit
EOF

run_case sha_pin_ok \
  'gen 1 loaded: myos/dep1.Run' \
  'gen 2 loaded: myos/app1.Run' \
  'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)' \
  '[gen 2] app1: dep1-v1 add= 42' <<'EOF'
load research/proto/build/dep1-meta.myx
load research/proto/build/app1pin-meta.myx
deps 2
start 2
sleep 1500
quit
EOF

run_case sha_pin_mismatch \
  'gen 1 loaded: myos/dep1.Run' \
  'dependency: dependency myos/dep1: image sha256 mismatch' <<'EOF'
load research/proto/build/dep1-meta.myx
load research/proto/build/app1badpin-meta.myx
quit
EOF

run_case sha_pin_other_generation \
  'gen 1 loaded: myos/dep1.Run' \
  'dependency: dependency myos/dep1: image sha256 mismatch' <<'EOF'
load research/proto/build/dep1v2-meta.myx
load research/proto/build/app1pin-meta.myx
quit
EOF

run_case crossos_hot_update_dep \
  'gen 1 loaded: myos/dep1.Run' \
  'gen 2 loaded: myos/app1.Run' \
  '[gen 2] app1: dep1-v1 add= 42' \
  'gen 3 loaded: myos/dep1.Run' \
  'gen 4 loaded: myos/app1.Run' \
  'deps gen 4 (myos/app1.Run):' \
  'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)' \
  '[gen 4] app1: dep1-v2 add= 42' \
  'unload refused: module still has references' \
  'unload gen 4: ok (mapping released)' \
  'unload gen 3: ok (mapping released)' \
  'unload gen 1: ok (mapping released)' <<'EOF'
load research/proto/build/dep1-meta.myx
load research/proto/build/app1-meta.myx
start 2
sleep 1200
load research/proto/build/dep1v2-meta.myx
load research/proto/build/app1-meta.myx
deps 4
start 4
sleep 1200
unload 2
unload 4
unload 2
unload 3
unload 1
quit
EOF

if [ "$HOSTOS" = windows ]; then
  run_case host_mismatch_dependency \
    'dependency: dependency myos/dep1 requires host=linux, this host=windows/amd64' <<'EOF'
load research/proto/build/app1-linuxdep-meta.myx
quit
EOF
  run_case crossos_to_host_windows \
    'gen 1 loaded: myos/plat1.Run' \
    'gen 2 loaded: myos/appwin.Run' \
    'myos/plat1  host=windows  ->  resolved: loaded module (host=windows)' \
    '[gen 2] appwin: windows-platform(windows)' \
    'retire gen 1: still required by loaded module(s) myos/appwin; unload them first' \
    'unload refused: generation 1 (myos/plat1.Run) is still required by loaded module(s) myos/appwin; unload them first' <<'EOF'
load research/proto/build/plat1-win-meta.myx
load research/proto/build/appwin-meta.myx
deps 2
start 2
sleep 1500
retire 1
unload 1
quit
EOF
fi

if [ "$HOSTOS" = linux ]; then
  # A dep declared host=linux may be satisfied by the crossos dep1 module on a
  # Linux host (declared host matches the running host; candidate host=crossos
  # is loadable everywhere).
  run_case linux_dep_satisfied_by_crossos \
    'myos/dep1  host=linux  ->  resolved: loaded module (host=crossos)' \
    '[gen 2] app1: dep1-v1 add= 42' <<'EOF'
load research/proto/build/dep1-meta.myx
load research/proto/build/app1-linuxdep-meta.myx
deps 2
start 2
sleep 1500
quit
EOF
fi

if [ "$HOSTOS" != windows ]; then
  # A crossos module whose dependency is a host=windows platform module
  # (WeCronGo's launcher myos/wecronx) must be rejected on non-Windows hosts
  # before any dependency lookup, with a clear host error.
  run_case host_dep_requires_windows \
    "dependency: dependency myos/wecron requires host=windows, this host=$HOSTOS/amd64" <<'EOF'
load research/proto/build/wecronx-meta.myx
quit
EOF
fi

echo "DEPS TEST ($HOSTOS): $pass/$total passed"
[ "$fail" = 0 ]
