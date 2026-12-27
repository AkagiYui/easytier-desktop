package configstore

import (
	"easytier.desktop/internal/domain"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture() domain.Profile {
	return domain.Profile{Name: "家庭网络", NetworkName: "controlled-local", Hostname: "desktop", IPv4: "10.126.0.2", Peers: []string{}, Listeners: []string{}}
}
func TestSaveConflictAndSecretSeparation(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	s, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Save(fixture(), "private-sentinel", 0)
	if e != nil {
		t.Fatal(e)
	}
	p.Name = "changed"
	if _, e = s.Save(p, "", 0); !errors.Is(e, ErrConflict) {
		t.Fatalf("stale edit: %v", e)
	}
	p, e = s.Save(p, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(s.List())
	if strings.Contains(string(b), "private-sentinel") {
		t.Fatal("secret returned")
	}
	s2, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	got, secret, e := s2.Get(p.ID)
	if e != nil || got.Name != "changed" || secret != "private-sentinel" || got.Revision != 2 {
		t.Fatalf("reload %v %v", got, e)
	}
	meta, e := os.ReadFile(filepath.Join(dir, "generations", s.generation, "profiles.json"))
	if e != nil || strings.Contains(string(meta), "private-sentinel") {
		t.Fatal("secret in metadata")
	}
}
func TestGenerationCommitFailureKeepsPreviousPair(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	s, _ := New(dir)
	p, e := s.Save(fixture(), "old-secret", 0)
	if e != nil {
		t.Fatal(e)
	}
	pointer, _ := os.ReadFile(filepath.Join(dir, "current.json"))
	if e = os.Remove(filepath.Join(dir, "current.json")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(dir, "current.json"), 0700); e != nil {
		t.Fatal(e)
	}
	p.Name = "new"
	if _, e = s.Save(p, "new-secret", 1); e == nil {
		t.Fatal("expected pointer commit failure")
	}
	_ = os.Remove(filepath.Join(dir, "current.json"))
	if e = os.WriteFile(filepath.Join(dir, "current.json"), pointer, 0600); e != nil {
		t.Fatal(e)
	}
	s2, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	got, secret, _ := s2.Get(p.ID)
	if got.Revision != 1 || secret != "old-secret" {
		t.Fatal("uncommitted secret became authoritative")
	}
}
func TestMissingCommittedGenerationFailsClosed(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	s, _ := New(dir)
	_, e := s.Save(fixture(), "secret", 0)
	if e != nil {
		t.Fatal(e)
	}
	_ = os.Remove(filepath.Join(dir, "generations", s.generation, "secrets.json"))
	if _, e = New(dir); e == nil {
		t.Fatal("corrupt committed state accepted")
	}
}
func TestImportRejectsPrivilegedFields(t *testing.T) {
	base := "hostname='node'\ninstance_name='safe'\n[network_identity]\nnetwork_name='private'\nnetwork_secret='sentinel'\n"
	for _, bad := range []string{"rpc_portal='0.0.0.0:5'\n", "config_file='/tmp/evil'\n", "socks5_proxy='tcp://0.0.0.0:9'\n", "instance_id='chosen'\n"} {
		if _, _, e := Import(bad + base); e == nil {
			t.Fatalf("allowed %s", bad)
		}
	}
	p, secret, e := Import(base)
	if e != nil || secret != "sentinel" || p.Hostname != "node" {
		t.Fatal("safe import rejected", e)
	}
}
func TestEndpointsAndProfileLimit(t *testing.T) {
	for _, endpoint := range []string{"tcp://user:pass@host:12", "file:///tmp/x", "tcp://host:1?cmd=x", "tcp://host:99999", "tcp://host:12/path"} {
		p := fixture()
		p.Peers = []string{endpoint}
		if Validate(p, "secret") == nil {
			t.Fatal(endpoint)
		}
	}
	dir := t.TempDir()
	_ = os.Chmod(dir, 0700)
	s, _ := New(dir)
	for i := 0; i < 64; i++ {
		if _, e := s.Save(fixture(), "secret", 0); e != nil {
			t.Fatal(i, e)
		}
	}
	if _, e := s.Save(fixture(), "secret", 0); !errors.Is(e, ErrInvalid) {
		t.Fatal("unbounded profile count", e)
	}
}
func TestSymlinkAndLoosePermissionsRejected(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e := New(dir); e == nil {
		t.Fatal("loose state permissions accepted")
	}
	_ = os.Chmod(dir, 0700)
	link := filepath.Join(t.TempDir(), "link")
	if e := os.Symlink(dir, link); e != nil {
		t.Skip(e)
	}
	if _, e := New(link); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestExplicitLoopbackProfiles(t *testing.T) {
	for _, tc := range []struct {
		peers, listeners []string
		local            bool
	}{
		{nil, nil, false},
		{[]string{"tcp://127.0.0.1:3011"}, nil, true},
		{nil, []string{"udp://127.0.0.1:3012"}, true},
		{[]string{"tcp://example.org:3011"}, []string{"tcp://127.0.0.1:3012"}, false},
		{[]string{"tcp://127.0.0.1:3011"}, []string{"udp://0.0.0.0:3012"}, false},
	} {
		p := fixture()
		p.Peers, p.Listeners = tc.peers, tc.listeners
		b, err := Render(p, "test-only", "instance", "", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, flag := range []string{"bind_device = false", "disable_p2p = true", "disable_upnp = true", "stun_servers = []", "tcp_stun_servers = []", "stun_servers_v6 = []"} {
			if strings.Contains(string(b), flag) != tc.local {
				t.Errorf("%+v: incorrect %q", tc, flag)
			}
		}
	}
}
