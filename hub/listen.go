package hub

import (
	"cmp"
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
	Drain       time.Duration

	ServesHealth bool
}

const DefaultDrain = 25 * time.Second

type drainKey struct{}

func Draining(ctx context.Context) <-chan struct{} {
	ch, _ := ctx.Value(drainKey{}).(chan struct{})
	return ch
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
		handler = behindProxy(handler, l.ServesHealth)
	}
	draining := make(chan struct{})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: time.Minute,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.Background(), drainKey{}, draining)
		}}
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
	var err error
	waiting := len(lns)
	select {
	case <-ctx.Done():
	case err = <-errs:
		waiting--
	}
	drain := cmp.Or(l.Drain, DefaultDrain)
	fmt.Fprintf(log, "hub draining: no new request, up to %s for those in flight\n", drain)
	close(draining)
	shut, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	if serr := srv.Shutdown(shut); serr != nil {
		fmt.Fprintf(log, "hub drain time %s passed: the requests still open are cut\n", drain)
		_ = srv.Close()
	}
	for range waiting {
		<-errs
	}
	fmt.Fprintln(log, "hub stopped")
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
