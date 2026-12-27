#!/usr/bin/env python3
"""Build a complete fixed-version bundle; does not install or alter host networking."""
from desktop_version import VERSION
import argparse,hashlib,json,os,pathlib,shutil,subprocess
ROOT=pathlib.Path(__file__).resolve().parents[1]
p=argparse.ArgumentParser();p.add_argument('target',choices=['linux-amd64','windows-amd64','darwin-arm64']);p.add_argument('--core-flavor',choices=['rpc-auth-v1','official-comparison'],default='rpc-auth-v1')
p.add_argument('--personal-key', help='Per-build Ed25519 public key for Windows personal installer')
a=p.parse_args()
if a.personal_key and (a.target!='windows-amd64' or a.core_flavor!='rpc-auth-v1' or len(a.personal_key)!=64 or bytes.fromhex(a.personal_key).hex()!=a.personal_key):raise SystemExit('Invalid Windows personal build')
goos,arch=a.target.split('-');suffix='.exe' if goos=='windows' else ''
lock=json.loads((ROOT/'build/lock.json').read_text()); target=next(t for t in lock['targets'] if t['target']==a.target)
source=ROOT/'resources/easytier'/a.target
for name,digest in target['files'].items():
 if not (source/name).is_file() or hashlib.sha256((source/name).read_bytes()).hexdigest()!=digest:raise SystemExit('Missing or invalid pinned payload: '+name+'; run scripts/fetch-core.py '+a.target)
original_source=source
files=dict(target['files'])
if a.core_flavor=='rpc-auth-v1':
 source=ROOT/'patches/upstream-rpc/bin'/a.target
 if not (source/'manifest.json').is_file():raise SystemExit('Authenticated Core/CLI missing: build patches/upstream-rpc first, or explicitly select --core-flavor official-comparison for an unsafe comparison-only bundle')
 patched=json.loads((source/'manifest.json').read_text());meta=patched.get('easytier',patched)
 if meta.get('rpc_auth_protocol')!='stdin-v1' or meta.get('patch_revision')!='rpc-auth-v1':raise SystemExit('Unsupported patched Core authentication contract')
 files={'easytier-core'+suffix:meta['core_sha256'],'easytier-cli'+suffix:meta['cli_sha256']}
 for name,digest in files.items():
  if hashlib.sha256((source/name).read_bytes()).hexdigest()!=digest:raise SystemExit('Patched payload hash mismatch: '+name)
out=ROOT/'artifacts'/(a.target+'-personal' if a.personal_key else a.target)
if a.personal_key:
 # Never sign leftovers from previous builds.
 if out.exists():shutil.rmtree(out)
 if patched['target']!=a.target or meta['commit']!=lock['easytier_commit'] or 'tun' not in patched['build']['features']:
  raise SystemExit('Unexpected patched Windows build')
bindir=out/'bin';bindir.mkdir(parents=True,exist_ok=True)
env=dict(os.environ,GOOS=goos,GOARCH=arch,CGO_ENABLED='0')
go=os.environ.get('GO','go')
for command,name in [('gui','easytier-desktop'),('helper','easytier-helper'),('healthcheck','easytier-healthcheck'),('installer','easytier-installer')]:
 linkflags='-s -w'+(' -H=windowsgui' if goos=='windows' and command=='gui' else '')
 if a.personal_key and command=='installer':linkflags+=' -X main.PersonalKey='+a.personal_key
 if a.personal_key and command=='helper':
  linkflags+=' -X easytier.desktop/internal/coreadapter.WindowsManifestSHA256='+hashlib.sha256((source/'manifest.json').read_bytes()).hexdigest()
 subprocess.run([go,'build','-buildvcs=false','-trimpath','-ldflags='+linkflags,'-o',str(bindir/(name+suffix)),'./cmd/'+command],cwd=ROOT,env=env,check=True)
for name in files:shutil.copy2(source/name,bindir/name)
if goos=='windows':shutil.copy2(original_source/'wintun.dll',bindir/'wintun.dll')
shutil.copy2(source/'manifest.json',bindir/'manifest.json')
if not a.personal_key:shutil.copytree(ROOT/'packaging',out/'packaging',dirs_exist_ok=True)
if (out/'licenses').exists():shutil.rmtree(out/'licenses')
shutil.copytree(ROOT/'resources/licenses',out/'licenses')
manifest={**lock,'product_version':VERSION,'target':a.target,'release_ready':False,'release_blockers':['Native RPC authentication acceptance incomplete on all target systems','Native install/TUN/reboot/rollback acceptance incomplete','Product package signing unavailable']}
manifest['core_flavor']=a.core_flavor
manifest['distributed_core']=json.loads((source/'manifest.json').read_text())
manifest['easytier']=manifest['distributed_core']['easytier']
if a.personal_key:
 manifest['channel']='personal'
 manifest['release_blockers']=['No Windows Authenticode publisher certificate','Native Windows acceptance pending']
manifest['official_payload_is_source_comparison']=a.core_flavor=='official-comparison'
if a.core_flavor=='official-comparison':manifest['release_blockers'].insert(0,'Official comparison payload has known unauthenticated RPC; product network start remains disabled')
(out/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n')
(out/'SHA256SUMS').write_text(''.join(hashlib.sha256(f.read_bytes()).hexdigest()+'  '+f.relative_to(out).as_posix()+'\n' for f in sorted(out.rglob('*')) if f.is_file() and f.name not in {'SHA256SUMS','SHA256SUMS.sig'}))
print(out)
