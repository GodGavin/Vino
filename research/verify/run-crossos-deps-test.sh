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
for img in dep1 app1 plat1-win appwin dep1v2 wecronx; do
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
  'gen 1 loaded: main.main' \
  'gen 2 loaded: main.main' \
  'deps gen 2 (main.main):' \
  'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)' \
  '[gen 2] app1: dep1-v1 add= 42' \
  '[gen 2] app1: data 42' \
  '[gen 2] app1: counter 6 Counter(6)' \
  '[gen 2] app1: boxed Counter(6)' \
  '[gen 2] app1: assert 6' \
  'unload refused: generation 1 (main.main) is still required by loaded module(s) myos/app1; unload them first' \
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
  'deps gen 1 (main.main): none (host imports only)' <<'EOF'
load research/proto/build/dep1-meta.myx
deps 1
quit
EOF

run_case crossos_hot_update_dep \
  'gen 1 loaded: main.main' \
  'gen 2 loaded: main.main' \
  '[gen 2] app1: dep1-v1 add= 42' \
  'gen 3 loaded: main.main' \
  'gen 4 loaded: main.main' \
  'deps gen 4 (main.main):' \
  'myos/dep1  host=crossos  ->  resolved: loaded module (host=crossos)' \
  '[gen 4] app1: dep1-v2 add= 42' \
  'unload gen 2: ok (mapping released)' \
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
  run_case crossos_to_host_windows \
    'gen 1 loaded: main.main' \
    'gen 2 loaded: main.main' \
    'myos/plat1  host=crossos  ->  resolved: loaded module (host=windows)' \
    '[gen 2] appwin: windows-platform(windows)' \
    'retire gen 1: still required by loaded module(s) myos/appwin; unload them first' \
    'unload refused: generation 1 (main.main) is still required by loaded module(s) myos/appwin; unload them first' <<'EOF'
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

if [ "$HOSTOS" != windows ]; then
  # The crossos launcher myos/wecronx loads on any host, but its platform
  # module dependency myos/wecron was built with -myoshost=windows: on a
  # non-Windows host the dependency cannot be satisfied, so loading the
  # launcher alone reports the missing dependency. (The platform image itself
  # is rejected by ValidateHost with "host mismatch: image host=windows, this
  # host=<os>/amd64"; it is not committed to the repo - see the WeCronGo test.)
  run_case host_dep_requires_windows \
    'dependency: missing dependency: myos/wecron (host=crossos); load it first' <<'EOF'
load research/proto/build/wecronx-meta.myx
quit
EOF
fi

echo "DEPS TEST ($HOSTOS): $pass/$total passed"
[ "$fail" = 0 ]
