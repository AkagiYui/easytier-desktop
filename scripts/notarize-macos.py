"""Local-only Developer ID distribution using the signed-in Xcode account."""
import argparse
import datetime
import hashlib
import os
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import tempfile
import time

from desktop_version import ROOT, VERSION, ZIP

parser = argparse.ArgumentParser()
parser.add_argument('--team', required=True, help='Developer ID team already signed in to Xcode')
parser.add_argument('--resume', type=Path, help='Previously uploaded .xcarchive')
args = parser.parse_args()
team = args.team
if not re.fullmatch('[A-Z0-9]{10}',team):
    raise SystemExit('Invalid team ID')
name = 'EasyTier Desktop'
bundle = name+'.app'
bundle_id = 'com.easytier.desktop'
identities = subprocess.check_output(['security','find-identity','-v','-p','codesigning'],text=True)
matches = re.findall(r'"(Developer ID Application: [^"]+ \('+team+r'\))"',identities)
if len(matches)!=1:
    raise SystemExit('Expected one valid Developer ID Application identity for the selected team')
identity = matches[0]
cache = ROOT/'.test-state'
cache.mkdir(exist_ok=True)
work = Path(tempfile.mkdtemp(prefix='notary-',dir=cache))
env = dict(os.environ, TMPDIR='/private/tmp', MACOS_OUTPUT_DIR=str(work),
           MACOS_SIGN_IDENTITY=identity, EASYTIER_VERIFY_SIGNING='1')

def run(*cmd):
    subprocess.run(cmd,cwd=ROOT,env=env,check=True)

def verify(app):
    run('codesign','--verify','--deep','--strict','--all-architectures',
        '-R=identifier "'+bundle_id+'" and anchor apple generic and certificate leaf[subject.OU] = "'+team+'"',app)
    info = plistlib.loads((app/'Contents/Info.plist').read_bytes())
    if info['CFBundleShortVersionString']!=VERSION:
        raise SystemExit('Unexpected desktop version')
    run(app/'Contents/MacOS'/name,'--self-test')

if args.resume:
    archive = args.resume.resolve()
else:
    run(sys.executable,ROOT/'scripts/macos-desktop.py')
    archive = work/(name+'.xcarchive')
    apps = archive/'Products/Applications'
    apps.mkdir(parents=True)
    run('ditto','-x','-k',work/ZIP,apps)
    verify(apps/bundle)
    properties = dict(ApplicationPath='Applications/'+bundle,Architectures=['arm64'],
                      CFBundleIdentifier=bundle_id,CFBundleShortVersionString=VERSION,
                      CFBundleVersion=VERSION,SigningIdentity=identity,Team=team)
    metadata = dict(ArchiveVersion=2,ApplicationProperties=properties,Name=name,
                    SchemeName=name,CreationDate=datetime.datetime.utcnow())
    (archive/'Info.plist').write_bytes(plistlib.dumps(metadata))
    options = work/'DeveloperIDUpload.plist'
    options.write_bytes(plistlib.dumps(dict(destination='upload',method='developer-id',
        signingStyle='manual',signingCertificate='Developer ID Application',teamID=team)))
    print('Archive:',archive,flush=True)
    run('xcodebuild','-exportArchive','-archivePath',archive,'-exportOptionsPlist',options,
        '-exportPath',work/'XcodeNotary')

# Staple the exact binary Xcode uploaded. Exporting twice can change its signature.
record = plistlib.loads((archive/'Info.plist').read_bytes())['Distributions'][0]
submission = record['identifier']
print('Submission:',submission,flush=True)
app = work/bundle
run('ditto',archive/'Submissions'/submission/bundle,app)
verify(app)
for attempt in range(40):
    if subprocess.run(['xcrun','stapler','staple',app]).returncode==0:
        break
    if attempt==39:
        raise SystemExit('Check the submission in Xcode, then use --resume with '+str(archive))
    time.sleep(15)
run('xcrun','stapler','validate',app)
run('spctl','--assess','--type','execute','-vv',app)
dist = work/'dist'
dist.mkdir()
run('ditto','-c','-k','--norsrc','--noextattr','--noacl','--keepParent',app,dist/ZIP)
run('ditto','-x','-k',dist/ZIP,work/'check')
verify(work/'check'/bundle)
run('xcrun','stapler','validate',work/'check'/bundle)
run('spctl','--assess','--type','execute','-vv',work/'check'/bundle)
# Xcode notarizes the submitted app. Only publish a ZIP of that stapled app.
# A separately created disk image would need an additional submission.
dest=ROOT/'artifacts'/('v'+VERSION)/'macos'
dest.mkdir(parents=True,exist_ok=True)
os.replace(dist/ZIP,dest/ZIP)
sums=hashlib.sha256((dest/ZIP).read_bytes()).hexdigest()+'  '+ZIP+'\n'
(dest/'SHA256SUMS').write_text(sums)
print(dest,sums,sep='\n')
