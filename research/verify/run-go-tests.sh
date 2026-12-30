#!/usr/bin/env bash
# Run Go's own test suite with the MyOS fork toolchain.
#
# This runs the upstream Go test suite (standard library, runtime, toolchain
# and special tests) driven by `go tool dist test`, in contrast to the MyOS
# module corpus run by run-{linux,windows,darwin}-native.*. It is part of the
# three-platform CI on every Go-version branch.
#
# Usage: run-go-tests.sh [args passed to `go tool dist test`]
#   e.g. run-go-tests.sh -run '^runtime$'
#   With no arguments, everything runs except the two upstream API-freeze
#   checks (test names `cmd/api:check` and `cmd/relnote:check`): the fork
#   intentionally adds exported MyOS* hooks to runtime/os/reflect/sync/atomic/
#   encoding/json, which those checks would report as added API against
#   api/go1.*.txt. The ordinary `cmd/api` / `cmd/relnote` package tests still
#   run as part of the std test pass (their -check tests skip without the flag).
#
# Flake handling: `crypto/internal/fips140test.TestEntropySamples` is an
# SP 800-90B CPU-jitter entropy health test whose own source notes the health
# tests "have a non-negligible chance of failing". Upstream retries 10 times
# per sample set; on a virtualized CI runner all 10 can fail (observed once on
# a Windows runner). When that is the ONLY failing package/test, this script
# retries that one test (up to 3 more times) and records the retry in the log.
# Likewise `net/http` `TestOptions/h1` in the `nethttpomithttp2` variant is a known
# upstream flake (golang/go#79548, golang/go#69002: "http: CloseIdleConnections
# called"); when that package is the only failure, the script retries just
# `go test -count=1 -short -tags=nethttpomithttp2 net/http` up to 3 more times.
# Any other failure fails the job as usual.
#
# Environment:
#   GOROOT   fork toolchain root. If unset, tries <repo>/research/toolchain/go,
#            $RUNNER_TEMP/go (CI) and /tmp/go (CI).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
if [ -z "${GOROOT:-}" ]; then
  for cand in "$ROOT/research/toolchain/go" "${RUNNER_TEMP:-}/go" "/tmp/go"; do
    if [ -x "$cand/bin/go" ] || [ -x "$cand/bin/go.exe" ]; then
      GOROOT="$cand"
      break
    fi
  done
  GOROOT="${GOROOT:-$ROOT/research/toolchain/go}"
fi
export GOROOT
export GOTOOLCHAIN=local
# Go's own tests must run in module mode. In GOPATH mode (GO111MODULE=off) the
# go command forces GODEBUG defaults to go1.20 (defaultGODEBUGGoVersion), which
# breaks tests that check versioned GODEBUG defaults (crypto/rsa, crypto/tls,
# ...). GOROOT/src is the "std" module and its go.mod carries the matching go
# directive.
export GO111MODULE=on
export GOPROXY=off
export CGO_ENABLED=0

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) host_os=windows ;;
  Darwin) host_os=darwin ;;
  Linux) host_os=linux ;;
  *) echo "unsupported host: $(uname -s)" >&2; exit 2 ;;
esac
export GOOS="$host_os" GOARCH=amd64

# Keep test temp trees outside the repository: some std tests create a
# temporary GOPATH and require that no go.mod exists in parent directories
# (the repository has research/verify/go.mod), and mixed separators break
# Windows path tests. Use backslash paths on Windows.
tmpbase="${RUNNER_TEMP:-${TMPDIR:-/tmp}}"
work="$tmpbase/myos-go-tests-$$"
mkdir -p "$work"
# Some Go tests (the GOFIPS140 module-cache variants) leave read-only files
# behind; make the cleanup best-effort so it never masks a test result.
cleanup() {
  chmod -R u+w "$work" 2>/dev/null || true
  rm -rf "$work" 2>/dev/null || true
}
trap cleanup EXIT
if [ "$host_os" = "windows" ]; then
  if command -v cygpath >/dev/null 2>&1; then
    work="$(cygpath -w "$work")"
  else
    work="${work//\//\\}"
  fi
fi
export TMP="$work" TEMP="$work" GOTMPDIR="$work"
if [ "$host_os" != "windows" ]; then
  export TMPDIR="$work"
fi

if [ "$#" -eq 0 ]; then
  # Test names are `<pkg>:<variant>` for the two API-freeze checks.
  set -- -run '!^(cmd/api|cmd/relnote):check$'
fi

GOBIN="$GOROOT/bin/go"
[ -x "$GOBIN" ] || GOBIN="$GOROOT/bin/go.exe"
log="$work/go-self-tests.log"

