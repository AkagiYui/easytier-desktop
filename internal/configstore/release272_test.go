package configstore

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"easytier.desktop/internal/domain"
)

const modernProfile = `ipv4="10.144.0.2/24"
dhcpv6=true
listeners=["wg://0.0.0.0:11011","ws://0.0.0.0:11012","wss://0.0.0.0:11013","quic://0.0.0.0:11014"]
[[peer]]
uri="derp://relay.example.com"
[network_identity]
network_name="sample-team"
network_secret="a-sample-Secret-01"
[[port_forward]]
bind_addr="127.0.0.1:15500"
dst_addr="10.144.0.3:8080"
proto="tcp"
comment="办公室 NAS"
[flags]
enable_udp_fec=true
enable_udp_fec_quic=true
enable_udp_fec_kcp=true
data_compress_algo="Lzo"
enable_quic_proxy=true
disable_kcp_input=true
`

func TestRelease272(t *testing.T) {
	p, k, err := Import(modernProfile)
	if err != nil || !p.DHCPv6 || !p.SecureMode || !p.Flags.QUICProxy || p.Flags.Compression != "Lzo" || !p.Flags.UDPFEC || p.Forwards[0].Comment != "办公室 NAS" {
		t.Fatalf("profile import %v", err)
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Save(p, k, 0)
	if err != nil {
		t.Fatal(err)
	}
	s, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, key, err := s.Get(out.ID)
	if err != nil || key != k || out.Flags != p.Flags || out.Forwards[0] != p.Forwards[0] || !out.SecureMode {
		t.Fatal("reopen")
	}
	b, err := Render(out, key, "00000000-0000-4000-8000-000000000001", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"[secure_mode]", "enabled = true", "dhcpv6 = true", "comment = '办公室 NAS'", "data_compress_algo = 'Lzo'", "enable_udp_fec_quic = true", "enable_udp_fec_kcp = true", "enable_quic_proxy = true"} {
		if !strings.Contains(string(b), field) {
			t.Errorf("missing %s", field)
		}
	}
	if bin := os.Getenv("EASYTIER_TEST_AUTH_BIN"); bin != "" {
		path := filepath.Join(dir, "r12.toml")
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		if data, err := exec.Command(filepath.Join(bin, "easytier-core"), "--disable-env-parsing", "--config-file", path, "--check-config").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, data)
		}
	}
	if _, _, err := Import(modernProfile + "\n[secure_mode]\nenabled=false"); !errors.Is(err, ErrDERP) {
		t.Fatalf("insecure DERP %v", err)
	}
	if _, _, err := Import(modernProfile + "\nenable_kcp_proxy=true"); err == nil {
		t.Fatal("conflicting proxies accepted")
	}
	for _, name := range []string{"mesh", "  Test ", "VPN", "xy", strings.Repeat("a", 65)} {
		if domain.ValidDERPName(name) {
			t.Error(name)
		}
	}
	for _, secret := range []string{"short1", "alllowercaseonly", "1234567890123456"} {
		if Validate(p, secret) == nil {
			t.Error("weak DERP password accepted")
		}
	}
	if !domain.ValidDERPSecret("éééééééÉ") {
		t.Error("UTF-8 byte calculation")
	}
}
