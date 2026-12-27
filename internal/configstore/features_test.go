package configstore

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const allFeatures = `ipv4="10.144.0.1/24"
exit_nodes=["10.144.0.2","10.144.0.4"]
[network_identity]
network_name="mesh-lab"
network_secret="test-key"
[flags]
multi_thread=false
multi_thread_count=4
enable_exit_node=true
accept_dns=true
[dns]
domain="team.test"
[[dns.zone]]
origin="office.test"
ttl=60
records=[{name="nas",type="A",value="10.144.0.4",ttl=0}]
[acl.acl_v1.group]
members=["staff"]
[[acl.acl_v1.group.declares]]
group_name="staff"
group_secret="hidden-group-key"
[[acl.acl_v1.chains]]
name="inbound"
chain_type=1
enabled=true
default_action=2
[[acl.acl_v1.chains.rules]]
name="ssh"
enabled=true
protocol=1
action=1
priority=100
source_groups=["staff"]
ports=["22","8000-8002"]
stateful=true
[vpn_portal_config]
enabled=true
wireguard_listen="127.0.0.1:51821"
[[vpn_portal_config.clients]]
name="phone"
virtual_ip="10.144.0.3/24"
groups=["staff"]
`

func TestFeaturesFull(t *testing.T) {
	p, s, e := Import(allFeatures)
	if e != nil {
		t.Fatal(e)
	}
	f := p.Features
	if !p.Flags.SingleThread || p.Flags.ThreadCount != 4 || !f.AcceptDNS || !f.ExitNode || len(f.ExitNodes) != 2 || len(f.Chains) != 1 || len(f.DNS.Zones) != 1 || !f.Portal.Enabled {
		t.Fatal("import lost fields")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	st, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	k, e := ImportKeys(allFeatures)
	if e != nil {
		t.Fatal(e)
	}
	p, e = st.SaveWithKeys(p, s, 0, k)
	if e != nil {
		t.Fatal(e)
	}
	keys, e := st.Keys(p)
	if e != nil || keys.Portal == "" || keys.Groups["staff"] != "hidden-group-key" {
		t.Fatal("protected keys missing")
	}
	p.Features.Chains[0].Rules[0].Ports[0] = "80"
	if st.List()[0].Features.Chains[0].Rules[0].Ports[0] != "22" {
		t.Fatal("shared ACL memory")
	}
	data, _ := json.Marshal(st.List())
	if strings.Contains(string(data), keys.Portal) || strings.Contains(string(data), "hidden-group-key") {
		t.Fatal("key returned to UI")
	}
	st, e = New(dir)
	if e != nil {
		t.Fatal(e)
	}
	p, e = st.Save(p, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	next, e := st.Keys(p)
	if e != nil || next.Portal != keys.Portal || next.Groups["staff"] != keys.Groups["staff"] {
		t.Fatal("lost keys")
	}
	b, e := next.Render(p, s, "00000000-0000-4000-8000-000000000001", "", false)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"multi_thread = false", "multi_thread_count = 4", "accept_dns = true", "enable_exit_node = true", "exit_nodes =", "[[dns.zone.records]]", "ttl = 0", "[[acl.acl_v1.chains.rules]]", "[[vpn_portal_config.clients]]", keys.Portal, "hidden-group-key"} {
		if !strings.Contains(string(b), field) {
			t.Error("missing rendered feature")
		}
	}
	if bin := os.Getenv("EASYTIER_TEST_AUTH_BIN"); bin != "" {
		path := filepath.Join(dir, "r13.toml")
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(filepath.Join(bin, "easytier-core"), "--disable-env-parsing", "--config-file", path, "--check-config").CombinedOutput(); err != nil {
			t.Fatalf("core rejected config %v %s", err, strings.NewReplacer(keys.Portal, "***", "hidden-group-key", "***").Replace(string(out)))
		}
	}
	if e := st.Delete(p.ID, p.Revision); e != nil || len(st.secrets) != 0 {
		t.Fatal("orphaned keys")
	}
}
func TestFeaturesDefaultsAndInvalid(t *testing.T) {
	p, s, e := Import(modernProfile)
	if e != nil || p.Flags.SingleThread || p.Flags.ThreadCount != 0 {
		t.Fatal("old profile threading")
	}
	b, e := Render(p, s, "test", "", false)
	if e != nil || !strings.Contains(string(b), "multi_thread = true") || !strings.Contains(string(b), "accept_dns = false") {
		t.Fatal("defaults")
	}
	for _, v := range [][2]string{{"10.144.0.3/24", "10.144.0.255/24"}, {"10.144.0.3/24", "10.144.0.1/24"}, {"10.144.0.2", "10.144.0.1"}, {"team.test", "x..y"}, {"8000-8002", "80-1"}, {"protocol=1", "protocol=8"}, {"type=\"A\"", "type=\"AAAA\""}, {"action=1", "action=99"}, {"multi_thread_count=4", "multi_thread_count=1"}, {"enabled=true\nwireguard_listen", "wireguard_private_key=\"short\"\nwireguard_listen"}, {"groups=[\"staff\"]", "groups=[\"unknown\"]"}} {
		if _, _, err := Import(strings.Replace(allFeatures, v[0], v[1], 1)); err == nil {
			t.Errorf("accepted invalid %s", v[1])
		}
	}
}
