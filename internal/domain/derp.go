package domain

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxPeers = 128

func HasDERP(peers []string) bool {
	for _, s := range peers {
		if strings.HasPrefix(strings.ToLower(s), "derp://") {
			return true
		}
	}
	return false
}

func DERPHost(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// DERPKey canonicalizes the default TLS port for map deduplication.
func DERPKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || u.Scheme != "derp" || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(raw, "?#%") || u.Path != "" && u.Path != "/" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if net.ParseIP(host) == nil && !DERPHost(host) {
		return ""
	}
	port := 443
	if u.Port() != "" {
		port, err = strconv.Atoi(u.Port())
		if err != nil || port <= 0 || port > 65535 {
			return ""
		}
	}
	return "derp://" + net.JoinHostPort(host, strconv.Itoa(port))
}

// Match the identity constraints in 2.7.2's validate_derp_settings.
func ValidDERPName(name string) bool {
	name = strings.TrimSpace(name)
	switch strings.ToLower(name) {
	case "default", "easytier", "mesh", "network", "test", "vpn":
		return false
	}
	n := utf8.RuneCountInString(name)
	return n >= 3 && n <= 64
}
func ValidDERPSecret(s string) bool {
	if len(s) < 16 || strings.TrimSpace(s) == "" {
		return false
	}
	var kinds int
	for _, r := range s {
		switch {
		case unicode.IsLower(r):
			kinds |= 1
		case unicode.IsUpper(r):
			kinds |= 2
		case unicode.IsNumber(r):
			kinds |= 4
		default:
			kinds |= 8
		}
	}
	return kinds&(kinds-1) != 0
}
