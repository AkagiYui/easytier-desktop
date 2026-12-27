package coreadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeFixtureDropsConfigAndChecksShape(t *testing.T) {
	b, e := os.ReadFile(filepath.Join("..", "..", "tests", "probe", "results.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Queries map[string]struct {
			Stdout string `json:"stdout"`
		} `json:"queries"`
	}
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	n, e := ParseNode([]byte(fixture.Queries["node_info"].Stdout))
	if e != nil || n.Hostname != "p0-node" || n.InstanceID != "11111111-2222-4333-8444-555555555555" {
		t.Fatal(n, e)
	}
	out, _ := json.Marshal(n)
	if strings.Contains(string(out), "secret") || strings.Contains(string(out), "config") {
		t.Fatal("secret field escaped")
	}
	for _, bad := range []string{"[]", "null", "{}", "{\"peer_id\":1} {}"} {
		if _, e := ParseNode([]byte(bad)); e == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
func TestPeerFixtureHumanUnits(t *testing.T) {
	b, e := os.ReadFile(filepath.Join("..", "..", "tests", "probe", "two-node-results.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Peers []json.RawMessage `json:"peers"`
	}
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	peers, traffic, e := ParsePeers(fixture.Peers[0])
	if e != nil || len(peers) != 1 || traffic.RXBytes != 988 || traffic.TXBytes != 1080 || peers[0].LatencyMS != 0.2 {
		t.Fatalf("%+v %+v %v", peers, traffic, e)
	}
	if p := peers[0]; p.Route != "p2p" || p.Protocol != "tcp" || !p.LatencyKnown || p.Loss != "0.0%" || p.Version != "2.7.0-8b7f1f01" || p.NAT != "Unknown" {
		t.Fatalf("lost public fields: %+v", p)
	}
	if _, _, e := ParsePeers([]byte("{}")); e == nil {
		t.Fatal("unexpected schema accepted")
	}
}
func TestOutputCap(t *testing.T) {
	c := capped{limit: 8}
	n, e := c.Write([]byte("123456789012345"))
	if n != 15 || e != nil || !c.exceeded || c.Len() != 8 {
		t.Fatal("output unbounded")
	}
}
func TestExactTrafficFixture(t *testing.T) {
	b, e := os.ReadFile(filepath.Join("..", "..", "tests", "probe", "results.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Queries map[string]struct {
			Stdout string `json:"stdout"`
		} `json:"queries"`
	}
	if e = json.Unmarshal(b, &fixture); e != nil {
		t.Fatal(e)
	}
	v, e := ParseTraffic([]byte(fixture.Queries["stats_show"].Stdout))
	if e != nil || v.RXBytes != 0 || v.TXBytes != 0 {
		t.Fatal(v, e)
	}
	v, e = ParseTraffic([]byte(`[{"name":"traffic_bytes_rx","value":"12345"},{"name":"traffic_bytes_tx","value":6789}]`))
	if e != nil || v.RXBytes != 12345 || v.TXBytes != 6789 {
		t.Fatal(v, e)
	}
	if _, e := ParseTraffic([]byte(`[{"name":"traffic_bytes_rx","value":"oops"}]`)); e == nil {
		t.Fatal("invalid counter accepted")
	}
}

func TestAuthenticationTokenCleanup(t *testing.T) {
	token := []byte("01234567890123456789012345678901")
	a := &Adapter{authProtocol: "stdin-v1", tokens: map[string][]byte{"127.0.0.1:1": token}}
	if !a.SecureRPC() {
		t.Fatal("authenticated manifest not recognized")
	}
	a.releaseToken("127.0.0.1:1", token)
	if len(a.tokens) != 0 {
		t.Fatal("credential retained")
	}
	for _, b := range token {
		if b != 0 {
			t.Fatal("credential not cleared")
		}
	}
}
