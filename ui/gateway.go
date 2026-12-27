package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"easytier.desktop/internal/domain"
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo/ui"
)

const (
	trafficPage = "traffic"
	gatewayPage = "gateway"
)

type trafficDraft struct {
	receive, relay, patterns string
	limitNetworks, relayRPC  bool
}

type forwardDraft struct {
	protocol, port, destination, comment string
}

type servicesDraft struct {
	trafficDraft
	socks    string
	forwards []forwardDraft
}

func servicesFor(p Profile) servicesDraft {
	d := servicesDraft{}
	d.relayRPC = p.Policy.RelayAllRPC
	if p.Policy.Receive != nil {
		d.receive = strconv.FormatInt(*p.Policy.Receive, 10)
	}
	if p.Policy.Relay != nil {
		d.relay = strconv.FormatInt(*p.Policy.Relay, 10)
	}
	if p.Policy.Whitelist != nil {
		d.limitNetworks = true
		d.patterns = strings.ReplaceAll(*p.Policy.Whitelist, " ", "\n")
	}
	if p.SOCKS5Port != 0 {
		d.socks = strconv.Itoa(int(p.SOCKS5Port))
	}
	for _, f := range p.Forwards {
		d.forwards = append(d.forwards, forwardDraft{f.Proto, strings.TrimPrefix(f.Bind, "127.0.0.1:"), f.Destination, f.Comment})
	}
	return d
}

func (d servicesDraft) changed(p Profile) bool {
	old := servicesFor(p)
	return d.trafficDraft != old.trafficDraft || d.socks != old.socks || !slices.Equal(d.forwards, old.forwards)
}

type serviceErrors struct {
	receive, relay, patterns, socks, forward string
	row                                      int
}

func (e serviceErrors) trafficError() string {
	for _, v := range []string{e.receive, e.relay, e.patterns} {
		if v != "" {
			return v
		}
	}
	return ""
}
func (e serviceErrors) gatewayError() string {
	if e.socks != "" {
		return e.socks
	}
	return e.forward
}

func rate(s string) (*int64, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, ""
	}
	n, err := strconv.ParseUint(s, 10, 63)
	if err != nil {
		return nil, "请填写非负整数，或留空不限速"
	}
	if n == 0 {
		return nil, ""
	}
	return new(int64(n)), ""
}

func (d servicesDraft) apply(p *Profile) (e serviceErrors) {
	p.Policy = domain.TrafficPolicy{RelayAllRPC: d.relayRPC}
	p.Policy.Receive, e.receive = rate(d.receive)
	p.Policy.Relay, e.relay = rate(d.relay)
	if d.limitNetworks {
		p.Policy.Whitelist = new(strings.Join(splitLines(d.patterns), " "))
		if !p.Policy.Valid() {
			e.patterns = "最多 32 个名称，每个不超过 100 字节"
		}
	}
	p.SOCKS5Port = 0
	p.Forwards = nil
	if s := strings.TrimSpace(d.socks); s != "" {
		port, ok := domain.LocalPort("127.0.0.1:" + s)
		if !ok {
			e.socks = "请输入 1024 至 65535 的端口"
		} else {
			p.SOCKS5Port = port
			if !p.ValidGateway() {
				e.socks = "端口与 TCP 监听冲突"
			}
		}
	}
	for i, f := range d.forwards {
		r := domain.PortForward{Comment: f.comment, Proto: f.protocol, Bind: "127.0.0.1:" + strings.TrimSpace(f.port), Destination: strings.TrimSpace(f.destination)}
		p.Forwards = append(p.Forwards, r)
		if !domain.SafeText(r.Comment, 256) {
			e.forward = "备注不能换行，最多 256 字节"
		} else if _, ok := domain.LocalPort(r.Bind); !ok {
			e.forward = "本机端口须为 1024 至 65535"
		} else if !domain.ValidDestination(r.Destination) {
			e.forward = "目标应为 IPv4 和端口，例如 10.144.0.2:80"
		} else if !p.ValidGateway() && e.socks == "" {
			e.forward = "本机端口与同协议的监听、代理或其他规则冲突"
		}
		if e.forward != "" {
			e.row = i
			e.forward = fmt.Sprintf("第 %d 条 · %s", i+1, e.forward)
			break
		}
	}
	return e
}

