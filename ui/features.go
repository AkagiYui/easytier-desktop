package desktop

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"easytier.desktop/internal/domain"
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo/ui"
)

const featuresPage = "features"
const (
	dnsTab = iota
	aclTab
	portalTab
	exitTab
)

var featureTabs = []string{"Magic DNS", "访问控制 ACL", "WireGuard 门户", "出口节点"}

type featureDraft struct {
	dns, exit, portal, useExit     bool
	suffix, nodes, listen, members string
	clients                        []clientDraft
	groups                         []groupDraft
	zones                          []zoneDraft
	chains                         []chainDraft
}
type clientDraft struct{ name, ip, groups string }
type groupDraft struct{ name, secret string }
type zoneDraft struct {
	origin, ttl string
	records     []recordDraft
}
type recordDraft struct{ name, kind, value, ttl string }
type chainDraft struct {
	chain domain.Chain
	rules []ruleDraft
}
type ruleDraft struct {
	rule                                                                                 domain.Rule
	priority, ports, source, destination, sourcePorts, rate, burst, srcGroups, dstGroups string
}

func csv(items []string) string { return strings.Join(items, ", ") }
func items(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\n' || r == '\t' })
}
func number(n uint32) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatUint(uint64(n), 10)
}
func ttlText(n *uint32) string {
	if n == nil {
		return ""
	}
	return strconv.FormatUint(uint64(*n), 10)
}
func featuresFor(f domain.Features) featureDraft {
	d := featureDraft{dns: f.AcceptDNS, exit: f.ExitNode, portal: f.Portal.Enabled, useExit: len(f.ExitNodes) > 0, suffix: f.DNS.Domain, nodes: strings.Join(f.ExitNodes, "\n"), listen: f.Portal.Listen, members: csv(f.Members)}
	for _, c := range f.Portal.Clients {
		d.clients = append(d.clients, clientDraft{c.Name, c.IP, csv(c.Groups)})
	}
	for _, n := range f.Groups {
		d.groups = append(d.groups, groupDraft{name: n})
	}
	for _, z := range f.DNS.Zones {
		v := zoneDraft{origin: z.Origin, ttl: ttlText(z.TTL)}
		for _, r := range z.Records {
			v.records = append(v.records, recordDraft{r.Name, r.Type, r.Value, ttlText(r.TTL)})
		}
		d.zones = append(d.zones, v)
	}
	for _, c := range f.Chains {
		v := chainDraft{chain: c}
		v.chain.Rules = nil
		for _, r := range c.Rules {
			v.rules = append(v.rules, ruleDraft{r, number(r.Priority), csv(r.Ports), csv(r.Sources), csv(r.Destinations), csv(r.SourcePorts), number(r.Rate), number(r.Burst), csv(r.SourceGroups), csv(r.DestinationGroups)})
		}
		d.chains = append(d.chains, v)
	}
	return d
}
func (d featureDraft) changed(p Profile) bool { return !reflect.DeepEqual(d, featuresFor(p.Features)) }
func (d featureDraft) groupKeys() map[string]string {
	result := map[string]string{}
	for _, g := range d.groups {
		if g.secret != "" {
			result[strings.TrimSpace(g.name)] = g.secret
		}
	}
	return result
}

type featureErrors [4]string

