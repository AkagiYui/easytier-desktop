#!/usr/bin/env python3
"""Real patched-Core auth regression; no TUN, external peers, STUN, UPnP or DNS."""
import hashlib,hmac,json,os,pathlib,socket,struct,subprocess,tempfile,time,uuid,select,threading
ROOT=pathlib.Path(__file__).resolve().parents[2]
BIN=ROOT/'patches/upstream-rpc'/('v'+(ROOT/'internal/version/core.txt').read_text().strip())/'bin/linux-amd64'
CORE=BIN/'easytier-core';CLI=BIN/'easytier-cli';ORIGINAL=ROOT/'resources/easytier/linux-amd64/easytier-cli'
original_version=subprocess.check_output([str(ORIGINAL),'--version'],text=True).strip()
assert '+rpc-auth' not in original_version, 'original CLI control must remain unmodified'
MAGIC=b'ETDAUTH1';DOMAIN=b'EasyTierDesktop/rpc-auth-v1/'
def freeport():
 with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]
def mac(token,role,client,server):return hmac.new(token,DOMAIN+role+client+server,hashlib.sha256).digest()
def send(s,payload):
 body=bytes(16)+MAGIC+payload;s.sendall(struct.pack('<I',len(body))+body)
def readexact(s,n):
 out=b''
 while len(out)<n:
  b=s.recv(n-len(out))
  if not b:raise EOFError('peer closed')
  out+=b
 return out
def recv(s):
 n=struct.unpack('<I',readexact(s,4))[0]
 assert 24<=n<=2000
 b=readexact(s,n);assert b[16:24]==MAGIC
 return b[24:]
