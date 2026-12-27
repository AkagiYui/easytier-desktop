package desktop

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"easytier.desktop/internal/domain"
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo/ui"
)

const (
	basicPage    = "basic"
	strategyPage = "strategy"
	routingPage  = "routing"
)

type advancedDraft struct {
	mtu, mapped, proxies, routes, threads string
	share                                 bool
}

func advancedFor(p Profile) advancedDraft {
	d := advancedDraft{mapped: strings.Join(p.MappedListeners, "\n"), proxies: strings.Join(p.ProxyNetworks, "\n"), routes: strings.Join(p.Routes, "\n"), share: len(p.ProxyNetworks) > 0}
	d.threads = number(p.Flags.ThreadCount)
	if p.Flags.MTU != 0 {
		d.mtu = strconv.Itoa(int(p.Flags.MTU))
	}
	return d
}

func (d advancedDraft) apply(p *Profile) {
	mtu, _ := strconv.ParseUint(strings.TrimSpace(d.mtu), 10, 32)
	p.Flags.MTU = uint32(mtu)
	n, _ := strconv.ParseUint(strings.TrimSpace(d.threads), 10, 32)
	p.Flags.ThreadCount = uint32(n)
	p.MappedListeners = splitLines(d.mapped)
	p.ProxyNetworks = nil
	if d.share {
		p.ProxyNetworks = splitLines(d.proxies)
	}
	p.Routes = nil
	if p.ManualRoutes {
		p.Routes = splitLines(d.routes)
	}
}

func subnetError(text string) string {
	var subnets []string
	for i, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if !domain.PrivateSubnet(s) {
			return fmt.Sprintf("第 %d 行请填私网段，例如 192.168.1.0/24", i+1)
		}
		subnets = append(subnets, s)
		if len(subnets) > 16 {
			return "最多填写 16 个网段"
		}
		if !domain.ValidSubnets(subnets) {
			return fmt.Sprintf("第 %d 行与上面的网段重叠", i+1)
		}
	}
	return ""
}

func (a *App) validateAdvanced(e *draftErrors) {
	d := a.advanced
	if s := strings.TrimSpace(d.threads); s != "" {
		if n, err := strconv.ParseUint(s, 10, 32); err != nil || n < 2 || n > 64 {
			e.threads = "请填 2 到 64 的整数，留空默认 2"
		}
	}
	if s := strings.TrimSpace(d.mtu); s != "" {
		if n, err := strconv.ParseUint(s, 10, 32); err != nil || !domain.ValidMTU(uint32(n)) {
			e.mtu = "请输入 400 到 1500 的整数，或留空"
		}
	}
	e.mapped = endpointError(d.mapped, false)
	if domain.HasDERP(splitLines(d.mapped)) {
		e.mapped = "DERP 只能作为对端节点"
	}
	if len(splitLines(d.mapped)) > 8 {
		e.mapped = "最多填写 8 个映射地址"
	}
	if a.draft.ManualRoutes {
		e.routes = subnetError(d.routes)
	}
	if d.share {
		e.proxies = subnetError(d.proxies)
		if a.draft.ManualRoutes && e.routes == "" && e.proxies == "" && domain.SubnetsOverlap(splitLines(d.routes), splitLines(d.proxies)) {
			e.proxies = "共享网段和手动路由不能重叠"
		}
		if strings.TrimSpace(d.proxies) == "" {
			e.proxies = "请填写要共享的私网段，或关闭共享"
		}
	}
}

func (e draftErrors) page() string {
	switch {
	case e.basic() != "":
		return basicPage
	case e.derp != "":
		return derpPage
	case e.mtu != "" || e.threads != "":
		return strategyPage
	case e.proxies != "" || e.routes != "" || e.mapped != "":
		return routingPage
	case e.trafficError() != "":
		return trafficPage
	case e.gatewayError() != "":
		return gatewayPage
	}
	if _, msg := e.features.first(); msg != "" {
		return featuresPage
	}
	return ""
}

