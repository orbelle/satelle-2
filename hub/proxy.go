package hub

import (
	"errors"
	"net"
	"net/http"
)

// ProxyAddresses resolves a --behind-proxy listen address to the IPv4
// addresses to bind, one listener each. Fly's documentation says Fly Proxy
// "reaches services through a private IPv4 address on each VM", and a machine
// carries several of them next to its 6PN IPv6 address, so "private:PORT"
// means every private IPv4 address of this machine and nothing else. It never
// yields an IPv6, wildcard or public address.
func ProxyAddresses(addr string) ([]string, error) {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	return proxyAddresses(addr, ifaces)
}

func proxyAddresses(addr string, ifaces []net.Addr) ([]string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host == "private" {
		var out []string
		seen := map[string]bool{}
		for _, a := range ifaces {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() || seen[n.IP.String()] {
				continue
			}
			seen[n.IP.String()] = true
			out = append(out, net.JoinHostPort(n.IP.String(), port))
		}
		if len(out) == 0 {
			return nil, errors.New("--behind-proxy: no private IPv4 address on this machine; specify --addr IP:PORT")
		}
		return out, nil
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return nil, errors.New("--behind-proxy requires a private or loopback IPv4 address, never a wildcard, public or IPv6 address")
	}
	return []string{net.JoinHostPort(ip.String(), port)}, nil
}

// The header is a transport sanity check, not authentication. Only the
// trusted TLS terminator should have network access to this listener.
func BehindProxy(next http.Handler) http.Handler { return behindProxy(next, false) }

func BehindProxyServingHealth(next http.Handler) http.Handler { return behindProxy(next, true) }

func behindProxy(next http.Handler, servesHealth bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if servesHealth && (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		proto := r.Header.Values("X-Forwarded-Proto")
		if len(proto) != 1 || proto[0] != "https" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
