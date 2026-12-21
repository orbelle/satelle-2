package hub

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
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
	// Grants is the sign-in grant store behind /v1/grants (satelle-server);
	// nil answers 404 there.
	Grants  Grants
	Members Members
	// Changes, when set, returns a channel closed at the next change of the
	// ledger: an append announced from any machine, or the announcements'
	// listener dropping or listening anew (SPEC 22.4 decision 3). The head
	// watcher waits on it and then reads the head; nil probes the head every
	// watchInterval.
	Changes    func() <-chan struct{}
	Probe      time.Duration
	CheckBlobs bool
	Features   []string
	ReplyGrace time.Duration
	Storage    Storage
	Blank      *BlankSeed
	// Logf logs what the hub does after an answer (intake checks that
	// failed); nil logs nothing.
	Logf    func(string, ...any)
	Release string
}

var ErrBlobStore = blobstore.ErrUnavailable

func checkBlobs(ctx context.Context, store blobstore.Store, c Command) (int, string) {
	for _, sum := range c.Blobs() {
		ok, err := store.Has(ctx, sum)
		if err != nil {
			return 503, ErrBlobStore.Error()
		}
		if !ok {
			return 409, fmt.Sprintf("blob %s is not recorded for this factory: upload it before the command that names it", sum)
		}
	}
	return 0, ""
}

func (h Server) authenticator() Authenticator {
	if h.Auth != nil {
		return h.Auth
	}
	return TokenFiles{Dir: h.Factory.Dir}
}

func NewHandler(f *factory.Factory) http.Handler { return Server{Factory: f} }

