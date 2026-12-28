#!/usr/bin/env bash
# Build the module-management demo crossos images from source:
#   mod79a (Run=1), mod79b (Run=2), mod85a/mod85b (cross-generation Type/Itab),
#   mod95 (module output), mod96 (module os.Exit), mod97 (module panic),
#   mod98 (module stdin/stdout echo).
#
# Delegates to research/verify/rebuild-crossos-images.py: modules are compiled
# with GOOS=myos against the API-only crossos stdlib contract and linked in
# linker module-link mode (no OS stdlib linked; target=crossos, host=crossos,
# abi=canonical, goos=myos). The OS-neutral source gate runs first. Rebuilding
# module images does NOT require rebuilding the host.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PY="${PY:-python3}"
exec "$PY" "$ROOT/research/verify/rebuild-crossos-images.py"   mod79a mod79b mod85a mod85b mod95 mod96 mod97 mod98
