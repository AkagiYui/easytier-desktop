"""Create and mount-test a read-only drag-to-Applications disk image."""
from desktop_version import CORE, DMG, REVISION
import plistlib
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[1]
out = root / 'artifacts/macos' / DMG
src = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else out.with_suffix('.zip')
out.parent.mkdir(parents=True, exist_ok=True)
name = 'EasyTier Desktop'


def run(*args):
    subprocess.run(args, check=True, env=dict(os.environ, TMPDIR='/private/tmp'))


with tempfile.TemporaryDirectory(dir=out.parent) as directory:
    work = Path(directory)
    stage = work / 'stage'
    mount = work / 'mount'
    image = work / 'release.dmg'
    mount.mkdir()
    run('ditto', '-x', '-k', src, stage)
    app = stage / (name + '.app')
    if set(stage.iterdir()) != {app} or app.is_symlink() or not app.is_dir():
        raise SystemExit('Expected exactly one application in the macOS archive')
    run('codesign', '--verify', '--deep', '--strict', app)
    info = plistlib.loads((app / 'Contents/Info.plist').read_bytes())
    if (info['CFBundleShortVersionString'], info['CFBundleVersion']) != (CORE, REVISION):
        raise SystemExit('Unexpected application version in macOS archive')
    (stage / 'Applications').symlink_to('/Applications')
    run('hdiutil', 'create', '-quiet', '-fs', 'HFS+', '-format', 'UDZO',
        '-volname', name, '-srcfolder', stage, image)
    run('hdiutil', 'verify', '-quiet', image)
    run('hdiutil', 'attach', '-readonly', '-nobrowse', '-quiet', '-mountpoint', mount, image)
    try:
        installed = mount / app.name
        if os.readlink(mount / 'Applications') != '/Applications':
            raise SystemExit('Invalid Applications link')
        run('codesign', '--verify', '--deep', '--strict', installed)
        run(installed / 'Contents/MacOS' / name, '--self-test')
    finally:
        run('hdiutil', 'detach', '-quiet', mount)
    os.replace(image, out)
print(out, out.stat().st_size, hashlib.sha256(out.read_bytes()).hexdigest())
