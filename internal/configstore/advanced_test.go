package configstore

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"easytier.desktop/internal/domain"
)

const advancedConfig = `ipv4 = "10.144.20.5/25"
mapped_listeners = ["udp://vpn.example.com:11010"]
routes = ["192.168.22.0/24"]
[[proxy_network]]
cidr = "192.168.21.0/24"
[network_identity]
network_name = "example"
network_secret = "dummy"
[flags]
mtu = 1350
default_protocol = "udp"
bind_device = false
enable_ipv6 = false
latency_first = true
private_mode = true
lazy_p2p = true
need_p2p = true
disable_udp_hole_punching = true
disable_sym_hole_punching = true
disable_relay_data = true
`

func TestAdvancedProfile(t *testing.T) {
	p, k, err := Import(advancedConfig)
	if err != nil || !p.ManualRoutes || !p.Flags.PreferUDP || !p.Flags.NoBindDevice || !p.Flags.DisableIPv6 || p.Flags.MTU != 1350 || !p.Flags.LatencyFirst || len(p.ProxyNetworks) != 1 {
		t.Fatalf("import %+v %v", p, err)
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Save(p, k, 0)
	if err != nil {
		t.Fatal(err)
	}
	saved.ProxyNetworks[0] = "bad"
	saved.MappedListeners[0] = "bad"
	saved.Routes[0] = "bad"
	if err = Validate(s.List()[0], k); err != nil {
		t.Fatal("mutable slices")
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, key, err := s.Get(saved.ID)
	if err != nil || out.Flags != p.Flags || key != k {
		t.Fatal("reopen")
	}
	b, err := Render(out, key, "00000000-0000-4000-8000-000000000001", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"routes = ['192.168.22.0/24']", "[[proxy_network]]", "cidr = '192.168.21.0/24'", "mapped_listeners = ['udp://vpn.example.com:11010']", "default_protocol = 'udp'", "enable_ipv6 = false", "bind_device = false", "mtu = 1350", "latency_first = true", "private_mode = true", "lazy_p2p = true", "need_p2p = true", "disable_udp_hole_punching = true", "disable_sym_hole_punching = true", "disable_relay_data = true"} {
		if !strings.Contains(string(b), field) {
			t.Errorf("missing %s in %s", field, b)
		}
	}
	if bin := os.Getenv("EASYTIER_TEST_AUTH_BIN"); bin != "" {
		path := filepath.Join(dir, "advanced.toml")
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		core := filepath.Join(bin, "easytier-core")
		if data, err := exec.Command(core, "--disable-env-parsing", "--config-file", path, "--check-config").CombinedOutput(); err != nil {
			t.Fatalf("core check %v %s", err, data)
		}
	}
}
func TestRouteDefaultsAndLegacy(t *testing.T) {
	p := fixture()
	data, _ := json.Marshal(p)
	if strings.Contains(string(data), "flags") || strings.Contains(string(data), "routes") {
		t.Fatal(string(data))
	}
	b, _ := Render(p, "dummy", "test", "", false)
	if strings.Contains(string(b), "routes") || strings.Contains(string(b), "mtu") || strings.Contains(string(b), "proxy_network") {
		t.Fatal(string(b))
	}
	p, _, err := Import("routes=[]\n[network_identity]\nnetwork_name='test'\nnetwork_secret='dummy'")
	if err != nil || !p.ManualRoutes {
		t.Fatal("empty routes lost")
	}
	b, _ = Render(p, "dummy", "test", "", false)
	if !strings.Contains(string(b), "routes = []") {
		t.Fatal(string(b))
	}
}
func TestAdvancedValidation(t *testing.T) {
	for _, s := range []string{"no_tun=true", "enable_encryption=false", "multi_thread_count=1", "multi_thread_count=65", "mtu=1501", "disable_p2p=true", "p2p_only=true", "socket_mark=1", "prefer_udp=true"} {
		cfg := strings.Replace(advancedConfig, "mtu = 1350", s, 1)
		if _, _, err := Import(cfg); err == nil {
			t.Errorf("accepted %v", s)
		}
	}
	for _, s := range []string{"0.0.0.0/0", "192.168.10.1/24", "192.168.0.0/13", "10.0.0.0/7", "172.16.0.0/11", "8.8.8.8/32", "fd00::/64", "127.0.0.0/8"} {
		if domain.PrivateSubnet(s) {
			t.Error(s)
		}
	}
	if domain.ValidSubnets([]string{"10.0.0.0/8", "10.1.1.0/24"}) {
		t.Fatal("overlap")
	}
	if !domain.ValidVirtualIPv4("10.144.20.5/24") || domain.ValidVirtualIPv4("10.1.1.1/32") || domain.ValidVirtualIPv4("10.1.1.1/0") {
		t.Fatal("prefix handling")
	}
}

const gatewayConfig = `dhcp = true
socks5_proxy = "socks5://127.0.0.1:1080"
[[port_forward]]
proto = "tcp"
bind_addr = "127.0.0.1:8080"
dst_addr = "10.144.0.2:80"
[[port_forward]]
proto = "udp"
bind_addr = "127.0.0.1:8080"
dst_addr = "10.144.0.3:53"
[network_identity]
network_name = "example"
network_secret = "dummy"
[flags]
relay_network_whitelist = "office-* team-01"
relay_all_peer_rpc = true
instance_recv_bps_limit = 10485760
foreign_relay_bps_limit = 524288
disable_tcp_hole_punching = false
use_smoltcp = true
`

func TestGatewayProfile(t *testing.T) {
	p, key, err := Import(gatewayConfig)
	if err != nil || p.SOCKS5Port != 1080 || len(p.Forwards) != 2 || !p.Flags.EnableTCP || !p.Flags.UseSmoltcp || !p.Policy.RelayAllRPC || p.Policy.Whitelist == nil || p.Policy.Receive == nil || p.Policy.Relay == nil {
		t.Fatalf("import: %+v %v", p, err)
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Save(p, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	*saved.Policy.Receive = -1
	*saved.Policy.Whitelist = "changed"
	saved.Forwards[0].Proto = "invalid"
	if got := s.List()[0]; !got.ValidGateway() || !got.Policy.Valid() || *got.Policy.Whitelist == "changed" {
		t.Fatal("aliased storage")
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := s.List()[0]
	b, err := Render(out, key, "00000000-0000-4000-8000-000000000001", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(gatewayConfig, "\"", "'"), "\n") {
		if !strings.Contains(string(b), line) {
			t.Fatalf("missing %s in %s", line, b)
		}
	}
	if bin := os.Getenv("EASYTIER_TEST_AUTH_BIN"); bin != "" {
		file := filepath.Join(dir, "gateway.toml")
		if err = os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
		if data, err := exec.Command(filepath.Join(bin, "easytier-core"), "--disable-env-parsing", "--config-file", file, "--check-config").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, data)
		}
	}
}
func TestGatewayValidation(t *testing.T) {
	for _, pair := range [][2]string{
		{"127.0.0.1:1080", "0.0.0.0:1080"}, {"127.0.0.1:1080", "127.0.0.1:8080"},
		{"127.0.0.1:8080", "127.0.0.1:80"}, {"127.0.0.1:8080", "0.0.0.0:8080"},
		{"udp", "tcp"}, {"udp", "http"}, {"10.144.0.2:80", "127.0.0.1:80"},
		{"10.144.0.2:80", "10.0.0.1:0"}, {"10485760", "-100"}, {"socks5://", "http://"},
		{"use_smoltcp = true", "use_smoltcp = true\nproxy_forward_by_system = true"},
		{"dhcp = true", "dhcp = true\nlisteners=['tcp://0.0.0.0:8080']"},
	} {
		if _, _, err := Import(strings.Replace(gatewayConfig, pair[0], pair[1], 1)); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	p, k, err := Import(strings.Replace(gatewayConfig, "office-* team-01", "", 1))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(p, k, "test", "", false)
	if err != nil || !strings.Contains(string(b), "relay_network_whitelist = ''") {
		t.Fatal("empty whitelist lost", string(b))
	}
}
