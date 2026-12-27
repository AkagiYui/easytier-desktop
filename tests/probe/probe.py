#!/usr/bin/env python3
"""Probe fixed Core on localhost, without TUN, peers, listeners, STUN or UPnP."""
import hashlib,json,os,pathlib,subprocess,sys,tempfile,time,uuid
ROOT=pathlib.Path(__file__).resolve().parents[2]
CORE=ROOT/'resources/easytier/linux-amd64/easytier-core'
CLI=ROOT/'resources/easytier/linux-amd64/easytier-cli'
assert os.environ.get('EASYTIER_PROBE_LOCAL_ONLY')=='1', 'Run via tests/probe/run.sh'
marker='probe-'+uuid.uuid4().hex
instance='11111111-2222-4333-8444-555555555555'
result={'core_version':subprocess.check_output([CORE,'--version'],text=True).strip(),'cli_version':subprocess.check_output([CLI,'--version'],text=True).strip(),'isolated_network_namespace':False,'isolation_limit':'private netns loopback activation denied by environment; no-TUN, no peers/listeners/STUN/UPnP, localhost RPC only','second_os_user':'not_run: newuidmap unavailable','queries':{}}
with tempfile.TemporaryDirectory(prefix='et-probe-') as tmp:
 cfg=pathlib.Path(tmp)/'core.toml'; cfg.write_text('instance_id = "'+instance+'"\ninstance_name = "p0-isolated"\nhostname = "p0-node"\nrpc_portal = "127.0.0.1:35888"\nlisteners = []\n[network_identity]\nnetwork_name = "local-p0-test"\nnetwork_secret = "'+marker+'"\n');cfg.chmod(0o600)
 args=[str(CORE),'-c',str(cfg),'--rpc-portal','127.0.0.1:35888','--no-tun','true','--no-listener','--disable-upnp','true','--stun-servers','--tcp-stun-servers','--stun-servers-v6','--disable-env-parsing']
 check=subprocess.run([*args,'--check-config'],capture_output=True,text=True,timeout=10)
 result['check_config_exit']=check.returncode
 log=open(pathlib.Path(tmp)/'core.log','w+');core=subprocess.Popen(args,stdout=log,stderr=log,start_new_session=True)
 try:
  def query(cmd):
   p=subprocess.run([str(CLI),'-p','127.0.0.1:35888','-i',instance,'-o','json',*cmd],capture_output=True,text=True,timeout=6)
   return p
  for _ in range(10):
   if core.poll() is not None:
    log.flush();log.seek(0);print(log.read().replace(marker,'[REDACTED_TEST_SECRET]'));raise RuntimeError('core exited')
   try:
    p=query(['node','info'])
    if p.returncode==0:break
   except subprocess.TimeoutExpired:pass
   time.sleep(.2)
  for label,cmd in [('node_info',['node','info']),('peer_list',['peer','list']),('node_config',['node','config']),('stats_show',['stats','show']),('logger_get',['logger','get']),('logger_set',['logger','set','error'])]:
   p=query(cmd);stdout=p.stdout.replace(marker,'[REDACTED_TEST_SECRET]');stderr=p.stderr.replace(marker,'[REDACTED_TEST_SECRET]')
   result['queries'][label]={'exit_code':p.returncode,'secret_present':marker in p.stdout or marker in p.stderr,'stdout':stdout,'stderr':stderr}
 finally:
  core.terminate()
  try:core.wait(timeout=5)
  except subprocess.TimeoutExpired:core.kill();core.wait()
 log.flush();log.seek(0);result['startup_log']=log.read().replace(marker,'[REDACTED_TEST_SECRET]');log.close()
result['core_cleaned_up']=True
(ROOT/'tests/probe/results.json').write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n')
print(json.dumps({k:v for k,v in result.items() if k!='queries'},ensure_ascii=False))
for k,v in result['queries'].items():print(k, 'exit',v['exit_code'],'secret_present',v['secret_present'])
assert result['check_config_exit']==0
assert all(v['exit_code']==0 for v in result['queries'].values()), 'CLI contract failed'
assert result['queries']['node_info']['secret_present'], 'RPC exposure behavior changed: review security assumptions'
assert result['queries']['node_config']['secret_present'], 'RPC exposure behavior changed: review security assumptions'
