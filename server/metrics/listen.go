package metrics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

func Addresses(addr string) ([]string, error) {
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	return addresses(addr, ifaces, net.LookupIP)
}

func private(ip net.IP) bool { return ip.IsPrivate() || ip.IsLoopback() }

func addresses(addr string, ifaces []net.Addr, lookup func(string) ([]net.IP, error)) ([]string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("--metrics-addr %q: %w", addr, err)
	}
	var ips []net.IP
	switch {
	case host == "private":
		for _, a := range ifaces {
			if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() {
				ips = append(ips, n.IP)
			}
		}
		if len(ips) == 0 {
			return nil, errors.New("--metrics-addr private: no private address on this machine")
		}
	case net.ParseIP(host) != nil:
		ips = []net.IP{net.ParseIP(host)}
	default:
		if ips, err = lookup(host); err != nil {
			return nil, fmt.Errorf("--metrics-addr %q: %w", addr, err)
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, ip := range ips {
		if !private(ip) {
			return nil, fmt.Errorf("--metrics-addr %q: %s is not a private or loopback address; /metrics is never served publicly", addr, ip)
		}
		if a := net.JoinHostPort(ip.String(), port); !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--metrics-addr %q: no address", addr)
	}
	return out, nil
}

func Serve(ctx context.Context, addr string, handler http.Handler, log io.Writer) (func(), error) {
	addrs, err := Addresses(addr)
	if err != nil {
		return nil, err
	}
	var lns []net.Listener
	closeAll := func() {
		for _, ln := range lns {
			_ = ln.Close()
		}
	}
	for _, a := range addrs {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			closeAll()
			return nil, err
		}
		lns = append(lns, ln)
		fmt.Fprintln(log, "metrics listening on", ln.Addr())
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute}
	for _, ln := range lns {
		go func() { _ = srv.Serve(ln) }()
	}
	stop := func() { _ = srv.Close() }
	go func() { <-ctx.Done(); stop() }()
	return stop, nil
}