func (a *App) editorHeader(c *ui.Context) {
	title := "新建网络配置"
	if a.draft.ID != "" {
		title = "编辑网络配置"
	} else if a.importText != "" {
		title = "导入网络配置"
	}
	ui.Row(c).FillWidth().Wrap().Padding(8, gutter(c), 0).AlignItems(ui.Center).Gap(5).Children(func() {
		width, _ := c.Size()
		if width >= 1350 {
			ui.Text(c, title).FontSize(18).Bold()
		}
		if a.dirty() && width >= 1040 {
			kit.Chip(c, kit.ChipOptions{Label: "未保存", Variant: kit.ChipSoft, Color: kit.ColorWarning})
		}
		if a.editingActive() && width >= 1490 {
			kit.Chip(c, kit.ChipOptions{Label: "当前连接", Variant: kit.ChipSoft, Color: kit.ColorSuccess})
		}
		if contentWidth(c) >= 720 {
			ui.Spacer(c)
		}
		for _, tab := range []struct {
			key, label string
			icon       *ui.SVG
		}{{basicPage, "基本配置", lucide.Network()}, {derpPage, "DERP", lucide.Globe()}, {strategyPage, "连接策略", lucide.Activity()}, {routingPage, "路由与映射", lucide.Waypoints()}, {trafficPage, "中转限速", lucide.Gauge()}, {gatewayPage, "本机代理", lucide.ArrowRightLeft()}, {featuresPage, "网络服务", lucide.Network()}} {
			if tab.key == featuresPage && !a.portable {
				continue
			}
			if width < 1210 {
				tab.icon = nil
			}
			variant := kit.ButtonGhost
			if a.editorPage == tab.key {
				variant = kit.ButtonPrimary
			}
			if action(c, "tab-"+tab.key, tab.label, variant, tab.icon, a.busy) {
				a.editorPage = tab.key
				a.revealSecret = false
			}
		}
	})
}

