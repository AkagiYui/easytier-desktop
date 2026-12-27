package desktop

import (
	"github.com/egoist/mygo/ui"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const mapFixture = `{"Regions":{"1":{"RegionID":1,"Nodes":[{"RegionID":1,"HostName":"relay.example.com","DERPPort":0},{"RegionID":1,"HostName":"new.example.com","DERPPort":8443},{"RegionID":1,"HostName":"other.example.com","STUNOnly":true}]}}}`

func TestMapImport(t *testing.T) {
	a := peerExample()
	a.edit(Profile{DHCP: true, Name: "test", NetworkName: "example-team", Peers: []string{"derp://RELAY.example.com/"}})
	a.secret = "example-secret-23"
	a.derp.source = mapFixture
	tt := ui.NewTester(a.view, 900, 600)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	for _, label := range []string{"DERP", "导入并去重", "基本配置"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if a.validateDraft().first() != "" || !a.draft.SecureMode || a.peerText != "derp://RELAY.example.com/\nderp://new.example.com:8443" || a.derp.source != "" || !a.dirty() {
		t.Fatal(a.peerText, a.derp, a.validateDraft())
	}
	a.draft.SecureMode = false
	a.save()
	if a.editorPage != derpPage || a.busy {
		t.Fatal("DERP error page")
	}
	a.secret = "weaksecret"
	if a.validateDraft().secret == "" {
		t.Fatal("missing password warning")
	}
	for _, src := range []string{"{}", strings.Replace(mapFixture, "relay.example.com", "-bad", 1), strings.Replace(mapFixture, "STUNOnly", "InsecureForTests", 1), strings.Replace(mapFixture, "8443", "99999", 1)} {
		if _, err := derpMapPeers([]byte(src)); err == nil {
			t.Fatal("invalid DERP map accepted")
		}
	}
}

func TestMapURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/map" {
			io.WriteString(w, mapFixture)
			return
		}
		io.WriteString(w, strings.Repeat("x", maxMapSize+1))
	}))
	defer server.Close()
	got, err := fetchMap(t.Context(), server.URL+"/map")
	if err != nil || len(got) != 2 || got[1] != "derp://new.example.com:8443" {
		t.Fatal(got, err)
	}
	for _, src := range []string{"file:///tmp/a", "https://user:pass@example.org/map", server.URL + "/large"} {
		if _, err := fetchMap(t.Context(), src); err == nil {
			t.Error("accepted invalid map")
		}
	}
}
