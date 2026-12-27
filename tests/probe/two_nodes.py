#!/usr/bin/env python3
"""A no-TUN handshake between two owned localhost nodes; no external peers."""
import json,pathlib,socket,subprocess,tempfile,time,uuid
ROOT=pathlib.Path(__file__).resolve().parents[2]
CORE=ROOT/'resources/easytier/linux-amd64/easytier-core';CLI=ROOT/'resources/easytier/linux-amd64/easytier-cli'
def port():
 with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]
rpcs=[port(),port()];listener=port();ids=[str(uuid.uuid4()),str(uuid.uuid4())];secret='local-'+uuid.uuid4().hex;children=[];result={'mode':'local-only no-TUN','real_tun_connectivity':False,'two_node_handshake':False,'ports':rpcs,'errors':[]}
with tempfile.TemporaryDirectory(prefix='et-two-') as tmp:
 try:
  for i in range(2):
   config=f'instance_id = "{ids[i]}"\ninstance_name = "p0-node-{i}"\nhostname = "p0-node-{i}"\nlisteners = []\n[network_identity]\nnetwork_name = "p0-two-local"\nnetwork_secret = "{secret}"\n'
   p=pathlib.Path(tmp)/f'node-{i}.toml';p.write_text(config);p.chmod(0o600)
   args=[str(CORE),'-c',str(p),'--rpc-portal',f'127.0.0.1:{rpcs[i]}','--no-tun','true','--disable-upnp','true','--stun-servers','--tcp-stun-servers','--stun-servers-v6','--disable-env-parsing']
   args+=['--listeners',f'tcp://127.0.0.1:{listener}'] if i==0 else ['--no-listener','--peers',f'tcp://127.0.0.1:{listener}']
   children.append(subprocess.Popen(args,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL))
  for attempt in range(40):
   observed=[]
   for i in range(2):
    try:
     p=subprocess.run([str(CLI),'-p',f'127.0.0.1:{rpcs[i]}','-i',ids[i],'-o','json','peer','list'],capture_output=True,text=True,timeout=2)
     observed.append(json.loads(p.stdout) if p.returncode==0 else [])
    except (subprocess.TimeoutExpired,json.JSONDecodeError):observed.append([])
   if all(len(x)>=2 for x in observed):result['two_node_handshake']=True;break
   time.sleep(.2)
  result['peers']=observed
 finally:
  for p in children:p.terminate()
  for p in children:
   try:p.wait(timeout=5)
   except subprocess.TimeoutExpired:p.kill();p.wait()
result['children_cleaned_up']=all(p.poll() is not None for p in children)
(ROOT/'tests/probe/two-node-results.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
print(json.dumps(result,ensure_ascii=False))
raise SystemExit(0 if result['two_node_handshake'] else 1)
