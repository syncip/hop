package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Address ranges of Cloudflare's proxies (https://www.cloudflare.com/ips/).
var cloudflareNets = mustPrefixes(
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
)

func mustPrefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// ParseProxies reads a comma-separated list of addresses and networks.
func ParseProxies(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, v := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		if a, err := netip.ParseAddr(v); err == nil {
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return nil, fmt.Errorf("ungültige Proxy-Adresse %q", v)
		}
		out = append(out, p)
	}
	return out, nil
}

func inNets(a netip.Addr, nets []netip.Prefix) bool {
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// clientIP returns the address used to limit failed logins. Behind a proxy all
// connections come from the proxy, so the real client has to be taken from the
// headers. These are only believed as far as they were written by known proxies:
// loopback and private addresses (Caddy, cloudflared, Docker), Cloudflare and
// Config.TrustedProxies. X-Forwarded-For is therefore read from right to left.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; ; i-- {
		addr = addr.Unmap().WithZone("")
		if inNets(addr, cloudflareNets) {
			if a, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); err == nil {
				addr = a.Unmap().WithZone("")
				break
			}
		} else if !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() && !inNets(addr, s.cfg.TrustedProxies) {
			break
		}
		if i < 0 {
			break
		}
		next, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = next
	}
	if addr.Is6() { // one household usually owns a whole /64
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
