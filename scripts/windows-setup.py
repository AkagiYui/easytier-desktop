"""Wrap the verified x64 GUI in a per-user installer and compare its payload."""
from desktop_version import EXE, SETUP, VERSION, WINDOWS_VERSION
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[1]
src = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else root / 'artifacts/windows' / EXE
out = root / 'artifacts/windows' / SETUP
out.parent.mkdir(parents=True, exist_ok=True)
seven = shutil.which('7zz') or shutil.which('7z')
if not seven or not src.is_file():
    raise SystemExit('Require 7-Zip and a built Windows desktop executable')

if (VERSION + '\0').encode('utf-16le') not in src.read_bytes():
    raise SystemExit('Desktop executable does not contain the expected version resource')

with tempfile.TemporaryDirectory(dir=out.parent) as directory:
    work = Path(directory)
    icon = work / 'app.ico'
    setup = work / out.name
    subprocess.run([os.environ.get('GO', 'go'), 'run', '-buildvcs=false',
                    './scripts/windows-icon', icon], cwd=root, check=True)
    subprocess.run(['makensis', '-V2', '-INPUTCHARSET', 'UTF8', f'-DAPP_ICON={icon}',
                    f'-DVERSION={VERSION}', f'-DNUMERIC_VERSION={WINDOWS_VERSION}',
                    f'-DPAYLOAD={src}', f'-DOUTPUT={setup}', root / 'packaging/windows/setup.nsi'],
                   check=True)
    subprocess.run([seven, 'x', '-bd', '-y', f'-o{work}', setup, 'EasyTier Desktop.exe'],
                   check=True, stdout=subprocess.DEVNULL)
    if (work / 'EasyTier Desktop.exe').read_bytes() != src.read_bytes():
        raise SystemExit('Installed executable does not match the desktop build')
    os.replace(setup, out)
print(out, out.stat().st_size, hashlib.sha256(out.read_bytes()).hexdigest())
