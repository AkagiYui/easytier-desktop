#!/bin/sh
# Build and stage a full pair. No system install or service action occurs.
set -eu
cd "$(dirname "$0")"
# Override upstream's 1.95 rust-toolchain.toml to reproduce the actually tested compiler.
export RUSTUP_TOOLCHAIN=1.100.0
case "$(rustc --version)" in 'rustc 1.100.0 '*) ;; *) echo 'Rust 1.100.0 required (rustup toolchain install 1.100.0 --profile minimal)' >&2; exit 1;; esac
case "$("${PROTOC:-protoc}" --version)" in 'libprotoc 32.1') ;; *) echo 'protoc 32.1 required; set PROTOC to its absolute executable' >&2; exit 1;; esac
version=$(cat ../../internal/version/core.txt)
[ -d "v$version/source" ] || python3 fetch_apply.py
cd "v$version"
export CARGO_BUILD_JOBS="${CARGO_BUILD_JOBS:-2}"
export CARGO_PROFILE_DEV_DEBUG=0
export CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$PWD/target}"
stage_strip=
if [ "${STRIP_BINARIES:-0}" = 1 ]; then stage_strip=--strip; fi
features=$(python3 -c 'import json;print(",".join(json.load(open("provenance.json"))["features"]))')
if [ -n "${TARGET:-}" ]; then
  cargo build --manifest-path source/Cargo.toml --locked -p easytier --bin easytier-core --bin easytier-cli --no-default-features --features "$features" --target "$TARGET"
  python3 ../stage.py --cargo-target-dir "$CARGO_TARGET_DIR" --target "$TARGET" $stage_strip
else
  cargo build --manifest-path source/Cargo.toml --locked -p easytier --bin easytier-core --bin easytier-cli --no-default-features --features "$features"
  python3 ../stage.py --cargo-target-dir "$CARGO_TARGET_DIR" $stage_strip
fi
# To reproduce stripped binaries, invoke stage.py again with --strip using the
# platform's matching STRIP tool. Never strip a cross-target binary with host strip.
# Signing is a later platform packaging step, after which hashes must be regenerated.
