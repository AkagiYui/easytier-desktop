package domain

import (
	"net/netip"
	"runtime"
)

// NetworkFlags contains only options exposed by both portable cores.
// The zero value keeps the original profile defaults.
type NetworkFlags struct {
	SingleThread     bool   `json:"single_thread,omitempty" toml:"-"`
	ThreadCount      uint32 `json:"multi_thread_count,omitempty" toml:"multi_thread_count,omitempty"`
	Compression      string `json:"data_compress_algo,omitempty" toml:"data_compress_algo,omitempty"`
	UDPFEC           bool   `json:"enable_udp_fec,omitempty" toml:"enable_udp_fec,omitempty"`
	KCPFEC           bool   `json:"enable_udp_fec_kcp,omitempty" toml:"enable_udp_fec_kcp,omitempty"`
	QUICFEC          bool   `json:"enable_udp_fec_quic,omitempty" toml:"enable_udp_fec_quic,omitempty"`
	KCPProxy         bool   `json:"enable_kcp_proxy,omitempty" toml:"enable_kcp_proxy,omitempty"`
	QUICProxy        bool   `json:"enable_quic_proxy,omitempty" toml:"enable_quic_proxy,omitempty"`
	DisableKCPInput  bool   `json:"disable_kcp_input,omitempty" toml:"disable_kcp_input,omitempty"`
	DisableQUICInput bool   `json:"disable_quic_input,omitempty" toml:"disable_quic_input,omitempty"`
	MTU              uint32 `json:"mtu,omitempty" toml:"mtu,omitempty"`
	LatencyFirst     bool   `json:"latency_first,omitempty" toml:"latency_first,omitempty"`
	PrivateMode      bool   `json:"private_mode,omitempty" toml:"private_mode,omitempty"`
	DisableP2P       bool   `json:"disable_p2p,omitempty" toml:"disable_p2p,omitempty"`
	LazyP2P          bool   `json:"lazy_p2p,omitempty" toml:"lazy_p2p,omitempty"`
	P2POnly          bool   `json:"p2p_only,omitempty" toml:"p2p_only,omitempty"`
	NeedP2P          bool   `json:"need_p2p,omitempty" toml:"need_p2p,omitempty"`
	EnableTCP        bool   `json:"enable_tcp_hole_punching,omitempty" toml:"-"`
	UseSmoltcp       bool   `json:"use_smoltcp,omitempty" toml:"use_smoltcp,omitempty"`
	SystemForward    bool   `json:"proxy_forward_by_system,omitempty" toml:"proxy_forward_by_system,omitempty"`
	Broadcast        bool   `json:"enable_udp_broadcast_relay,omitempty" toml:"enable_udp_broadcast_relay,omitempty"`
	DisableUDP       bool   `json:"disable_udp_hole_punching,omitempty" toml:"disable_udp_hole_punching,omitempty"`
	DisableSym       bool   `json:"disable_sym_hole_punching,omitempty" toml:"disable_sym_hole_punching,omitempty"`
	DisableRelayData bool   `json:"disable_relay_data,omitempty" toml:"disable_relay_data,omitempty"`
	PreferUDP        bool   `json:"prefer_udp,omitempty" toml:"-"`
	DisableIPv6      bool   `json:"disable_ipv6,omitempty" toml:"-"`
	NoBindDevice     bool   `json:"no_bind_device,omitempty" toml:"-"`
}

func ValidMTU(n uint32) bool { return n >= 400 && n <= 1500 }

func (f NetworkFlags) Valid() bool {
	if f.ThreadCount == 1 || f.ThreadCount > 64 {
		return false
	}
	if (f.Compression != "" && f.Compression != "Zstd" && f.Compression != "Lzo") || (f.KCPProxy && f.QUICProxy) {
		return false
	}
	return (!f.Broadcast || runtime.GOOS == "windows") && !(f.SystemForward && f.UseSmoltcp) && (f.MTU == 0 || ValidMTU(f.MTU)) &&
		!(f.DisableP2P && (f.LazyP2P || f.P2POnly || f.NeedP2P)) &&
		!(f.LazyP2P && f.P2POnly)
}

// PrivateSubnet permits only canonical prefixes wholly in RFC 1918 space.
// A host in a private range alone does not ensure the entire route is private.
func PrivateSubnet(s string) bool {
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p != p.Masked() {
		return false
	}
	switch p.Addr().As4()[0] {
	case 10:
		return p.Bits() >= 8
	case 172:
		return p.Bits() >= 12
	case 192:
		return p.Bits() >= 16
	}
	return false
}

func ValidSubnets(list []string) bool {
	if len(list) > 16 {
		return false
	}
	for i, s := range list {
		if !PrivateSubnet(s) {
			return false
		}
		if SubnetsOverlap(list[i:i+1], list[:i]) {
			return false
		}
	}
	return true
}

// SubnetsOverlap checks validated inbound and outbound network lists.
func SubnetsOverlap(left, right []string) bool {
	for _, a := range left {
		p, _ := netip.ParsePrefix(a)
		for _, b := range right {
			q, _ := netip.ParsePrefix(b)
			if p.Overlaps(q) {
				return true
			}
		}
	}
	return false
}
