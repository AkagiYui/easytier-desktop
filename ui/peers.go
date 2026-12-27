package desktop

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/Cyenoch/mygoui/theme"
	"github.com/egoist/mygo/ui"
)

func (a networkView) hasSample() bool {
	return a.connected && a.data.ObservedState == "Running" &&
		(a.data.SampledAt != "" || len(a.data.Peers) > 0)
}

func (a networkView) peerCount() string {
	if !a.hasSample() {
		return "—"
	}
	return fmt.Sprint(max(a.data.PeersTotal, len(a.data.Peers)))
}

// Peer links open the complete list for this scope, without a stale text search.
func (a *App) peerLink(c *ui.Context, scope, label string, content func()) {
	opts := kit.ButtonOptions{
		Label: label, Variant: kit.ButtonLink, Tooltip: "查看在线节点", Size: theme.ButtonSmall,
		Content: content, Align: kit.ButtonAlignStart,
	}
	if content == nil {
		opts.EndIcon = lucide.ChevronRight()
	}
	link := kit.Button(c.Key("show-peers-"+scope), opts).Padding(0).MinHeight(18).TextColor(c.Theme().Accent)
	if link.Clicked() {
		a.page = "nodes"
		a.scope = scope
		a.peerFilter = ""
	}
}

func (v networkView) peerMetric(c *ui.Context, count string, size float32) {
	v.peerLink(c, v.profile.ID, "在线对端 "+count, func() {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, "在线对端").FontSize(12).TextColor(c.Theme().TextMuted)
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, count).FontSize(size).Bold()
				ui.Icon(c, lucide.ChevronRight()).Size(15, 15)
			})
		})
	})
}

