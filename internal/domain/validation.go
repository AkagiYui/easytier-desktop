package domain

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

// ValidVirtualIPv4 checks a manually assigned address in the editor and helper.
func ValidVirtualIPv4(value string) bool {
	if strings.Contains(value, "/") {
		prefix, err := netip.ParsePrefix(value)
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 31 {
			return false
		}
		value = prefix.Addr().String()
	}
	ip := net.ParseIP(value)
	return ip != nil && ip.To4() != nil && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast()
}

// SafeText checks the encoded length and forbidden characters of a profile value.
func SafeText(s string, max int) bool {
	return utf8.ValidString(s) && len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}

// ValidEndpoint accepts the transports in the portable build. Listeners require a literal IP.
func ValidEndpoint(s string, listener bool) bool {
	if len(s) > 300 {
		return false
	}
	u, e := url.Parse(s)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "tcp", "udp", "ws", "wss", "wg", "quic":
	default:
		return false
	}
	host, port, e := net.SplitHostPort(u.Host)
	if e != nil || host == "" || port == "" {
		return false
	}
	for _, c := range port {
		if c < '0' || c > '9' {
			return false
		}
	}
	var n int
	if _, e = fmt.Sscanf(port, "%d", &n); e != nil || n < 1 || n > 65535 {
		return false
	}
	if listener && net.ParseIP(host) == nil {
		return false
	}
	return !strings.ContainsAny(host, "\x00\r\n ")
}
