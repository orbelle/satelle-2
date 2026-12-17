package replica

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/pool"
	"github.com/pelletier/go-toml/v2"
)

// client picks the credential (SPEC 17.3): SATELLE_TOKEN_FILE (a lease
// credential from the driver), then the sign-in credential in hubs.toml
// (signIn; it refreshes itself once on HTTP 401), then hub.local.toml's
// token file.
func (r *remote) client() (*hub.Client, error) {
	c, err := r.credentialed()
	if err == nil {
		c.ObserveClock(func(skew time.Duration) { r.skew.Store(int64(skew)) })
	}
	return c, err
}

func (r *remote) credentialed() (*hub.Client, error) {
	readFile := func(path string) (*hub.Client, error) {
		token, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("hub token: %w", err)
		}
		return hub.NewClientCA(r.url, strings.TrimSpace(string(token)), r.ca)
	}
	if r.leaseFile != "" {
		return readFile(r.leaseFile)
	}
	c, _, err := r.signIn()
	if err == nil {
		return c, nil
	}
	if !errors.Is(err, hub.ErrNotSignedIn) {
		return nil, err
	}
	if r.tokenFile != "" && r.auth != policy.AuthLogin {
		return readFile(r.tokenFile)
	}
	url := hub.HubURL(r.url)
	return nil, fmt.Errorf("not signed in to %s; run satelle login %s", url, url)
}

func (r *remote) leaseEnded(err error) bool {
	var refused pool.RemoteError
	return r.leaseFile != "" && errors.As(err, &refused) && refused.StatusCode == http.StatusUnauthorized
}

// signIn is the sign-in client of hubs.toml: the entry of the principal
// this replica joined as when there is one, else the resource's default
// entry (its one person entry, or its only entry, such as a headless box's
// one device grant).
func (r *remote) signIn() (*hub.Client, hub.Credential, error) {
	c, cred, err := hub.SignInClient(r.url, r.principal, r.ca)
	if r.principal != "" && errors.Is(err, hub.ErrNotSignedIn) {
		c, cred, err = hub.SignInClient(r.url, "", r.ca)
	}
	return c, cred, err
}

// Client is a hub client of the checkout whose runtime is dir, with the
// credential its commands use (client): for whoami and hub grants.
func Client(dir string) (*hub.Client, string, error) {
	s, err := open(dir, true)
	if err != nil {
		return nil, "", err
	}
	if s.remote == nil {
		return nil, "", errors.New("this checkout has joined no hub; satelle hub join or satelle login URL")
	}
	c, err := s.remote.client()
	return c, hub.HubURL(s.remote.url), err
}

func initial(ctx context.Context, c *hub.Client, url string) (view, error) {
	var events []factory.Event
	var pos hub.Position
	for {
		rep, err := c.Events(ctx, pos.Head.Seq, 0)
		if err != nil {
			return view{}, err
		}
		if pos.Head.Seq == 0 {
			pos.Hub = rep.Hub
		}
		if rep.Hub != pos.Hub || rep.Prev != pos.Head.Hash || rep.Head.Seq < pos.Head.Seq || len(rep.Events) > hub.PageSize {
			return view{}, hub.ErrDiverged
		}
		for _, wire := range rep.Events {
			e := wire.Event(wire.Hash)
			if e.Sequence != pos.Head.Seq+1 || e.Prev != pos.Head.Hash || e.Hash != ledger.HashOf(e) || !ledger.ValidKind(e.ActorKind) {
				return view{}, fmt.Errorf("invalid hash chain at event %d", e.Sequence)
			}
			events = append(events, e)
			pos.Head = hub.Head{Seq: e.Sequence, Hash: e.Hash}
		}
		if pos.Head.Seq < rep.Head.Seq && len(rep.Events) > 0 {
			continue
		}
		if pos != rep.Position || rep.State == nil || len(rep.State.Events) != 0 || rep.Principal == "" {
			return view{}, hub.ErrDiverged
		}
		s := rep.State
		s.Events = events
		if err := factory.VerifyReplica(s); err != nil {
			return view{}, err
		}
		if hub.At(s) != pos {
			return view{}, hub.ErrDiverged
		}
		if _, ok := s.Authority[rep.Principal]; !ok {
			return view{}, errors.New("unknown hub principal")
		}
		return view{metadata: metadata{pos, url, rep.Principal, time.Now()}, state: s}, nil
	}
}

