package domain

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Features struct {
	DNS       DNS      `json:"dns,omitzero" toml:"dns"`
	AcceptDNS bool     `json:"accept_dns,omitzero" toml:"accept_dns"`
	ExitNode  bool     `json:"enable_exit_node,omitzero" toml:"enable_exit_node"`
	ExitNodes []string `json:"exit_nodes,omitzero" toml:"exit_nodes"`
	Portal    Portal   `json:"vpn_portal_config,omitzero" toml:"vpn_portal_config"`
	Chains    []Chain  `json:"chains,omitzero" toml:"chains"`
	Groups    []string `json:"groups,omitzero" toml:"groups"`
	Members   []string `json:"members,omitzero" toml:"members"`
}

type DNS struct {
	Domain string `json:"domain,omitzero" toml:"domain,omitempty"`
	Zones  []Zone `json:"zone,omitzero" toml:"zone"`
}

type Zone struct {
	Origin  string   `json:"origin,omitzero" toml:"origin"`
	TTL     *uint32  `json:"ttl,omitzero" toml:"ttl,omitempty"`
	Records []Record `json:"records,omitzero" toml:"records"`
}

type Record struct {
	Name  string  `json:"name,omitzero" toml:"name"`
	Type  string  `json:"type,omitzero" toml:"type"`
	Value string  `json:"value,omitzero" toml:"value"`
	TTL   *uint32 `json:"ttl,omitzero" toml:"ttl,omitempty"`
}

type Portal struct {
	Enabled bool     `json:"enabled,omitzero" toml:"enabled"`
	Listen  string   `json:"wireguard_listen,omitzero" toml:"wireguard_listen"`
	Clients []Client `json:"clients,omitzero" toml:"clients"`
}

type Client struct {
	Name   string   `json:"name,omitzero" toml:"name"`
	IP     string   `json:"virtual_ip,omitzero" toml:"virtual_ip"`
	Groups []string `json:"groups,omitzero" toml:"groups"`
}

type Chain struct {
	Name        string `json:"name,omitzero" toml:"name"`
	Direction   int    `json:"chain_type,omitzero" toml:"chain_type"`
	Description string `json:"description,omitzero" toml:"description"`
	Enabled     bool   `json:"enabled,omitzero" toml:"enabled"`
	Default     int    `json:"default_action,omitzero" toml:"default_action"`
	Rules       []Rule `json:"rules,omitzero" toml:"rules"`
}

type Rule struct {
	Name              string   `json:"name,omitzero" toml:"name"`
	Description       string   `json:"description,omitzero" toml:"description"`
	Priority          uint32   `json:"priority,omitzero" toml:"priority"`
	Enabled           bool     `json:"enabled,omitzero" toml:"enabled"`
	Protocol          int      `json:"protocol,omitzero" toml:"protocol"`
	Ports             []string `json:"ports,omitzero" toml:"ports"`
	Sources           []string `json:"source_ips,omitzero" toml:"source_ips"`
	Destinations      []string `json:"destination_ips,omitzero" toml:"destination_ips"`
	SourcePorts       []string `json:"source_ports,omitzero" toml:"source_ports"`
	Action            int      `json:"action,omitzero" toml:"action"`
	Rate              uint32   `json:"rate_limit,omitzero" toml:"rate_limit"`
	Burst             uint32   `json:"burst_limit,omitzero" toml:"burst_limit"`
	Stateful          bool     `json:"stateful,omitzero" toml:"stateful"`
	SourceGroups      []string `json:"source_groups,omitzero" toml:"source_groups"`
	DestinationGroups []string `json:"destination_groups,omitzero" toml:"destination_groups"`
}