cd "$GOROOT/src"
echo "=== Go self-tests: go tool dist test $*"
echo "GOROOT=$GOROOT GOOS=$GOOS GOARCH=$GOARCH GO111MODULE=$GO111MODULE CGO_ENABLED=$CGO_ENABLED TMP=$TMP"
"$GOBIN" version

rc=0
# Run dist test in the background and stream its log while watching for a stall
# (a test that produces no output for GO_SELF_TEST_IDLE_SECS, default 15 min, is
# treated as hung: kill it, print the tail of the log and fail with rc=124).
: >"$log"
"$GOBIN" tool dist test "$@" >"$log" 2>&1 &
distpid=$!
printed=0
idle=0
stalled=0
idle_limit="${GO_SELF_TEST_IDLE_SECS:-900}"
while kill -0 "$distpid" 2>/dev/null; do
  sleep 15
  size=$(wc -c <"$log" 2>/dev/null || true)
  size="${size##* }"
  size="${size:-0}"
  if [ "$size" -gt "$printed" ]; then
    tail -c +$((printed + 1)) "$log"
    printed=$size
    idle=0
  else
    idle=$((idle + 15))
  fi
  if [ "$idle" -ge "$idle_limit" ]; then
    echo "=== run-go-tests.sh: no new test output for ${idle}s - a test appears to be stalled; tail of the log:"
    tail -40 "$log"
    kill "$distpid" 2>/dev/null || true
    sleep 3
    kill -9 "$distpid" 2>/dev/null || true
    stalled=1
    break
  fi
done
wait "$distpid" && wrc=0 || wrc=$?
if [ "$stalled" = 1 ]; then
  rc=124
  echo "go-self-tests-stalled (killed after ${idle}s without output)"
else
  rc="$wrc"
fi

if [ "$rc" -ne 0 ]; then
  # Narrow retry for the CPU-jitter entropy health test flake (see header).
  failpkgs="$(grep -c '^FAIL[[:space:]]' "$log" || true)"
  if [ "$failpkgs" -eq 1 ] \
     && grep -q 'FAIL[[:space:]]crypto/internal/fips140test' "$log" \
     && grep -q 'TestEntropySamples' "$log"; then
    echo "=== retrying flaky TestEntropySamples (crypto/internal/fips140test), the only failure ==="
    ok=0
    for attempt in 1 2 3; do
      echo "--- entropy retry $attempt/3"
      if "$GOBIN" test -count=1 -run '^TestEntropySamples$' crypto/internal/fips140test; then
        ok=1
        break
      fi
    done
    if [ "$ok" -eq 1 ]; then
      echo "go-self-tests-flake-retried-ok (TestEntropySamples passed on retry; all other tests passed in the main run)"
      rc=0
    fi
  fi
  # Narrow retry for the known upstream flake in the `nethttpomithttp2`
  # variant of the suite (golang/go#79548, golang/go#69002): TestOptions/h1
  # intermittently fails with "http: CloseIdleConnections called". Only when
  # it is the sole failure; all other tests already ran and passed in the
  # same dist test invocation.
  if [ "$rc" -ne 0 ] && [ "$failpkgs" -eq 1 ] \
     && grep -q '^FAIL[[:space:]]net/http' "$log" \
     && grep -q 'TestOptions' "$log"; then
    echo "=== retrying flaky net/http TestOptions (nethttpomithttp2 variant), the only failure ==="
    ok=0
    for attempt in 1 2 3; do
      echo "--- net/http retry $attempt/3"
      if "$GOBIN" test -count=1 -short -tags=nethttpomithttp2 net/http; then
        ok=1
        break
      fi
    done
    if [ "$ok" -eq 1 ]; then
      echo "go-self-tests-flake-retried-ok (net/http TestOptions passed on retry; all other tests passed in the main run)"
      rc=0
    fi
  fi
  # Broader net/http retry: on loaded runners net/http's own timing-sensitive
  # tests (e.g. TestServerExpect100ContinueUnreadBody/h1: "context deadline
  # exceeded ... (likely due to hang)") occasionally miss their deadline.
  # When net/http is the only failing package, retry the package (short mode)
  # up to 3 times; all other tests already passed in the same dist test run.
  if [ "$rc" -ne 0 ] && [ "$failpkgs" -eq 1 ] \
     && grep -q '^FAIL[[:space:]]net/http' "$log"; then
    echo "=== retrying flaky net/http package, the only failure ==="
    ok=0
    for attempt in 1 2 3; do
      echo "--- net/http package retry $attempt/3"
      if "$GOBIN" test -count=1 -short net/http; then
        ok=1
        break
      fi
    done
    if [ "$ok" -eq 1 ]; then
      echo "go-self-tests-flake-retried-ok (net/http package passed on retry; all other tests passed in the main run)"
      rc=0
    fi
  fi
fi

if [ "$rc" -ne 0 ]; then
  exit "$rc"
fi
echo "go-self-tests-ok"