func (a *App) strategy(c *ui.Context, e draftErrors, panel func(func()), pair func(func(), func())) {
	f := &a.draft.Flags
	toggle := func(key, label, help string, v *bool) func() {
		return func() {
			form.Switch(c.Key(key), form.SwitchOptions{On: v, Label: label, Description: help, Size: form.SwitchSmall, Disabled: a.busy})
		}
	}
	panel(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "直连方式").FontSize(16).Bold()
			ui.Spacer(c)
			if action(c, "reset-strategy", "恢复默认策略", kit.ButtonGhost, lucide.RotateCw(), a.busy) {
				*f = domain.NetworkFlags{UseSmoltcp: f.UseSmoltcp, SystemForward: f.SystemForward}
				a.advanced.mtu = ""
				a.advanced.threads = ""
			}
		})
		options := []struct {
			name, desc string
			on         *bool
		}{
			{"自动", "主动尝试与其他节点直连，无法直连时可经其他节点中转。", nil},
			{"按需直连", "有流量时再尝试直连，减少空闲连接。", &f.LazyP2P},
			{"仅限直连", "仅与已建立直连的节点通信，无法直连时将无法访问。", &f.P2POnly},
			{"关闭自动直连", "不主动建立普通直连，仍会连接指定对端和要求直连的节点。", &f.DisableP2P},
		}
		selected := 0
		for i, v := range options {
			if v.on != nil && *v.on {
				selected = i
			}
		}
		ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
			for i, v := range options {
				variant := kit.ButtonOutline
				if i == selected {
					variant = kit.ButtonPrimary
				}
				if action(c, "mode-"+strconv.Itoa(i), v.name, variant, nil, a.busy) {
					f.LazyP2P, f.P2POnly, f.DisableP2P = false, false, false
					if v.on != nil {
						*v.on = true
					}
					if f.DisableP2P {
						f.NeedP2P = false
					}
				}
			}
		})
		ui.Text(c, options[selected].desc).FontSize(13).TextColor(c.Theme().TextMuted)
		pair(func() {
			ui.Text(c, "首选直连协议").FontSize(13).Bold()
			ui.Row(c).Gap(6).Children(func() {
				for i, name := range []string{"TCP", "UDP"} {
					variant := kit.ButtonOutline
					if f.PreferUDP == (i == 1) {
						variant = kit.ButtonPrimary
					}
					if action(c, "protocol-"+name, name, variant, nil, a.busy) {
						f.PreferUDP = i == 1
					}
				}
			})
		}, func() {
			form.Input(c.Key("mtu"), &a.advanced.mtu, form.InputOptions{Label: "虚拟网卡 MTU（字节）", Placeholder: "400 – 1500，留空由核心决定", FullWidth: true, Disabled: a.busy, Error: e.mtu})
		})
		pair(toggle("latency", "延迟优先", "优先选择延迟较低的路径", &f.LatencyFirst), func() {
			form.Switch(c.Key("need-p2p"), form.SwitchOptions{On: &f.NeedP2P, Label: "请求对端主动直连", Description: "请按需直连的节点提前连接本机", Size: form.SwitchSmall, Disabled: a.busy || f.DisableP2P})
		})
	})
	panel(func() {
		multi := !f.SingleThread
		pair(func() {
			toggle("multi-thread", "启用多线程", "当前网络实例默认使用 2 个工作线程", &multi)()
			f.SingleThread = !multi
			if !multi && e.threads != "" {
				a.advanced.threads = ""
			}
		}, func() {
			form.Input(c.Key("thread-count"), &a.advanced.threads, form.InputOptions{Label: "工作线程数", Placeholder: "2（默认）", FullWidth: true, Disabled: a.busy || !multi, Error: e.threads})
		})
	})
	panel(func() {
		ui.Text(c, "传输与纠错").FontSize(16).Bold()
		choices := func(key, label string, options []string, index int, set func(int)) func() {
			return func() {
				ui.Text(c, label).FontSize(13).Bold()
				ui.Row(c).Gap(6).Children(func() {
					for i, name := range options {
						variant := kit.ButtonOutline
						if i == index {
							variant = kit.ButtonPrimary
						}
						if action(c, key+strconv.Itoa(i), name, variant, nil, a.busy) {
							set(i)
						}
					}
				})
			}
		}
		proxy := 0
		if f.KCPProxy {
			proxy = 1
		} else if f.QUICProxy {
			proxy = 2
		}
		compress := 0
		if f.Compression == "Zstd" {
			compress = 1
		} else if f.Compression == "Lzo" {
			compress = 2
		}
		pair(choices("proxy", "TCP 流代理", []string{"关闭", "KCP", "QUIC"}, proxy, func(i int) { f.KCPProxy = i == 1; f.QUICProxy = i == 2 }),
			choices("compress", "数据压缩", []string{"关闭", "Zstd", "LZO"}, compress, func(i int) { f.Compression = []string{"", "Zstd", "Lzo"}[i] }))
		pair(toggle("no-kcp-in", "禁止 KCP 入站", "不接收对端的 KCP 代理请求", &f.DisableKCPInput), toggle("no-quic-in", "禁止 QUIC 入站", "不接收对端的 QUIC 代理请求", &f.DisableQUICInput))
		ui.Row(c).FillWidth().Wrap().Gap(16).Children(func() {
			toggle("udp-fec", "UDP 纠错", "", &f.UDPFEC)()
			toggle("kcp-fec", "KCP 纠错", "", &f.KCPFEC)()
			toggle("quic-fec", "QUIC 纠错", "", &f.QUICFEC)()
		})
		ui.Text(c, "前向纠错（FEC）需要双方支持，会增加带宽开销，适用于丢包链路。").FontSize(12).TextColor(c.Theme().TextMuted)
	})
	panel(func() {
		ui.Text(c, "选路与中转").FontSize(16).Bold()
		pair(toggle("private", "私有模式", "限制其他网络借用本机中转", &f.PrivateMode), toggle("relay", "禁止转发数据", "本机不为其他节点中转数据", &f.DisableRelayData))
		pair(toggle("ipv6", "禁用 IPv6", "仅使用 IPv4 建立底层连接", &f.DisableIPv6), toggle("bind", "取消网卡绑定", "由系统选择出站网卡", &f.NoBindDevice))
		pair(toggle("tcp-punch", "启用 TCP 打洞", "尝试使用 TCP 建立直连", &f.EnableTCP), func() {
			if runtime.GOOS == "windows" {
				toggle("udp-broadcast", "转发本地 UDP 广播", "将物理网卡收到的广播转入虚拟网络", &f.Broadcast)()
			}
		})
		pair(toggle("udp-punch", "禁用 UDP 打洞", "不影响手动填写的 UDP 对端", &f.DisableUDP), toggle("sym-punch", "禁用对称 NAT 打洞", "减少复杂网络中的打洞尝试", &f.DisableSym))
	})
}

