package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// Listen is how a hub binary listens: TLS with a certificate, or a private
// HTTP listener behind a TLS proxy (never plain HTTP without one).
type Listen struct {
	Addr        string
	BehindProxy bool
	Cert, Key   string
}

// Check refuses an incomplete or ambiguous choice of TLS, and a proxy
// address that is not private IPv4, before anything is opened.
func (l Listen) Check() error {
	if (l.Cert == "") != (l.Key == "") {
		return errors.New("--tls-cert and --tls-key go together")
	}
	if l.BehindProxy == (l.Cert != "") {
		return errors.New("choose either --tls-cert and --tls-key or --behind-proxy; refusing plain HTTP without a TLS proxy")
	}
	if l.BehindProxy {
		_, err := ProxyAddresses(l.Addr)
		return err
	}
	return nil
}

// Serve serves handler until ctx ends, announcing each listener on log.
// Behind a proxy it wraps handler in BehindProxy.
func (l Listen) Serve(ctx context.Context, handler http.Handler, log io.Writer) error {
	if err := l.Check(); err != nil {
		return err
	}
	addrs := []string{l.Addr}
	if l.BehindProxy {
		resolved, err := ProxyAddresses(l.Addr)
		if err != nil {
			return err
		}
		addrs = resolved
		handler = BehindProxy(handler)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: time.Minute}
	// Every listener is IPv4-only ("tcp4"): a private IPv4 address never
	// becomes an IPv6 or wildcard socket. All share one handler and stop together.
	network := "tcp"
	if l.BehindProxy {
		network = "tcp4"
	}
	var lns []net.Listener
	for _, a := range addrs {
		ln, err := net.Listen(network, a)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return err
		}
		lns = append(lns, ln)
		fmt.Fprintln(log, "hub listening on", ln.Addr())
	}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	errs := make(chan error, len(lns))
	for _, ln := range lns {
		go func() {
			if l.Cert != "" {
				errs <- srv.ServeTLS(ln, l.Cert, l.Key)
			} else {
				errs <- srv.Serve(ln)
			}
		}()
	}
	err := <-errs
	_ = srv.Close() // one listener ending ends them all
	for range lns[1:] {
		<-errs
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
