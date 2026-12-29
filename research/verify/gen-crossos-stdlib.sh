#!/usr/bin/env bash
# Maintainer tool: regenerate the crossos standard-library contract stubs and
# the contract manifest (full standard library + generics).
#
# The generated stub tree is committed under research/verify/crossos-stdlib/ so
# ordinary builds/CI do not need the three-OS stdlib export data; run
# research/verify/prepare-crossos-toolchain.sh to assemble the crossos GOROOT
# used for GOOS=myos module compilation.
#
# The pipeline lives in gen-crossos-stdlib.py:
#   inputs : fork toolchain (research/toolchain/go or CROSSOS_TOOLCHAIN) and its
#            linux/windows/darwin stdlib export data (`go list std`);
#   output : research/verify/crossos-stdlib/<pkg>/stub.go (354 packages),
#            research/verify/crossos-stdlib-contract.json
#            (emitted/opaque/omitted/generic_bodies + reasons).
# Exported generic functions and methods on generic types carry their real
# implementation copied from the reference stdlib source; non-generic functions
# stay bodyless (host-resolved at load time).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PY="${PY:-python3}"
exec "$PY" "$ROOT/research/verify/gen-crossos-stdlib.py" "$@"
