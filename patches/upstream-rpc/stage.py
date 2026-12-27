#!/usr/bin/env python3
"""Stage a complete same-build Core/CLI pair; record hashes after optional stripping."""
import argparse,hashlib,json,os,pathlib,platform,shutil,subprocess
root=pathlib.Path(__file__).resolve().parent
if root.name=='upstream-rpc':
 import sys
 sys.path.insert(0,str(root.parents[1]/'scripts'))
 from desktop_version import PATCHES
 root=PATCHES
parser=argparse.ArgumentParser();parser.add_argument('--cargo-target-dir',required=True);parser.add_argument('--target',default='');parser.add_argument('--profile',choices=['debug','release'],default='debug');parser.add_argument('--strip',action='store_true');args=parser.parse_args()
meta=json.loads((root/'provenance.json').read_text())
if hashlib.sha256((root/'rpc-auth-v1.patch').read_bytes()).hexdigest()!=meta['patch_sha256']:raise SystemExit('reviewed patch digest mismatch')
for name,digest in meta.get('patched_files',{}).items():
 if hashlib.sha256((root/'source'/name).read_bytes()).hexdigest()!=digest:raise SystemExit('reviewed patched source differs: '+name)
map_target={'x86_64-unknown-linux-gnu':'linux-amd64','aarch64-unknown-linux-gnu':'linux-arm64','x86_64-pc-windows-msvc':'windows-amd64','x86_64-pc-windows-gnu':'windows-amd64','aarch64-pc-windows-msvc':'windows-arm64','aarch64-apple-darwin':'darwin-arm64','x86_64-apple-darwin':'darwin-amd64'}
target=args.target
if not target:
 system=platform.system();machine=platform.machine().lower()
 native={('Linux','x86_64'):'x86_64-unknown-linux-gnu',('Linux','aarch64'):'aarch64-unknown-linux-gnu',('Darwin','arm64'):'aarch64-apple-darwin',('Darwin','x86_64'):'x86_64-apple-darwin',('Windows','amd64'):'x86_64-pc-windows-msvc'}
 target=native.get((system,machine),'')
if target not in map_target:raise SystemExit('unsupported explicit target: '+target)
source=pathlib.Path(args.cargo_target_dir).resolve()
if args.target:source/=args.target
source/=args.profile
out=root/'bin'/map_target[target];out.mkdir(parents=True,exist_ok=True)
suffix='.exe' if target.startswith(('x86_64-pc-windows','aarch64-pc-windows')) else ''
files={}
for name in ['easytier-core','easytier-cli']:
 filename=name+suffix;src=source/filename
 if not src.is_file():raise SystemExit('missing built binary: '+str(src))
 destination=out/filename;temporary=out/(filename+'.staging');shutil.copy2(src,temporary)
 if args.strip:subprocess.run([os.environ.get('STRIP','strip'),str(temporary)],check=True)
 files[name]=hashlib.sha256(temporary.read_bytes()).hexdigest();os.replace(temporary,destination)
manifest={'easytier':{'version':meta['version'],'commit':meta['commit'],'core_sha256':files['easytier-core'],'cli_sha256':files['easytier-cli'],'patch_revision':meta['patch_revision'],'rpc_auth_protocol':meta['rpc_auth_protocol']},'target':map_target[target],'rust_target':target,'release_ready':False,'source_sha256':meta['source_sha256'],'patch_sha256':meta['patch_sha256'],'build':{'rustc':subprocess.check_output(['rustc','--version'],text=True).split()[1],'profile':args.profile,'features':meta['features'],'stripped':args.strip,'signed':False,'authenticity':'local unsigned build; hashes verify integrity, not publisher identity'}}
(out/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n');print(out)
