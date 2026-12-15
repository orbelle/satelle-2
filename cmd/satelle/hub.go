package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
)

const readBudget = 2 * time.Second

func staleRead(age time.Duration, err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("refresh exceeded the %s read budget", readBudget)
	}
	return fmt.Sprintf("satelle: reading STALE replica (age %s): %v; run satelle sync to retry", age.Round(time.Millisecond), err)
}

type joinedReader struct {
	*replica.Store
	stale    atomic.Bool
	watching bool
}

func openReader(dir string) (*joinedReader, error) {
	s, err := replica.Open(dir)
	if err != nil {
		return nil, err
	}
	return &joinedReader{Store: s}, nil
}

func (j *joinedReader) Snapshot() (*factory.State, error) {
	if j.watching {
		return j.Store.Snapshot()
	}
	err := j.Refresh(readBudget, false)
	j.stale.Store(err != nil)
	if err != nil {
		age, _ := j.Age()
		fmt.Fprintln(os.Stderr, staleRead(age, err))
	}
	return j.Store.Snapshot()
}

func (j *joinedReader) health() frame.Hub {
	age, ok := j.Age()
	return frame.Hub{OK: ok && !j.stale.Load(), AgeMS: age.Milliseconds()}
}

func (j *joinedReader) Do(string, factory.Command) (factory.Result, error) {
	return factory.Result{}, errors.New("read-only view")
}

// Explicit --hub reads have no durable replica. Check the snapshot before
// rendering it; --actor can constrain a token, never choose its identity.
type directReader struct {
	ctx       context.Context
	client    *hub.Client
	principal string
	first     *factory.State
}

func directHub(ctx context.Context, url, path, actor string) (*directReader, string, error) {
	if path == "" {
		return nil, "", errors.New("--hub requires --token-file")
	}
	token, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	c, err := hub.NewClient(url, strings.TrimSpace(string(token)))
	if err != nil {
		return nil, "", err
	}
	d := &directReader{ctx: ctx, client: c, principal: actor}
	d.first, err = d.Snapshot()
	return d, d.principal, err
}
func (d *directReader) Snapshot() (*factory.State, error) {
	if d.first != nil {
		s := d.first
		d.first = nil
		return s, nil
	}
	rep, err := d.client.Snapshot(d.ctx)
	if err != nil {
		return nil, err
	}
	if err := factory.VerifyReplica(rep.State); err != nil {
		return nil, err
	}
	if rep.Position != hub.At(rep.State) {
		return nil, hub.ErrDiverged
	}
	if d.principal != "" && d.principal != rep.Principal {
		return nil, errors.New("actor does not match hub token")
	}
	d.principal = rep.Principal
	return rep.State, nil
}
func (d *directReader) Do(string, factory.Command) (factory.Result, error) {
	return factory.Result{}, errors.New("join a replica for writes")
}

const hubUsage = "usage: satelle hub serve [--addr HOST:PORT] [--data DIR] (--tls-cert FILE --tls-key FILE | --behind-proxy) | hub token add PRINCIPAL|rm ID|ls [--data DIR] | hub seed URL --token-file FILE [--ca FILE] | hub join URL --token-file FILE [--ca FILE] | sync | pull [--reset]"

