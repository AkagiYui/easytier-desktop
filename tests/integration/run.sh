#!/bin/sh
# Run from any directory; GO may point at the explicitly selected Go toolchain.
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)"
mkdir -p artifacts
GO=${GO:-go}
"$GO" build -buildvcs=false -tags integration -o artifacts/test-harness ./cmd/test-harness
export EASYTIER_TEST_BINARIES="${EASYTIER_TEST_BINARIES:-$PWD/patches/upstream-rpc/v$(cat internal/version/core.txt)/bin/linux-amd64}"
cp -- "$EASYTIER_TEST_BINARIES/manifest.json" artifacts/integration-bundle-manifest.json
export EASYTIER_TEST_HARNESS="$PWD/artifacts/test-harness"
status=0
"$GO" test -buildvcs=false -tags integration -count=1 -v ./tests/integration > artifacts/integration-native.log 2>&1 || status=$?
printf '%s\n' "$status" > artifacts/integration-native.exit
cat artifacts/integration-native.log
exit "$status"
