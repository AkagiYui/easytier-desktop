"""Assemble only third-party legal notices, including those in Go modules."""
import json
import os
from pathlib import Path
import subprocess


def license_files(root: Path, upstream: Path, windows: bool):
    folder = root / 'resources/licenses'
    for name in ('EasyTier-LICENSE', 'dependencies.json'):
        yield name, (folder / name).read_bytes()
    if windows:
        yield 'Wintun-LICENSE.txt', (folder / 'Wintun-LICENSE.txt').read_bytes()
    meta = json.loads((upstream / 'provenance.json').read_text())
    yield 'SOURCES.txt', (
        f"EasyTier {meta['version']} (LGPL-3.0)\n{meta['source_url']}\n"
        f"Desktop modifications: patches/upstream-rpc/v{meta['version']}/\n"
        "https://github.com/AkagiYui/easytier-desktop\n"
    ).encode()
    for dep in json.loads((folder / 'dependencies.json').read_text()):
        module = dep['module']
        base = Path('dependencies') / module.replace('/', '__')
        mod_dir = None
        for name in dep['licenses']:
            path = folder / base / name
            if name.endswith('.md'):
                # Resolve upstream attribution notices from the go.sum-verified module.
                if mod_dir is None:
                    info = json.loads(subprocess.check_output(
                        [os.environ.get('GO', 'go'), 'mod', 'download', '-json', module], cwd=root))
                    if info['Version'] != dep['version']:
                        raise RuntimeError(f'License version mismatch for {module}')
                    mod_dir = Path(info['Dir'])
                path = mod_dir / name
            yield (base / name).as_posix(), path.read_bytes()
