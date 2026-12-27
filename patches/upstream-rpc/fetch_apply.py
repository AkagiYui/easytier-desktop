#!/usr/bin/env python3
"""Fetch a fixed archive, verify its digest, apply the reviewed local patch."""
import sys,hashlib,json,pathlib,subprocess,tarfile,tempfile,urllib.request
root=pathlib.Path(__file__).resolve().parent
if sys.argv[1:]==['--portable']:
 sys.path.insert(0, str(root.parents[1]/'scripts'))
 from desktop_version import PATCHES
 root=PATCHES
meta=json.loads((root/'provenance.json').read_text());dest=root/'source'
if dest.exists():raise SystemExit('source directory already exists; use an empty build workspace')
patch=root/'rpc-auth-v1.patch'
if hashlib.sha256(patch.read_bytes()).hexdigest()!=meta['patch_sha256']:raise SystemExit('patch digest mismatch')
with tempfile.TemporaryDirectory(dir=root) as temp:
 archive=pathlib.Path(temp)/'source.tar.gz'
 with urllib.request.urlopen(meta['source_url']) as response,open(archive,'wb') as f:
  while block:=response.read(1<<20):f.write(block)
 if hashlib.sha256(archive.read_bytes()).hexdigest()!=meta['source_sha256']:raise SystemExit('upstream archive digest mismatch')
 with tarfile.open(archive) as tar:tar.extractall(path=temp,filter='data')
 extracted=pathlib.Path(temp)/('EasyTier-'+meta['commit']);extracted.rename(dest)
subprocess.run(['patch','--batch','--forward','-p1','-i',str(patch)],cwd=dest,check=True)
print(dest)
