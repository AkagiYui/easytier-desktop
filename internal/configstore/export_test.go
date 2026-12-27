package configstore

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportTOMLRoundTrip(t *testing.T) {
	loopback := `instance_name = "测试网络"
dhcp = true
routes = []
listeners = ["tcp://127.0.0.1:11010"]
[network_identity]
network_name = "local"
network_secret = "example"
[flags]
disable_tcp_hole_punching = false
lazy_p2p = true
`
	for name, input := range map[string]string{
		"features": allFeatures, "routing": advancedConfig, "gateway": gatewayConfig,
		"disabled portal": strings.Replace(allFeatures, "enabled=true\nwireguard", "enabled=false\nwireguard", 1),
		"transports":      modernProfile, "local": loopback,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			s, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			p, secret, err := Import(input)
			if err != nil {
				t.Fatal(err)
			}
			keys, err := ImportKeys(input)
			if err != nil {
				t.Fatal(err)
			}
			p, err = s.SaveWithKeys(p, secret, 0, keys)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ExportTOML(p.ID, p.Revision+1); !errors.Is(err, ErrConflict) {
				t.Fatal("expected conflict")
			}
			out, err := s.ExportTOML(p.ID, p.Revision)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"instance_id", "rpc_portal", "stun_servers", "disable_upnp", p.ID} {
				if bytes.Contains(out, []byte(field)) {
					t.Fatalf("unexpected runtime field %s", field)
				}
			}
			next, sec, err := Import(string(out))
			if err != nil || sec != secret || next.ID != "" || next.Autoconnect {
				t.Fatalf("invalid backup: %v", err)
			}
			imported, err := ImportKeys(string(out))
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.Keys(p)
			if err != nil || imported.Portal != before.Portal || imported.Groups["staff"] != before.Groups["staff"] {
				t.Fatal("feature key changed")
			}
			again, err := imported.encode(next, sec, "", false)
			if err != nil || !bytes.Equal(again, out) {
				t.Fatalf("round trip changed TOML: %v", err)
			}
			if name == "local" && (!next.Flags.EnableTCP || !next.Flags.LazyP2P || next.Flags.DisableP2P || !next.ManualRoutes) {
				t.Fatal("runtime overrides leaked")
			}
			if name == "disabled portal" && (next.Features.Portal.Enabled || len(next.Features.Portal.Clients) != 1) {
				t.Fatal("inactive portal changed")
			}
			if bin := os.Getenv("EASYTIER_TEST_AUTH_BIN"); bin != "" {
				file := filepath.Join(dir, "export.toml")
				if err := os.WriteFile(file, out, 0600); err != nil {
					t.Fatal(err)
				}
				if err := exec.Command(filepath.Join(bin, "easytier-core"), "--disable-env-parsing", "--config-file", file, "--check-config").Run(); err != nil {
					t.Fatalf("Core rejected export: %v", err)
				}
			}
		})
	}
}