func (app *App) overview(c *ui.Context) {
	a := app.networkView(c)
	if a.all {
		a.allOverview(c)
		return
	}
	p, ok := a.displayProfile()
	state := a.data.ObservedState
	active := isActive(state)
	title := p.Name
	if !ok {
		title = "还没有网络配置"
		if !a.connected {
			title = "等待网络进程"
		} else if len(a.profiles) > 1 {
			title = fmt.Sprintf("已保存 %d 个网络", len(a.profiles))
		}
	}
	status := stateLabel(state)
	if !a.connected {
		status = "等待同步"
	} else if state == "Running" && a.hasSample() && len(a.data.Peers) == 0 {
		status = "等待对端"
	}
	t := c.Theme()
	kit.Card(c, kit.CardOptions{}, func() {
		header := func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(21).Bold().TextColor(t.Text).MaxLines(1).Ellipsis("…").Shrink(1).Tooltip(title)
				statusColor := kit.ColorDefault
				if a.hasSample() && len(a.data.Peers) > 0 {
					statusColor = kit.ColorSuccess
				} else if a.connected && state == "Failed" {
					statusColor = kit.ColorDanger
				}
				kit.Chip(c, kit.ChipOptions{Label: status, Color: statusColor, Variant: kit.ChipSoft, Icon: lucide.Activity()}).AlignSelf(ui.Center)
			})
			info := "新建网络或导入 TOML 配置后即可连接。"
			if !a.connected {
				info = "同步后即可查看网络状态。"
			} else if a.editing {
				info = "打开「我的网络」继续编辑配置。"
			} else if !ok && len(a.profiles) > 1 {
				info = "可同时连接多个网络。"
			}
			if ok {
				info = "网络名称  " + p.NetworkName + "    ·    对端地址  " + fmt.Sprint(len(p.Peers))
			}
			if a.hasSample() {
				info = "本机  " + placeholder(a.data.Node.Hostname) + "    ·    Peer ID  " + placeholder(a.data.Node.PeerID)
			}
			ui.Text(c, info).TextColor(t.TextMuted).FontSize(13).MaxLines(1).Ellipsis("…").Tooltip(info)
		}
		controls := func() {
			if !a.connected {
				return
			}
			if !ok && len(a.profiles) > 1 {
				if action(c, "manage-main", "前往连接", kit.ButtonPrimary, lucide.Network(), false) {
					a.page = "networks"
				}
				return
			}
			if !ok && !active && !a.editing {
				if action(c, "import-main", "导入 TOML", kit.ButtonOutline, lucide.FileInput(), !a.connected || a.busy) {
					a.importFile()
				}
			}
			if active {
				if action(c, "stop-main", "断开网络", kit.ButtonDestructiveOutline, lucide.PowerOff(), !a.connected || a.busy || state == "Stopping") {
					a.lifecycle("StopNetwork", p)
				}
			} else if ok {
				if action(c, "start-main", "连接网络", kit.ButtonPrimary, lucide.Power(), !a.connected || a.busy) {
					a.lifecycle("StartNetwork", p)
				}
			} else if !a.editing && action(c, "first-create", "新建网络", kit.ButtonPrimary, lucide.Plus(), !a.connected) {
				a.edit(Profile{DHCP: true})
			}
		}
		if stacked(c) {
			ui.Column(c).FillWidth().Gap(10).Padding(14, 16).Children(func() {
				header()
				ui.Row(c).FillWidth().Gap(10).Children(controls)
			})
		} else {
			ui.Row(c).FillWidth().Gap(10).Padding(16, 18).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(header)
				controls()
			})
		}
		if ok || active {
			ip, rx, tx := "—", "—", "—"
			if a.hasSample() {
				ip = placeholder(a.data.Node.IPv4)
				rx = byteLabel(a.data.Traffic.RX)
				tx = byteLabel(a.data.Traffic.TX)
			}
			metrics := []struct {
				key, value string
				weight     float32
			}{{"本机虚拟 IP", ip, 1.55}, {"在线对端", a.peerCount(), .8}, {"累计接收", rx, 1}, {"累计发送", tx, 1}}
			columns, size := 4, float32(22)
			if contentWidth(c) < 810 {
				size = 17
			}
			if stacked(c) {
				columns = 2
			}
			ui.Column(c).FillWidth().Padding(14, 18, 17).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Gap(12).Children(func() {
				for start := 0; start < len(metrics); start += columns {
					ui.Row(c).FillWidth().Gap(10).Children(func() {
						for _, m := range metrics[start : start+columns] {
							if columns == 2 {
								m.weight = 1
							}
							ui.Column(c).Grow(m.weight).MinWidth(0).Gap(5).Children(func() {
								if m.key == "在线对端" && a.hasSample() {
									a.peerMetric(c, m.value, size)
									return
								}
								ui.Text(c, m.key).FontSize(12).TextColor(t.TextMuted)
								ui.Text(c, m.value).FontSize(size).Bold().TextColor(t.Text).MaxLines(1).Ellipsis("…").Tooltip(m.value).Selectable()
							})
						}
					})
				}
			})
		}
	})
	if !a.connected {
		return
	}
	if a.data.LastError != "" {
		a.banner(c, "网络状态异常", a.data.LastError, kit.ColorWarning)
	}
	if a.hasSample() {
		a.overviewStats(c, a.profile.ID)
	}
	if a.portable && !active {
		ui.Row(c).Gap(6).AlignItems(ui.Center).TextColor(t.TextMuted).Children(func() {
			ui.Icon(c, lucide.LockKeyhole()).Size(14, 14)
			ui.Text(c, "配置和密钥加密保存在本机，确认退出后会断网。").FontSize(12)
		})
	}
	if a.hello.SecurityWarning != "" {
		a.banner(c, "安全与发布状态", a.hello.SecurityWarning, kit.ColorWarning)
	}
}

func routeLabel(cost string) string {
	if cost == "p2p" {
		return "直连"
	}
	if strings.HasPrefix(cost, "relay(") && strings.HasSuffix(cost, ")") {
		return "中继"
	}
	return "—"
}

