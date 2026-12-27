package desktop

import (
	"fmt"
	"net/netip"
	"net/url"

	"strings"

	"easytier.desktop/internal/domain"
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo/ui"
)

func (a *App) dirty() bool {
	if !a.editing {
		return false
	}
	p, old := a.draft, a.original
	return a.secret != "" || a.importText != "" || p.Name != old.Name ||
		p.NetworkName != old.NetworkName || p.Hostname != old.Hostname ||
		p.SecureMode != old.SecureMode || p.DHCPv6 != old.DHCPv6 || a.derp.source != "" || p.Flags != old.Flags || p.ManualRoutes != old.ManualRoutes || a.advanced != advancedFor(old) || a.services.changed(old) || a.features.changed(old) ||
		p.DHCP != old.DHCP || p.IPv4 != old.IPv4 ||
		a.peerText != strings.Join(old.Peers, "\n") || a.listenText != strings.Join(old.Listeners, "\n")
}

func (a *App) editingActive() bool {
	return a.connected && a.draft.ID != "" && a.state(a.draft.ID).ObservedState == "Running"
}

func (a *App) endEdit() {
	a.editing, a.revealSecret, a.submitted, a.importReviewed, a.confirmDiscard = false, false, false, false, false
	a.original, a.draft = Profile{}, Profile{}
	a.advanced = advancedDraft{}
	a.features = featureDraft{}
	a.reviewFeatures = false
	a.derp = derpDraft{}
	a.services = servicesDraft{}
	a.reviewGateway = false
	a.editorPage = ""
	a.secret, a.savedIP, a.importText, a.peerText, a.listenText = "", "", "", "", ""
	a.problem, a.notice = "", ""
}

func (a *App) cancelEdit() {
	if a.dirty() {
		a.revealSecret = false
		a.confirmDiscard = true
		return
	}
	a.endEdit()
}

func (a *App) toggleDHCP(auto bool) {
	if auto {
		a.savedIP, a.draft.IPv4 = a.draft.IPv4, ""
	} else {
		a.draft.IPv4 = a.savedIP
	}
}

type draftErrors struct {
	threads  string
	features featureErrors
	derp     string
	serviceErrors
	name, network, hostname, secret, ip, peers, listeners, mtu, routes, proxies, mapped string
}

func (e draftErrors) basic() string {
	for _, s := range []string{e.name, e.network, e.hostname, e.ip, e.secret, e.peers, e.listeners} {
		if s != "" {
			return s
		}
	}
	return ""
}

func (e draftErrors) first() string {
	for _, msg := range []string{e.basic(), e.mtu, e.threads, e.routes, e.proxies, e.mapped, e.trafficError(), e.gatewayError(), e.derp, e.features[0], e.features[1], e.features[2], e.features[3]} {
		if msg != "" {
			return msg
		}
	}
	return ""
}

func endpointError(text string, listener bool) string {
	limit, example := domain.MaxPeers, "tcp://192.168.1.10:11010"
	if listener {
		limit, example = 8, "udp://0.0.0.0:11010"
	}
	count := 0
	for i, line := range strings.Split(text, "\n") {
		v := strings.TrimSpace(line)
		if v == "" {
			continue
		}
		count++
		if count > limit {
			return fmt.Sprintf("最多填写 %d 个地址", limit)
		}
		if !domain.ValidEndpoint(v, listener) && (listener || domain.DERPKey(v) == "") {
			return fmt.Sprintf("第 %d 行格式有误，例如 %s", i+1, example)
		}
	}
	return ""
}

func (a *App) validateDraft() draftErrors {
	var e draftErrors
	p := a.draft
	if strings.TrimSpace(p.Name) == "" {
		e.name = "请填写配置名称"
	} else if !domain.SafeText(p.Name, 100) {
		e.name = "配置名称限 100 字节，不能换行"
	}
	if strings.TrimSpace(p.NetworkName) == "" {
		e.network = "请填写网络名称"
	} else if !domain.SafeText(p.NetworkName, 100) {
		e.network = "网络名称限 100 字节，不能换行"
	}
	if !domain.SafeText(p.Hostname, 63) {
		e.hostname = "设备名称限 63 字节，不能换行"
	}
	if p.ID == "" && a.secret == "" && a.importText == "" {
		e.secret = "请填写网络密钥"
	} else if !domain.SafeText(a.secret, 256) {
		e.secret = "密钥限 256 字节，不能换行"
	}
	ip := strings.TrimSpace(p.IPv4)
	switch {
	case p.DHCP && ip != "":
		e.ip = "自动分配与固定 IPv4 地址不能同时使用"
	case !p.DHCP && ip == "" && (a.portable || a.hello.TUNReady):
		e.ip = "请填写 IPv4 地址或开启自动分配"
	case ip != "" && !domain.ValidVirtualIPv4(ip):
		e.ip = "请填写 IPv4，可带 /8 到 /31 前缀"
	}
	e.peers = endpointError(a.peerText, false)
	if domain.HasDERP(splitLines(a.peerText)) {
		if !p.SecureMode {
			e.derp = "请开启安全模式，或移除 DERP 节点"
		}
		if !domain.ValidDERPName(p.NetworkName) {
			e.network = "DERP 需要 3 至 64 个字符，请避免 test、vpn 等常用名称"
		}
		if a.secret != "" && !domain.ValidDERPSecret(a.secret) {
			e.secret = "DERP 密钥至少 16 字节，含至少两类字符"
		}
	}
	if strings.TrimSpace(a.derp.source) != "" {
		e.derp = "请先导入节点列表，或清空输入框"
	}
	e.listeners = endpointError(a.listenText, true)
	a.validateAdvanced(&e)
	p.Listeners = splitLines(a.listenText)
	e.serviceErrors = a.services.apply(&p)
	e.features = a.features.apply(&p, a.original)
	if a.reviewFeatures {
		if _, msg := e.features.first(); msg == "" {
			e.features[a.featureTab] = "请先确认导入的网络服务设置"
		}
	}
	if a.reviewGateway && e.gatewayError() == "" && (p.SOCKS5Port != 0 || len(p.Forwards) > 0) {
		e.socks = "请确认导入的本机代理和转发规则"
	}
	return e
}

