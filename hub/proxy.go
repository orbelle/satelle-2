package hub

import (
	"errors"
	"net"
	"net/http"
)

// ProxyAddress never binds a wildcard. Fly Proxy connects to the guest's
// private IPv4, not its 6PN address. Reject ambiguous interface selection.
func ProxyAddress(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "private" {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return "", err
		}
		host = ""
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if ok && n.IP.To4() != nil && n.IP.IsPrivate() {
				if host != "" {
					return "", errors.New("multiple private IPv4 addresses; specify --addr IP:PORT")
				}
				host = n.IP.String()
			}
		}
	}
	ip := net.ParseIP(host)
	if !ip.IsPrivate() && !ip.IsLoopback() {
		return "", errors.New("--behind-proxy requires a private or loopback IP, never a wildcard or public address")
	}
	return net.JoinHostPort(ip.String(), port), nil
}

// The header is a transport sanity check, not authentication. Only the
// trusted TLS terminator should have network access to this listener.
func BehindProxy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
