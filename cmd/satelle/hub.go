package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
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
	runtime  string
	held     *factory.State
	sessions sessionProbe
}

type sessionProbe struct{ tail, seen uint64 }

func (p *sessionProbe) probe(log factory.ObservationLog) (uint64, error) {
	if log == nil {
		return 0, nil
	}
	tail, _, err := log.ObservationTail()
	if err != nil || tail == p.tail {
		return p.seen, err
	}
	if tail < p.tail {
		p.tail, p.seen = 0, 0
	}
	err = log.ScanObservations(factory.ObsMatch{After: p.tail, Ops: []string{factory.OpSessionSeen}}, func(o factory.ObsLine) bool {
		p.seen = o.N
		return true
	})
	if err == nil {
		p.tail = tail
	}
	return p.seen, err
}

func openReader(dir string) (*joinedReader, error) {
	s, err := replica.Open(dir)
	if err != nil {
		return nil, err
	}
	return &joinedReader{Store: s, runtime: dir}, nil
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

func (j *joinedReader) current() (*factory.State, error) {
	s, err := j.atHead()
	if err != nil || s == nil {
		return s, err
	}
	x, err := j.Expiries()
	if err != nil {
		return nil, err
	}
	return factory.Overlaid(s, x), nil
}

func (j *joinedReader) atHead() (*factory.State, error) {
	at, err := j.Store.Head()
	if err == nil && j.held != nil && hub.At(j.held).Head == at.Head {
		return j.held, nil
	}
	var s *factory.State
	if j.Local != nil {
		s, err = factory.View(j.Local).Current()
	} else {
		s, err = j.Snapshot()
	}
	j.held = s
	return s, err
}

func (j *joinedReader) health() frame.Hub {
	age, ok := j.Age()
	h := frame.Hub{OK: ok && !j.stale.Load(), AgeMS: age.Milliseconds()}
	if since, down := driver.UnreachableSince(j.runtime); down {
		h.OK, h.UnreachableSince, h.Held = false, since.UTC().Format(time.RFC3339), driver.HeldThroughOutage(j.runtime)
	}
	if l, ok := driver.HubLatencyIn(j.runtime); ok && l.Slow() {
		h.SlowMedianMS = l.MedianMS
	}
	return h
}

func (j *joinedReader) stopped(reported *factory.StoppedSpell, primary *frame.Primary) *factory.StoppedSpell {
	if sp := driver.StoppedSpellIn(j.runtime); sp != nil {
		return sp
	}
	if host, _ := os.Hostname(); primary != nil && primary.Host == host {
		return nil
	}
	return reported
}

func (j *joinedReader) observe(f *frame.Frame) {
	f.Hub = j.health()
	f.Stopped = j.stopped(f.Stopped, f.Primary)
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
	at        atomic.Uint64
}

func directHub(ctx context.Context, url, path, actor string) (*directReader, string, error) {
	var c *hub.Client
	if path == "" {
		var err error
		if c, _, err = hub.SignInClient(url, actor, ""); err != nil {
			if errors.Is(err, hub.ErrNotSignedIn) {
				return nil, "", fmt.Errorf("%w; sign in with satelle login %s or pass --token-file", err, hub.HubURL(url))
			}
			return nil, "", err
		}
	} else {
		token, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		if c, err = hub.NewClient(url, strings.TrimSpace(string(token))); err != nil {
			return nil, "", err
		}
	}
	d := &directReader{ctx: ctx, client: c, principal: actor}
	var err error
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
	d.at.Store(rep.State.Sequence)
	return factory.Overlaid(rep.State, rep.Expiries), nil
}

func (d *directReader) follow(ctx context.Context, changed func()) {
	after := d.at.Load()
	var expiries factory.Expiries
	var retry time.Duration
	for ctx.Err() == nil {
		rep, err := d.client.Events(ctx, after, int(replica.PollWait/time.Second))
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			retry = min(max(2*retry, replica.RetryFirst), replica.RetryLast)
			changed()
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
			continue
		}
		retry = 0
		renewed := !reflect.DeepEqual(rep.Expiries, expiries)
		expiries = rep.Expiries
		if rep.Head.Seq != after || renewed {
			after = rep.Head.Seq
			changed()
		}
	}
}
func (d *directReader) Do(string, factory.Command) (factory.Result, error) {
	return factory.Result{}, errors.New("join a replica for writes")
}

