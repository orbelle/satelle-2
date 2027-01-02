package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
)

const (
	machineSetting = "FLY_MACHINE_ID"
	patience       = 5 * time.Second
)

type Program struct {
	Name    string
	Version string
	Commit  string
	Usage   string
	Address string
	Open    func(ctx context.Context, s *Service) (Work, error)
}

type Work struct {
	Handler   http.Handler
	Elsewhere func(name string) bool
	Known     func(context.Context) (int, error)
	Tell      func(context.Context, cloud.Copy) error
	Close     func()
}

type Service struct {
	Report *Report
	Log    cloud.Log
}

func (p Program) Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := p.Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", p.Name, err)
		os.Exit(1)
	}
}

func (p Program) Run(ctx context.Context, args []string, out, logs io.Writer) error {
	if len(args) == 0 {
		return errors.New(p.Usage)
	}
	switch args[0] {
	case "serve":
		return p.serve(ctx, args[1:], logs)
	case "version":
		line := p.Name + " version " + p.Version
		if commit := p.commit(); commit != "" {
			line += " commit " + commit
		}
		_, err := fmt.Fprintln(out, line)
		return err
	}
	return errors.New(p.Usage)
}

func (p Program) commit() string {
	if p.Commit != "" {
		return p.Commit
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}

func (p Program) serve(ctx context.Context, args []string, logs io.Writer) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", p.Address, "")
	proxy := flags.Bool("behind-proxy", false, "")
	metrics := flags.String("metrics-addr", "", "")
	drain := flags.Duration("drain", 25*time.Second, "")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *drain <= 0 {
		return errors.New(p.Usage)
	}
	public, err := addresses(*addr, func(ip net.IP) bool { return ip.IsLoopback() || *proxy && ip.To4() != nil && ip.IsPrivate() })
	if err != nil {
		return fmt.Errorf("--addr %s: %w; a private one needs --behind-proxy", *addr, err)
	}
	var private []string
	if *metrics != "" {
		if private, err = addresses(*metrics, func(ip net.IP) bool { return ip.IsLoopback() || ip.IsPrivate() }); err != nil {
			return fmt.Errorf("--metrics-addr %s: %w", *metrics, err)
		}
	}
	started, kept := time.Now(), newDiary(p.Name, logs)
	s := &Service{Report: NewReport(p.Name), Log: kept}
	work, err := p.Open(ctx, s)
	if err != nil {
		return err
	}
	defer work.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+cloud.HealthPath, p.health(work.Known, s.Log))
	handler := s.Report.Watch(through(mux, work, *proxy))
	servers := []*http.Server{{Handler: handler}, {Handler: metricsOnly(s.Report)}}
	ended := make(chan error, len(public)+len(private))
	at := ""
	for i, addrs := range [][]string{public, private} {
		srv := servers[i]
		srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout = 10*time.Second, time.Minute, 2*time.Minute
		srv.ErrorLog = log.New(kept, "", 0)
		defer srv.Close()
		for _, a := range addrs {
			ln, err := net.Listen("tcp", a)
			if err != nil {
				return err
			}
			s.Log.Printf("%s listening on %s", []cloud.Own{"requests", "metrics"}[i], cloud.Own(ln.Addr().String()))
			at = cmp.Or(at, ln.Addr().String())
			go func() { ended <- srv.Serve(ln) }()
		}
	}
	if work.Tell != nil {
		t := &teller{Program: p, diary: kept, report: s.Report, work: work, id: copyID(at), started: started}
		running, stop := context.WithCancel(ctx)
		var telling sync.WaitGroup
		telling.Go(func() { t.run(running) })
		defer func() {
			stop()
			telling.Wait()
			t.tell(context.Background(), lastMoment)
		}()
	}
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
	}
	s.Log.Printf("stopping: the requests in flight have %s", *drain)
	stopping, cancel := context.WithTimeout(context.Background(), *drain)
	defer cancel()
	if err := servers[0].Shutdown(stopping); err != nil {
		s.Log.Printf("requests were still in flight and were cut")
	}
	return nil
}

func copyID(at string) string {
	if id := os.Getenv(machineSetting); id != "" {
		return id
	}
	name, _ := os.Hostname()
	return strings.TrimSpace(name + " " + at)
}

