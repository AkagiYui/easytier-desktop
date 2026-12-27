package desktop

import "testing"

// TestPackagedTransportsRejectUnsupportedSchemes prevents the UI promising unbuilt transports.
func TestPackagedTransportsRejectUnsupportedSchemes(t *testing.T) {
	for _, supported := range []string{"tcp://192.0.2.1:11010", "udp://192.0.2.1:11010", "tcp://[::1]:11010", "udp://localhost:11010", "derp://relay.example.org", "wg://192.0.2.1:11011", "quic://192.0.2.1:11010", "ws://192.0.2.1:11010", "wss://192.0.2.1:11010"} {
		if got := endpointError(supported, false); got != "" {
			t.Fatalf("supported endpoint rejected: %s", got)
		}
	}
	for _, unsupported := range []string{"derp://user@relay.example", "http://example.invalid:80", "file:///tmp/socket", "192.0.2.1:11010", "tcp+tls://example.invalid:11010"} {
		if endpointError(unsupported, false) == "" || endpointError(unsupported, true) == "" {
			t.Fatal("unsupported peer/listener scheme accepted")
		}
	}
}

// TestSaveRejectsUnsupportedTransportBeforeIPC verifies the form never submits an invalid scheme.
func TestSaveRejectsUnsupportedTransportBeforeIPC(t *testing.T) {
	a := &App{draft: Profile{Name: "配置", NetworkName: "network"}, secret: "test-only", peerText: "ftp://192.0.2.1:11010"}
	// A nil client would panic if the invalid configuration reached the asynchronous RPC path.
	a.save()
	if !a.submitted || a.validateDraft().peers == "" || a.busy {
		t.Fatal("unsupported scheme reached save operation")
	}
}
