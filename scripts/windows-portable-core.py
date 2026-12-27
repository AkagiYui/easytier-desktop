"""Build the portable Core in a private tree without editing the installed edition."""
from desktop_version import PATCHES
from pathlib import Path
import hashlib, json, os, shutil, subprocess, sys, tempfile

root = Path(__file__).resolve().parents[1]
patches = PATCHES
cache = root / '.test-state'
cache.mkdir(exist_ok=True)
target = 'x86_64-pc-windows-gnu'
cargo = cache / 'portable-rust'
meta = json.loads((patches/'provenance.json').read_text())
patch = patches/'windows-portable.patch'
env = dict(os.environ, CARGO_TARGET_DIR=str(cargo), CARGO_PROFILE_RELEASE_OPT_LEVEL='2',
           CARGO_PROFILE_RELEASE_CODEGEN_UNITS='32', CARGO_PROFILE_RELEASE_LTO='false',
           CARGO_PROFILE_RELEASE_DEBUG='0', STRIP='x86_64-w64-mingw32-strip',
           CARGO_TARGET_X86_64_PC_WINDOWS_GNU_LINKER='x86_64-w64-mingw32-gcc')

if sys.platform=='darwin' and 'KCP_SYS_EXTRA_HEADER_PATH' not in env:
    sysroot=subprocess.check_output(['x86_64-w64-mingw32-gcc','-print-sysroot'],text=True).strip()
    env['KCP_SYS_EXTRA_HEADER_PATH']=str(Path(sysroot)/'x86_64-w64-mingw32/include')
env.setdefault('PROTOC',str(cache/'protoc/bin/protoc'))
with tempfile.TemporaryDirectory(dir=cache) as tmp:
    work = Path(tmp)
    source = work / 'source'
    shutil.copytree(patches/'source', source, ignore=shutil.ignore_patterns('target','.git'))
    for filename in ['stage.py','provenance.json','rpc-auth-v1.patch']:
        shutil.copyfile((patches.parent if filename=='stage.py' else patches)/filename,work/filename)
    subprocess.run(['patch','--batch','--forward','-p1','-i',patch],cwd=source,check=True)
    subprocess.run(['cargo','build','--manifest-path',source/'Cargo.toml','--locked',
                    '--release','--target',target,'-p','easytier','--bin','easytier-core',
                    '--bin','easytier-cli','--no-default-features','--features',
                    ','.join(meta['features'])],cwd=root,env=env,check=True)
    subprocess.run([sys.executable,work/'stage.py','--target',target,'--cargo-target-dir',
                    cargo,'--profile','release','--strip'],env=env,check=True)
    stage = work/'bin/windows-amd64'
    manifest = stage/'manifest.json'
    record = json.loads(manifest.read_text())
    record['build']['features'] = meta['features']
    record['portable_patch_sha256'] = hashlib.sha256(patch.read_bytes()).hexdigest()
    manifest.write_text(json.dumps(record,indent=2)+'\n')
    shutil.copytree(stage, cache/'portable-bin',dirs_exist_ok=True)