const hubUsage = "usage: satelle hub serve [--addr HOST:PORT] [--data DIR] (--tls-cert FILE --tls-key FILE | --behind-proxy) | hub token add PRINCIPAL|rm ID|ls [--data DIR] | hub seed URL [--check] [--replace-blank | --replace-unseeded] [--token-file FILE] [--ca FILE] | hub unseed --restore | hub init URL [--ca FILE] | hub join URL --token-file FILE [--ca FILE] | hub grants ls | hub grants rm ID | hub invite PRINCIPAL --person --roles R,... | hub members ls | hub members rm PRINCIPAL | sync | pull [--reset]"

func hubCommand(ctx context.Context, op string, args []string, g globals) error {
	if op != "hub" {
		reset := op == "pull" && len(args) == 1 && args[0] == "--reset"
		if !reset && len(args) != 0 {
			return errors.New(hubUsage)
		}
		dir, _, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		if reset {
			if os.Getenv("SATELLE_ITEM") != "" {
				return refused(errors.New("pull --reset requires a person"))
			}
			if err := personAct("pull --reset", "a person"); err != nil {
				return err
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
	if (args[0] == "join" || args[0] == "seed" || args[0] == "init") && len(args) > 1 && !strings.HasPrefix(strings.ToLower(args[1]), "https://") {
		return errors.New("hub join, seed and init require HTTPS")
	}
	switch args[0] {
	case "init":
		if len(args) < 2 {
			return errors.New(hubUsage)
		}
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("hub init requires the pending owner, a person"))
		}
		if err := personAct("hub init", "the pending owner, "+ownerPerson); err != nil {
			return err
		}
		fs := flag.NewFlagSet("hub init", flag.ContinueOnError)
		ca := fs.String("ca", "", "private CA certificate file")
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
			return errors.New(hubUsage)
		}
		return hubInit(ctx, args[1], *ca)
	case "seed":
		if len(args) < 2 {
			return errors.New(hubUsage)
		}
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("hub seed requires the local owner"))
		}
		if err := personAct("hub seed", ownerPerson); err != nil {
			return err
		}
		fs := flag.NewFlagSet("hub seed", flag.ContinueOnError)
		path := fs.String("token-file", "", "deployment seed token file")
		ca := fs.String("ca", "", "private CA certificate file")
		check := fs.Bool("check", false, "report every precondition of the seed and change nothing")
		replace := fs.Bool("replace-blank", false, "seed over a hub whose ledger holds only its init events")
		unseeded := fs.Bool("replace-unseeded", false, "seed over a hub never seeded whose ledger holds only people's events, archiving it")
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
			return errors.New(hubUsage)
		}
		if *replace && *unseeded {
			return refused(errors.New("give --replace-blank or --replace-unseeded, not both"))
		}
		if *check {
			return runSeedCheck(ctx, os.Stdout, args[1], *ca, *path, g.dir, *unseeded)
		}
		if *path == "" {
			return seedSignedIn(ctx, args[1], *ca, g.dir, hub.SeedOptions{ReplaceBlank: *replace, ReplaceUnseeded: *unseeded})
		}
		if *replace || *unseeded {
			return refused(errors.New("--replace-blank and --replace-unseeded need the bound owner's sign-in: satelle login URL, then seed without --token-file"))
		}
		token, err := os.ReadFile(*path)
		if err != nil {
			return err
		}
		client, err := hub.NewClientCA(args[1], strings.TrimSpace(string(token)), *ca)
		if err != nil {
			return err
		}
		f, project, err := hubFactory(g.dir)
		if err != nil {
			return err
		}
		actor, err := principalForOSUser(f)
		if err != nil {
			return refused(err)
		}
		backup, err := seedBackup(f, project)
		if err != nil {
			return refused(err)
		}
		out, err := client.SeedWith(ctx, f, actor, hub.SeedOptions{Backup: backup})
		printBackup(os.Stdout, backup, out)
		if err != nil {
			return refused(err)
		}
		pos := out.Seeded
		fmt.Printf("seeded %s at %d %s; local writer retired; join with the owner token\n", pos.Hub, pos.Head.Seq, pos.Head.Hash)
		return nil
	case "unseed":
		if len(args) != 2 || args[1] != "--restore" {
			return errors.New(hubUsage)
		}
		if g.actor != "" || os.Getenv("SATELLE_ITEM") != "" {
			return refused(errors.New("hub unseed requires the owner, a person"))
		}
		return unseedRestore(ctx, os.Stdout, g)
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
		f, actor, err := guardedLedger(dir, "")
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
	case "grants":
		return grantsCommand(ctx, args[1:], g)
	case "invite":
		return inviteCommand(ctx, args[1:], g)
	case "members":
		return membersCommand(ctx, args[1:], g)
	case "serve":
		return serveHub(ctx, args[1:], g.dir)
	default:
		return errors.New(hubUsage)
	}
}

