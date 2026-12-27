#!/usr/bin/env python3
"""Package an authenticated Windows build. Requires Go, OpenSSL 3+, and staged Core/CLI."""
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import zipfile

root = Path(__file__).resolve().parents[1]
os.chdir(root)
out = root / 'artifacts'
out.mkdir(exist_ok=True)
bundle = out / 'windows-amd64-personal'
openssl = os.environ.get('OPENSSL', 'openssl')
go = os.environ.get('GO', 'go')
target = out / 'EasyTier-Desktop-0.1.0-Windows-x64-Setup.exe'

def run(*args, **kw):
    subprocess.run(args, check=True, **kw)

# Each self-contained installer and its boot recovery executable pin the same
# verification key. Never distribute or persist the signing key.
private = subprocess.check_output([openssl,'genpkey','-algorithm','ED25519'])
der = subprocess.check_output([openssl,'pkey','-pubout','-outform','DER'], input=private)
if len(der) != 44 or der[:12].hex() != '302a300506032b6570032100':
    raise ValueError('Unexpected Ed25519 public key format')
key = der[-32:].hex()
run(sys.executable, 'scripts/build.py', 'windows-amd64', '--personal-key', key)
run(openssl,'pkeyutl','-sign','-rawin','-inkey','/dev/stdin','-in',bundle/'SHA256SUMS',
    '-out',bundle/'SHA256SUMS.sig',input=private)
del private
with tempfile.TemporaryDirectory(dir=out, prefix='setup-') as tmp:
    folder = Path(tmp)
    pub = folder/'check.der'
    pub.write_bytes(der)
    run(openssl,'pkeyutl','-verify','-rawin','-pubin','-keyform','DER','-inkey',pub,
        '-in',bundle/'SHA256SUMS','-sigfile',bundle/'SHA256SUMS.sig')
    for f in (root/'cmd/installer').glob('*.go'):
        shutil.copyfile(f,folder/f.name)
    payload = folder/'payload.zip'
    with zipfile.ZipFile(payload,'w',zipfile.ZIP_DEFLATED,strict_timestamps=False) as z:
        for f in sorted(bundle.rglob('*')):
            if f.is_file():
                z.write(f,f.relative_to(bundle).as_posix())
    with zipfile.ZipFile(payload) as z:
        if z.testzip() is not None:
            raise ValueError('Invalid payload ZIP')
    env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
    run(go,'build','-buildvcs=false','-trimpath','-tags=personalsetup',
        '-ldflags=-s -w -H=windowsgui -X main.PersonalKey='+key,
        '-o',folder/'setup.exe','.',cwd=folder,env=env)
    for executable in (folder/'setup.exe',bundle/'bin/easytier-installer.exe'):
        if key.encode() not in executable.read_bytes():
            raise ValueError('Signing key was not pinned')
    pin = hashlib.sha256((bundle/'bin/manifest.json').read_bytes()).hexdigest().encode()
    if pin not in (bundle/'bin/easytier-helper.exe').read_bytes():
        raise ValueError('Helper did not pin the Core manifest')
    if payload.read_bytes() not in (folder/'setup.exe').read_bytes():
        raise ValueError('Embedded payload missing')
    os.replace(folder/'setup.exe',target)
digest = hashlib.sha256(target.read_bytes()).hexdigest()
target.with_suffix('.exe.sha256').write_text(digest+'  '+target.name+'\n')
print(target, digest)
