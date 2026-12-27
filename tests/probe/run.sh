#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
exec env EASYTIER_PROBE_LOCAL_ONLY=1 python3 tests/probe/probe.py