func hubCommand(ctx context.Context, op string, args []string, g globals) error {
	if op != "hub" {
		reset := op == "pull" && len(args) == 1 && args[0] == "--reset"
		if !reset && len(args) != 0 {
			return errors.New(hubUsage)
		}
		if g.dir == "" {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			if p, _, ok := worktree.ReadPointer(cwd); ok {
				g.dir = filepath.Join(p.Project, "runtime")
			}
		}
		dir, _, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		if reset {
			if os.Getenv("SATELLE_ITEM") != "" {
				return refused(errors.New("pull --reset requires a person"))
			}
			err = replica.Reset(ctx, dir)
		} else {
			var s *replica.Store
			s, err = replica.Open(dir)
			if err == nil {
				err = s.Sync(ctx, false)
			}
		}
		if err != nil {
			return refused(err)
		}
		return printSync(dir)
	}
	if len(args) == 0 {
		return errors.New(hubUsage)
	}
	if (args[0] == "join" || args[0] == "seed") && len(args) > 1 && !strings.HasPrefix(strings.ToLower(args[1]), "https://") {
		return errors.New("hub join and seed require HTTPS")
	}
	switch args[0] {
	case "seed":
		if len(args) < 3 {
			return errors.New(hubUsage)
		}
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("hub seed requires the local owner"))
		}
		fs := flag.NewFlagSet("hub seed", flag.ContinueOnError)
		path := fs.String("token-file", "", "deployment seed token file")
		ca := fs.String("ca", "", "private CA certificate file")
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 || *path == "" {
			return errors.New(hubUsage)
		}
		token, err := os.ReadFile(*path)
		if err != nil {
			return err
		}
		client, err := hub.NewClientCA(args[1], strings.TrimSpace(string(token)), *ca)
		if err != nil {
			return err
		}
		f, _, err := hubFactory(g.dir)
		if err != nil {
			return err
		}
		actor, err := principalForOSUser(f)
		if err != nil {
			return refused(err)
		}
		pos, err := client.Seed(ctx, f, actor)
		if err != nil {
			return refused(err)
		}
		fmt.Printf("seeded %s at %d %s; local writer retired; join with the owner token\n", pos.Hub, pos.Head.Seq, pos.Head.Hash)
		return nil
	case "join":
		if len(args) < 3 || g.actor != "" {
			return errors.New(hubUsage)
		}
		fs := flag.NewFlagSet("hub join", flag.ContinueOnError)
		token := fs.String("token", "", "machine bearer")
		tokenFile := fs.String("token-file", "", "machine bearer file")
		ca := fs.String("ca", "", "private CA certificate file")
		if fs.Parse(args[2:]) != nil || (*token == "") == (*tokenFile == "") || fs.NArg() != 0 {
			return errors.New(hubUsage)
		}
		if *tokenFile != "" {
			data, err := os.ReadFile(*tokenFile)
			if err != nil {
				return err
			}
			*token = strings.TrimSpace(string(data))
		}
		dir := g.dir
		if dir == "" {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			project, err := findProject(cwd)
			if err != nil {
				return err
			}
			if project == "" {
				return errors.New("join in a control checkout with .satelle; run satelle init for a new project")
			}
			dir = filepath.Join(project, "runtime")
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		if err := checkJoinPaths(abs); err != nil {
			return err
		}
		if err := replica.JoinCA(ctx, abs, args[1], *token, *ca); err != nil {
			return err
		}
		return printSync(abs)
	case "token":
		if len(args) < 2 {
			return errors.New(hubUsage)
		}
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("token administration requires a person with role owner"))
		}
		target := ""
		rest := args[2:]
		switch args[1] {
		case "add", "rm":
			if len(rest) == 0 {
				return errors.New(hubUsage)
			}
			target, rest = rest[0], rest[1:]
		case "ls":
		default:
			return errors.New(hubUsage)
		}
		fs := flag.NewFlagSet("hub token", flag.ContinueOnError)
		data := fs.String("data", g.dir, "hub store")
		if fs.Parse(rest) != nil || fs.NArg() != 0 {
			return errors.New(hubUsage)
		}
		dir, _, err := ledgerPaths(*data)
		if err != nil {
			return err
		}
		f, actor, err := openLedger(dir, "")
		if err != nil {
			return err
		}
		result, err := f.Tokens(actor, args[1], target)
		if err != nil {
			return refused(err)
		}
		if result.Token != "" {
			fmt.Println(result.Token)
		}
		for _, t := range result.Tokens {
			fmt.Println(t.ID, t.Principal)
		}
		return nil
	case "serve":
		return serveHub(ctx, args[1:], g.dir)
	default:
		return errors.New(hubUsage)
	}
}

// Never place a machine secret in a tracked path. init and a normal clone
// already carry these ignores; refuse broken or incomplete installations.
func checkJoinPaths(dir string) error {
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return errors.New("runtime must be a real directory")
	}
	project := filepath.Dir(dir)
	for _, p := range []string{filepath.Join(project, "hub.local.toml"), filepath.Join(dir, "hub.token")} {
		if err := exec.Command("git", "-C", project, "check-ignore", "-q", "--", p).Run(); err != nil {
			return fmt.Errorf("%s must be Git-ignored before joining; check .satelle/.gitignore", p)
		}
	}
	return nil
}

