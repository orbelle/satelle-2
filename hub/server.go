package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

var commitID = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)

type Server struct {
	Checkout string
	Policy   func(string) factory.PolicySource
	Factory  *factory.Factory
	// Intake runs fields-only checks.
	Intake func(context.Context, *factory.Factory, string) error
	// Auth maps a bearer to a principal; nil means the token files of
	// Factory.Dir, as satelle hub serve has always done.
	Auth Authenticator
	// Grants is the sign-in grant store behind /v1/grants (satelle-dev);
	// nil answers 404 there.
	Grants Grants
	// Changes, when set, returns a channel closed at the next change of the
	// ledger: an append announced from any machine, or the announcements'
	// listener dropping or listening anew (SPEC 22.4 decision 3). A long
	// poll waits on it and then reads the store. Nil watches the file
	// store's state.json.
	Changes func() <-chan struct{}
}

// changeFallback bounds a long poll's wait on Changes between reads of the
// store, should a notice ever be lost.
const changeFallback = 5 * time.Second

func (h Server) authenticator() Authenticator {
	if h.Auth != nil {
		return h.Auth
	}
	return TokenFiles{Dir: h.Factory.Dir}
}

func NewHandler(f *factory.Factory) http.Handler { return Server{Factory: f} }

func (h Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Satelle-Protocol", strconv.Itoa(Protocol))
	rep := Reply{Protocol: Protocol}
	respond := func(status int, message string) {
		rep.Error = message
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(rep)
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(r.Header.Values("Authorization")) != 1 {
		respond(401, ErrUnauthenticated.Error())
		return
	}
	auth := h.authenticator()
	actor, credential, scope, err := authenticate(auth, token)
	if errors.Is(err, ErrNotMember) || errors.Is(err, ErrScoped) {
		respond(403, err.Error())
		return
	}
	if err != nil || actor == "" {
		respond(401, ErrUnauthenticated.Error())
		return
	}
	if target, err := h.Factory.RetiredTo(); err != nil || target != "" {
		respond(503, "local writer retired or unavailable")
		return
	}
	s, err := h.Factory.Snapshot()
	if err != nil {
		respond(503, err.Error())
		return
	}
	if _, ok := s.Authority[actor]; !ok || actor == "" {
		respond(403, "unknown principal")
		return
	}
	if scope != nil {
		// A lease credential lives only as long as its lease (SPEC 17.3): it
		// is refused at the first request after the lease is fenced,
		// released or expires, reads included.
		if err := scope.Live(s, actor, h.Factory.Now().UnixMilli()); err != nil {
			respond(401, err.Error())
			return
		}
	}
	rep.Position, rep.Principal = At(s), actor
	w.Header().Set("Satelle-Hub", s.HubID)
	if v := r.Header.Get("Satelle-Protocol"); v != "" && v != strconv.Itoa(Protocol) {
		respond(400, fmt.Sprintf("protocol mismatch: client %s, hub %d", v, Protocol))
		return
	}
	switch {
	case r.URL.Path == "/v1/snapshot" && r.Method == "GET":
		rep.State = s
	case r.URL.Path == "/v1/whoami" && r.Method == "GET":
		rep.Identity = identity(s, actor, credential)
	case r.URL.Path == "/v1/grants" || strings.HasPrefix(r.URL.Path, "/v1/grants/"):
		if status, message := h.serveGrants(r, s, actor, credential, &rep); status != 200 {
			respond(status, message)
			return
		}
	case r.URL.Path == "/v1/events" && r.Method == "GET":
		q := r.URL.Query()
		after, err := strconv.ParseUint(q.Get("after"), 10, 64)
		if err != nil {
			respond(400, "expected after=N")
			return
		}
		if wait := q.Get("wait"); wait != "" {
			seconds, err := strconv.Atoi(strings.TrimSuffix(wait, "s"))
			if err != nil || seconds < 0 || seconds > 30 {
				respond(400, "wait must be 0..30 seconds")
				return
			}
			deadline := time.Now().Add(time.Duration(seconds) * time.Second)
			for h.Changes != nil && after == s.Sequence && time.Now().Before(deadline) {
				// Take the channel before reading, so that an append
				// between the read and the wait still wakes this poll.
				changed := h.Changes()
				if s, err = h.Factory.Snapshot(); err != nil {
					respond(503, err.Error())
					return
				}
				rep.Position = At(s)
				if after != s.Sequence {
					break
				}
				select {
				case <-r.Context().Done():
					return
				case <-changed:
				case <-time.After(min(time.Until(deadline), changeFallback)):
				}
			}
			// The store publishes by atomic rename. Avoid folding the same
			// ledger for every idle waiter four times a second.
			// A SQLite ledger is polled by its head row alone.
			var last os.FileInfo
			var lastMark string
			for h.Changes == nil && after == s.Sequence && time.Now().Before(deadline) {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(250 * time.Millisecond):
				}
				if path := h.Factory.StatePath(); path != "" {
					info, err := os.Stat(path)
					if err != nil {
						respond(503, err.Error())
						return
					}
					if last != nil && os.SameFile(info, last) && info.ModTime() == last.ModTime() {
						continue
					}
					last = info
				} else {
					mark, err := h.Factory.Mark()
					if err != nil {
						respond(503, err.Error())
						return
					}
					if mark == lastMark {
						continue
					}
					lastMark = mark
				}
				s, err = h.Factory.Snapshot()
				if err != nil {
					respond(503, err.Error())
					return
				}
				rep.Position = At(s)
			}
		}
		if after > s.Sequence {
			respond(409, ErrDiverged.Error())
			return
		}
		if after > 0 {
			rep.Prev = s.Events[after-1].Hash
		}
		end := min(after+PageSize, s.Sequence)
		for _, e := range s.Events[after:end] {
			rep.Events = append(rep.Events, Event{e.Envelope(), e.Hash})
		}
		// The compact events do not carry full item fields. Send the fold once,
		// at the exact head of the last page, without retransmitting history.
		if after < end && end == s.Sequence && q.Get("fold") == "1" {
			s.Events = nil
			rep.State = s
		}
	case r.URL.Path == "/v1/command" && r.Method == "POST":
		var c Command
		if err := pool.DecodeCommand(w, r, 0, &c); err != nil {
			respond(400, err.Error())
			return
		}
		if c.Expected != "" && c.Expected != actor {
			respond(403, pool.ErrActorMismatch.Error())
			return
		}
		if scope != nil {
			if err := scope.Permit(c); err != nil {
				respond(403, err.Error())
				return
			}
		}
		f := *h.Factory
		f.Guard = func(current *factory.State) error {
			if now, nowScope, err := AuthenticateScoped(auth, token); err != nil || now != actor || (nowScope == nil) != (scope == nil) {
				return errors.New("hub token revoked")
			}
			if scope != nil {
				// Checked again under the store lock: a lease fenced since
				// the request began ends the credential here too.
				if err := scope.Live(current, actor, f.Now().UnixMilli()); err != nil {
					return err
				}
			}
			if c.Op == "token.rm" && c.Item == filepath.Base(tokenPath(f.Dir, token)) {
				return errors.New("switch to another owner token before revoking this one")
			}
			if c.Base != nil {
				if err := c.Base.Check(current); err != nil {
					return err
				}
			}
			if _, ok := current.Authority[actor]; !ok {
				return errors.New("unknown principal")
			}
			switch c.Op {
			case "policy.apply":
				if !current.Authority[actor].Person || kernel.Require(current.Authority, actor, "owner") != nil {
					return errors.New("remote policy apply requires a person with role owner")
				}
			case factory.OpBind, "renew.bound":
				it := current.Items[c.Item]
				if it == nil || it.Lease == nil || it.Lease.Owner != actor {
					return factory.ErrFenced
				}
			case factory.OpClaim:
				if current.Policy != nil && c.Policy != "" && current.Policy.Revision != c.Policy {
					return errors.New("policy moved; fetch the applied revision and sync before claiming")
				}
			}
			return nil
		}
		if c.Story != nil {
			c.Story.DeriveSections()
		}
		var result Result
		if c.Op == "policy.apply" {
			var load factory.PolicySource
			switch {
			case c.Tree != "":
				load = h.uploaded(c)
			case h.Policy != nil && commitID.MatchString(c.Revision):
				load = h.Policy(c.Revision) // pre-upload clients
			default:
				respond(409, "policy apply needs a resolved commit and policy tree")
				return
			}
			f.Origin = c.Origin
			var report factory.ApplyReport
			report, err = f.ApplyPolicyTree(actor, c.Item, c.Epoch, c.Branch, load, c.Tree)
			result.Applied = &report
		} else {
			result, err = c.Apply(f, actor)
		}
		if err != nil {
			respond(409, err.Error())
			return
		}
		if c.Op == "story.new" && result.Item.Station != "" && h.Intake != nil {
			if err := h.Intake(r.Context(), h.Factory, result.ID); err != nil {
				result.Warning = err.Error()
			}
		}
		s, err = h.Factory.Snapshot()
		if err != nil {
			respond(503, err.Error())
			return
		}
		rep.Position, rep.Result = At(s), &result
	case strings.HasPrefix(r.URL.Path, "/v1/blobs/"):
		sum := strings.TrimPrefix(r.URL.Path, "/v1/blobs/")
		switch r.Method {
		case "PUT":
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBlob))
			if err != nil {
				respond(413, "cannot read blob (limit 16 MiB)")
				return
			}
			if factory.BlobDigest(data) != sum {
				respond(400, "blob digest mismatch")
				return
			}
			if _, err := h.Factory.PutBlob(data); err != nil {
				respond(500, err.Error())
				return
			}
		case "GET":
			data, err := h.Factory.Blob(sum)
			if err != nil {
				respond(404, "missing or corrupt blob")
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(data)
			return
		default:
			respond(405, "method not allowed")
			return
		}
	default:
		respond(404, "unknown hub endpoint")
		return
	}
	respond(200, "")
}
