"""Two patched peers on loopback only. No TUN, external peers, STUN or UPnP."""
import argparse
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import uuid

def reserve():
    with socket.socket() as s:
        s.bind(('127.0.0.1',0))
        return '127.0.0.1:%d' % s.getsockname()[1]

def check_gateway(target, proxy, forward, protocol):
    local = '127.0.0.1'
    with socket.create_connection((local, proxy), timeout=5) as client:
        client.sendall(b'\x05\x01\x00')
        assert client.recv(2, socket.MSG_WAITALL) == b'\x05\x00'
    data = os.urandom(64)
    if protocol == 'tcp':
        with socket.create_connection((local, forward), timeout=5) as client:
            client.sendall(data)
            with target.accept()[0] as server:
                server.settimeout(5)
                assert server.recv(len(data), socket.MSG_WAITALL) == data
                server.sendall(data[::-1])
            assert client.recv(len(data), socket.MSG_WAITALL) == data[::-1]
    else:
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as client:
            client.settimeout(5)
            client.sendto(data, (local, forward))
            packet, addr = target.recvfrom(1024)
            assert packet == data
            target.sendto(data[::-1], addr)
            assert client.recv(1024) == data[::-1]
    print(protocol, 'PASS: SOCKS5 greeting and bidirectional port forward (no TUN)')

def check(folder, protocol, subnet=False, gateway=False, modern=False):
    suffix = '.exe' if os.name == 'nt' else ''
    core = folder / ('easytier-core'+suffix)
    cli = folder / ('easytier-cli'+suffix)
    env = dict(os.environ, EASYTIER_DESKTOP_RPC_AUTH='stdin-v1')
    secret = os.urandom(18).hex()
    endpoint = protocol+'://'+reserve()
    processes = []
    nodes = []
    def query(i, cmd, token=None):
        rpc, inst, auth = nodes[i]
        return subprocess.run([cli, '-p', rpc, '-i', inst, '-o','json', *cmd],
                              input=auth if token is None else token, env=env,
                              capture_output=True,timeout=8)
    with tempfile.TemporaryDirectory() as tmp:
        target = None
        try:
            if gateway:
                kind = socket.SOCK_STREAM if protocol == 'tcp' else socket.SOCK_DGRAM
                target = socket.socket(socket.AF_INET, kind)
                target.bind(('127.0.0.1',0))
                target.settimeout(5)
                if protocol == 'tcp':
                    target.listen()
                proxy = int(reserve().split(':')[1])
                with socket.socket(socket.AF_INET,kind) as sock:
                    sock.bind(('127.0.0.1',0))
                    forward = sock.getsockname()[1]
            for i in range(2):
                rpc, inst, auth = reserve(),str(uuid.uuid4()),os.urandom(32)
                nodes.append((rpc, inst, auth))
                config = Path(tmp)/f'node{i}.toml'
                listen = [] if i else [endpoint]
                # Both processes are isolated no-TUN peers. Announce only a test
                # prefix and inspect the other peer's routing table without sending
                # traffic to any machine on the announced subnet.
                extra = ''
                if subnet:
                    extra = ('routes = ["192.168.237.0/24"]\n' if i else
                             'routes = []\n[[proxy_network]]\ncidr = "192.168.237.0/24"\n')
                if gateway and i == 0:
                    extra = (f'socks5_proxy="socks5://127.0.0.1:{proxy}"\n' + extra +
                             f'[[port_forward]]\nproto="{protocol}"\nbind_addr="127.0.0.1:{forward}"\n'
                             f'dst_addr="10.174.8.2:{target.getsockname()[1]}"\n')
                flags = ''
                if modern:
                    extra += '[secure_mode]\nenabled=true\n'
                    flags = 'data_compress_algo="Lzo"\nenable_udp_fec=true\n'
                config.write_text(f'instance_id="{inst}"\ninstance_name="probe{i}"\nhostname="probe{i}"\n'
                    f'ipv4="10.174.8.{i+1}"\ndhcp=false\nlisteners={json.dumps(listen)}\n'
                    f'{extra}[flags]\n{flags}mtu=1360\nlatency_first=true\naccept_dns=false\nbind_device=false\n[network_identity]\nnetwork_name="local-only-test"\n'
                    f'network_secret="{secret}"\n'+(f'[[peer]]\nuri="{endpoint}"\n' if i else ''))
                args = [core,'--disable-env-parsing','--config-file',config]
                subprocess.run(args+['--check-config'],capture_output=True,check=True,timeout=8)
                args += ['--rpc-portal',rpc,'--no-tun','true','--disable-upnp','true',
                         '--disable-ipv6','true','--disable-p2p','true',
                         '--stun-servers','--tcp-stun-servers','--stun-servers-v6']
                proc = subprocess.Popen(args, stdin=subprocess.PIPE, env=env,
                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                processes.append(proc)
                proc.stdin.write(auth)
                proc.stdin.close()
                for _ in range(60):
                    if proc.poll() is not None:
                        raise RuntimeError(f'node {i} stopped: {proc.returncode}')
                    q = query(i, ['node','info'])
                    if q.returncode == 0:
                        node = json.loads(q.stdout)
                        assert node.get('node_info',node)['inst_id']==inst
                        break
                    time.sleep(.2)
                else:
                    raise TimeoutError('node info')
                assert query(i,['node','info'],os.urandom(32)).returncode != 0
            for i in range(2):
                for _ in range(60):
                    q=query(i,['peer','list'])
                    if not q.returncode and any(row.get('hostname')==f'probe{1-i}' for row in json.loads(q.stdout)):
                        break
                    time.sleep(.2)
                else:
                    raise TimeoutError(f'{protocol} peer discovery on node {i}')
                q=query(i,['stats','show'])
                assert not q.returncode
                assert {'traffic_bytes_rx','traffic_bytes_tx'} <= {row['name'] for row in json.loads(q.stdout)}
            if subnet:
                for _ in range(50):
                    q = query(1, ['route', 'list'])
                    if not q.returncode and '192.168.237.0/24' in json.dumps(json.loads(q.stdout)):
                        break
                    time.sleep(.2)
                else:
                    raise TimeoutError('no subnet announcement from probe0')
                print(protocol, 'PASS: peer advertised the configured subnet (no TUN)')
            if gateway:
                check_gateway(target,proxy,forward,protocol)
            print(protocol, 'PASS: config, RPC, two-way peer visibility and traffic counters (no TUN)')
        finally:
            if target is not None:
                target.close()
            for proc in processes:
                proc.kill()
                proc.wait(timeout=5)

if __name__ == '__main__':
    parser=argparse.ArgumentParser()
    parser.add_argument('bin',type=Path)
    parser.add_argument('--subnet', action='store_true', help='check portable subnet announcements')
    parser.add_argument('--gateway', action='store_true', help='check local SOCKS5 and port forwards')
    parser.add_argument('--modern',action='store_true',help='2.7.2 secure mode, LZO, UDP FEC and extra transports')
    args = parser.parse_args()
    folder=args.bin.resolve()
    for protocol in (('tcp','udp','ws','wss','quic','wg') if args.modern else ('tcp','udp')):
        check(folder,protocol,args.subnet,args.gateway and protocol in ('tcp','udp'),args.modern)