func (f Features) Empty() bool {
	return !f.AcceptDNS && !f.ExitNode && !f.Portal.Enabled && f.Portal.Listen == "" && f.DNS.Domain == "" && len(f.ExitNodes)+len(f.Portal.Clients)+len(f.DNS.Zones)+len(f.Chains)+len(f.Groups)+len(f.Members) == 0
}
func (f Features) Clone() Features {
	if f.Empty() {
		return Features{}
	}
	var result Features
	data, _ := json.Marshal(f)
	_ = json.Unmarshal(data, &result)
	return result
}

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validDomain(s string) bool {
	s = strings.TrimSuffix(s, ".")
	if len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !dnsLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func (f Features) DNSError() string {
	if f.DNS.Domain != "" && !validDomain(f.DNS.Domain) {
		return "请输入有效的 DNS 域名，例如 et.net"
	}
	seen := map[string]bool{}
	for _, z := range f.DNS.Zones {
		k := strings.TrimSuffix(strings.ToLower(z.Origin), ".")
		if !validDomain(z.Origin) || seen[k] {
			return "DNS 区域域名无效或重复"
		}
		seen[k] = true
		for _, r := range z.Records {
			if !SafeText(r.Name, 255) || r.Name == "" || !SafeText(r.Value, 2048) || r.Value == "" || !slices.Contains(strings.Fields("A NS CNAME SOA PTR HINFO MX TXT AAAA SRV NAPTR CERT SSHFP TLSA CSYNC SVCB HTTPS OPENPGPKEY CAA ANAME"), r.Type) {
				return "请检查 DNS 记录的名称、类型和值"
			}
			if r.Type == "A" || r.Type == "AAAA" {
				ip, err := netip.ParseAddr(r.Value)
				if err != nil || ip.Zone() != "" || ip.Is4() != (r.Type == "A") {
					return "DNS 地址记录与 IP 类型不符"
				}
			}
		}
	}
	return ""
}
func (f Features) ExitError(self string) string {
	seen := map[netip.Addr]bool{}
	for _, item := range f.ExitNodes {
		a, e := netip.ParseAddr(item)
		if e != nil || a.Zone() != "" || !a.IsGlobalUnicast() || a.Is4In6() || seen[a] || a.String() == strings.Split(self, "/")[0] {
			return "出口请填写其他节点的虚拟 IP，不能重复或包含掩码"
		}
		seen[a] = true
	}
	return ""
}
func validGroups(names, allowed []string) bool {
	for i, n := range names {
		if strings.ContainsAny(n, " ,，\t") || !SafeText(n, 100) || strings.TrimSpace(n) == "" || slices.Contains(names[:i], n) || (allowed != nil && !slices.Contains(allowed, n)) {
			return false
		}
	}
	return true
}
func validRanges(items []string, ports bool) bool {
	for _, item := range items {
		if ports {
			a, b, pair := strings.Cut(item, "-")
			low, e := strconv.ParseUint(a, 10, 16)
			if e != nil {
				return false
			}
			if pair {
				high, e := strconv.ParseUint(b, 10, 16)
				if e != nil || high < low {
					return false
				}
			}
		} else if ip, err := netip.ParseAddr(item); err != nil || ip.Zone() != "" {
			p, e := netip.ParsePrefix(item)
			if e != nil || p != p.Masked() {
				return false
			}
		}
	}
	return true
}
func (f Features) ACLError() string {
	declared := append([]string{}, f.Groups...)
	if !validGroups(f.Groups, nil) || !validGroups(f.Members, declared) {
		return "组名不能为空或重复，本机加入的组需先声明"
	}
	for _, c := range f.Chains {
		if !SafeText(c.Name, 100) || !SafeText(c.Description, 512) || c.Direction < 1 || c.Direction > 3 || c.Default < 0 || c.Default > 2 {
			return "请检查 ACL 链名称、方向和默认动作"
		}
		for _, r := range c.Rules {
			if !SafeText(r.Name, 100) || !SafeText(r.Description, 512) || r.Protocol < 1 || r.Protocol > 5 || r.Action < 0 || r.Action > 2 || r.Priority > 65535 {
				return "请检查 ACL 规则、协议、动作和优先级"
			}
			if !validRanges(r.Sources, false) || !validRanges(r.Destinations, false) {
				return "ACL 地址需为 IP 或规范网段，例如 10.0.0.0/24"
			}
			if !validRanges(r.Ports, true) || !validRanges(r.SourcePorts, true) {
				return "ACL 端口需为 0 至 65535 的整数或范围，例如 8000-8080"
			}
			if !validGroups(r.SourceGroups, declared) || !validGroups(r.DestinationGroups, declared) {
				return "ACL 规则中的组需先声明且不能重复"
			}
		}
	}
	return ""
}
func (f Features) PortalError(self string) string {
	p := f.Portal
	if p.Enabled || p.Listen != "" || len(p.Clients) > 0 {
		addr, err := netip.ParseAddrPort(p.Listen)
		if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || addr.Addr().IsMulticast() {
			return "WireGuard 监听请填写 IP 和端口，例如 0.0.0.0:51820"
		}
	}
	if len(p.Clients) > 64 {
		return "最多配置 64 个 WireGuard 客户端"
	}
	names := map[string]bool{}
	ips := map[netip.Addr]bool{}
	for _, c := range p.Clients {
		if !dnsLabel.MatchString(c.Name) || names[c.Name] {
			return "客户端名称需唯一，限 1 至 63 个英文字母、数字和内部连字符"
		}
		names[c.Name] = true
		net, e := netip.ParsePrefix(c.IP)
		ip := net.Addr()
		if e != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.String() == strings.Split(self, "/")[0] || ips[ip] || ip == net.Masked().Addr() || !net.Contains(ip.Next()) {
			return "客户端需使用未占用的 IPv4 地址和掩码，不能用网络或广播地址"
		}
		ips[ip] = true
		if !validGroups(c.Groups, append([]string{}, f.Groups...)) {
			return "客户端所属的 ACL 组需先声明且不能重复"
		}
	}
	return ""
}
func (f Features) Valid(ip string) bool {
	return f.DNSError() == "" && f.ACLError() == "" && f.ExitError(ip) == "" && f.PortalError(ip) == ""
}
