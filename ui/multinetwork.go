package desktop

import (
	"fmt"
	"time"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/egoist/mygo/ui"
)

func isActive(state string) bool {
	return state != "" && state != "Stopped" && state != "Failed"
}

func (a *App) state(id string) NetworkState {
	if n := a.snapshot.Networks[id]; n != nil {
		return *n
	}
	return NetworkState{ObservedState: "Stopped", DesiredState: "Stopped"}
}

func (a *App) profileName(id string) string {
	for _, p := range a.profiles {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

func (a *App) visibleNetworks() []Profile {
	var ps []Profile
	if a.connected {
		for _, p := range a.profiles {
			if a.state(p.ID).ObservedState != "Stopped" {
				ps = append(ps, p)
			}
		}
	}
	return ps
}

type networkView struct {
	*App
	profile Profile
	all     bool
	data    NetworkState
}

func (v networkView) displayProfile() (Profile, bool) { return v.profile, v.profile.ID != "" }

// The overview and peer list share the same filter. Choosing a saved profile
// in the editor never redirects a disconnect action to another instance.
func (a *App) networkView(c *ui.Context) networkView {
	ps := a.visibleNetworks()
	if len(ps) == 0 {
		a.scope = ""
		p, _ := a.current()
		return networkView{App: a, profile: p, data: a.state(p.ID)}
	}
	if len(ps) == 1 {
		a.scope = ""
		return networkView{App: a, profile: ps[0], data: a.state(ps[0].ID)}
	}
	if a.state(a.scope).ObservedState == "Stopped" {
		a.scope = ""
	}
	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		button := func(id, name string) {
			variant := kit.ButtonOutline
			if a.scope == id {
				variant = kit.ButtonPrimary
			}
			if label := []rune(name); len(label) > 16 {
				name = string(label[:15]) + "…"
			}
			if action(c, "scope-"+id, name, variant, nil, false) {
				a.scope = id
				a.peerFilter = ""
			}
		}
		button("", "全部网络")
		for _, p := range ps {
			button(p.ID, p.Name)
		}
	})
	for _, p := range ps {
		if p.ID == a.scope {
			return networkView{App: a, profile: p, data: a.state(p.ID)}
		}
	}
	return networkView{App: a, all: true, data: aggregate(a.snapshot, ps)}
}

// Each row keeps its network identity, including peers with identical IDs.
// Timestamp comparisons use instants, not lexicographic fractional seconds.
func aggregate(s Snapshot, ps []Profile) NetworkState {
	var total NetworkState
	var latest time.Time
	var groups [][]Peer
	for _, p := range ps {
		n := s.Networks[p.ID]
		if n == nil || n.ObservedState != "Running" {
			continue
		}
		total.ObservedState = "Running"
		at, err := time.Parse(time.RFC3339Nano, n.SampledAt)
		if err != nil {
			total.PeersTruncated = true
			continue
		}
		if at.After(latest) {
			latest = at
			total.SampledAt = n.SampledAt
		}
		total.PeersTotal += max(n.PeersTotal, len(n.Peers))
		total.PeersTruncated = total.PeersTruncated || n.PeersTruncated
		total.Traffic.RX += n.Traffic.RX
		total.Traffic.TX += n.Traffic.TX
		group := make([]Peer, 0, len(n.Peers))
		for _, peer := range n.Peers {
			peer.networkID, peer.networkName = p.ID, p.Name
			group = append(group, peer)
		}
		groups = append(groups, group)
	}
	// Show a peer from each network before a large network fills the preview.
	for row := 0; ; row++ {
		before := len(total.Peers)
		for _, g := range groups {
			if row < len(g) {
				total.Peers = append(total.Peers, g[row])
			}
		}
		if before == len(total.Peers) {
			break
		}
	}
	return total
}

func (v networkView) allOverview(c *ui.Context) {
	ps := v.visibleNetworks()
	running := 0
	for _, p := range ps {
		if v.state(p.ID).ObservedState == "Running" {
			running++
		}
	}
	t := c.Theme()
	kit.Card(c, kit.CardOptions{}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(12, 16).Gap(10).Children(func() {
			ui.Textf(c, "%d 个网络运行中", running).Bold().FontSize(19)
			ui.Spacer(c)
			if action(c, "manage-all", "我的网络", kit.ButtonOutline, lucide.Network(), false) {
				v.page = "networks"
			}
		})
		for _, p := range ps {
			n := v.state(p.ID)
			row := ui.Row(c.Key("running-"+p.ID)).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Padding(10, 16).Gap(10).AlignItems(ui.Center)
			row.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(c, p.Name).FontSize(15).Bold().MaxLines(1).Ellipsis("…").Tooltip(p.Name)
					info := stateLabel(n.ObservedState)
					if n.ObservedState == "Running" && n.SampledAt != "" {
						info = fmt.Sprintf("%s   ·   %d 个对端", placeholder(n.Node.IPv4), max(n.PeersTotal, len(n.Peers)))
					}
					ui.Text(c, info).FontSize(12).TextColor(t.TextMuted).Selectable()
					if n.LastError != "" {
						ui.Text(c, n.LastError).FontSize(12).TextColor(t.Danger)
					}
				})
				if !stacked(c) && n.SampledAt != "" {
					ui.Textf(c, "接收 %s    发送 %s", byteLabel(n.Traffic.RX), byteLabel(n.Traffic.TX)).FontSize(13).TextColor(t.TextMuted)
				}
				if action(c, "details-"+p.ID, "详情", kit.ButtonGhost, nil, false) {
					v.scope = p.ID
					v.peerFilter = ""
				}
				if isActive(n.ObservedState) {
					if action(c, "stop-"+p.ID, "断开", kit.ButtonDestructiveOutline, lucide.PowerOff(), v.busy || n.ObservedState == "Stopping") {
						v.lifecycle("StopNetwork", p)
					}
				} else if action(c, "retry-"+p.ID, "重试", kit.ButtonOutline, lucide.RotateCw(), v.busy) {
					v.lifecycle("StartNetwork", p)
				}
			})
		}
		if v.hasSample() {
			ui.Row(c).FillWidth().Wrap().Gap(14).Padding(11, 16).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
				for _, label := range []string{"在线对端 " + v.peerCount(), "累计接收 " + byteLabel(v.data.Traffic.RX), "累计发送 " + byteLabel(v.data.Traffic.TX)} {
					ui.Text(c, label).FontSize(13).Bold()
				}
			})
		}
	})
	if v.hasSample() {
		v.overviewStats(c, "")
	}
	v.peerPanel(c, true)
}
