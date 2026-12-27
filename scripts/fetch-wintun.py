"""Fetch only the pinned Windows driver library, independently of the Core."""
import hashlib
import io
import json
from pathlib import Path
import urllib.request
import zipfile

root = Path(__file__).resolve().parents[1]
pin = json.loads((root / 'build/lock.json').read_text())['wintun']
with urllib.request.urlopen(pin['url'], timeout=120) as response:
    data = response.read()
if hashlib.sha256(data).hexdigest() != pin['archive_sha256']:
    raise SystemExit('Wintun archive checksum mismatch')
with zipfile.ZipFile(io.BytesIO(data)) as archive:
    dll = archive.read('wintun/bin/amd64/wintun.dll')
if hashlib.sha256(dll).hexdigest() != pin['amd64_sha256']:
    raise SystemExit('Wintun DLL checksum mismatch')
dest = root / 'resources/easytier/windows-amd64/wintun.dll'
dest.parent.mkdir(parents=True,exist_ok=True)
dest.write_bytes(dll)
