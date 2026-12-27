"""Desktop release identity and the independently pinned portable EasyTier core."""
import json
import os
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]


def stable_version(filename):
    value = (ROOT / 'internal/version' / filename).read_text().strip()
    if not re.fullmatch(r'(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}', value):
        raise SystemExit(f'{filename}: expected a stable version X.Y.Z')
    return value


VERSION = stable_version('desktop.txt')
CORE = stable_version('portable-core.txt')
if any(int(n) > 65535 for n in VERSION.split('.')):
    raise SystemExit('Version exceeds the Windows file version range')
# Only the binary PE resource needs a fourth WORD. Display strings stay X.Y.Z.
WINDOWS_VERSION = VERSION + '.0'
PATCHES = ROOT / 'patches' / 'upstream-rpc' / ('v' + CORE)
PROVENANCE = json.loads((PATCHES / 'provenance.json').read_text())
if PROVENANCE['version'] != CORE:
    raise SystemExit('Portable core version does not match pinned EasyTier provenance')

TAG = 'v' + VERSION
PREFIX = 'EasyTier-Desktop-' + VERSION
EXE = PREFIX + '-Windows-x64-Portable.exe'
SETUP = PREFIX + '-Windows-x64-Setup.exe'
ZIP = PREFIX + '-macOS-arm64.zip'
DMG = PREFIX + '-macOS-arm64.dmg'

if __name__ == '__main__':
    ref = os.environ.get('GITHUB_REF', '')
    if ref.startswith('refs/tags/') and ref != 'refs/tags/' + TAG:
        raise SystemExit(f'Unexpected tag {ref}, expected {TAG}')
    upstream = {k: PROVENANCE[k] for k in ('version', 'commit', 'patch_revision', 'patch_sha256')}
    manifest = dict(product_version=VERSION, easytier=upstream)
    for key, value in dict(version=VERSION, core=CORE, tag=TAG, exe=EXE,
                           setup=SETUP, zip=ZIP, dmg=DMG,
                           manifest=json.dumps(manifest, separators=(',', ':'))).items():
        print(f'{key}={value}')
