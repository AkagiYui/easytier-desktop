package service

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"easytier.desktop/internal/domain"
)

type binding struct {
	protocol string
	address  netip.AddrPort
}

func bindings(p domain.Profile) []binding {
	var out []binding
	add := func(proto, addr string) {
		ap, err := netip.ParseAddrPort(addr)
		if err != nil {
			return
		}
		switch proto {
		case "ws", "wss":
			proto = "tcp"
		case "wg", "quic":
			proto = "udp"
		}
		out = append(out, binding{proto, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())})
	}
	for _, raw := range p.Listeners {
		if u, err := url.Parse(raw); err == nil {
			add(u.Scheme, u.Host)
		}
	}
	if p.SOCKS5Port != 0 {
		add("tcp", fmt.Sprintf("127.0.0.1:%d", p.SOCKS5Port))
	}
	for _, f := range p.Forwards {
		add(f.Proto, f.Bind)
	}
	if p.Features.Portal.Enabled {
		add("udp", p.Features.Portal.Listen)
	}
	return out
}

func prefixes(p domain.Profile) []string {
	routes := append([]string{}, p.Routes...)
	routes = append(routes, p.ProxyNetworks...)
	if p.IPv4 != "" {
		addr := p.IPv4
		if !strings.Contains(addr, "/") {
			addr += "/24"
		}
		routes = append(routes, addr)
	}
	return routes
}

func resourceConflict(a, b domain.Profile) string {
	left, right := bindings(a), bindings(b)
	for _, x := range left {
		for _, y := range right {
			if x.protocol != y.protocol || x.address.Port() != y.address.Port() {
				continue
			}
			u, v := x.address.Addr(), y.address.Addr()
			if u == v || u.IsUnspecified() || v.IsUnspecified() {
				return fmt.Sprintf("%s 端口 %d 已被其他网络占用，请调整监听或转发端口", strings.ToUpper(x.protocol), x.address.Port())
			}
		}
	}
	if domain.SubnetsOverlap(prefixes(a), prefixes(b)) {
		return "虚拟网段或路由与其他网络重叠，请调整地址或路由"
	}
	if len(a.Features.ExitNodes) > 0 && len(b.Features.ExitNodes) > 0 {
		return "已有网络使用出口节点，请检查默认路由"
	}
	if a.Features.AcceptDNS && b.Features.AcceptDNS && a.Features.DNS.Domain != "" && strings.EqualFold(a.Features.DNS.Domain, b.Features.DNS.Domain) {
		return "其他网络已接管相同的 DNS 域名"
	}
	return ""
}

// Retain the last confirmed DHCP address across temporary sampling errors.
func (n *networkRuntime) reservationLocked() domain.Profile {
	p := n.profile
	if n.assigned != "" {
		p.IPv4 = n.assigned
	}
	return p
}

func (s *Service) conflictLocked(p domain.Profile) string {
	for id, n := range s.networks {
		if p.ID == id || !n.busyLocked() {
			continue
		}
		other := n.reservationLocked()
		if reason := resourceConflict(p, other); reason != "" {
			return reason
		}
		if n.retiring != nil {
			if reason := resourceConflict(p, *n.retiring); reason != "" {
				return reason
			}
		}
	}
	return ""
}

func (s *Service) addressConflictLocked(p domain.Profile, ip string) string {
	if ip == "" || s.opts.NoTUN {
		return ""
	}
	p.IPv4 = ip
	return s.conflictLocked(p)
}