// grantsCommand is hub grants ls and hub grants rm ID (SPEC 17.3): the
// sign-in grants of this checkout's hub. The hub decides: an owner lists
// and revokes any grant of the factory, another person only their own, and
// an agent or lease credential gets 403.
func grantsCommand(ctx context.Context, args []string, g globals) error {
	if len(args) == 0 || args[0] == "ls" && len(args) != 1 || args[0] == "rm" && len(args) != 2 || args[0] != "ls" && args[0] != "rm" {
		return errors.New("usage: satelle hub grants ls | satelle hub grants rm ID")
	}
	if err := personAct("hub grants", "a person, and "+ownerPerson+" for another principal's grant"); err != nil {
		return err
	}
	dir, err := runtimeDir(g)
	if err != nil {
		return err
	}
	c, _, err := replica.Client(dir)
	if err != nil {
		return refused(err)
	}
	if args[0] == "rm" {
		gr, err := c.RevokeGrant(ctx, args[1])
		if err != nil {
			return refused(err)
		}
		if gr.Kind == hub.KindMCP && len(gr.Factories) > 0 {
			fmt.Printf("removed this factory from grant %s (%s, %s); it keeps %s\n", gr.ID, gr.Principal, gr.Kind, strings.Join(gr.Factories, ", "))
			return nil
		}
		fmt.Printf("revoked grant %s (%s, %s)\n", gr.ID, gr.Principal, gr.Kind)
		return nil
	}
	grants, err := c.ListGrants(ctx)
	if err != nil {
		return refused(err)
	}
	printGrants(os.Stdout, grants)
	return nil
}

func clientLabel(gr hub.GrantInfo) string {
	if gr.ClientName != "" {
		return strings.Join(strings.Fields(gr.ClientName), "_")
	}
	return gr.ClientID
}

func printGrants(w io.Writer, grants []hub.GrantInfo) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	mcp := slices.ContainsFunc(grants, func(gr hub.GrantInfo) bool { return gr.Kind == hub.KindMCP })
	header := "ID\tPRINCIPAL\tKIND\tHOST\tCREATED\tLAST USED"
	if mcp {
		header += "\tCLIENT\tFACTORIES\tSCOPE"
	}
	fmt.Fprintln(tw, header)
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return "-"
		}
		return t.UTC().Format(time.RFC3339)
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	for _, gr := range grants {
		row := fmt.Sprintf("%s\t%s\t%s\t%s\t%s\t%s", gr.ID, dash(gr.Principal), gr.Kind, dash(gr.Host), stamp(gr.Created), stamp(gr.LastUsed))
		if mcp {
			row += fmt.Sprintf("\t%s\t%s\t%s", dash(clientLabel(gr)), dash(strings.Join(gr.Factories, ",")), dash(strings.ReplaceAll(gr.Scope, " ", ",")))
		}
		fmt.Fprintln(tw, row)
	}
	tw.Flush()
}