func (e featureErrors) first() (int, string) {
	for i, s := range e {
		if s != "" {
			return i, s
		}
	}
	return 0, ""
}
func (d featureDraft) apply(p *Profile, original Profile) (e featureErrors) {
	parse := func(text string, tab int, label string) uint32 {
		text = strings.TrimSpace(text)
		if text == "" {
			return 0
		}
		n, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			e[tab] = label + " 需填写非负整数"
		}
		return uint32(n)
	}
	ttl := func(s string) *uint32 {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return new(parse(s, dnsTab, "TTL"))
	}
	f := domain.Features{AcceptDNS: d.dns, ExitNode: d.exit, Members: items(d.members)}
	f.DNS.Domain = strings.TrimSpace(d.suffix)
	for _, z := range d.zones {
		dz := domain.Zone{Origin: strings.TrimSpace(z.origin), TTL: ttl(z.ttl)}
		for _, r := range z.records {
			dz.Records = append(dz.Records, domain.Record{Name: strings.TrimSpace(r.name), Type: strings.ToUpper(strings.TrimSpace(r.kind)), Value: r.value, TTL: ttl(r.ttl)})
		}
		f.DNS.Zones = append(f.DNS.Zones, dz)
	}
	if d.useExit {
		f.ExitNodes = splitLines(d.nodes)
		if len(f.ExitNodes) == 0 {
			e[exitTab] = "请填写至少一个出口节点，或关闭使用出口"
		}
	}
	f.Portal = domain.Portal{Enabled: d.portal, Listen: strings.TrimSpace(d.listen)}
	for _, c := range d.clients {
		f.Portal.Clients = append(f.Portal.Clients, domain.Client{Name: strings.TrimSpace(c.name), IP: strings.TrimSpace(c.ip), Groups: items(c.groups)})
	}
	for _, g := range d.groups {
		n := strings.TrimSpace(g.name)
		if n == "" || strings.ContainsAny(n, " ,，\t") || !domain.SafeText(g.secret, 256) || (g.secret == "" && !slices.Contains(original.Features.Groups, n)) {
			e[aclTab] = "请为新组填写名称和组密钥，名称不能含空格或逗号"
		}
		f.Groups = append(f.Groups, n)
	}
	for _, v := range d.chains {
		c := v.chain
		c.Rules = nil
		for _, x := range v.rules {
			r := x.rule
			r.Priority = parse(x.priority, aclTab, "优先级")
			r.Rate = parse(x.rate, aclTab, "速率")
			r.Burst = parse(x.burst, aclTab, "突发量")
			r.Ports = items(x.ports)
			r.SourcePorts = items(x.sourcePorts)
			r.Sources = items(x.source)
			r.Destinations = items(x.destination)
			r.SourceGroups = items(x.srcGroups)
			r.DestinationGroups = items(x.dstGroups)
			c.Rules = append(c.Rules, r)
		}
		f.Chains = append(f.Chains, c)
	}
	for i, msg := range []string{f.DNSError(), f.ACLError(), f.PortalError(p.IPv4), f.ExitError(p.IPv4)} {
		if e[i] == "" {
			e[i] = msg
		}
	}
	p.Features = f
	return
}