func (a *App) trafficEditor(c *ui.Context, e serviceErrors, panel func(func()), pair func(func(), func())) {
	d := &a.services
	panel(func() {
		section(c, "带宽限制", "单位为字节/秒（B/s），留空或填 0 不限速。1 MiB/s = 1048576 B/s。")
		input := func(key, label string, v *string, msg string) func() {
			return func() {
				form.Input(c.Key(key), v, form.InputOptions{Label: label, FullWidth: true, Disabled: a.busy, Placeholder: "不限速", Error: msg})
			}
		}
		pair(input("rate-rx", "本网络接收上限", &d.receive, e.receive), input("rate-relay", "其他网络中转上限", &d.relay, e.relay))
	})
	panel(func() {
		section(c, "中转网络白名单", "控制本机为哪些网络中转。名称支持 * 和 ? 通配符，不影响本机的对端列表。")
		form.Switch(c.Key("whitelist"), form.SwitchOptions{Label: "只为指定网络中转", On: &d.limitNetworks, Disabled: a.busy})
		if d.limitNetworks {
			form.TextArea(c.Key("relay-networks"), &d.patterns, form.TextAreaOptions{Label: "每行一个网络名称或匹配模式，留空不允许其他网络中转", FullWidth: true, MinLines: 3, MaxLines: 6, Placeholder: "office-*\nteam-01", Disabled: a.busy, Error: e.patterns})
		}
		form.Switch(c.Key("relay-rpc"), form.SwitchOptions{Label: "允许转发所有节点的 RPC", Description: "允许白名单外的网络通过本机交换连接协商信息。", On: &d.relayRPC, Disabled: a.busy})
	})
}

func (a *App) gatewayEditor(c *ui.Context, e serviceErrors, panel func(func())) {
	d := &a.services
	panel(func() {
		if a.importText != "" && (a.original.SOCKS5Port != 0 || len(a.original.Forwards) > 0) {
			confirmed := !a.reviewGateway
			form.Switch(c.Key("review-gateway"), form.SwitchOptions{On: &confirmed, Label: "已核对导入的本机代理和转发规则", Disabled: a.busy, OnChange: func(v bool) { a.reviewGateway = !v }})
		}
		section(c, "SOCKS5 代理", "让本机应用通过 EasyTier 访问虚拟网络。只监听 127.0.0.1，留空关闭。")
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "127.0.0.1").FontSize(14).Bold()
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				form.Input(c.Key("socks-port"), &d.socks, form.InputOptions{FullWidth: true, Disabled: a.busy, Placeholder: "本机端口，例如 1080", Error: e.socks})
			})
			if d.socks == "" {
				if action(c, "socks-default", "使用 1080", kit.ButtonOutline, nil, a.busy) {
					d.socks = "1080"
				}
			} else if action(c, "socks-clear", "关闭代理", kit.ButtonOutline, nil, a.busy) {
				d.socks = ""
			}
		})
	})
	panel(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "端口转发").FontSize(16).Bold()
			ui.Textf(c, "%d / %d", len(d.forwards), domain.MaxForwards).FontSize(12).TextColor(c.Theme().TextMuted)
			ui.Spacer(c)
			if action(c, "add-forward", "新增规则", kit.ButtonOutline, lucide.Plus(), a.busy || len(d.forwards) >= domain.MaxForwards) {
				d.forwards = append(d.forwards, forwardDraft{protocol: "tcp"})
			}
		})
		kit.CardDescription(c, "将本机 127.0.0.1 的端口转发到虚拟网络中的设备。连接网络后生效。")
		if len(d.forwards) == 0 {
			ui.Text(c, "暂无规则。例如，把本机 TCP 8080 转发到 10.144.0.2:80。").FontSize(13).TextColor(c.Theme().TextMuted)
		}
		remove := -1
		for i := range d.forwards {
			f := &d.forwards[i]
			key := "forward-" + strconv.Itoa(i)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				for _, proto := range []string{"tcp", "udp"} {
					variant := kit.ButtonOutline
					if proto == f.protocol {
						variant = kit.ButtonPrimary
					}
					if action(c, key+proto, strings.ToUpper(proto), variant, nil, a.busy) {
						f.protocol = proto
					}
				}
				ui.Column(c).Width(112).Children(func() {
					form.Input(c.Key(key+"-bind"), &f.port, form.InputOptions{FullWidth: true, Placeholder: "本机端口", Disabled: a.busy})
				})
				if stacked(c) {
					ui.Spacer(c)
				} else {
					ui.Text(c, "→").FontSize(16)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						form.Input(c.Key(key+"-dst"), &f.destination, form.InputOptions{FullWidth: true, Placeholder: "目标 IPv4:端口", Disabled: a.busy})
					})
				}
				if action(c, key+"-delete", "移除", kit.ButtonGhost, lucide.Trash2(), a.busy) {
					remove = i
				}
			})
			if stacked(c) {
				form.Input(c.Key(key+"-dst"), &f.destination, form.InputOptions{FullWidth: true, Placeholder: "目标 IPv4:端口", Disabled: a.busy})
			}
			form.Input(c.Key(key+"-comment"), &f.comment, form.InputOptions{FullWidth: true, Placeholder: "备注（选填），例如办公室 NAS", Disabled: a.busy})
			if e.forward != "" && e.row == i && (a.submitted || f.port != "" || f.destination != "") {
				ui.Text(c, e.forward).FontSize(12).TextColor(c.Theme().Danger)
			}
		}
		if remove >= 0 {
			d.forwards = slices.Delete(d.forwards, remove, remove+1)
		}
	})
}