port=freeport();instance=str(uuid.uuid4());token=os.urandom(32);marker='p0-secret-'+uuid.uuid4().hex
clean={k:v for k,v in os.environ.items() if not k.startswith('ET_') and k!='EASYTIER_DESKTOP_RPC_AUTH'}
auth={**clean,'EASYTIER_DESKTOP_RPC_AUTH':'stdin-v1'}
result={'patch_revision':'rpc-auth-v1','mode':'local-only no-TUN','checks':{},'real_tun':False,'original_cli_version':original_version}
with tempfile.TemporaryDirectory(prefix='et-auth-') as tmp:
 cfg=pathlib.Path(tmp)/'core.toml';cfg.write_text(f'instance_id="{instance}"\nhostname="authenticated-test"\nlisteners=[]\n[network_identity]\nnetwork_name="private-local-test"\nnetwork_secret="{marker}"\n');cfg.chmod(0o600)
 args=[str(CORE),'-c',str(cfg),'--rpc-portal',f'127.0.0.1:{port}','--no-tun','true','--no-listener','--disable-upnp','true','--stun-servers','--tcp-stun-servers','--stun-servers-v6','--disable-env-parsing']
 def corecheck(label,env,data):
  p=subprocess.run(args,input=data,env=env,capture_output=True,timeout=7)
  result['checks'][label]={'exit_code':p.returncode,'denied':p.returncode!=0,'secret_leaked':marker.encode() in p.stdout+p.stderr}
 for label,env,data in [('core_missing_token',clean,b''),('core_short_token',auth,b'short'),('core_zero_token',auth,bytes(32))]:corecheck(label,env,data)
 result['check_config_exit']=subprocess.run(args+['--check-config'],env=clean,capture_output=True,timeout=7).returncode
 log=open(pathlib.Path(tmp)/'core.log','w+');p=subprocess.Popen(args,env=auth,stdin=subprocess.PIPE,stdout=log,stderr=log)
 p.stdin.write(token);p.stdin.close()
 metadata=pathlib.Path(f"/proc/{p.pid}/cmdline").read_bytes()+pathlib.Path(f"/proc/{p.pid}/environ").read_bytes()
 result["checks"]["process_metadata_no_secrets"]={"passed":token not in metadata and marker.encode() not in metadata and token.hex().encode() not in metadata}
 try:
  def query(label,exe=CLI,data=token,env=auth,cmd=('node','info')):
   q=subprocess.run([str(exe),'-p',f'127.0.0.1:{port}','-i',instance,'-o','json',*cmd],input=data,env=env,capture_output=True,timeout=8)
   r={'exit_code':q.returncode,'secret_leaked':marker.encode() in q.stdout+q.stderr,'stderr':q.stderr.decode(errors='replace').replace(marker,'[REDACTED_TEST_SECRET]')}
   result['checks'][label]=r
   return q
  for _ in range(30):
   q=query('authorized_node')
   if q.returncode==0:break
   if p.poll() is not None:
    log.flush();log.seek(0);print(log.read().replace(marker,'[REDACTED_TEST_SECRET]'));raise RuntimeError('patched Core exited')
   time.sleep(.15)
  query('unauthorized_original_cli',exe=ORIGINAL,data=b'',env=clean)
  query('unauthorized_missing_token',data=b'',env=clean)
  query('unauthorized_wrong_token',data=os.urandom(32))
  query('unauthorized_short_token',data=b'short')
  query('unauthorized_logger_write',data=os.urandom(32),cmd=('logger','set','error'))
  query('authorized_logger_write',cmd=('logger','set','error'))
  # Obtain a valid proof transcript, then replay it against a fresh server nonce.
  nonce=os.urandom(32)
  with socket.create_connection(('127.0.0.1',port),timeout=4) as s:
   send(s,nonce);response=recv(s);server_nonce=response[:32]
   assert hmac.compare_digest(response[32:],mac(token,b'server',nonce,server_nonce))
   proof=mac(token,b'client',nonce,server_nonce);send(s,proof)
   assert hmac.compare_digest(recv(s),mac(token,b'accepted',nonce,server_nonce))
  denied=False
  with socket.create_connection(('127.0.0.1',port),timeout=4) as s:
   send(s,nonce);response=recv(s);assert response[:32]!=server_nonce
   send(s,proof)
   try:recv(s)
   except (EOFError,ConnectionResetError,OSError):denied=True
  result['checks']['replay_denied']={'passed':denied}
  with socket.create_connection(('127.0.0.1',port),timeout=4) as s:
   s.sendall(struct.pack('<I',65536))
   try:closed=s.recv(1)==b''
   except ConnectionResetError:closed=True
  result['checks']['oversized_frame_denied']={'passed':closed}
  # Incomplete authentication must expire, without dispatching a management RPC.
  with socket.create_connection(('127.0.0.1',port),timeout=5) as s:
   started=time.monotonic()
   try:closed=s.recv(1)==b''
   except ConnectionResetError:closed=True
   result['checks']['idle_auth_timeout']={'passed':closed,'seconds':round(time.monotonic()-started,2)}
  # An impostor server cannot cause the CLI to emit a management request.
  listener=socket.socket();listener.bind(('127.0.0.1',0));listener.listen(1)
  fakeport=listener.getsockname()[1];observed={}
  def impostor():
   try:
    conn,_=listener.accept();conn.settimeout(4)
    with conn:
     observed['nonce_length']=len(recv(conn));send(conn,os.urandom(64))
     try:observed['no_rpc_after_bad_server_proof']=conn.recv(4096)==b''
     except ConnectionResetError:observed['no_rpc_after_bad_server_proof']=True
   finally:listener.close()
  thread=threading.Thread(target=impostor);thread.start()
  q=subprocess.run([str(CLI),'-p',f'127.0.0.1:{fakeport}','-i',instance,'-o','json','node','info'],input=token,env=auth,capture_output=True,timeout=8)
  thread.join(timeout=5)
  result['checks']['fake_server_rejected']={'passed':q.returncode!=0 and observed.get('no_rpc_after_bad_server_proof')==True,'only_nonce_received':observed.get('nonce_length')==32}
  # More than the configured pending bound are promptly dropped; this is not a load benchmark.
  idle=[socket.create_connection(('127.0.0.1',port),timeout=4) for _ in range(40)]
  time.sleep(.2);readable,_,_=select.select(idle,[],[],.5);closed=0
  for conn in readable:
   try:closed+=conn.recv(1)==b''
   except ConnectionResetError:closed+=1
  result['checks']['pending_connections_bounded']={'passed':closed>=8,'excess_connections_closed':closed,'attempted':40,'configured_max_pending':32}
  for conn in idle:conn.close()
  query('authorized_after_attacks')
 finally:
  p.terminate()
  try:p.wait(timeout=5)
  except subprocess.TimeoutExpired:p.kill();p.wait()
result['core_cleaned_up']=p.poll() is not None
result['core_sha256']=hashlib.sha256(CORE.read_bytes()).hexdigest();result['cli_sha256']=hashlib.sha256(CLI.read_bytes()).hexdigest()
(ROOT/'tests/probe/authenticated-rpc-results.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
print(json.dumps(result,ensure_ascii=False,indent=2))
assert result['check_config_exit']==0
for name,r in result['checks'].items():
 if name.startswith('core_'):assert r['denied'] and not r['secret_leaked'],name
 elif name.startswith('unauthorized'):assert r['exit_code']!=0 and not r['secret_leaked'],name
 elif name.startswith('authorized'):assert r['exit_code']==0,name
 else:assert r['passed'],name
