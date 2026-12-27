package desktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func peerExample() *App {
	p := Profile{ID: "test", Name: "开发组内网", NetworkName: "office-mesh", Peers: []string{"udp://192.0.2.14:11010", "tcp://192.0.2.14:11010"}, Listeners: []string{"udp://0.0.0.0:11010", "tcp://0.0.0.0:11010"}}
	a := &App{page: "overview", connected: true, portable: true, theme: appearanceTheme("light", false), profiles: []Profile{p}, lastContact: time.Date(2026, 12, 1, 10, 26, 44, 0, time.Local)}
	s := &NetworkState{}
	a.snapshot.Networks = map[string]*NetworkState{p.ID: s}
	s.ObservedState = "Running"

	s.SampledAt = a.lastContact.Format(time.RFC3339)
	s.Node.Hostname = "Studio-PC"
	s.Node.PeerID = "387429615"
	s.Node.IPv4 = "10.126.0.1/24"
	s.Traffic.RX = 234450000
	s.Traffic.TX = 187120000
	for i, name := range []string{"office-nas", "Design-Mac", "测试工作站", "edge-gateway", "notebook-07", "dev-ubuntu"} {
		peer := Peer{Hostname: name, ID: fmt.Sprint(217564723 + i), IPv4: fmt.Sprintf("10.126.0.%d", i+2), Route: "p2p", Protocol: "udp", Latency: float64(3+i) + .25, RX: uint64(17880000 * (i + 1)), TX: uint64(7652340 * (i + 1)), NAT: "PortRestricted", Loss: "0.0%", Version: "2.7.2"}
		if i == 2 {
			peer.Route = "relay(2)"
			peer.Protocol = ""
			peer.Latency = 45.62
			peer.NAT = "Symmetric"
		}
		if i == 1 {
			peer.Protocol = "tcp"
		}
		s.Peers = append(s.Peers, peer)
	}
	s.PeersTotal = len(s.Peers)
	return a
}

