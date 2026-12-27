"""Check that a DERP peer starts an outbound TLS connection to a local listener.
No external service, certificate override, or traffic forwarding is involved.
"""
from pathlib import Path
import argparse
import os
import socket
import subprocess
import tempfile
import uuid

def check(core):
    with tempfile.TemporaryDirectory() as tmp, socket.socket() as listener:
        listener.bind(('127.0.0.1',0))
        listener.listen()
        listener.settimeout(15)
        with socket.socket() as rpc:
            rpc.bind(('127.0.0.1',0))
            portal = '127.0.0.1:%d' % rpc.getsockname()[1]
        config = Path(tmp)/'test.toml'
        config.write_text(f'''instance_id="{uuid.uuid4()}"
instance_name="test-derp"
ipv4="10.174.8.1/24"
listeners=[]
[network_identity]
network_name="local-probe"
network_secret="Tmp-{os.urandom(16).hex()}"
[secure_mode]
enabled=true
[flags]
bind_device=false
[[peer]]
uri="derp://127.0.0.1:{listener.getsockname()[1]}"
''')
        args=[core,'--disable-env-parsing','--config-file',config,
              '--rpc-portal',portal,'--no-tun','true','--disable-upnp','true',
              '--disable-ipv6','true','--disable-p2p','true',
              '--stun-servers','--tcp-stun-servers','--stun-servers-v6']
        proc=subprocess.Popen(args,stdin=subprocess.PIPE,stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,env=dict(os.environ,EASYTIER_DESKTOP_RPC_AUTH='stdin-v1'))
        try:
            proc.stdin.write(os.urandom(32))
            proc.stdin.close()
            with listener.accept()[0] as incoming:
                incoming.settimeout(5)
                if incoming.recv(2,socket.MSG_WAITALL)!=bytes([22,3]):
                    raise RuntimeError('TLS handshake did not start')
                print('PASS: local DERP endpoint received TLS handshake initiation')
        finally:
            proc.kill()
            proc.wait(timeout=5)

if __name__=='__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('bin',type=Path)
    check(parser.parse_args().bin.resolve()/'easytier-core')
