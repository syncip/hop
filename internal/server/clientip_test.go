package server

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	proxies, err := ParseProxies("198.51.100.7, 203.0.113.0/28")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseProxies("quatsch"); err == nil {
		t.Fatal("invalid proxy accepted")
	}
	s := &Server{cfg: Config{TrustedProxies: proxies}}
	for _, c := range []struct{ name, peer, xff, cf, want string }{
		{"direct", "8.8.8.8:1", "", "", "8.8.8.8"},
		{"direct, forged headers", "8.8.8.8:1", "1.2.3.4", "1.2.3.4", "8.8.8.8"},
		{"caddy", "127.0.0.1:1", "8.8.8.8", "", "8.8.8.8"},
		{"caddy, forged headers", "127.0.0.1:1", "1.2.3.4, 8.8.8.8", "1.2.3.4", "8.8.8.8"},
		{"cloudflare tunnel in docker", "172.18.0.3:1", "8.8.8.8", "8.8.8.8", "8.8.8.8"},
		{"cloudflare to docker port", "172.68.1.1:1", "8.8.8.8", "8.8.8.8", "8.8.8.8"},
		{"cloudflare via docker gateway", "172.17.0.1:1", "1.2.3.4, 8.8.8.8", "8.8.8.8", "8.8.8.8"},
		{"cloudflare, then caddy", "172.18.0.2:1", "172.68.1.1", "8.8.8.8", "8.8.8.8"},
		{"cloudflare, then caddy that keeps the list", "172.18.0.2:1", "8.8.8.8, 172.68.1.1", "", "8.8.8.8"},
		{"configured proxy", "198.51.100.7:1", "8.8.8.8", "", "8.8.8.8"},
		{"private client", "127.0.0.1:1", "192.168.1.5", "", "192.168.1.5"},
		{"proxy without headers", "172.18.0.2:1", "", "", "172.18.0.2"},
		{"garbage", "127.0.0.1:1", "unknown", "", "127.0.0.1"},
		{"ipv6 network", "[::1]:1", "2a02:8000:1:2:3:4:5:6", "", "2a02:8000:1:2::/64"},
		{"ipv4 in ipv6", "[::ffff:127.0.0.1]:1", "::ffff:8.8.8.8", "", "8.8.8.8"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.cf != "" {
			r.Header.Set("CF-Connecting-IP", c.cf)
		}
		if got := s.clientIP(r); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

// Wrong keys from one address must not lock out others behind the same proxy.
func TestLockoutIsPerClient(t *testing.T) {
	ts, _, anna := setup(t)
	get := func(key, ip string) int {
		r, _ := do(t, "GET", ts.URL+"/api/v1/items", key, "", "X-Forwarded-For", ip)
		return r.StatusCode
	}
	for i := 0; i < 20; i++ {
		get("falsch", "8.8.8.8")
	}
	if c := get("falsch", "8.8.8.8"); c != 429 {
		t.Fatalf("attacker: got %d, want 429", c)
	}
	if c := get(anna, "9.9.9.9"); c != 200 {
		t.Fatalf("other client: got %d, want 200", c)
	}
}
