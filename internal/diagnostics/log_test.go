package diagnostics

import (
	"strings"
	"testing"
)

func TestSplitSecretsAndOversizedLogs(t *testing.T) {
	var logs []string
	w := NewWriter("sensitive-token", func(s string) { logs = append(logs, s) })
	_, _ = w.Write([]byte("node sensitive-"))
	_, _ = w.Write([]byte("token joined\nnetwork_secret = \"sensitive-token\"\n"))
	_, _ = w.Write([]byte(strings.Repeat("x", 9000) + "sensitive-token\n"))
	if len(logs) != 3 {
		t.Fatal(logs)
	}
	for _, s := range logs {
		if strings.Contains(s, "sensitive") || len(s) > 600 {
			t.Fatal("secret or oversized log", s)
		}
	}
}

func TestStartupConfigurationDumpIsOmitted(t *testing.T) {
	var entries []string
	w := NewWriter("secret", func(s string) { entries = append(entries, s) })
	_, _ = w.Write([]byte("############### TOML ###############\nnetwork_name = 'private-network'\nnetwork_secret = 'secret'\n-----------------------------------\ncore running\n"))
	if len(entries) != 2 || entries[1] != "core running" {
		t.Fatal(entries)
	}
	for _, s := range entries {
		if strings.Contains(s, "private-network") {
			t.Fatal("configuration dump persisted")
		}
	}
}

func TestFeatureLogs(t *testing.T) {
	var logs []string
	w := NewWriter("network", func(s string) { logs = append(logs, s) }, "group-secret", "portal-secret")
	for _, line := range []string{"PrivateKey = unsafe", "client_config = unsafe", "group_secret=unsafe", "wireguard_private_key=unsafe", "keys group-secret portal-secret"} {
		_, _ = w.Write([]byte(line + "\n"))
	}
	if len(logs) != 5 || strings.Contains(strings.Join(logs, " "), "unsafe") || strings.Contains(strings.Join(logs, " "), "secret") {
		t.Fatal("key disclosure")
	}
}
