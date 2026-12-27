# Run in a native Windows MSVC developer environment; this script does not install services.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$env:RUSTUP_TOOLCHAIN = '1.100.0'
if (-not ((rustc --version) -like 'rustc 1.100.0 *')) { throw 'Rust 1.100.0 required' }
$protoc = if ($env:PROTOC) { $env:PROTOC } else { 'protoc' }
if ((& $protoc --version) -ne 'libprotoc 32.1') { throw 'protoc 32.1 required' }
if (-not (Test-Path source)) { python fetch_apply.py; if ($LASTEXITCODE) { throw 'Source preparation failed' } }
if (-not $env:CARGO_TARGET_DIR) { $env:CARGO_TARGET_DIR = Join-Path $PSScriptRoot 'target' }
$env:CARGO_BUILD_JOBS = '2'
$env:CARGO_PROFILE_DEV_DEBUG = '0'
$features = 'cli,management,tun,linux-netlink,smoltcp,icmp-proxy,ring-crypto,dhcp-ipv4'
cargo build --manifest-path source/Cargo.toml --locked -p easytier --bin easytier-core --bin easytier-cli --no-default-features --features $features
if ($LASTEXITCODE) { throw 'Core/CLI build failed' }
python stage.py --cargo-target-dir $env:CARGO_TARGET_DIR
if ($LASTEXITCODE) { throw 'Bundle staging failed' }
