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

// The overview and peer list share a filter over visible networks only.
func (a *App) networkView(c *ui.Context) networkView {
	ps := a.visibleNetworks()
	if len(ps) == 0 {
		a.scope = ""
		if a.connected && len(a.profiles) == 1 {
			return networkView{App: a, profile: a.profiles[0], data: a.state(a.profiles[0].ID)}
		}
		return networkView{App: a, data: NetworkState{ObservedState: "Stopped"}}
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
		for _, peer := range n.Peers {
			peer.networkID, peer.networkName = p.ID, p.Name
			total.Peers = append(total.Peers, peer)
		}
	}
	return total
}

// The title and tray always describe all running networks, independent of the filter.
func (a *App) runningTotals() (count, peers int) {
	for _, n := range a.snapshot.Networks {
		if n != nil && n.ObservedState == "Running" {
			count++
			peers += max(n.PeersTotal, len(n.Peers))
		}
	}
	return count, peers
}

func (v networkView) allOverview(c *ui.Context) {
	t := c.Theme()
	kit.Card(c, kit.CardOptions{}, func() {
		for i, p := range v.visibleNetworks() {
			n := v.state(p.ID)
			row := ui.Row(c.Key("running-"+p.ID)).FillWidth().Padding(10, 16).Gap(10).AlignItems(ui.Center)
			if i > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(t.Border)
			}
			row.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(c, p.Name).FontSize(15).Bold().MaxLines(1).Ellipsis("…").Tooltip(p.Name)
					if n.ObservedState == "Running" && n.SampledAt != "" {
						ui.Row(c).Wrap().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, placeholder(n.Node.IPv4)).FontSize(12).TextColor(t.TextMuted).Selectable()
							v.peerLink(c, p.ID, fmt.Sprintf("%d 个对端", max(n.PeersTotal, len(n.Peers))), nil)
						})
					} else {
						ui.Text(c, stateLabel(n.ObservedState)).FontSize(12).TextColor(t.TextMuted)
					}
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
			ui.Row(c).FillWidth().Wrap().Gap(14).AlignItems(ui.Center).Padding(10, 16).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
				v.peerLink(c, "", "在线对端 "+v.peerCount(), nil)
				for _, label := range []string{"累计接收 " + byteLabel(v.data.Traffic.RX), "累计发送 " + byteLabel(v.data.Traffic.TX)} {
					ui.Text(c, label).FontSize(13).Bold()
				}
			})
		}
	})
	if v.hasSample() {
		v.overviewStats(c, "")
	}
}
