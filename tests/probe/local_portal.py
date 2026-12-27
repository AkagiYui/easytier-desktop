"""Check v2.7.2 portal output via authenticated local RPC, no virtual adapter."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid

from local_pair import reserve

def check(folder):
    suffix = '.exe' if os.name == 'nt' else ''
    env = dict(os.environ, EASYTIER_DESKTOP_RPC_AUTH='stdin-v1')
    auth = os.urandom(32)
    key = base64.b64encode(os.urandom(32)).decode()
    rpc, inst = reserve(), str(uuid.uuid4())
    endpoint = reserve()
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / 'test.toml'
        path.write_text(f'''instance_id="{inst}"
instance_name="portal-test"
ipv4="10.174.8.1/24"
dhcp=false
listeners=[]
[network_identity]
network_name="portal-probe"
network_secret="{os.urandom(18).hex()}"
[flags]
accept_dns=false
multi_thread=true
multi_thread_count=3
bind_device=false
[dns]
domain="example.test"
[[acl.acl_v1.chains]]
name="test"
chain_type=1
enabled=true
default_action=1
[[acl.acl_v1.chains.rules]]
enabled=true
name="drop-test-port"
action=2
protocol=1
ports=["43210"]
[vpn_portal_config]
enabled=true
wireguard_listen="{endpoint}"
wireguard_private_key="{key}"
[[vpn_portal_config.clients]]
name="phone"
virtual_ip="10.174.8.3/24"
''')
        args = [folder / ('easytier-core'+suffix),'--disable-env-parsing','--config-file',path,
                '--rpc-portal',rpc,'--no-tun','true','--disable-upnp','true','--no-listener',
                '--disable-ipv6','true','--disable-p2p','true','--stun-servers','--tcp-stun-servers','--stun-servers-v6']
        proc = subprocess.Popen(args, stdin=subprocess.PIPE, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            proc.stdin.write(auth)
            proc.stdin.flush()
            for _ in range(20):
                time.sleep(0.25)
                res = subprocess.run([folder/('easytier-cli'+suffix), '-p',rpc,'-i',inst,'-o','json','vpn-portal'],
                                     input=auth, env=env, capture_output=True, timeout=6)
                if res.returncode == 0:
                    data = json.loads(res.stdout)
                    print('portal fields',list(data.keys()))
                    assert key.encode() not in res.stdout
                    client = data['clients'][0]
                    print(list(client.keys()))
                    if 'clientConfig' not in client and 'client_config' not in client: continue
                    cfg=client.get('clientConfig') or client.get('client_config')
                    assert client['name']=='phone' and 'PrivateKey = ' in cfg and endpoint in cfg
                    print('PASS authenticated client config, server key excluded')
                    return
            raise RuntimeError('portal unavailable')
        finally:
            proc.terminate()
            proc.wait(timeout=8)

if __name__ == '__main__':
    check(Path(sys.argv[1]))
