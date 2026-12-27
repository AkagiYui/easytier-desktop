package domain

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// Nil means use the core default. An explicit empty whitelist
// must survive a save and re-open.
type TrafficPolicy struct {
	Receive     *int64  `json:"instance_recv_bps_limit,omitempty" toml:"instance_recv_bps_limit,omitempty"`
	Relay       *int64  `json:"foreign_relay_bps_limit,omitempty" toml:"foreign_relay_bps_limit,omitempty"`
	Whitelist   *string `json:"relay_network_whitelist,omitempty" toml:"relay_network_whitelist,omitempty"`
	RelayAllRPC bool    `json:"relay_all_peer_rpc,omitempty" toml:"relay_all_peer_rpc,omitempty"`
}

func (t TrafficPolicy) Clone() TrafficPolicy {
	if t.Receive != nil {
		t.Receive = new(*t.Receive)
	}
	if t.Relay != nil {
		t.Relay = new(*t.Relay)
	}
	if t.Whitelist != nil {
		t.Whitelist = new(*t.Whitelist)
	}
	return t
}

func (t TrafficPolicy) Valid() bool {
	if (t.Receive != nil && *t.Receive <= 0) || (t.Relay != nil && *t.Relay <= 0) {
		return false
	}
	if t.Whitelist == nil || *t.Whitelist == "" {
		return true
	}
	fields := strings.Split(*t.Whitelist, " ")
	if len(fields) > 32 {
		return false
	}
	for _, s := range fields {
		if s == "" || !SafeText(s, 100) || strings.IndexFunc(s, unicode.IsSpace) >= 0 {
			return false
		}
	}
	return true
}

type PortForward struct {
	Comment     string `json:"comment,omitempty" toml:"comment,omitempty"`
	Proto       string `json:"proto" toml:"proto"`
	Bind        string `json:"bind_addr" toml:"bind_addr"`
	Destination string `json:"dst_addr" toml:"dst_addr"`
}

const MaxForwards = 16

// Only expose local gateways to applications on this machine.
func LocalPort(bind string) (uint16, bool) {
	a, err := netip.ParseAddrPort(bind)
	return a.Port(), err == nil && a.Addr() == netip.AddrFrom4([4]byte{127, 0, 0, 1}) && a.Port() >= 1024 && a.String() == bind
}

func ValidDestination(s string) bool {
	a, err := netip.ParseAddrPort(s)
	return err == nil && a.Addr().Is4() && a.Addr().IsGlobalUnicast() && a.Port() != 0 && a.String() == s
}

func (p Profile) ValidGateway() bool {
	if len(p.Forwards) > MaxForwards || p.SOCKS5Port != 0 && p.SOCKS5Port < 1024 {
		return false
	}
	used := map[string]bool{}
	for _, raw := range p.Listeners {
		u, err := url.Parse(raw)
		if err != nil {
			return false
		}
		if u.Hostname() == "127.0.0.1" || u.Hostname() == "0.0.0.0" {
			proto := u.Scheme
			switch proto {
			case "ws", "wss":
				proto = "tcp"
			case "quic", "wg":
				proto = "udp"
			}
			used[proto+u.Port()] = true
		}
	}
	reserve := func(proto string, port uint16) bool {
		key := proto + strconv.Itoa(int(port))
		if used[key] {
			return false
		}
		used[key] = true
		return true
	}
	if p.SOCKS5Port != 0 && !reserve("tcp", p.SOCKS5Port) {
		return false
	}
	for _, f := range p.Forwards {
		n, ok := LocalPort(f.Bind)
		if !SafeText(f.Comment, 256) || !ok || (f.Proto != "tcp" && f.Proto != "udp") || !ValidDestination(f.Destination) || !reserve(f.Proto, n) {
			return false
		}
	}
	return true
}