func (a *App) featureEditor(c *ui.Context, e draftErrors, panel func(func()), pair func(func(), func())) {
	d := &a.features
	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for i, name := range featureTabs {
			variant := kit.ButtonGhost
			if i == a.featureTab {
				variant = kit.ButtonPrimary
			}
			if action(c, "feature-"+name, name, variant, nil, a.busy) {
				a.featureTab = i
			}
		}
	})
	if msg := e.features[a.featureTab]; msg != "" {
		ui.Text(c, msg).FontSize(13).TextColor(c.Theme().Danger)
	}
	hint := func(text string) { ui.Text(c, text).FontSize(13).TextColor(c.Theme().TextMuted) }
	input := func(key, label, placeholder string, v *string) func() {
		return func() {
			form.Input(c.Key(key), v, form.InputOptions{FullWidth: true, Label: label, Placeholder: placeholder, Disabled: a.busy})
		}
	}
	toggle := func(key, label, help string, v *bool) {
		form.Switch(c.Key(key), form.SwitchOptions{On: v, Label: label, Description: help, Size: form.SwitchSmall, Disabled: a.busy})
	}
	add := func(key, label string) bool { return action(c, key, label, kit.ButtonOutline, lucide.Plus(), a.busy) }
	remove := func(key, label string) bool { return action(c, key, label, kit.ButtonGhost, lucide.Trash2(), a.busy) }
	heading := func(label string) { ui.Text(c, label).FontSize(16).Bold() }
	bar := func(title string, buttons func()) {
		if stacked(c) {
			heading(title)
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(6).Children(buttons)
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() { heading(title); ui.Spacer(c); buttons() })
	}
	switch a.featureTab {
	case exitTab:
		panel(func() {
			toggle("exit-server", "允许本机作为出口节点", "其他设备可以借用本机访问外部网络。仅对可信网络开启。", &d.exit)
			hint("请确认本机有外网访问权限，并按需用 ACL 限制转发。")
		})
		panel(func() {
			toggle("exit-use", "使用其他出口节点", "按顺序选择可用的出口。对外流量可能经该设备转发。", &d.useExit)
			form.TextArea(c.Key("exit-ips"), &d.nodes, form.TextAreaOptions{FullWidth: true, Label: "出口节点虚拟 IP · 每行一个，优先级从高到低", MinLines: 3, MaxLines: 6, Placeholder: "10.144.0.1\n10.144.0.2", Disabled: a.busy || !d.useExit})
			hint("请填写 EasyTier 网络内的地址。保存后重新连接生效。")
		})
	case dnsTab:
		panel(func() {
			toggle("dns-on", "启用 Magic DNS", "连接后由系统解析网络内的设备名和自定义记录。", &d.dns)
			input("dns-domain", "网络域名", "et.net（默认）", &d.suffix)()
			name := strings.TrimSpace(a.draft.Hostname)
			if name == "" {
				name = "my-device"
			}
			suffix := strings.TrimSuffix(strings.TrimSpace(d.suffix), ".")
			if suffix == "" {
				suffix = "et.net"
			}
			hint("连接后可尝试访问 " + name + "." + suffix + "。请选择与现有 DNS 不冲突的域名。")
		})
		panel(func() {
			bar("自定义 DNS 区域", func() {
				if add("new-zone", "添加区域") {
					d.zones = append(d.zones, zoneDraft{records: []recordDraft{{kind: "A"}}})
				}
			})
			if len(d.zones) == 0 {
				hint("可选。为服务添加 A、AAAA、CNAME、TXT、SRV 等记录。")
			}
		})
		for i := range d.zones {
			z := &d.zones[i]
			key := fmt.Sprintf("zone-%d-", i)
			drop := false
			panel(func() {
				bar(fmt.Sprintf("区域 %d", i+1), func() {
					if add(key+"add", "添加记录") {
						z.records = append(z.records, recordDraft{kind: "A"})
					}
					drop = remove(key+"del", "删除区域")
				})
				pair(input(key+"origin", "域名", "office.test", &z.origin), input(key+"ttl", "区域 TTL（秒）", "留空使用默认值", &z.ttl))
				for j := range z.records {
					r := &z.records[j]
					id := fmt.Sprintf("%sr%d", key, j)
					del := false
					bar(fmt.Sprintf("记录 %d", j+1), func() { del = remove(id+"del", "删除记录") })
					pair(input(id+"name", "主机记录", "nas 或 @", &r.name), input(id+"kind", "记录类型", "A", &r.kind))
					pair(input(id+"value", "记录值", "10.144.0.2", &r.value), input(id+"ttl", "TTL（秒）", "继承区域设置", &r.ttl))
					if del {
						z.records = slices.Delete(z.records, j, j+1)
						break
					}
				}
			})
			if drop {
				d.zones = slices.Delete(d.zones, i, i+1)
				break
			}
		}
	case portalTab:
		panel(func() {
			toggle("portal-enable", "WireGuard VPN 门户", "允许使用 WireGuard 的设备接入此虚拟网络。", &d.portal)
			if d.portal && d.listen == "" && !a.portalInitialized {
				d.listen = "0.0.0.0:51820"
				a.portalInitialized = true
			}
			input("portal-listen", "UDP 监听地址", "0.0.0.0:51820", &d.listen)()
			hint("0.0.0.0 会监听所有 IPv4 接口。门户私钥自动生成，随配置安全保存。")
		})
		panel(func() {
			bar(fmt.Sprintf("客户端 · %d / 64", len(d.clients)), func() {
				if len(d.clients) < 64 && add("new-client", "添加客户端") {
					d.clients = append(d.clients, clientDraft{})
				}
			})
			hint("保存并连接后可导出含客户端私钥的 .conf 文件。请妥善保管，并核对 Endpoint。")
		})
		for i := range d.clients {
			x := &d.clients[i]
			key := fmt.Sprintf("client-%d-", i)
			drop := false
			panel(func() {
				bar(fmt.Sprintf("客户端 %d", i+1), func() {
					if action(c, key+"export", "导出 .conf", kit.ButtonOutline, lucide.Download(), !d.portal || !a.editingActive() || a.dirty() || a.busy) {
						a.exportPortal(x.name)
					}
					drop = remove(key+"del", "删除")
				})
				pair(input(key+"name", "客户端名称", "phone", &x.name), input(key+"ip", "虚拟 IPv4 与掩码", "10.144.0.3/24", &x.ip))
				input(key+"groups", "所属 ACL 组", "可选，多个组用逗号分隔", &x.groups)()
			})
			if drop {
				d.clients = slices.Delete(d.clients, i, i+1)
				break
			}
		}
	case aclTab:

		choices := func(key, label string, labels []string, n *int, base int) func() {
			return func() {
				ui.Text(c, label).FontSize(13).Bold()
				ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
					for i, t := range labels {
						variant := kit.ButtonOutline
						if *n == i+base {
							variant = kit.ButtonPrimary
						}
						if action(c, key+t, t, variant, nil, a.busy) {
							*n = i + base
						}
					}
				})
			}
		}
		actions := []string{"跳过", "允许", "丢弃"}
		panel(func() {
			bar("访问控制", func() {
				if add("add-chain", "添加规则链") {
					d.chains = append(d.chains, chainDraft{chain: domain.Chain{Direction: 1, Default: 1, Enabled: true, Name: fmt.Sprintf("chain-%d", len(d.chains)+1)}})
				}
				if add("add-group", "添加组") {
					d.groups = append(d.groups, groupDraft{})
				}
			})
			hint("数字越大优先级越高。地址、端口、组支持逗号分隔，留空匹配全部。")
			if len(d.groups) > 0 {
				for i := range d.groups {
					g := &d.groups[i]
					id := fmt.Sprintf("group-%d", i)
					drop := false
					bar(fmt.Sprintf("组 %d", i+1), func() { drop = remove(id+"del", "删除组") })
					pair(input(id+"name", "组名", "staff", &g.name), func() {
						form.PasswordField(c.Key(id+"key"), &g.secret, form.PasswordFieldOptions{FullWidth: true, Label: "组密钥", Placeholder: "已有组留空保留原值", Disabled: a.busy})
					})
					if drop {
						d.groups = slices.Delete(d.groups, i, i+1)
						break
					}
				}
			}
			if len(d.groups) > 0 || d.members != "" {
				input("members", "本机加入的组", "staff, admin", &d.members)()
			}
		})
		for i := range d.chains {
			v := &d.chains[i]
			ch := &v.chain
			key := fmt.Sprintf("chain-%d-", i)
			drop := false
			panel(func() {
				bar(fmt.Sprintf("规则链 %d · %d 条规则", i+1, len(v.rules)), func() {
					toggle(key+"on", "启用", "", &ch.Enabled)
					if add(key+"add", "添加规则") {
						v.rules = append(v.rules, ruleDraft{rule: domain.Rule{Name: fmt.Sprintf("rule-%d", len(v.rules)+1), Protocol: 5, Enabled: true, Action: 1}, priority: "100"})
					}
					drop = remove(key+"del", "删除链")
				})
				pair(input(key+"name", "链名称", "inbound", &ch.Name), input(key+"desc", "说明", "可选", &ch.Description))
				pair(choices(key+"dir", "流量方向", []string{"入站", "出站", "转发"}, &ch.Direction, 1), choices(key+"default", "未命中时", actions, &ch.Default, 0))
			})
			if drop {
				d.chains = slices.Delete(d.chains, i, i+1)
				break
			}
			for j := range v.rules {
				x := &v.rules[j]
				r := &x.rule
				id := fmt.Sprintf("%sr%d-", key, j)
				del := false
				panel(func() {
					bar(fmt.Sprintf("规则 %d.%d", i+1, j+1), func() {
						toggle(id+"on", "启用", "", &r.Enabled)
						toggle(id+"state", "连接跟踪", "", &r.Stateful)
						del = remove(id+"del", "删除规则")
					})
					pair(input(id+"name", "规则名称", "allow-ssh", &r.Name), input(id+"priority", "优先级（0 – 65535）", "0", &x.priority))
					choices(id+"proto", "协议", []string{"TCP", "UDP", "ICMP", "ICMPv6", "任意"}, &r.Protocol, 1)()
					pair(choices(id+"action", "命中动作", actions, &r.Action, 0), input(id+"desc", "说明", "可选", &r.Description))
					pair(input(id+"src", "源 IP 或网段", "10.144.0.0/24", &x.source), input(id+"dst", "目标 IP 或网段", "10.144.0.1", &x.destination))
					pair(input(id+"sport", "源端口", "任意", &x.sourcePorts), input(id+"port", "目标端口", "22, 80, 8000-8080", &x.ports))
					pair(input(id+"sg", "源组", "任意", &x.srcGroups), input(id+"dg", "目标组", "任意", &x.dstGroups))
					pair(input(id+"rate", "速率限制（包/秒）", "0 表示不限速", &x.rate), input(id+"burst", "突发量（包）", "0", &x.burst))
				})
				if del {
					v.rules = slices.Delete(v.rules, j, j+1)
					break
				}
			}
		}
	}
}
func onOff(b bool) string {
	if b {
		return "开"
	}
	return "关"
}
