#!/usr/bin/env python3
"""Fetch exactly the reviewed release; verify archive and extracted executable hashes."""
import argparse,hashlib,io,json,pathlib,urllib.request,zipfile
ROOT=pathlib.Path(__file__).resolve().parents[1]
p=argparse.ArgumentParser();p.add_argument('target',choices=['linux-amd64','windows-amd64','darwin-arm64','all']);a=p.parse_args()
lock=json.loads((ROOT/'build/lock.json').read_text())
for t in lock['targets']:
 if a.target not in ('all',t['target']):continue
 data=urllib.request.urlopen(t['url'],timeout=120).read()
 if hashlib.sha256(data).hexdigest()!=t['archive_sha256']:raise SystemExit('archive checksum mismatch')
 out=ROOT/'resources/easytier'/t['target'];out.mkdir(parents=True,exist_ok=True)
 with zipfile.ZipFile(io.BytesIO(data)) as z:
  for name,digest in t['files'].items():
   matches=[i for i in z.infolist() if pathlib.PurePosixPath(i.filename).name==name]
   if len(matches)!=1:raise SystemExit('ambiguous archive entry')
   b=z.read(matches[0])
   if hashlib.sha256(b).hexdigest()!=digest:raise SystemExit('binary checksum mismatch')
   dest=out/name;dest.write_bytes(b);dest.chmod(0o755)
 suffix='.exe' if t['target'].startswith('windows') else ''
 (out/'manifest.json').write_text(json.dumps({'easytier':{'version':lock['easytier_version'],'core_sha256':t['files']['easytier-core'+suffix],'cli_sha256':t['files']['easytier-cli'+suffix]}},indent=2)+'\n')
 print(t['target']+': verified')
