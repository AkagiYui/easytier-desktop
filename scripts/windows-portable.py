#!/usr/bin/env python3
"""Make one portable GUI EXE with the authenticated Windows pair and Wintun."""
from desktop_version import EXE, PATCHES, VERSION, WINDOWS_VERSION
from portable_licenses import license_files
import hashlib
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile
import zipfile


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def require_windowless(path):
    # IMAGE_OPTIONAL_HEADER64.Subsystem must be IMAGE_SUBSYSTEM_WINDOWS_GUI.
    with path.open('rb') as image:
        image.seek(0x3c)
        header = struct.unpack('<I', image.read(4))[0]
        image.seek(header)
        pe = image.read(94)
    if (len(pe) != 94 or pe[:4] != b'PE\0\0' or
            struct.unpack_from('<H', pe, 24)[0] != 0x20b or
            struct.unpack_from('<H', pe, 24 + 68)[0] != 2):
        raise SystemExit('Expected a Windows GUI subsystem executable: ' + path.name)


root = Path(__file__).resolve().parents[1]
cache = root/'.test-state'
source = cache/'portable-bin'
out = root/'artifacts'/'portable'
out.mkdir(parents=True,exist_ok=True)
exe = out/EXE
lock = json.loads((root/'build/lock.json').read_text())
pinned = next(t['files'] for t in lock['targets'] if t['target']=='windows-amd64')
manifest = source/'manifest.json'
if not manifest.is_file():
    raise SystemExit('Build the authenticated pair with scripts/windows-portable-core.py first')
record = json.loads(manifest.read_text())
pair = record['easytier']
patches = PATCHES
meta=json.loads((patches/'provenance.json').read_text())
if (record['target'] != 'windows-amd64' or pair['commit'] != meta['commit']
        or pair['version'] != meta['version'] or record['build']['features'] != meta['features']
        or pair['rpc_auth_protocol'] != 'stdin-v1' or pair['patch_revision'] != 'rpc-auth-v1'
        or record['portable_patch_sha256'] != digest(patches/'windows-portable.patch')
        or record['patch_sha256'] != digest(patches/'rpc-auth-v1.patch')):
    raise SystemExit('Unexpected portable Core manifest')
files = {
    'bin/easytier-core.exe': (source/'easytier-core.exe',pair['core_sha256']),
    'bin/easytier-cli.exe': (source/'easytier-cli.exe',pair['cli_sha256']),
    'bin/wintun.dll': (root/'resources/easytier/windows-amd64/wintun.dll',pinned['wintun.dll']),
}
with tempfile.TemporaryDirectory(dir=cache,prefix='portable-') as tmp:
    work = Path(tmp)
    # Stamp the packaged copy only. The cached core can serve multiple desktop releases.
    record['product_version'] = VERSION
    manifest = work/'manifest.json'
    manifest.write_text(json.dumps(record, indent=2)+'\n')
    files['bin/manifest.json'] = (manifest, digest(manifest))
    for file in (root/'cmd/portable').glob('*.go'):
        shutil.copyfile(file,work/file.name)
    payload = work/'payload.zip'
    with zipfile.ZipFile(payload,'w',zipfile.ZIP_DEFLATED,strict_timestamps=False) as archive:
        for name,(path,expected) in files.items():
            if digest(path)!=expected:
                raise SystemExit('Verification failed for '+name)
            if name.endswith('.exe'):
                require_windowless(path)
            archive.write(path,name)
        for name, data in license_files(root, patches, windows=True):
            archive.writestr('licenses/' + name, data)
    with zipfile.ZipFile(payload) as archive:
        if archive.testzip() is not None:
            raise SystemExit('Payload integrity check failed')
    args = dict(cwd=work,env=dict(os.environ,GOOS='windows',GOARCH='amd64',CGO_ENABLED='0'),check=True)
    go = os.environ.get('GO','go')
    # The shell reads resources from the PE before the GUI or tray exists.
    subprocess.run([go,'run','-buildvcs=false','./scripts/windows-icon',work/'app.ico'],
                   cwd=root,check=True)
    resource = (root/'packaging/windows/portable.rc').read_text()
    (work/'app.rc').write_text(resource.replace('@VERSION@', VERSION)
                               .replace('@NUMERIC@', WINDOWS_VERSION.replace('.', ',')), encoding='ascii')
    subprocess.run([os.environ.get('WINDRES','x86_64-w64-mingw32-windres'),
                    '-i','app.rc','-O','coff','-o','app_windows_amd64.syso'],cwd=work,check=True)
    subprocess.run([go,'vet','-buildvcs=false','-tags=portable','.'],**args)
    flags = ('-s -w -H=windowsgui -X main.payloadHash='+digest(payload)
             +' -X easytier.desktop/internal/coreadapter.WindowsManifestSHA256='+digest(manifest)
             +' -X easytier.desktop/internal/coreadapter.TUNPrefix=EasyTierPortable')
    subprocess.run([go,'build','-buildvcs=false','-trimpath','-tags=portable',
                    '-ldflags='+flags,'-o','portable.exe','.'],**args)
    require_windowless(work/'portable.exe')
    image = (work/'portable.exe').read_bytes()
    ico=(work/'app.ico').read_bytes()
    for i in range(struct.unpack_from('<H',ico,4)[0]):
        size,offset=struct.unpack_from('<II',ico,6+16*i+8)
        if ico[offset:offset+size] not in image:
            raise SystemExit('Missing embedded Windows icon image')
    for value in [VERSION.encode('utf-16le'), payload.read_bytes(),digest(manifest).encode(),digest(payload).encode(),b'EasyTierPortable']:
        if value not in image:
            raise SystemExit('Embedded component or integrity pin missing')
    os.replace(work/'portable.exe',exe)
print(exe,exe.stat().st_size,digest(exe))