func (a *App) routing(c *ui.Context, e draftErrors, panel func(func()), pair func(func(), func())) {
	d := &a.advanced
	area := func(key, label, hint, msg string, v *string, enabled bool) {
		form.TextArea(c.Key(key), v, form.TextAreaOptions{Label: label, FullWidth: true, MinLines: 3, MaxLines: 6, Placeholder: hint, Error: msg, Disabled: a.busy || !enabled})
	}
	note := func(s string) { ui.Text(c, s).FontSize(13).TextColor(c.Theme().TextMuted) }
	panel(func() {
		ui.Text(c, "子网路由").FontSize(16).Bold()
		note("每行一个私有 IPv4 网段，最多 16 个。请避开本机局域网与虚拟地址的冲突。")
		pair(func() {
			form.Switch(c.Key("manual"), form.SwitchOptions{Label: "手动指定路由", On: &a.draft.ManualRoutes, Disabled: a.busy})
			if a.draft.ManualRoutes {
				note("覆盖自动路由，留空则不接收对端子网。")
			} else {
				note("自动接收对端发布的子网路由。")
			}
			area("routes", "本机要访问的网段", "192.168.20.0/24", e.routes, &d.routes, a.draft.ManualRoutes)
		}, func() {
			form.Switch(c.Key("share"), form.SwitchOptions{Label: "共享本地子网", On: &d.share, Disabled: a.busy})
			note("开启后，同网节点可通过本机访问这些网段。")
			area("proxies", "共享给其他节点的网段", "192.168.10.0/24", e.proxies, &d.proxies, d.share)
		})
		f := &a.draft.Flags
		pair(func() {
			form.Switch(c.Key("userspace"), form.SwitchOptions{Label: "使用 smoltcp", Description: "用用户态协议栈处理子网代理", On: &f.UseSmoltcp, Disabled: a.busy, OnChange: func(on bool) {
				if on {
					f.SystemForward = false
				}
			}})
		}, func() {
			form.Switch(c.Key("system-forward"), form.SwitchOptions{Label: "系统转发", Description: "需自行配置系统路由与 IP 转发", On: &f.SystemForward, Disabled: a.busy, OnChange: func(on bool) {
				if on {
					f.UseSmoltcp = false
				}
			}})
		})
		if !d.share && len(splitLines(d.proxies)) > 0 {
			note("共享已关闭，保存后不会保留右侧网段。")
		}
		if !a.draft.ManualRoutes && len(splitLines(d.routes)) > 0 {
			note("已恢复自动路由，保存后不会保留左侧网段。")
		}
	})
	panel(func() {
		ui.Text(c, "监听地址映射").FontSize(16).Bold()
		note("已有端口转发时，填写对端能访问的外部地址。此处不会修改路由器设置。")
		area("mapped", "外部地址 · 每行一个，最多 8 个", "tcp://vpn.example.com:11010\nudp://vpn.example.com:11010", e.mapped, &d.mapped, true)
	})
}