// seedSignedIn is hub seed URL without --token-file (SPEC 17.3): it seeds a
// sign-in hub awaiting its owner with the owner's sign-in credential from
// hubs.toml (satelle login URL first), uploads no token files, retires the
// local writer as token-file seeding does, then joins this checkout in
// sign-in mode (auth = "login") and pulls the initial replica.
func seedSignedIn(ctx context.Context, url, ca, dir string, opts hub.SeedOptions) error {
	replace := opts.ReplaceBlank || opts.ReplaceUnseeded
	if err := personAct("hub seed", ownerPerson); err != nil {
		return err
	}
	f, project, err := hubFactory(dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("hub seed with a sign-in runs in a control checkout with .satelle, which it then joins")
	}
	runtime, err := filepath.Abs(f.Dir)
	if err != nil {
		return err
	}
	if err := checkJoinPaths(runtime); err != nil {
		return err
	}
	actor, err := principalForOSUser(f)
	if err != nil {
		return refused(err)
	}
	client, cred, err := hub.SignInClient(url, actor, ca)
	if errors.Is(err, hub.ErrNotSignedIn) {
		return refused(fmt.Errorf("%w; sign in first: satelle login %s (or seed a token-file hub with --token-file)", err, hub.HubURL(url)))
	}
	if err != nil {
		return refused(err)
	}
	if replace && cred.Kind != hub.KindPerson && cred.Kind != hub.KindDevice {
		return refused(fmt.Errorf("%w: hubs.toml holds a %s credential for %s; satelle login %s as the owner, a person", hub.ErrNotBoundOwner, cmp.Or(cred.Kind, "unknown"), actor, hub.HubURL(url)))
	}
	backup, err := seedBackup(f, project)
	if err != nil {
		return refused(err)
	}
	opts.SignIn, opts.Backup = true, backup
	out, err := client.SeedWith(ctx, f, actor, opts)
	printBackup(os.Stdout, backup, out)
	if err != nil {
		return refused(err)
	}
	pos := out.Seeded
	fmt.Printf("seeded %s at %d %s; local writer retired\n", pos.Hub, pos.Head.Seq, pos.Head.Hash)
	if out.Hosted != pos {
		fmt.Printf("the hub archived its ledger and recorded %s: its head is %d %s\n", factory.OpHubSeeded, out.Hosted.Head.Seq, out.Hosted.Head.Hash)
	}
	if err := replica.JoinLogin(ctx, runtime, url, cred.Principal, ca); err != nil {
		return fmt.Errorf("seeded, but joining this checkout failed (retry with satelle login %s): %w", hub.HubURL(url), err)
	}
	return printSync(runtime)
}

// hubInit is hub init URL (SPEC 17.3): in a control checkout with no local
// ledger, the pending owner asks a sign-in hub awaiting its owner to start a
// blank schema 3 ledger owned by them, then joins as hub seed does.
func hubInit(ctx context.Context, url, ca string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	project, err := findProject(cwd)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("hub init runs in a control checkout with .satelle, which it then joins")
	}
	runtime := filepath.Join(project, "runtime")
	if held, err := factory.HasLedger(runtime); err != nil {
		return err
	} else if held {
		return refused(fmt.Errorf("this checkout has a local ledger; seed it instead: satelle hub seed %s", hub.HubURL(url)))
	}
	if err := checkJoinPaths(runtime); err != nil {
		return err
	}
	client, cred, err := hub.SignInClient(url, "", ca)
	if errors.Is(err, hub.ErrNotSignedIn) {
		return refused(fmt.Errorf("%w; sign in first: satelle login %s", err, hub.HubURL(url)))
	}
	if err != nil {
		return refused(err)
	}
	rep, err := client.Init(ctx, filepath.Base(filepath.Dir(project)))
	if err != nil {
		return refused(err)
	}
	fmt.Printf("initialised %s at %d %s; owner %s\n", rep.Hub, rep.Head.Seq, rep.Head.Hash, rep.Principal)
	if err := replica.JoinLogin(ctx, runtime, url, cred.Principal, ca); err != nil {
		return fmt.Errorf("initialised, but joining this checkout failed (retry with satelle login %s): %w", hub.HubURL(url), err)
	}
	return printSync(runtime)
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
	l := hub.Listen{Addr: *addr, BehindProxy: *proxy, Cert: *cert, Key: *key}
	if err := l.Check(); err != nil {
		return err
	}
	handler, err := hostedHandler(dir)
	if err != nil {
		return err
	}
	return l.Serve(ctx, handler, os.Stderr)
}

func hostedHandler(dir string) (http.Handler, error) {
	h := hub.Server{Intake: func(ctx context.Context, f *factory.Factory, id string) error { return gate.Intake(ctx, f, "", id) }}
	if dir != "" {
		mounted := filepath.Join(dir, "authority")
		if _, err := os.Lstat(mounted); err == nil {
			dir = mounted
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		} else if held, err := factory.HasLedger(dir); err != nil {
			return nil, err
		} else if !held {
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
		h.Policy = func(rev string) factory.PolicySource { return appliedSource(filepath.Dir(project), rev, nil, nil) }
		h.Intake = func(ctx context.Context, f *factory.Factory, id string) error {
			return gate.Intake(ctx, f, filepath.Dir(project), id)
		}
	}
	return h, nil
}