func through(own *http.ServeMux, work Work, proxy bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.HealthPath && (work.Elsewhere == nil || !work.Elsewhere(r.Host)) {
			own.ServeHTTP(w, r)
			return
		}
		if proto := r.Header.Values("X-Forwarded-Proto"); proxy && (len(proto) != 1 || proto[0] != "https") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		work.Handler.ServeHTTP(w, r)
	})
}

func metricsOnly(report *Report) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", report)
	return mux
}

func (p Program) stands(ctx context.Context, known func(context.Context) (int, error)) (cloud.Health, error) {
	at, err := known(ctx)
	return cloud.Health{Name: p.Name, Version: p.Version, Commit: p.commit(), Machine: os.Getenv(machineSetting), Database: err == nil, Schema: at}, err
}

func (p Program) health(known func(context.Context) (int, error), log cloud.Log) http.HandlerFunc {
	var fault atomic.Value
	fault.Store("")
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), patience)
		defer cancel()
		now := ""
		h, err := p.stands(ctx, known)
		if err != nil && r.Context().Err() != nil {
			log.Printf("a health check ended because its asker went away")
			return
		}
		if err != nil {
			Fail(r.Context(), err)
			now = err.Error()
		}
		if was := fault.Swap(now); was != now && now != "" {
			log.Printf("the database is not ready: %v", err)
		} else if was != now {
			log.Printf("the database is ready")
		}
		status := http.StatusOK
		if !h.Database {
			status = http.StatusServiceUnavailable
		}
		Write(w, status, h)
	}
}

func addresses(addr string, may func(net.IP) bool) ([]string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != "private" {
		if ip := net.ParseIP(host); ip == nil || !may(ip) {
			return nil, errors.New("it is not a loopback or private address that may be used here")
		}
		return []string{addr}, nil
	}
	all, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var found []string
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() && may(n.IP) {
			found = append(found, net.JoinHostPort(n.IP.String(), port))
		}
	}
	if len(found) == 0 {
		return nil, errors.New("this machine has no private address that may be used here")
	}
	return found, nil
}

func Write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func WriteText(w http.ResponseWriter, status int, text []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	w.Write(text)
}

type Do func(w http.ResponseWriter, r *http.Request) error

func (s *Service) Handle(do Do, show func(w http.ResponseWriter, r *http.Request, f cloud.Fault)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := do(w, r)
		if err == nil {
			return
		}
		var f cloud.Fault
		if !errors.As(err, &f) {
			s.Log.Printf("%s failed: %v", cloud.Own(r.Pattern), err)
			Fail(r.Context(), err)
			f = cloud.Fault{Status: http.StatusInternalServerError, Text: "the service failed, and its log says why"}
		}
		show(w, r, f)
	})
}

func (s *Service) Machine(do Do) http.Handler {
	return s.Handle(do, func(w http.ResponseWriter, _ *http.Request, f cloud.Fault) { Write(w, f.Status, f) })
}

func Read(w http.ResponseWriter, r *http.Request, most int64, into any) error {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, most)).Decode(into)
	var large *http.MaxBytesError
	if errors.As(err, &large) {
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "the request is larger than %d bytes", most)
	}
	if err != nil {
		return cloud.Refuse(http.StatusBadRequest, "the request cannot be read")
	}
	return nil
}

func Bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token
}

func Setting(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", fmt.Errorf("%s is not set", name)
	}
	return value, nil
}

func (s *Service) AllOf(without cloud.Own, settings map[string]*string) bool {
	var missing []string
	for name, into := range settings {
		if *into = strings.TrimSpace(os.Getenv(name)); *into == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 && len(missing) != len(settings) {
		slices.Sort(missing)
		s.Log.Printf("%s: not set is %s", without, cloud.Own(strings.Join(missing, ", ")))
	}
	return len(missing) == 0
}

func (s *Service) OpenContents(prefix string, without cloud.Own) (*blob.Store, error) {
	var b blob.Settings
	endpoint := prefix + "ENDPOINT"
	if !s.AllOf(without, map[string]*string{prefix + "BUCKET": &b.Bucket, endpoint: &b.Endpoint, prefix + "ACCESS_KEY_ID": &b.KeyID, prefix + "SECRET_ACCESS_KEY": &b.Secret}) {
		return nil, nil
	}
	var err error
	if b.Endpoint, err = Origin(endpoint); err != nil {
		return nil, err
	}
	return blob.New(b)
}

func Origin(name string) (string, error) {
	value, err := Setting(name)
	if err != nil {
		return "", err
	}
	origin, err := cloud.Origin(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return origin, nil
}