func (h Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	proto, protoErr := servedProtocol(r.Header.Get("Satelle-Protocol"), OldestProtocol)
	if protoErr == nil {
		protoErr = sealRefusal(proto, h.Release)
	}
	w.Header().Set("Satelle-Protocol", strconv.Itoa(proto))
	rep := Reply{Protocol: proto, Commands: CommandSet}
	var afterAnswer func()
	var snapshot *factory.State
	command, op, wrote, shed := false, "", false, false
	respond := func(status int, message string) {
		if command {
			recordOutcome(status, op, message, wrote, shed)
		}
		rep.Error = message
		if h.Factory != nil {
			rep.Now = h.Factory.Now().UnixMilli()
			if rep.Hub != "" {
				rep.Expiries, _ = h.Factory.Expiries()
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if snapshot != nil && status == 200 {
			w.WriteHeader(status)
			_ = writeSnapshot(w, rep, snapshot)
			return
		}
		if afterAnswer == nil {
			w.WriteHeader(status)
			enc := json.NewEncoder(w)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(rep)
			return
		}
		var body bytes.Buffer
		enc := json.NewEncoder(&body)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(rep)
		// The length is sent and the answer flushed, so the client has the
		// whole answer while the work after it (intake) still runs.
		w.Header().Set("Content-Length", strconv.Itoa(body.Len()))
		w.WriteHeader(status)
		_, _ = w.Write(body.Bytes())
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}
	if r.URL.Path == InfoPath && r.Method == "GET" && len(r.Header.Values("Authorization")) == 0 {
		s, err := h.watch().current()
		if err != nil {
			respond(503, err.Error())
			return
		}
		rep.Info = h.info(s, "")
		rep.Info.Detail, rep.Info.Unseeded = "", nil
		respond(200, "")
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(r.Header.Values("Authorization")) != 1 {
		respond(401, ErrUnauthenticated.Error())
		return
	}
	auth := h.authenticator()
	actor, credential, scope, err := authenticate(auth, token)
	if errors.Is(err, ErrUnauthenticated) && h.Factory != nil {
		if p, ok := orchestratorCredential(h.Factory.Dir, token); ok {
			actor, credential, scope, err = p, KindOrchestrator, nil, nil
		}
	}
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
	// One cached State per head: a request reads only the head (AC1). The
	// State is shared by every request and is never changed here.
	watch := h.watch()
	s, err := watch.current()
	if err != nil {
		respond(503, err.Error())
		return
	}
	if credential == KindOrchestrator {
		if err := s.OrchestratorLapsed(actor, h.Factory.Now().UnixMilli()); err != nil || s.Orchestrators[actor] == nil {
			respond(401, fmt.Sprintf("orchestrator session credential: %v", cmp.Or(err, errors.New("no such session"))))
			return
		}
	}
	if _, ok := s.Authority[actor]; !ok || actor == "" {
		respond(403, "unknown principal")
		return
	}
	if scope != nil {
		// A lease credential lives only as long as its lease (SPEC 17.3): it
		// is refused at the first request after the lease is fenced,
		// released or expires, reads included.
		leased, err := watch.withExpiries(h.Factory, s)
		if err != nil {
			respond(503, err.Error())
			return
		}
		if err := scope.Live(leased, actor, h.Factory.Now().UnixMilli()); err != nil {
			respond(401, err.Error())
			return
		}
	}
	rep.Position, rep.Integrity, rep.Principal = At(s), watch.integrity(s, proto), actor
	w.Header().Set("Satelle-Hub", s.HubID)
	if protoErr != nil {
		respond(400, protoErr.Error())
		return
	}
	if retired, ok := factory.HostedRetired(s); ok && r.Method != "GET" {
		respond(http.StatusGone, fmt.Sprintf("%v: it went back to host %s", factory.ErrHostedRetired, retired.Host))
		return
	}
	switch {
	case r.URL.Path == InfoPath && r.Method == "GET":
		rep.Info = h.info(s, h.boundOwner())
		rep.Info.Credential, rep.Info.Grant = credential, seedGrant(auth, token)
	case strings.HasPrefix(r.URL.Path, ReplaceBlankPath) && r.Method == "POST":
		if status, message := h.replaceBlank(w, r, actor, credential, seedGrant(auth, token), &rep); status != 200 {
			respond(status, message)
			return
		}
	case strings.HasPrefix(r.URL.Path, ReplaceUnseededPath) && r.Method == "POST":
		if status, message := h.replaceUnseeded(w, r, actor, credential, seedGrant(auth, token), &rep); status != 200 {
			respond(status, message)
			return
		}
	case r.URL.Path == SnapshotPath && r.Method == "GET":
		release, ok := admitSnapshot()
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(SnapshotRetryAfter/time.Second)))
			respond(503, ErrSnapshotsBusy.Error())
			return
		}
		defer release()
		snapshot = watch.snapshot(s, proto)
	case strings.HasPrefix(r.URL.Path, ItemsPath) && r.Method == "GET":
		if proto < 2 {
			respond(400, fmt.Sprintf("GET %s needs protocol 2; this client speaks protocol %d", ItemsPath, proto))
			return
		}
		if at, err := strconv.ParseUint(r.URL.Query().Get("at"), 10, 64); err == nil && at > s.Sequence {
			// As for events: never diverged on a cached head that lags.
			if s, err = watch.latest(); err != nil {
				respond(503, err.Error())
				return
			}
			rep.Position, rep.Integrity = At(s), watch.integrity(s, proto)
		}
		if status, message := h.serveItem(r.Context(), s, r.URL.Path, r.URL.Query().Get("at"), &rep); status != 200 {
			respond(status, message)
			return
		}
	case r.URL.Path == ObservationsPath && r.Method == "GET":
		if proto < 2 {
			respond(400, fmt.Sprintf("GET %s needs protocol 2; this client speaks protocol %d", ObservationsPath, proto))
			return
		}
		report, err := ReportObservations(s, r.URL.Query().Get("item"))
		if err != nil {
			respond(503, fmt.Sprintf("the observation log could not be read: %v", err))
			return
		}
		rep.Observations = report
	case r.URL.Path == "/v1/whoami" && r.Method == "GET":
		rep.Identity = identity(s, actor, credential)
	case r.URL.Path == "/v1/grants" || strings.HasPrefix(r.URL.Path, "/v1/grants/"):
		if status, message := h.serveGrants(r, s, actor, credential, &rep); status != 200 {
			respond(status, message)
			return
		}
	case r.URL.Path == "/v1/invitations" || r.URL.Path == "/v1/members" || strings.HasPrefix(r.URL.Path, "/v1/members/"):
		f := *h.Factory
		f.Guard = func(*factory.State) error {
			if now, nowScope, err := AuthenticateScoped(auth, token); err != nil || now != actor || nowScope != nil {
				return errors.New("hub token revoked")
			}
			return nil
		}
		if status, message := h.serveMembers(r, &f, s, actor, credential, &rep); status != 200 {
			respond(status, message)
			return
		}
		if rep.Invitation != nil {
			if s, err = watch.latest(); err != nil {
				respond(503, err.Error())
				return
			}
			rep.Position = At(s)
		}
	case r.URL.Path == "/v1/events" && r.Method == "GET":
		q := r.URL.Query()
		after, err := strconv.ParseUint(q.Get("after"), 10, 64)
		if err != nil {
			respond(400, "expected after=N")
			return
		}
		if after > s.Sequence {
			// The cached head may lag a commit another process made: read
			// the head before telling a replica it has diverged.
			if s, err = watch.latest(); err != nil {
				respond(503, err.Error())
				return
			}
			rep.Position, rep.Integrity = At(s), watch.integrity(s, proto)
		}
		fold := q.Get("fold")
		switch {
		case (fold == FoldActive || fold == FoldChanges) && proto < 2:
			respond(400, fmt.Sprintf("fold=%s needs protocol 2; this client speaks protocol %d", fold, proto))
			return
		case fold != "" && fold != FoldFull && fold != FoldActive && fold != FoldChanges:
			respond(400, fmt.Sprintf("fold must be %s, %s or %s", FoldFull, FoldActive, FoldChanges))
			return
		}
		if wait := q.Get("wait"); wait != "" {
			seconds, err := strconv.Atoi(strings.TrimSuffix(wait, "s"))
			if err != nil || seconds < 0 || seconds > 30 {
				respond(400, "wait must be 0..30 seconds")
				return
			}
			// Every waiting poll is woken from one read of the new head: by
			// the request that commits through this hub, or by the one head
			// watcher for a commit made by another process or announced on Changes
			// (AC3, AC4). A wait
			// that ends with no commit reads nothing (AC5).
			if after == s.Sequence && seconds > 0 {
				held := reqtrace.Time(reqtrace.Held)
				s, err = watch.wait(r.Context(), after, s, time.Now().Add(time.Duration(seconds)*time.Second))
				held()
				if err != nil {
					return
				}
				rep.Position, rep.Integrity = At(s), watch.integrity(s, proto)
			}
		}
		if fold == FoldActive || fold == FoldChanges {
			rep.Integrity = watch.activeIntegrity(s)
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
		if after < end && end == s.Sequence {
			switch fold {
			case FoldFull:
				rep.State = watch.fold(s, proto)
			case FoldActive:
				rep.Active = watch.active(s)
			case FoldChanges:
				if after > 0 && s.Seal == factory.SealVersion {
					rep.Changes = watch.activeChanges(s, after)
				}
				if rep.Changes == nil {
					rep.Active = watch.active(s)
				}
			}
		}
	case r.URL.Path == "/v1/command" && r.Method == "POST":
		command = true
		var c Command
		if err := pool.DecodeCommand(w, r, 0, &c); err != nil {
			respond(400, err.Error())
			return
		}
		op = c.Op
		if field := c.namedTarget(); field != "" {
			respond(400, fmt.Sprintf("%v: %s carries no target, and this one names %s", ErrMalformed, c.Op, field))
			return
		}
		if c.Expected != "" && c.Expected != actor {
			respond(403, pool.ErrActorMismatch.Error())
			return
		}
		if o := s.Orchestrators[actor]; credential == KindOrchestrator && o != nil {
			c.Origin = factory.Origin{Host: o.Host, Session: o.Session}
		}
		if scope != nil {
			if err := scope.Permit(c); err != nil {
				respond(403, err.Error())
				return
			}
		}
		if err := c.unfencedDriverAct(); err != nil {
			respond(409, err.Error())
			return
		}
		if DriverLeaseOp(c.Op) || c.DriverEpoch != 0 {
			if err := s.MayHoldDriverLease(actor); err != nil {
				respond(403, fmt.Sprintf("%s is the driver's act: %v", driverAct(c), err))
				return
			}
		}
		key := r.Header.Get(IdempotencyKey)
		if !validCommandKey(key) {
			respond(400, fmt.Sprintf("%s must be 1 to 128 letters, digits, '-' or '_'", IdempotencyKey))
			return
		}
		committedBefore := false
		if key != "" {
			_, found, err := h.Factory.CommittedCommandOn(s, factory.CommandRequest{Hub: s.HubID, Actor: actor, Key: key})
			if err != nil {
				respond(503, err.Error())
				return
			}
			committedBefore = found
		}
		if c.DriverEpoch != 0 && !committedBefore {
			if err := s.DriverFence(c.DriverEpoch); err != nil {
				respond(409, err.Error())
				return
			}
		}
		if c.DriverCommand() && !committedBefore {
			leased, err := watch.withExpiries(h.Factory, s)
			if err != nil {
				respond(503, err.Error())
				return
			}
			if status, message := h.admitDriver(r.Context(), leased, actor, c); status != 0 {
				respond(status, message)
				return
			}
		}
		if c.Dispatches() {
			if err := kernel.Require(s.Authority, actor, factory.DriverRole); err != nil {
				respond(403, fmt.Sprintf("a claim that carries a selection or names the principal it is for is the driver's act: %v", err))
				return
			}
		}
		if c.Op == factory.OpStoryRevise && !s.Authority[actor].Person {
			respond(403, fmt.Sprintf("principal %q is not a person: story revise needs a person's sign-in with role intake or operator", actor))
			return
		}
		if c.Op == OpHubRetire && credential != KindPerson && credential != CredentialTokenFile {
			respond(403, "hub retire is a person's act: it needs the owner's own sign-in")
			return
		}
		readsRows := r.Header.Get(ReadsRowsHeader) == ReadsHostRows
		if c.Driver != nil {
			c.Driver.ReadsRows = readsRows
		}
		for _, e := range c.Batch {
			if e.Report != nil {
				e.Report.ReadsRows = readsRows
			}
		}
		f := *h.Factory
		f.DriverEpoch = c.DriverEpoch
		f.OnCommit = func() { wrote = true }
		// The command runs for its request: dropped before it takes the
		// factory's lock once its client has gone or its deadline passed,
		// and refused at once when the line is longer than the deadline.
		cmdCtx, cancelCmd := context.WithTimeout(r.Context(), commandDeadline(r))
		defer cancelCmd()
		f.Context = cmdCtx
		if key != "" {
			f.Request = &factory.CommandRequest{Actor: actor, Key: key}
		}
		// The token was authenticated once, at the request's entry, and the
		// identity it named is what the guard checks under the lock: the
		// lock is never held across a second authentication. A command
		// waits for the lock no longer than its deadline, so a revocation
		// stops every command that has not yet taken the lock when it lands.
		f.Guard = func(current *factory.State) error {
			if scope != nil {
				// Checked again under the store lock: a lease fenced since
				// the request began ends the credential here too.
				if err := scope.Live(current, actor, f.Now().UnixMilli()); err != nil {
					return err
				}
			}
			if credential == KindOrchestrator {
				if err := current.OrchestratorLapsed(actor, f.Now().UnixMilli()); err != nil {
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
			if c.DriverCommand() {
				if err := c.driverFence(current, actor, f.Now()); err != nil {
					return err
				}
			}
			if c.Dispatches() {
				if err := kernel.Require(current.Authority, actor, factory.DriverRole); err != nil {
					return err
				}
			}
			switch c.Op {
			case "policy.apply":
				if err := current.MayApply(actor, c.Item); err != nil {
					return fmt.Errorf("remote policy apply: %w", err)
				}
			case factory.OpApplyCancel:
				if !current.Authority[actor].Person || kernel.Require(current.Authority, actor, "owner") != nil {
					return errors.New("remote policy apply --cancel requires a person with role owner")
				}
			case factory.OpBind, "renew.bound":
				it := current.Items[c.Item]
				if it == nil || it.Lease == nil || it.Lease.Owner != actor {
					return factory.ErrFenced
				}
			case factory.OpContainment:
				it := current.Items[c.Item]
				if it == nil || it.Lease == nil || it.Lease.Owner != actor && it.Lease.Dispatcher != actor {
					return factory.ErrFenced
				}
			case factory.OpClaim:
				if current.Policy != nil && c.Policy != "" && current.Policy.Revision != c.Policy {
					return errors.New("policy moved; fetch the applied revision and sync before claiming")
				}
			}
			return nil
		}
		if h.CheckBlobs && !committedBefore {
			if status, message := checkBlobs(r.Context(), h.Factory.BlobStore(), c); status != 0 {
				respond(status, message)
				return
			}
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
			report, err = f.ApplyPolicyWhen(actor, factory.ApplyRequest{Via: c.Item, Epoch: c.Epoch, Branch: c.Branch, Tree: c.Tree, WhenClear: c.WhenClear}, load)
			result.Applied = &report
		} else {
			c.checkout = h.Checkout
			result, err = c.Apply(f, actor)
		}
		if f.Request != nil && f.Request.Committed != (factory.Head{}) {
			rep.Committed, rep.Replayed = &Head{f.Request.Committed.Seq, f.Request.Committed.Hash}, f.Request.Replayed
		}
		if errors.Is(err, factory.ErrReplayed) {
			if f.Request.Refusal != "" {
				respond(409, f.Request.Refusal)
				return
			}
			if c.Op == "token.add" {
				respond(409, fmt.Sprintf("%s was committed as event %d, and the hub kept no reply to repeat: %s", c.Op, f.Request.Committed.Seq, unkeptReply(c.Op)))
				return
			}
			kept, ok := h.keptReply(r.Context(), *f.Request)
			if s, err = watch.latest(); err != nil {
				respond(503, err.Error())
				return
			}
			if !ok {
				kept = rebuiltReply(s, c.Op, f.Request.Committed)
			}
			rep.Position, rep.Integrity, rep.Result = At(s), watch.integrity(s, proto), &kept
			break
		}
		if errors.Is(err, blobstore.ErrUnavailable) {
			respond(503, ErrBlobStore.Error())
			return
		}
		if after, ok := shedFor(err); ok {
			shed = true
			w.Header().Set("Retry-After", strconv.Itoa(int(after/time.Second)))
			respond(503, err.Error())
			return
		}
		if err != nil {
			respond(409, err.Error())
			return
		}
		if placesStory(c.Op) && result.Item != nil && result.Item.Station != "" && h.Intake != nil {
			// Intake is the story's second transaction: it runs after the
			// answer, which carries the one write the command made.
			id := result.ID
			afterAnswer = func() { h.intakeAfterAnswer(context.WithoutCancel(r.Context()), id) }
		}
		if f.Request != nil && f.Request.Committed != (factory.Head{}) && result.Token == "" {
			kept := *f.Request
			if kept.Reply, err = json.Marshal(result); err == nil {
				err = keepReply(h.Factory, kept)
			}
			if err != nil && result.Warning == "" {
				result.Warning = fmt.Sprintf("the hub kept no reply to repeat if this command is sent again: %v", err)
			}
		}
		// The commit's new head, read once; it wakes every waiting poll.
		s, err = watch.latest()
		if err != nil {
			respond(503, err.Error())
			return
		}
		rep.Position, rep.Integrity, rep.Result = At(s), watch.integrity(s, proto), &result
	case strings.HasPrefix(r.URL.Path, "/v1/blobs/"):
		sum := strings.TrimPrefix(r.URL.Path, "/v1/blobs/")
		store := h.Factory.BlobStore()
		switch {
		case !factory.ValidBlobDigest(sum) && r.Method == "PUT":
			respond(400, "blob digest mismatch")
			return
		case !factory.ValidBlobDigest(sum):
			respond(404, "missing or corrupt blob")
			return
		}
		switch r.Method {
		case "PUT":
			_, err := store.Put(r.Context(), http.MaxBytesReader(w, r.Body, MaxBlob), sum)
			switch {
			case errors.Is(err, blobstore.ErrTooLarge):
				respond(413, "cannot read blob (limit 16 MiB)")
				return
			case errors.Is(err, blobstore.ErrMismatch), errors.Is(err, blobstore.ErrInvalid):
				respond(400, "blob digest mismatch")
				return
			case err != nil:
				respond(503, ErrBlobStore.Error())
				return
			}
		case "GET":
			body, err := store.Open(r.Context(), sum)
			switch {
			case errors.Is(err, blobstore.ErrNotFound), errors.Is(err, blobstore.ErrInvalid):
				respond(404, "missing or corrupt blob")
				return
			case err != nil:
				respond(503, ErrBlobStore.Error())
				return
			}
			defer body.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.Copy(w, body)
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
	if afterAnswer != nil {
		afterAnswer()
	}
}

// DefaultCommandDeadline is how long a command waits for the factory's lock
// when its client names no deadline: replica.DefaultTimeout, the hosts'.
const DefaultCommandDeadline = 10 * time.Second

// TimeoutHeader carries how long the client waits for the answer, in
// milliseconds; a command waits for the factory's lock no longer.
const TimeoutHeader = "Satelle-Timeout"

func commandDeadline(r *http.Request) time.Duration {
	d := DefaultCommandDeadline
	if ms, err := strconv.ParseInt(r.Header.Get(TimeoutHeader), 10, 64); err == nil && ms > 0 {
		d = min(time.Duration(ms)*time.Millisecond, MaxCommandDeadline)
	}
	return d - transitMargin(d)
}

// transitMargin is taken off the client's deadline: the hub's deadline
// starts when the request arrives, with the client's remaining time, so
// without it the hub would end one network transit after its client and
// could commit for a client that has already gone. It is 10% of the
// deadline and at least 500 ms, but never more than half of it.
func transitMargin(d time.Duration) time.Duration {
	return min(max(d/10, MinTransitMargin), d/2)
}

// MinTransitMargin is the least transitMargin takes off a deadline.
const MinTransitMargin = 500 * time.Millisecond

// MaxCommandDeadline bounds the deadline a client may set: a command waits
// for the factory's lock no longer (so a revoked token, authenticated only
// at entry, is honoured no longer), and a client asking for more is shed
// like any other when the line is longer.
const MaxCommandDeadline = 30 * time.Second

// ReadsRowsHeader, sent as ReadsHostRows, says the client reads host reports
// from the expiry rows the hub's replies carry (factory.DriverClaim.ReadsRows).
// An older hub ignores it.
const (
	ReadsRowsHeader = "Satelle-Reads"
	ReadsHostRows   = "host-rows"
)

func outcome(status int, wrote, shed bool) string {
	switch {
	case shed:
		return reqtrace.Shed
	case status >= 500:
		return reqtrace.Unavailable
	case status >= 400:
		return reqtrace.Refused
	case wrote:
		return reqtrace.Committed
	}
	return reqtrace.Noop
}

// shedFor is the Retry-After of a command the hub refused without running
// it: shed from a line longer than its deadline, or dropped because its
// request ended before it took the factory's lock.
func shedFor(err error) (time.Duration, bool) {
	var shed *factory.ShedError
	switch {
	case errors.As(err, &shed):
		return max(shed.RetryAfter.Round(time.Second), time.Second), true
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return time.Second, true
	}
	return 0, false
}

// intakeAfterAnswer runs the intake checks of a story the command placed,
// after its answer was sent: a failure is the story's to show at its
// station, as the driver's checks are, and is logged here.
func (h Server) intakeAfterAnswer(ctx context.Context, id string) {
	err := h.Intake(ctx, h.Factory, id)
	if errors.Is(err, blobstore.ErrUnavailable) {
		err = ErrBlobStore // never the bucket's address
	}
	if err != nil && h.Logf != nil {
		h.Logf("intake checks of %s pending: %v", id, err)
	}
}

func (h Server) admitDriver(ctx context.Context, s *factory.State, actor string, c Command) (int, string) {
	if err := kernel.Require(s.Authority, actor, factory.DriverRole); err != nil {
		return 403, fmt.Sprintf("%s is the driver's act: %v", c.Op, err)
	}
	if err := c.driverFence(s, actor, h.Factory.Now()); err != nil {
		return 409, err.Error()
	}
	store := h.Factory.BlobStore()
	for _, sum := range c.Blobs() {
		ok, err := store.Has(ctx, sum)
		switch {
		case err != nil && !errors.Is(err, blobstore.ErrInvalid):
			return 503, ErrBlobStore.Error()
		case err != nil || !ok:
			return 409, fmt.Sprintf("%s names blob %s, which the hub does not hold; upload it first (PUT /v1/blobs/%s)", c.Op, sum, sum)
		}
	}
	return 0, ""
}

func placesStory(op string) bool {
	return op == "story.new" || op == factory.OpStoryRevise || op == factory.OpUnpark || op == factory.OpStoryConfirm
}

func driverAct(c Command) string {
	if DriverLeaseOp(c.Op) {
		return c.Op
	}
	return fmt.Sprintf("%s at driver epoch %d", c.Op, c.DriverEpoch)
}

const IdempotencyKey = "Idempotency-Key"

const DefaultReplyGrace = 3 * time.Second

const replyPoll = 25 * time.Millisecond

var keepReplyPauses = []time.Duration{0, 50 * time.Millisecond, 200 * time.Millisecond}

var pauseBeforeKeep = time.Sleep

func keepReply(f *factory.Factory, r factory.CommandRequest) error {
	var err error
	for _, pause := range keepReplyPauses {
		pauseBeforeKeep(pause)
		if err = f.KeepReply(r); err == nil {
			return nil
		}
	}
	return err
}

func (h Server) keptReply(ctx context.Context, r factory.CommandRequest) (Result, bool) {
	deadline := time.Now().Add(cmp.Or(h.ReplyGrace, DefaultReplyGrace))
	for {
		var kept Result
		if len(r.Reply) > 0 && json.Unmarshal(r.Reply, &kept) == nil {
			return kept, true
		}
		if !time.Now().Before(deadline) {
			return Result{}, false
		}
		select {
		case <-ctx.Done():
			return Result{}, false
		case <-time.After(replyPoll):
		}
		found, ok, err := h.Factory.CommittedCommand(r)
		if err == nil && ok {
			r = found
		}
	}
}

func rebuiltReply(s *factory.State, op string, committed factory.Head) Result {
	var rebuilt Result
	if committed.Seq >= 1 && committed.Seq <= uint64(len(s.Events)) {
		if ev := s.Events[committed.Seq-1]; ev.Sequence == committed.Seq {
			rebuilt.ID = ev.Subject
			if it := s.Items[ev.Subject]; it != nil {
				rebuilt.Item = it
			}
		}
	}
	rebuilt.Warning = fmt.Sprintf("%s was committed as event %d, and the hub that committed it kept no reply to repeat: this reply is rebuilt from the ledger, so %s", op, committed.Seq, unkeptReply(op))
	return rebuilt
}

func unkeptReply(op string) string {
	if op == "token.add" {
		return "a token's secret is shown once; remove the token and add another"
	}
	return "read the ledger for its outcome"
}

func validCommandKey(key string) bool {
	if len(key) > 128 {
		return false
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
