"""Build the arm64 portable Mac app and a signed, self-contained network helper."""
from desktop_version import PATCHES, VERSION, ZIP
from portable_licenses import license_files
import hashlib
import json
import os
from pathlib import Path
import platform
import plistlib
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[1]
cache = root/'.test-state'
cache.mkdir(exist_ok=True)
target = 'aarch64-apple-darwin'
upstream = PATCHES
meta = json.loads((upstream/'provenance.json').read_text())
out = root/'artifacts/macos'
out.mkdir(parents=True,exist_ok=True)
archive = out/ZIP
if platform.system() != 'Darwin' or platform.machine() != 'arm64':
    raise SystemExit('Requires an Apple Silicon Mac')
os.chdir(root)
go = os.environ.get('GO','go')
env = dict(os.environ, GOOS='darwin', GOARCH='arm64', CGO_ENABLED='0',
           MACOSX_DEPLOYMENT_TARGET='13.0', CARGO_TARGET_DIR=str(cache/'rust'),
           CARGO_PROFILE_RELEASE_CODEGEN_UNITS='16', CARGO_PROFILE_RELEASE_OPT_LEVEL='2',
           CARGO_PROFILE_RELEASE_LTO='off')
env.setdefault('PROTOC',str(cache/'protoc/bin/protoc'))
env.setdefault('CARGO_BUILD_JOBS','8')

def run(*args):
    subprocess.run(args, env=env,check=True)

def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()

def sign(p):
    run('/usr/bin/codesign','--force','--sign','-','--timestamp=none',p)
    run('/usr/bin/codesign','--verify','--strict',p)

if digest(upstream/'rpc-auth-v1.patch') != meta['patch_sha256']:
    raise SystemExit('RPC patch mismatch')
for name,h in meta['patched_files'].items():
    if digest(upstream/'source'/name)!=h:
        raise SystemExit('Patched source mismatch: '+name)
source=upstream/'source'
run('cargo','build','--offline','--locked','--release','--target',target,
        '--manifest-path',source/'Cargo.toml','-p','easytier','--bin','easytier-core',
        '--bin','easytier-cli','--no-default-features','--features',','.join(meta['features']))
with tempfile.TemporaryDirectory(prefix='mac-',dir=cache) as work:
    tmp=Path(work)
    bundle=tmp/'EasyTier Desktop.app'
    contents=bundle/'Contents'
    resources=contents/'Resources'
    gui=contents/'MacOS/EasyTier Desktop'
    helper=contents/'Helpers/EasyTierHelper'
    project=tmp/'helper'
    binary=project/'bin'
    for p in [gui.parent,helper.parent,resources,binary]:
        p.mkdir(parents=True)
    shutil.copyfile(root/'cmd/mac-helper/main_darwin.go',project/'main_darwin.go')
    pair={k:meta[k] for k in ('version','commit','patch_revision','rpc_auth_protocol')}
    for tool in ('core','cli'):
        name='easytier-'+tool
        path=binary/name
        shutil.copy(cache/'rust'/target/'release'/name,path)
        sign(path)
        pair[tool+'_sha256']=digest(path)
    manifest=binary/'manifest.json'
    manifest.write_text(json.dumps(dict(product_version=VERSION, easytier=pair,target='darwin-arm64',
        source_sha256=meta['source_sha256'],patch_sha256=meta['patch_sha256'],
        features=meta['features'],release_ready=False),indent=2)+'\n')
    # Retain a testable, byte-identical pair outside the distribution directory.
    shutil.copytree(binary,cache/'mac-pair',dirs_exist_ok=True)
    signflags='-s -w -X easytier.desktop/internal/coreadapter.DarwinManifestSHA256='+digest(manifest)
    run(go,'vet','-buildvcs=false','-tags=portable,macbundle',project,'./cmd/portable')
    run(go,'build','-trimpath','-buildvcs=false','-tags=portable,macbundle','-ldflags='+signflags,'-o',helper,project)
    sign(helper)
    run(go,'build','-trimpath','-buildvcs=false','-tags=portable',
        '-ldflags=-s -w -X main.helperSHA256='+digest(helper),'-o',gui,'./cmd/portable')
    iconset=tmp/'App.iconset'
    iconset.mkdir()
    generator=tmp/'icon.go'
    generator.write_text('''package main
import ("fmt";"os";"path/filepath"; desktop "easytier.desktop/ui")
func main(){
    for _,s:=range []int{16,32,128,256,512}{
        for i,suffix:=range []string{"","@2x"}{
            data,err:=desktop.AppIcon(s*(i+1));if err!=nil{panic(err)}
            file:=fmt.Sprintf("icon_%dx%d%s.png",s,s,suffix)
            if err=os.WriteFile(filepath.Join(os.Args[1],file),data,0644);err!=nil{panic(err)}
        }
    }
}
''')
    run(go,'run','-buildvcs=false',generator,iconset)
    run('iconutil','-c','icns',iconset,'-o',resources/'App.icns')
    for name, data in license_files(root, upstream, windows=False):
        dest = resources / 'licenses' / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(data)
    (contents/'Info.plist').write_bytes(plistlib.dumps(dict(
        CFBundleName='EasyTier Desktop',CFBundleDisplayName='EasyTier Desktop',
        CFBundleExecutable=gui.name,CFBundleIdentifier='com.easytier.desktop.portable',
        CFBundleIconFile='App.icns',CFBundlePackageType='APPL',CFBundleVersion=VERSION,
        CFBundleShortVersionString=VERSION,CFBundleInfoDictionaryVersion='6.0',
        CFBundleDevelopmentRegion='zh_CN',LSMinimumSystemVersion='13.0',
        LSApplicationCategoryType='public.app-category.utilities',NSHighResolutionCapable=True,
        NSLocalNetworkUsageDescription='连接你配置的 EasyTier 网络并发现局域网中的在线节点。')))
    sign(bundle)
    run('/usr/bin/codesign','--verify','--deep','--strict',bundle)
    output=tmp/'bundle.zip'
    run('ditto','-c','-k','--norsrc','--keepParent',bundle,output)
    os.replace(output,archive)
    print(archive,archive.stat().st_size,digest(archive))