// A saved key never enters the form. Only newly typed text can be revealed.
func (a *App) editor(c *ui.Context) {
	p := &a.draft
	e := a.validateDraft()
	if !a.submitted {
		if p.Name == "" {
			e.name = ""
		}
		if p.NetworkName == "" {
			e.network = ""
		}
		if p.IPv4 == "" {
			e.ip = ""
		}
		if a.secret == "" {
			e.secret = ""
		}
	}
	input := func(key, label, hint string, v *string, msg string, required bool) {
		form.Input(c.Key(key), v, form.InputOptions{Label: label, Placeholder: hint, Required: required, Disabled: a.busy, FullWidth: true, Error: msg})
	}
	pair := func(left, right func()) {
		if stacked(c) {
			ui.Column(c).FillWidth().Gap(8).Children(left)
			ui.Column(c).FillWidth().Gap(8).Children(right)
			return
		}
		ui.Row(c).FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).MinWidth(0).Grow(1).Gap(8).Children(left)
			ui.Column(c).MinWidth(0).Grow(1).Gap(8).Children(right)
		})
	}
	_, height := c.Size()
	vertical, spacing := float32(19), float32(14)
	if height <= 680 {
		vertical, spacing = 11, 9
	}
	panel := func(content func()) {
		kit.Card(c, kit.CardOptions{}, func() { ui.Column(c).FillWidth().Padding(vertical, 19).Gap(spacing).Children(content) })
	}
	switch a.editorPage {
	case featuresPage:
		if a.reviewFeatures {
			panel(func() {
				f := a.features
				ui.Text(c, fmt.Sprintf("导入内容 · DNS %s / ACL %d 条链 / 门户 %s / 提供出口 %s / 使用出口 %s", onOff(f.dns), len(f.chains), onOff(f.portal), onOff(f.exit), onOff(f.useExit))).FontSize(13).Bold()
				if action(c, "confirm-features", "已核对网络服务，允许保存", kit.ButtonOutline, nil, a.busy) {
					a.reviewFeatures = false
				}
			})
		}
		a.featureEditor(c, e, panel, pair)
		return
	case derpPage:
		a.derpEditor(c, e, panel)
		return
	case trafficPage:
		a.trafficEditor(c, e.serviceErrors, panel, pair)
		return
	case gatewayPage:
		a.gatewayEditor(c, e.serviceErrors, panel)
		return
	case strategyPage:
		a.strategy(c, e, panel, pair)
		return
	case routingPage:
		a.routing(c, e, panel, pair)
		return
	}
	panel(func() {
		pair(func() {
			input("profile-name", "配置名称", "仅用于区分本机保存的网络", &p.Name, e.name, true)
		}, func() {
			input("hostname", "设备名称", "选填，用于让其他节点识别本机", &p.Hostname, e.hostname, false)
		})
		pair(func() {
			input("network-name", "网络名称", "与其他设备的网络名称一致", &p.NetworkName, e.network, true)
		}, func() {
			hint := "与其他设备使用相同的密钥"
			if p.ID != "" {
				hint = "留空沿用已保存的密钥"
			} else if a.importReviewed {
				hint = "留空沿用导入的密钥"
			}
			form.PasswordField(c.Key("network-secret"), &a.secret, form.PasswordFieldOptions{
				Label: "网络密钥", Placeholder: hint, FullWidth: true, Revealed: &a.revealSecret, Disabled: a.busy, Error: e.secret,
				Required: p.ID == "" && a.importText == "",
			})
		})
		pair(func() {
			ui.Text(c, "地址分配").FontSize(13).Bold()
			form.Switch(c.Key("dhcp"), form.SwitchOptions{On: &p.DHCP, Label: "自动分配虚拟地址", Disabled: a.busy, OnChange: a.toggleDHCP})
		}, func() {
			hint := "10.144.0.2 或 10.144.0.2/24"
			if p.DHCP {
				hint = "连接时自动分配"
			}
			form.Input(c.Key("ipv4"), &p.IPv4, form.InputOptions{Label: "IPv4 地址", FullWidth: true, Disabled: a.busy || p.DHCP, Placeholder: hint, Error: e.ip})
		})
		pair(func() {
			form.Switch(c.Key("secure"), form.SwitchOptions{On: &p.SecureMode, Label: "安全模式", Description: "DERP 组网需要开启", Disabled: a.busy, Error: e.derp})
		}, func() {
			form.Switch(c.Key("dhcpv6"), form.SwitchOptions{On: &p.DHCPv6, Label: "自动分配虚拟 IPv6 地址", Description: "在现有 IPv4 网络上同时分配 IPv6", Disabled: a.busy})
		})
	})
	panel(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Icon(c, lucide.Network()).Size(16, 16).TextColor(c.Theme().Accent)
			ui.Text(c, "节点与监听").FontSize(15).Bold()
			ui.Spacer(c)
			if !stacked(c) {
				ui.Text(c, "TCP / UDP / WG / WS / WSS / QUIC").FontSize(12).TextColor(c.Theme().TextMuted)
			}
			if strings.TrimSpace(a.listenText) == "" && action(c, "fill-listeners", "填入默认监听", kit.ButtonOutline, nil, a.busy) {
				port := a.defaultListenerPort()
				a.listenText = fmt.Sprintf("tcp://0.0.0.0:%d\nudp://0.0.0.0:%d", port, port)
			}
		})
		area := func(key, label string, value *string, hint, msg string) {
			form.TextArea(c.Key(key), value, form.TextAreaOptions{Label: label, FullWidth: true, MinLines: 3, MaxLines: 6, Disabled: a.busy, Placeholder: hint, Error: msg})
		}
		pair(func() {
			area("peers", "对端节点", &a.peerText, "tcp://192.168.1.10:11010\nudp://192.168.1.10:11010", e.peers)
		},
			func() {
				area("listeners", "监听地址", &a.listenText, "tcp://0.0.0.0:11010\nudp://0.0.0.0:11010", e.listeners)
			})
	})
	if a.importText != "" && !a.importReviewed && action(c, "preview-import", "重新校验导入文件", kit.ButtonOutline, nil, a.busy) {
		a.previewImport()
	}
}