// Join pins the URL alongside the credential. Never send a stored bearer to
// a URL taken from a newly checked-out branch.
func Join(ctx context.Context, dir, url, token string) error {
	return JoinCA(ctx, dir, url, token, "")
}

func JoinCA(ctx context.Context, dir, url, token, ca string) error {
	return joinHub(ctx, dir, url, token, ca, false)
}

// JoinLogin joins with principal's sign-in credential: hub.local.toml
// records the URL with auth = "login" and no token file, and no file under
// .satelle/ holds the bearer, which stays in hubs.toml alone.
func JoinLogin(ctx context.Context, dir, url, principal, ca string) error {
	return joinHub(ctx, dir, hub.HubURL(url), principal, ca, true)
}

// joinHub joins dir to url with token, or with login the sign-in
// credential of the principal token names.
func joinHub(ctx context.Context, dir, url, token, ca string, login bool) error {
	if ca != "" {
		abs, err := filepath.Abs(ca)
		if err != nil {
			return err
		}
		ca = abs
	}
	var c *hub.Client
	var err error
	if login {
		c, _, err = hub.SignInClient(url, token, ca)
	} else {
		c, err = hub.NewClientCA(url, token, ca)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	r := remote{dir: dir, url: url, tokenFile: filepath.Join(dir, "hub.token"), ca: ca}
	settings := policy.HubSettings{Hub: url, TokenFile: r.tokenFile, CA: ca}
	if login {
		r.tokenFile, r.auth = "", policy.AuthLogin
		settings = policy.HubSettings{Hub: url, CA: ca, Auth: policy.AuthLogin}
	}
	return r.withSync(ctx, func() error {
		config := filepath.Join(filepath.Dir(dir), "hub.local.toml")
		for _, name := range []string{config, r.path("replica"), r.path("outbox.jsonl")} {
			if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s already exists; use satelle sync", name)
			}
		}
		var retired *hub.Position
		if local, err := factory.Open(dir); err == nil {
			s, err := local.Snapshot()
			if err != nil {
				return err
			}
			target, err := local.RetiredTo()
			if err != nil {
				return err
			}
			if target != "" {
				if strings.TrimRight(url, "/") != target {
					return errors.New("join the seeded destination of this retired ledger")
				}
				pos := hub.At(s)
				retired = &pos
			} else if !s.Blank || s.Sequence > 3 || len(s.Items) != 0 || s.Policy != nil {
				return errors.New("cannot join over an active local ledger; use a fresh checkout")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		v, err := initial(ctx, c, url)
		if err != nil {
			return err
		}
		if retired != nil && retired.Check(v.state) != nil {
			return errors.New("hub does not contain the retired ledger")
		}
		cfg, err := toml.Marshal(settings)
		if err != nil {
			return err
		}
		if !login {
			if err := writeAtomic(r.tokenFile, []byte(token+"\n")); err != nil {
				return err
			}
		}
		if err := r.publish(v); err != nil {
			return err
		}
		return writeAtomic(config, cfg)
	})
}

// pull checks the boundary even on an empty page (or a restored backup).
// Each page must continue the preceding page and reach its announced head.
func (r *remote) pull(ctx context.Context, c *hub.Client, v *view, target *hub.Position) error {
	return r.apply(ctx, c, v, target, nil, false)
}

func (r *remote) apply(ctx context.Context, c *hub.Client, v *view, target *hub.Position, first *hub.Reply, quiet bool) error {
	events := v.state.Events
	pos := v.Position
	var advertised []hub.Position
	if target != nil {
		advertised = append(advertised, *target)
	}
	for {
		var rep hub.Reply
		var err error
		if first != nil {
			rep, first = *first, nil
		} else {
			rep, err = c.Events(ctx, pos.Head.Seq, 0)
		}
		bad := func(err error) error { return r.quarantine(*v, rep.Position, err) }
		if errors.Is(err, hub.ErrDiverged) {
			return bad(err)
		}
		if err != nil {
			return err
		}
		if rep.Hub != pos.Hub || rep.Prev != pos.Head.Hash || rep.Head.Seq < pos.Head.Seq || len(rep.Events) > hub.PageSize {
			return bad(hub.ErrDiverged)
		}
		if rep.Principal != r.as(*v) {
			return errors.New("hub token belongs to another principal")
		}
		advertised = append(advertised, rep.Position)
		for _, wire := range rep.Events {
			e := wire.Event(wire.Hash)
			if e.Sequence != pos.Head.Seq+1 || e.Prev != pos.Head.Hash || e.Hash != ledger.HashOf(e) || !ledger.ValidKind(e.ActorKind) {
				return bad(fmt.Errorf("invalid hash chain at event %d", e.Sequence))
			}
			events = append(events, e)
			pos.Head = hub.Head{Seq: e.Sequence, Hash: e.Hash}
		}
		if pos.Head.Seq < rep.Head.Seq && len(rep.Events) > 0 {
			continue
		}
		if pos != rep.Position {
			return bad(hub.ErrDiverged)
		}
		if pos == v.Position && rep.Integrity != "" && rep.Integrity != v.state.Integrity {
			return bad(fmt.Errorf("replica state differs from the hub's at event %d", pos.Head.Seq))
		}
		s := v.state
		if pos != v.Position {
			if rep.State == nil || len(rep.State.Events) != 0 {
				return bad(errors.New("missing or inconsistent hub fold"))
			}
			s = rep.State
			s.Events = events
			if err := factory.VerifyReplica(s); err != nil {
				return bad(err)
			}
		}
		for _, p := range advertised {
			if err := p.Check(s); err != nil {
				return bad(err)
			}
		}
		base := *v
		v.Position, v.Checked, v.state = pos, time.Now(), s
		r.remember(*v)
		if pos != base.Position {
			return r.advance(base, v)
		}
		if quiet {
			r.confirmed.Store(v.Checked.UnixMilli())
			return nil
		}
		return r.put(r.path("replica/hub.json"), v.metadata)
	}
}

func (r *remote) send(ctx context.Context, c *hub.Client, v view, cmd hub.Command) (hub.Reply, error) {
	cmd.Base = &v.Position
	cmd.Expected = r.as(v)
	rep, err := c.Command(ctx, cmd)
	if errors.Is(err, hub.ErrDiverged) {
		return rep, r.quarantine(v, rep.Position, err)
	}
	if err == nil && (rep.Hub != v.Hub || rep.Principal != r.as(v) || rep.Result == nil) {
		return rep, r.quarantine(v, rep.Position, hub.ErrDiverged)
	}
	return rep, err
}

func (r *remote) sync(ctx context.Context, cmd *hub.Command) (res hub.Result, err error) {
	err = r.withSync(ctx, func() error {
		if r.quarantined() {
			return ErrQuarantined
		}
		v, err := r.load()
		if err != nil {
			return r.quarantine(v, hub.Position{}, err)
		}
		c, err := r.client()
		if err != nil {
			return err
		}
		if cmd != nil && cmd.Op == factory.OpClaim && v.state.Policy != nil {
			cmd.Policy = v.state.Policy.Revision
		}
		// Pull before replay, then pin every command to the verified prefix too:
		// the hub may have been replaced between the GET and POST.
		if cmd == nil || r.flushes() {
			if err := r.pull(ctx, c, &v, nil); err != nil {
				return err
			}
		}
		if r.flushes() {
			if err := r.flush(ctx, c, &v); err != nil {
				return err
			}
		}
		if cmd == nil {
			return r.preserve(ctx, c, &v)
		}
		if cmd.Expected != "" && cmd.Expected != r.as(v) {
			return errors.New("actor does not match hub token")
		}
		if cmd.Upload != nil {
			if err := r.pull(ctx, c, &v, nil); err != nil {
				return err
			}
			cmd.Tree, err = c.UploadPolicy(ctx, cmd.Upload)
			if err != nil {
				return err
			}
		}
		rep, err := r.send(ctx, c, v, *cmd)
		if err != nil {
			return err
		}
		res = *rep.Result
		if err := r.pull(ctx, c, &v, &rep.Position); err != nil {
			if r.leaseEnded(err) {
				return nil
			}
			return fmt.Errorf("hub accepted %s at %d; local refresh failed, run satelle sync: %w", cmd.Op, rep.Head.Seq, err)
		}
		return nil
	})
	return
}

// Reset archives observations as evidence, never as commands in the new history.
func (r *remote) reset(ctx context.Context) error {
	return r.withSync(ctx, func() error {
		if !r.quarantined() {
			return errors.New("replica is not quarantined")
		}
		c, err := r.client()
		if err != nil {
			return err
		}
		fresh, err := initial(ctx, c, r.url)
		if err != nil {
			return err
		}
		if !fresh.state.Authority[fresh.Principal].Person {
			return errors.New("pull --reset requires a person")
		}
		archive, err := os.MkdirTemp(r.dir, "replica-"+time.Now().UTC().Format("20060102T150405")+"-")
		if err != nil {
			return err
		}
		return lock(r.path("outbox.lock"), func() error {
			old, _ := r.load()
			if err := os.CopyFS(filepath.Join(archive, "replica"), os.DirFS(r.path("replica"))); err != nil {
				return err
			}
			b, err := r.outbox()
			if err != nil {
				return err
			}
			if err := writeAtomic(filepath.Join(archive, "outbox.jsonl"), b); err != nil {
				return err
			}
			evidence, _ := json.Marshal(map[string]any{"local": old.Position, "remote": fresh.Position, "archive": archive, "outbox": factory.BlobDigest(b)})
			rep, err := r.send(ctx, c, fresh, hub.Command{Op: "replica.diverged", Evidence: string(evidence)})
			if err != nil {
				return err
			}
			if err := os.Remove(r.path("outbox.jsonl")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return r.pull(ctx, c, &fresh, &rep.Position)
		})
	})
}

// Wait is the monitor's long poll. Never hold the replica write lock while
// waiting: a local command can advance the head and wake the poll itself.
// Re-read under the lock before applying any changes.
func (s *Store) Wait(ctx context.Context) error {
	_, err := s.await(ctx)
	return err
}

func (s *Store) await(ctx context.Context) (bool, error) {
	r := s.remote
	if r == nil {
		return false, errors.New("no joined hub")
	}
	if r.quarantined() {
		return false, ErrQuarantined
	}
	if r.hasOutbox() {
		before, _ := r.position()
		if err := s.Sync(ctx, false); err != nil {
			return false, err
		}
		after, err := r.position()
		return err == nil && after != before, nil
	}
	k, err := r.current()
	if err != nil {
		return false, err
	}
	c, err := r.client()
	if err != nil {
		return false, err
	}
	rep, err := c.Events(ctx, k.Head.Seq, s.pollSeconds())
	if err != nil && !errors.Is(err, hub.ErrDiverged) {
		return false, err
	}
	if err == nil && k.idle(rep) {
		r.confirmed.Store(time.Now().UnixMilli())
		return false, nil
	}
	first := &rep
	if err != nil {
		first = nil
	}
	moved := false
	err = r.withSync(ctx, func() error {
		if r.quarantined() {
			return ErrQuarantined
		}
		v, err := r.load()
		if err != nil {
			return r.quarantine(v, hub.Position{}, err)
		}
		r.remember(v)
		switch {
		case first != nil && v.Position == first.Position && v.Position != k.Position:
			r.confirmed.Store(time.Now().UnixMilli())
		case v.Position != k.Position:
			if err := r.apply(ctx, c, &v, nil, nil, true); err != nil {
				return err
			}
		default:
			if err := r.apply(ctx, c, &v, nil, first, true); err != nil {
				return err
			}
		}
		moved = v.Position != k.Position
		return nil
	})
	return moved, err
}

func (s *Store) pollSeconds() int {
	return max(1, int(cmp.Or(s.Poll, PollWait)/time.Second))
}

func (r *remote) position() (hub.Position, error) {
	var m metadata
	err := r.disk(func() error { return get(r.path("replica/hub.json"), &m) })
	return m.Position, err
}

func (r *remote) current() (known, error) {
	var m metadata
	if err := r.disk(func() error { return get(r.path("replica/hub.json"), &m) }); err != nil {
		return known{}, r.quarantine(view{}, hub.Position{}, err)
	}
	if k := r.seen.Load(); k != nil && k.Position == m.Position {
		return *k, nil
	}
	v, err := r.load()
	if err != nil {
		return known{}, r.quarantine(v, hub.Position{}, err)
	}
	return r.remember(v), nil
}