func printSync(dir string) error {
	s, err := replica.Snapshot(dir)
	if err != nil {
		return err
	}
	p := hub.At(s)
	fmt.Printf("%s synced at %d %s\n", p.Hub, p.Head.Seq, p.Head.Hash)
	return nil
}

func hubFactory(dir string) (*factory.Factory, string, error) {
	dir, project, err := ledgerPaths(dir)
	if err != nil {
		return nil, "", err
	}
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return nil, "", errors.New("a replica cannot serve or seed")
	}
	f, err := factory.Open(dir)
	if err != nil {
		return nil, "", fmt.Errorf("hub needs an existing satelle init runtime: %w", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, "", err
	}
	if !s.Blank || len(s.Authority) == 0 {
		return nil, "", errors.New("hub needs a schema 3 ledger with an owner")
	}
	return f, project, nil
}

func serveHub(ctx context.Context, args []string, dir string) error {
	fs := flag.NewFlagSet("hub serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:27652", "listen address")
	fs.StringVar(&dir, "data", dir, "existing hub store directory")
	proxy := fs.Bool("behind-proxy", false, "private HTTP listener behind a TLS proxy")
	cert := fs.String("tls-cert", "", "TLS certificate")
	key := fs.String("tls-key", "", "TLS private key")
	if fs.Parse(args) != nil || fs.NArg() != 0 || (*cert == "") != (*key == "") {
		return errors.New(hubUsage)
	}
	if *proxy == (*cert != "") {
		return errors.New("choose either --tls-cert and --tls-key or --behind-proxy; refusing plain HTTP without a TLS proxy")
	}
	addrs := []string{*addr}
	if *proxy {
		resolved, err := hub.ProxyAddresses(*addr)
		if err != nil {
			return err
		}
		addrs = resolved
	}
	handler, err := hostedHandler(dir)
	if err != nil {
		return err
	}
	if *proxy {
		handler = hub.BehindProxy(handler)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: time.Minute}
	// Every listener is IPv4-only ("tcp4"): a private IPv4 address never
	// becomes an IPv6 or wildcard socket. All share one handler and stop together.
	network := "tcp"
	if *proxy {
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
		fmt.Fprintln(os.Stderr, "hub listening on", ln.Addr())
	}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	errs := make(chan error, len(lns))
	for _, ln := range lns {
		go func() {
			if *cert != "" {
				errs <- srv.ServeTLS(ln, *cert, *key)
			} else {
				errs <- srv.Serve(ln)
			}
		}()
	}
	err = <-errs
	_ = srv.Close() // one listener ending ends them all
	for range lns[1:] {
		<-errs
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func hostedHandler(dir string) (http.Handler, error) {
	h := hub.Server{Intake: func(ctx context.Context, f *factory.Factory, id string) error { return gate.Intake(ctx, f, "", id) }}
	if dir != "" {
		mounted := filepath.Join(dir, "authority")
		if _, err := os.Lstat(mounted); err == nil {
			dir = mounted
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		} else if _, err := os.Lstat(filepath.Join(dir, "state.json")); errors.Is(err, os.ErrNotExist) {
			return hub.EmptyVolume(dir, os.Getenv("SATELLE_SEED_TOKEN"), h)
		}
	}
	f, project, err := hubFactory(dir)
	if err != nil {
		return nil, err
	}
	if target, err := f.RetiredTo(); err != nil {
		return nil, err
	} else if target != "" {
		return nil, errors.New("local writer retired; join the hosted hub")
	}
	h.Factory = f
	if project != "" {
		h.Checkout = filepath.Dir(project)
		h.Policy = func(rev string) factory.PolicySource { return appliedSource(filepath.Dir(project), rev, nil) }
		h.Intake = func(ctx context.Context, f *factory.Factory, id string) error {
			return gate.Intake(ctx, f, filepath.Dir(project), id)
		}
	}
	return h, nil
}
