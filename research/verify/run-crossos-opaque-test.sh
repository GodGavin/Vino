#!/usr/bin/env bash
# M9: tests for the crossos opaque-type by-value gate.
#
# Verifies that:
#   - every committed module tree (research/proto/prog*) is clean;
#   - pointer/`*T` use of an opaque contract type (net.Dialer, net.ListenConfig,
#     os.ProcAttr, os.ProcessState, internal/poll.FD/SysFile) passes;
#   - by-value use is rejected for each of:
#       variable, parameter, struct field, slice element, map value, new(T),
#       composite literal T{}, conversion T(x), type assertion x.(T),
#       and a dot import that would hide the package qualifier.
#
# Opaque types are the ones whose layout differs across linux/windows/darwin or
# mentions OS-specific types, so the contract emits a zero-size placeholder and
# the module must never allocate/copy them by value.
set -u
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$ROOT/.gotmp/opaque-gate-test"
rm -rf "$WORK"
mkdir -p "$WORK/ok" "$WORK/bad"
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) BIN="${CROSSOS_WORK:-$ROOT/.gotmp}/crossosopaque.exe" ;;
  *) BIN="${CROSSOS_WORK:-$ROOT/.gotmp}/crossosopaque" ;;
esac
CONTRACT="$ROOT/research/verify/crossos-stdlib-contract.json"
pass=0; fail=0

# First call builds the helper and audits the whole committed corpus.
if bash "$ROOT/research/verify/check-crossos-opaque.sh" > "$WORK/corpus.out" 2>&1; then
  if grep -q 'program dirs clean' "$WORK/corpus.out"; then pass=$((pass+1)); echo "PASS corpus clean: $(grep -o '[0-9]*/[0-9]* program dirs clean' "$WORK/corpus.out" | head -1)"; else fail=$((fail+1)); echo "FAIL corpus: unexpected output"; sed 's/^/    /' "$WORK/corpus.out"; fi
else
  fail=$((fail+1)); echo "FAIL corpus: opaque-type by-value usage found"; sed 's/^/    /' "$WORK/corpus.out"
fi
[ -x "$BIN" ] || { echo "FAIL opaque gate: helper binary missing at $BIN"; exit 1; }

# --- allowed: pointer use only ---
cat > "$WORK/ok/x.go" <<'EOF'
package x

import (
	"net"
	"os"
)

var _ *net.Dialer
var _ []*net.Dialer
var _ map[string]*os.ProcAttr

type P *net.Dialer

func f(d *net.Dialer, p *os.ProcAttr) *os.ProcessState { return nil }
func g(x any) *net.Dialer                           { v, _ := x.(*net.Dialer); return v }
EOF
if out="$("$BIN" -contract "$CONTRACT" "$WORK/ok" 2>&1)"; then pass=$((pass+1)); echo "PASS pointer use clean"; else fail=$((fail+1)); echo "FAIL pointer use: expected clean"; echo "$out" | sed 's/^/    /'; fi

# --- rejected: one file per by-value pattern (all in one directory, one call) ---
cat > "$WORK/bad/var.go" <<'EOF'
package x

import "net"

var d net.Dialer
EOF
cat > "$WORK/bad/param.go" <<'EOF'
package x

import "os"

func f(p os.ProcAttr) {}
EOF
cat > "$WORK/bad/field.go" <<'EOF'
package x

import "net"

type S struct{ d net.Dialer }
EOF
cat > "$WORK/bad/slice.go" <<'EOF'
package x

import "os"

var _ []os.ProcessState
EOF
cat > "$WORK/bad/map.go" <<'EOF'
package x

import "net"

var _ map[string]net.ListenConfig
EOF
cat > "$WORK/bad/new.go" <<'EOF'
package x

import "net"

func f() { _ = new(net.Dialer) }
EOF
cat > "$WORK/bad/lit.go" <<'EOF'
package x

import "os"

var _ = os.ProcAttr{}
EOF
cat > "$WORK/bad/assert.go" <<'EOF'
package x

import "net"

func f(x any) { _ = x.(net.Dialer) }
EOF
cat > "$WORK/bad/conv.go" <<'EOF'
package x

import "net"

func f(x any) { _ = net.Dialer(x.(struct{})) }
EOF
cat > "$WORK/bad/dot.go" <<'EOF'
package x

import . "net"

var _ *Dialer
EOF
out="$("$BIN" -contract "$CONTRACT" "$WORK/bad" 2>&1)"; rc=$?
if [ "$rc" = 1 ] && echo "$out" | grep -q 'OPAQUE-VALUE'; then
  pass=$((pass+1)); echo "PASS by-value use rejected"
else
  fail=$((fail+1)); echo "FAIL by-value use: expected rejection (rc=$rc)"; echo "$out" | sed 's/^/    /'
fi
for f in var param field slice map new lit assert conv dot; do
  if echo "$out" | grep -Eq "bad[/\\]${f}\.go:[0-9]+: "; then pass=$((pass+1)); echo "PASS rejected: $f.go"; else fail=$((fail+1)); echo "FAIL $f.go: no violation reported"; fi
done
n=$(echo "$out" | grep -c 'OPAQUE-VALUE')
if [ "$n" -ge 10 ]; then pass=$((pass+1)); echo "PASS 10+ violations reported ($n)"; else fail=$((fail+1)); echo "FAIL expected 10+ violations, got $n"; fi
if echo "$out" | grep -q 'opaque type' && echo "$out" | grep -q 'used by value'; then
  pass=$((pass+1)); echo "PASS violation message names the type and the pointer rule"
else
  fail=$((fail+1)); echo "FAIL violation message"; echo "$out" | sed 's/^/    /'
fi

echo "OPAQUE GATE TEST: $pass/$((pass+fail)) passed"
[ "$fail" = 0 ]
