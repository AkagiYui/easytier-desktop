"""Shared release identity for the portable app and its two installers."""
import json
import os
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]
VERSION = (ROOT / 'internal/version/portable.txt').read_text().strip()
if not re.fullmatch(r'(?:(?:0|[1-9][0-9]*)\.){3}[1-9][0-9]*', VERSION):
    raise SystemExit('Expected an EasyTier version and a positive desktop revision')
if any(int(n) > 65535 for n in VERSION.split('.')):
    raise SystemExit('Version exceeds the Windows file version range')
CORE, REVISION = VERSION.rsplit('.', 1)
PATCHES = ROOT / 'patches' / 'upstream-rpc' / ('v' + CORE)
if json.loads((PATCHES / 'provenance.json').read_text())['version'] != CORE:
    raise SystemExit('Release version does not match pinned EasyTier provenance')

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
    for key, value in dict(version=VERSION, core=CORE, tag=TAG, exe=EXE,
                           setup=SETUP, zip=ZIP, dmg=DMG).items():
        print(f'{key}={value}')