// Keep actions reachable even when the fields have to scroll.
func (a *App) editorActions(c *ui.Context) {
	disabled := !a.connected || a.busy || (a.importText != "" && !a.importReviewed)
	active := a.editingActive()
	ui.Row(c).FillWidth().Padding(10, gutter(c)).Gap(6).AlignItems(ui.Center).Background(c.Theme().Surface).
		BorderWidth(1, 0, 0, 0).BorderColor(c.Theme().Border).Children(func() {
		hint := "保存后手动连接"
		if active {
			hint = "仅保存不影响当前连接，重连会短暂断网。"
		}
		color := c.Theme().TextMuted
		if msg := a.validateDraft().first(); a.submitted && msg != "" {
			hint = msg
			color = c.Theme().Danger
		}
		if stacked(c) && active && color == c.Theme().TextMuted {
			hint = "重连会短暂断网"
		}
		ui.Text(c, hint).FontSize(12).TextColor(color).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…").Tooltip(hint)
		if action(c, "cancel-edit", "取消", kit.ButtonGhost, nil, a.busy) {
			a.cancelEdit()
		}
		variant := kit.ButtonPrimary
		if active {
			variant = kit.ButtonOutline
		}
		if action(c, "save-profile", "保存配置", variant, lucide.Save(), disabled) {
			a.save()
		}
		if active && action(c, "save-reconnect", "保存并重连", kit.ButtonPrimary, lucide.RotateCw(), disabled) {
			a.saveProfile(true)
		}
	})
}

// Suggest a pair of ports without changing user-entered or imported listeners.
// The helper authoritatively checks the running profiles at connection time.
func (a *App) defaultListenerPort() int {
	reserved := map[int]bool{}
	reserve := func(addr string) {
		if ap, err := netip.ParseAddrPort(addr); err == nil {
			reserved[int(ap.Port())] = true
		}
	}
	for _, p := range a.profiles {
		if p.ID != a.draft.ID {
			for _, raw := range p.Listeners {
				if u, err := url.Parse(raw); err == nil {
					reserve(u.Host)
				}
			}
		}
		reserved[int(p.SOCKS5Port)] = true
		for _, f := range p.Forwards {
			reserve(f.Bind)
		}
		if p.Features.Portal.Enabled {
			reserve(p.Features.Portal.Listen)
		}
	}
	port := 11010
	for reserved[port] {
		port++
	}
	return port
}
