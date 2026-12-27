#!/usr/bin/env python3
"""Build the Linux systemd package from the same pinned pair as desktop builds."""
from desktop_version import CORE, PATCHES, PROVENANCE, ROOT, VERSION
import argparse
import hashlib
import json
import os
import shutil
import subprocess
import tempfile
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument('target', choices=['linux-amd64'])
target = parser.parse_args().target
source = PATCHES / 'bin' / target
pair = json.loads((source / 'manifest.json').read_text())
meta = pair['easytier']
if (pair['target'] != target or meta['version'] != CORE or
        meta['commit'] != PROVENANCE['commit'] or
        pair['patch_sha256'] != PROVENANCE['patch_sha256'] or
        meta['rpc_auth_protocol'] != 'stdin-v1'):
    raise SystemExit('Unexpected Linux Core manifest')
out = ROOT / 'artifacts' / target
out.parent.mkdir(exist_ok=True)
env = dict(os.environ, GOOS='linux', GOARCH='amd64', CGO_ENABLED='0')
with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
    work = Path(tmp)
    bindir = work / 'bin'
    bindir.mkdir()
    for tool in ('core','cli'):
        name = 'easytier-' + tool
        if hashlib.sha256((source / name).read_bytes()).hexdigest() != meta[tool+'_sha256']:
            raise SystemExit('Linux executable checksum mismatch')
        shutil.copy2(source / name,bindir/name)
    shutil.copy2(source/'manifest.json',bindir/'manifest.json')
    for command in ('desktop','helper','healthcheck','installer'):
        subprocess.run([os.environ.get('GO','go'),'build','-buildvcs=false','-trimpath',
                        '-ldflags=-s -w','-o',bindir/('easytier-'+command),'./cmd/'+command],
                       cwd=ROOT,env=env,check=True)
    shutil.copytree(ROOT/'packaging/linux',work/'packaging/linux')
    shutil.copytree(ROOT/'resources/licenses',work/'licenses')
    lock = json.loads((ROOT/'build/lock.json').read_text())
    manifest = dict(product_version=VERSION, target=target, release_ready=False,
                    helper_protocol=lock['helper_protocol'],config_schema=lock['config_schema'],
                    distributed_core=pair,easytier=meta,core_flavor='rpc-auth-v1')
    (work/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n')
    sums = ''.join(f'{hashlib.sha256(f.read_bytes()).hexdigest()}  {f.relative_to(work).as_posix()}\n'
                   for f in sorted(work.rglob('*')) if f.is_file())
    (work/'SHA256SUMS').write_text(sums)
    if out.exists():
        raise SystemExit(f'Output already exists: {out}. Move it before building.')
    work.rename(out)
print(out)