func (p Peer) matches(query string) bool {
	for _, value := range []string{p.Hostname, p.IPv4, p.ID, p.Protocol, p.Route, routeLabel(p.Route), p.NAT, p.Version, p.networkName} {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}

func (app *App) nodes(c *ui.Context) {
	a := app.networkView(c)
	a.peerPanel(c)
}

func (a networkView) peerPanel(c *ui.Context) {
	t := c.Theme()
	s := a.data
	kit.Card(c, kit.CardOptions{}, func() {
		ui.Row(c).FillWidth().Gap(10).Padding(13, 16).AlignItems(ui.Center).Children(func() {
			heading := "对端设备"
			if profile, ok := a.displayProfile(); ok && a.connected {
				heading = profile.Name
			} else if a.all {
				heading = "全部网络"
			}
			ui.Text(c, heading).FontSize(17).Bold().TextColor(t.Text).Shrink(1).MaxLines(1).Ellipsis("…").Tooltip(heading)
			kit.Chip(c, kit.ChipOptions{Label: a.peerCount(), Color: kit.ColorAccent, Variant: kit.ChipSoft}).AlignSelf(ui.Center)
			if !stacked(c) && a.hasSample() && s.SampledAt != "" {
				ui.Text(c, "采样 "+logTime(s.SampledAt)).FontSize(12).TextColor(t.TextMuted)
			}
			ui.Spacer(c)
			if a.hasSample() && len(s.Peers) > 0 {
				width := float32(248)
				hint := "搜索设备、IP、ID 或协议"
				if stacked(c) {
					width = 186
					hint = "搜索设备或 IP"
				}
				ui.Column(c).Width(width).Children(func() {
					form.SearchField(c.Key("peer-filter"), &a.peerFilter, form.SearchFieldOptions{FullWidth: true, Placeholder: hint, AriaLabel: "搜索节点"})
				})
			}
		})
		if !a.connected || !a.hasSample() || len(s.Peers) == 0 {
			msg := "连接网络后，这里会显示已发现的设备。"
			switch {
			case !a.connected:
				msg = "网络进程未连接，无法获取节点。"
			case s.ObservedState == "Starting":
				msg = "正在启动网络，等待首次节点采样。"
			case s.ObservedState == "Failed":
				msg = "网络连接失败，请查看运行日志。"
			case s.ObservedState == "Running" && !a.hasSample():
				msg = "暂时无法读取节点，正在重新采样。"
			case s.ObservedState == "Running":
				msg = "本机已启动，尚未发现其他设备。请确认双方使用相同的网络名称和密钥，并检查对端地址与端口。"
				if p, ok := a.displayProfile(); ok && len(p.Peers) == 0 {
					msg = "未配置对端地址。请在“我的网络”添加对端，或等待其他设备主动连接本机。"
				}
			}
			ui.Text(c, msg).FillWidth().Padding(10, 16, 20).FontSize(13).TextColor(t.TextMuted)
			return
		}
		if s.PeersTruncated {
			ui.Textf(c, "本次只返回 %d 个节点，共 %d 个。", len(s.Peers), s.PeersTotal).Padding(6, 16).TextColor(t.Warning)
		}
		query := strings.ToLower(strings.TrimSpace(a.peerFilter))
		wide := contentWidth(c) >= 840
		ui.Row(c).FillWidth().Padding(9, 16).Gap(8).Background(t.Background).Children(func() {
			for _, v := range []struct {
				name  string
				width float32
			}{{"设备 / Peer ID", 0}, {"虚拟 IP · 点击复制", 130}, {"连接 / 协议", 86}, {"延迟 / 丢包", 90}, {"接收 / 发送", 100}, {"NAT / 版本", 138}} {
				if (!wide && v.width == 138) || (stacked(c) && (v.width == 90 || v.width == 100)) {
					continue
				}
				text := ui.Text(c, v.name).FontSize(12).TextColor(t.TextMuted)
				if v.width == 130 {
					text.TextAlign(ui.Center)
				}
				if v.width == 0 {
					text.Grow(1)
				} else {
					text.Width(v.width)
				}
			}
		})
		shown := 0
		for _, p := range s.Peers {
			if query != "" && !p.matches(query) {
				continue
			}
			a.peerRow(c, p, wide)
			shown++
		}
		if shown == 0 {
			ui.Text(c, "没有匹配的节点").Padding(16).TextColor(t.TextMuted)
		}

	})
}

// EasyTier appends a Git revision and sometimes a date or patch metadata.
// Keep prerelease names and unrecognized formats intact.
var peerBuildVersion = regexp.MustCompile(`^(v?[0-9]+\.[0-9]+\.[0-9]+)(?:-[[:xdigit:]]{7,40}(?:-[0-9]{8})?~?)?(?:\+.+)?$`)

func peerVersionLabel(version string) string {
	if match := peerBuildVersion.FindStringSubmatch(version); match != nil {
		return match[1]
	}
	return placeholder(version)
}

func (a *App) peerRow(c *ui.Context, p Peer, wide bool) {
	t := c.Theme()
	version := peerVersionLabel(p.Version)
	route := routeLabel(p.Route)
	routeColor := t.Accent
	if route == "中继" {
		routeColor = t.Warning
		if !t.Dark {
			routeColor = ui.RGB(161, 83, 5)
		}
	} else if route == "—" {
		routeColor = t.TextMuted
	}
	latency := "—"
	if p.LatencyKnown || p.Latency > 0 {
		latency = fmt.Sprintf("%.2f ms", p.Latency)
	}
	loss, rx, tx := placeholder(p.Loss), byteLabel(p.RX), byteLabel(p.TX)
	if route == "中继" && p.Protocol == "" {
		loss = "—"
		rx = "—"
		tx = "—"
	}
	ui.Column(c.Key("peer-"+p.networkID+"-"+p.ID)).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Padding(10, 16).Gap(5).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			pair := func(width float32, top, bottom string, color ui.Color, tip ...string) {
				bottomTip := bottom
				if len(tip) > 0 {
					bottomTip = tip[0]
				}
				col := ui.Column(c).Gap(4)
				if width == 0 {
					col.Grow(1).MinWidth(0)
				} else {
					col.Width(width)
				}
				col.Children(func() {
					ui.Text(c, top).FontSize(13).Bold().TextColor(color).MaxLines(1).Ellipsis("…").Tooltip(top)
					ui.Text(c, bottom).FontSize(12).TextColor(t.TextMuted).MaxLines(1).Ellipsis("…").Tooltip(bottomTip)
				})
			}
			identity := placeholder(p.ID)
			if p.networkName != "" {
				identity = p.networkName + " · " + identity
			}
			pair(0, placeholder(p.Hostname), identity, t.Text)
			ui.Column(c).Width(130).Children(func() {
				if net.ParseIP(p.IPv4).To4() != nil {
					if kit.Button(c.Key("ip-"+p.networkID+"-"+p.ID), kit.ButtonOptions{Label: p.IPv4, Variant: kit.ButtonLink, Size: theme.ButtonSmall, Tooltip: "点击复制虚拟 IP", FullWidth: true}).TextColor(t.Accent).Clicked() {
						c.WriteClipboard(p.IPv4)
						c.Toast("已复制 " + p.IPv4)
					}
				} else {
					ui.Text(c, "—").TextColor(t.TextMuted)
				}
			})
			pair(86, route, placeholder(strings.ToUpper(p.Protocol)), routeColor)
			if !stacked(c) {
				pair(90, latency, loss, t.Text)
				pair(100, "↓ "+rx, "↑ "+tx, t.Text)
			}
			if wide {
				pair(138, placeholder(p.NAT), version, t.Text, p.Version)
			}
		})
		if stacked(c) {
			ui.Row(c).FillWidth().Wrap().Gap(12).Children(func() {
				for _, s := range []string{"延迟 " + latency, "丢包 " + loss, "↓ " + rx, "↑ " + tx} {
					ui.Text(c, s).FontSize(12).TextColor(t.TextMuted)
				}
			})
		}
		if !wide {
			ui.Text(c, "NAT  "+placeholder(p.NAT)+"    ·    版本  "+version).FontSize(11).MaxLines(1).Ellipsis("…").TextColor(t.TextMuted).Tooltip(p.Version)
		}
	})
}