func TestPeerViews(t *testing.T) {
	for _, width := range []int{1180, 900} {
		a := peerExample()
		tt := ui.NewTester(a.view, width, 820)
		if tt.HasText("office-nas") || tt.HasText("查看全部") || !tt.HasText("10.126.0.1/24") {
			t.Fatal("overview should only summarize peers")
		}
		a.peerFilter = "stale"
		if err := tt.Click("在线对端"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.page != "nodes" || a.peerFilter != "" {
			t.Fatal("peer link failed")
		}
		for _, value := range []string{"office-nas", "10.126.0.2", "3.25 ms", "中继", "直连", "UDP", "TCP", "0.0%"} {
			if !tt.HasText(value) {
				t.Errorf("width %d missing %s: %v", width, value, tt.Texts())
			}
		}
		if err := tt.Click("10.126.0.2"); err != nil || tt.Clipboard() != "10.126.0.2" {
			t.Errorf("copy: %v %q", err, tt.Clipboard())
		}
		if !tt.HasText("dev-ubuntu") {
			t.Fatal("last peer missing")
		}
		a.peerFilter = "DESIGN"
		tt.Frame()
		if !tt.HasText("Design-Mac") || tt.HasText("office-nas") {
			t.Fatal("search failed")
		}
		a.connected = false
		tt.Frame()
		if tt.HasText("Design-Mac") {
			t.Fatal("stale peer")
		}
	}
}

func TestRenderPeerPreview(t *testing.T) {
	dir := os.Getenv("ET_PREVIEW_DIR")
	if dir == "" {
		t.Skip("optional headless preview")
	}
	for _, layout := range []struct {
		page, theme   string
		width, height int
	}{{"portal", "light", 1180, 820}, {"acl", "dark", 900, 600}, {"dns", "light", 900, 600}, {"overview", "light", 1180, 820}, {"nodes", "dark", 900, 600}, {"nodes", "light", 1180, 820}, {"empty", "light", 900, 600},
		{"derp", "light", 1180, 820}, {"derp", "dark", 900, 600}, {"gateway", "light", 1180, 820}, {"gateway", "dark", 900, 600}, {"traffic", "light", 1180, 820}, {"traffic", "dark", 900, 600}, {"advanced", "light", 1180, 820}, {"advanced", "dark", 900, 600}, {"routing", "light", 1180, 820}, {"routing", "dark", 900, 600}, {"editor", "light", 1180, 820}, {"editor", "dark", 1180, 820}, {"exit", "light", 900, 600}, {"invalid", "light", 900, 600}, {"networks", "light", 900, 600}, {"settings", "light", 900, 600}, {"start", "light", 900, 600}} {
		a := peerExample()
		a.tray = new(mygo.Tray) // render the controls shown after tray initialization
		a.windowsCaption = true
		a.page = layout.page
		a.theme = appearanceTheme(layout.theme, false)
		if layout.page == "portal" || layout.page == "acl" || layout.page == "dns" || layout.page == "derp" || layout.page == "gateway" || layout.page == "traffic" || layout.page == "advanced" || layout.page == "routing" || layout.page == "editor" || layout.page == "exit" || layout.page == "invalid" {
			a.profiles[0].HasSecret = true
			a.profiles[0].Hostname = "Studio-PC"
			a.profiles[0].DHCP = true
			a.edit(a.profiles[0])
			if layout.page == "derp" {
				a.editorPage = derpPage
				a.mergeMap([]string{"derp://relay.example.com:443"}, nil)
			}
			if layout.page == "gateway" {
				a.editorPage = gatewayPage
				a.services.socks = "1080"
				a.services.forwards = []forwardDraft{{"tcp", "8080", "10.144.0.2:80", "办公室 NAS"}, {"udp", "5353", "10.144.0.5:53", "内部 DNS"}}
			}
			if layout.page == "traffic" {
				a.editorPage = trafficPage
				a.services.receive = "10485760"
				a.services.limitNetworks = true
				a.services.patterns = "office-*\nteam-01"
			}
			if layout.page == "portal" || layout.page == "acl" || layout.page == "dns" {
				a.editorPage = featuresPage
				a.featureTab = map[string]int{"portal": portalTab, "acl": aclTab, "dns": dnsTab}[layout.page]
				a.features.portal = true
				a.features.listen = "0.0.0.0:51820"
				a.features.clients = []clientDraft{{name: "phone", ip: "10.144.0.3/24"}}
				a.features.dns = true
				a.features.chains = []chainDraft{{}}
				a.features.chains[0].chain.Direction = 1
				a.features.chains[0].chain.Enabled = true
				a.features.chains[0].chain.Default = 1
				a.features.chains[0].chain.Name = "inbound"
			}
			if layout.page == "advanced" {
				a.editorPage = strategyPage
				a.draft.Flags.PreferUDP = true
				a.draft.Flags.QUICProxy = true
				a.draft.Flags.UDPFEC = true
				a.draft.Flags.Compression = "Lzo"
				a.draft.Flags.LatencyFirst = true
				a.draft.Flags.LazyP2P = true
				a.advanced.mtu = "1380"
			}
			if layout.page == "routing" {
				a.editorPage = routingPage
				a.draft.ManualRoutes = true
				a.advanced.routes = "192.168.20.0/24"
				a.advanced.mapped = "udp://vpn.example.com:11010"
			}
			if layout.page == "exit" {
				a.confirmExit = true
				a.draft.Name = "开发组"
			}
			if layout.page == "invalid" {
				a.peerText += "\nftp://invalid:111"
				a.draft.DHCP = false
				a.draft.IPv4 = "10.144.50.280"
				a.save()
			}
		}
		if layout.page == "start" {
			a.snapshot = Snapshot{}
			a.profiles = nil
			a.page = "overview"
		}
		if layout.page == "empty" {
			a.page = "overview"
			a.snapshot.Networks["test"].Peers = nil
			a.snapshot.Networks["test"].PeersTotal = 0
		}
		tt := ui.NewTester(a.view, layout.width, layout.height)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		f, e := os.Create(filepath.Join(dir, layout.page+"-"+layout.theme+".png"))
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, tt.Image()); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
}

func TestConfiguredPeersAreNotOnline(t *testing.T) {
	a := peerExample()
	a.snapshot.Networks["test"].Peers = nil
	a.snapshot.Networks["test"].PeersTotal = 0
	tt := ui.NewTester(a.view, 900, 600)
	if (networkView{App: a, data: a.state("test")}).peerCount() != "0" || !tt.HasText("等待对端") || tt.HasText(a.profiles[0].Peers[0]) || tt.HasText("配置中的地址") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("在线对端"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.page != "nodes" || !tt.HasText("尚未发现其他设备") {
		t.Fatal("missing empty peer list")
	}
	a.snapshot.Networks["test"].SampledAt = ""
	tt.Frame()
	if (networkView{App: a, data: a.state("test")}).peerCount() != "—" || !tt.HasText("暂时无法读取节点，正在重新采样。") {
		t.Fatal(tt.Texts())
	}
}

func TestPeerMetadataPrivacyAndRouting(t *testing.T) {
	a := peerExample()
	a.profiles = append([]Profile{{ID: "inactive", Name: "next"}}, a.profiles...)
	tt := ui.NewTester(a.view, 900, 600)
	if tt.HasText("next") || !tt.HasText(a.profiles[1].Name) {
		t.Fatal("wrong active profile")
	}
	for _, filter := range []string{"p2p", "直连", "tcp", "10.126.0.3", "217564724"} {
		if !a.snapshot.Networks["test"].Peers[1].matches(filter) {
			t.Fatal("lost filter: ", filter)
		}
	}
	a.connected = false
	tt.Frame()
	if tt.HasText(a.snapshot.Networks["test"].Node.IPv4) || tt.HasText(a.snapshot.Networks["test"].Peers[0].Hostname) || tt.HasText(a.profiles[1].Peers[0]) {
		t.Fatal("stale network details")
	}
}

func TestPeerVersionLabel(t *testing.T) {
	for raw, want := range map[string]string{
		"2.7.1-fb7f4dad-20261222":    "2.7.1",
		"2.7.2-2d5d1c9e+rpc-auth-v1": "2.7.2",
		"2.7.0-8b7f1f01":             "2.7.0",
		"2.7.2+build.4":              "2.7.2",
		"2.7.2":                      "2.7.2",
		"2.8.0-rc.1":                 "2.8.0-rc.1",
		"custom-dev":                 "custom-dev",
		"":                           "—",
	} {
		if got := peerVersionLabel(raw); got != want {
			t.Errorf("%q displayed as %q, want %q", raw, got, want)
		}
	}
}

func TestPeerVersionViews(t *testing.T) {
	for _, width := range []int{minWindowWidth, 930, 1180} {
		a := peerExample()
		a.windowsCaption = true
		a.tray = new(mygo.Tray)
		a.page = "nodes"
		peers := a.snapshot.Networks["test"].Peers
		peers[0].Version = "2.7.2-2d5d1c9e+rpc-auth-v1"
		peers[1].Version = "2.7.1-fb7f4dad-20261222"
		tt := ui.NewTester(a.view, width, 720)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		tt.Frame()
		label := "2.7.2"
		if width < 1180 {
			label = "NAT  " + peers[0].NAT + "    ·    版本  " + label
		}
		r, ok := tt.Find(label)
		if !ok || !tt.HasText("2.7.1") || tt.HasText("rpc-auth") || tt.HasText("fb7f4dad") {
			t.Fatalf("%d: inconsistent peer version labels", width)
		}
		savePreview(t, tt, fmt.Sprintf("versions-%d", width))
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(time.Second)
		savePreview(t, tt, fmt.Sprintf("versions-hover-%d", width))
		if !tt.HasText(peers[0].Version) {
			t.Errorf("%d: missing complete version on hover", width)
		}
		tt.Move(0, 0)
		a.peerFilter = "rpc-auth-v1"
		tt.Frame()
		if !tt.HasText(peers[0].Hostname) || tt.HasText(peers[1].Hostname) {
			t.Errorf("%d: cannot filter by original build metadata", width)
		}
	}
}
