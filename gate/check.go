// Package gate runs the non-agent checks of a presented station. It has no
// scheduler and accepts neither an agent verdict nor a command from the caller.
package gate

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/intake"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Run is the handoff from presentation. The serve host supplies the control
// repository root and the recorded full member commit IDs, never a branch or
// the performer's worktree. Before a tree exists, fields need neither ID.
// One call runs one station. Waits leave it retryable; rejection advances in
// observe mode. No station action, dispatch or later gate kind is implicit.
// At a worktree station base and revision must be exactly those of the
// presentation satelle done recorded (factory.State.PresentedRevision),
// under the policy applied then.
func Run(ctx context.Context, f *factory.Factory, control, id, base, revision string) ([]factory.CheckResult, error) {
	return run(ctx, f, control, id, base, revision, false, nil)
}

// Expect is the item as the caller saw it when it chose to run its
// station's checks: the station, the lease epoch, the presentation (its
// event sequence, 0 for none), the base and revision to check and the
// applied policy. RunExpect runs only on exactly that item, and its result
// commits only while the item is unchanged, so a stale caller never checks
// one revision and advances another.
type Expect struct {
	Station                string
	Epoch, Presented       uint64
	Base, Revision, Policy string
}

// ExpectOf is what id's current station's checks run on in s: the
// presentation at a worktree station, else the recorded pushed tip.
func ExpectOf(s *factory.State, id string) Expect {
	it := s.Items[id]
	if it == nil {
		return Expect{}
	}
	e := Expect{Station: it.Station, Epoch: it.Epoch}
	if s.Policy != nil {
		e.Policy = s.Policy.Revision
	}
	if p, ok := s.PresentedRevision(id); ok {
		e.Presented, e.Base, e.Revision = p.Seq, p.Base, p.Revision
	} else if it.Git != nil {
		e.Base, e.Revision = it.Git.Base, it.Git.Pushed
	} else if it.Revision != "" {
		e.Base, e.Revision = it.Revision, it.Revision
	}
	return e
}

// ErrStale refuses a run whose expectation no longer holds.
var ErrStale = errors.New("the item changed since its checks were chosen")

// RunExpect is Run bound to e (see Expect).
type Ledger interface {
	Blobs
	Blob(sum string) ([]byte, error)
	Snapshot() (*factory.State, error)
	AdvanceUngated(before *factory.State, id string) error
	RecordChecks(before *factory.State, id string, results []factory.CheckResult) error
}

func RunExpect(ctx context.Context, f Ledger, control, id string, e Expect) ([]factory.CheckResult, error) {
	return run(ctx, f, control, id, e.Base, e.Revision, false, &e)
}

// Intake presents a fields-only start station at story new (SPEC 11), before
// a worktree exists. Leave work requiring a performer or action to the driver.
// A data-only hub (no control checkout) runs the shared fields-only check.
func Intake(ctx context.Context, f *factory.Factory, control, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if control == "" {
		return intake.Run(ctx, f, id)
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	if it := s.Items[id]; it != nil && intake.WaitsForAHost(s, it, f.Now()) {
		return nil
	}
	_, err = run(ctx, f, control, id, "", "", true, nil)
	return err
}

var commitID = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func run(ctx context.Context, f Ledger, control, id, base, revision string, intake bool, expect *Expect) ([]factory.CheckResult, error) {
	s, err := f.Snapshot()
	if err != nil {
		return nil, err
	}
	it := s.Items[id]
	if it == nil || it.Station == "" || it.Done || it.Cancelled || it.Lease != nil || it.Hold != nil || s.Policy == nil {
		if intake {
			return nil, nil
		}
		return nil, fmt.Errorf("%s is not ready for checks", id)
	}
	flow := s.Policy.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	if intake && !fieldsOnly(flow, it.Station) {
		return nil, nil
	}
	// A presented worktree station with nothing to check moves on. Propose is
	// that station: its checks are the next station's, and no driver runs yet.
	if len(st.Gates) == 0 && (st.Worktree || st.PresentsRecords()) && st.Wait == "" && st.Action == "" && st.Command == "" && st.Next != "" {
		p, ok := s.PresentedRevision(id)
		if !ok {
			return nil, fmt.Errorf("%s has nothing presented at %s; satelle done presents its tree", id, it.Station)
		}
		if revision != p.Revision || base != p.Base || s.Policy.Revision != p.Policy {
			return nil, fmt.Errorf("%s presented revision %s on base %s under policy %s; the checks must run on exactly those", id, p.Revision, p.Base, p.Policy)
		}
		if err := f.AdvanceUngated(s, id); err != nil {
			return nil, err
		}
		return nil, nil
	}
	// A rebase station's gates check the revision the driver's merge of
	// main recorded there (factory.RecordRebase), like a presentation.
	rebase := st.Action == "rebase"
	if len(st.Gates) == 0 || st.Wait != "" || st.Action != "" && !rebase || st.Command != "" || st.Next == "" {
		return nil, fmt.Errorf("%s is not a checks-only station", it.Station)
	}
	if len(st.Outputs) > 0 && !st.PresentsRecords() {
		return nil, fmt.Errorf("station %s requires outputs %s, which only an agent station without a worktree attaches (satelle attach)", it.Station, strings.Join(st.Outputs, ", "))
	}
	if expect != nil {
		if now := ExpectOf(s, id); now != *expect {
			return nil, fmt.Errorf("%w: expected %+v, now %+v", ErrStale, *expect, now)
		}
	}
	if !st.Worktree && !st.PresentsRecords() && !intake && it.Git != nil && it.Git.Pushed != "" && (revision != it.Git.Pushed || base != it.Git.Base) {
		// Downstream of the tree, checks run on the recorded pushed tip.
		return nil, fmt.Errorf("%s's recorded revision is %s on base %s; the checks must run on exactly those", id, it.Git.Pushed, it.Git.Base)
	}
	if it.Revision != "" && it.Revision != revision {
		return nil, errors.New("presented revision changed")
	}
	if (st.Worktree || st.PresentsRecords() || rebase) && !intake {
		// A worktree station's gates check exactly what satelle done presented;
		// a rebase station's, exactly what the driver's update recorded.
		p, ok := s.PresentedRevision(id)
		if !ok && rebase {
			return nil, fmt.Errorf("%s has no updated revision recorded at %s; the driver merges main there first", id, it.Station)
		}
		if !ok {
			return nil, fmt.Errorf("%s has nothing presented at %s; satelle done presents its tree", id, it.Station)
		}
		if revision != p.Revision || base != p.Base || s.Policy.Revision != p.Policy {
			return nil, fmt.Errorf("%s presented revision %s on base %s under policy %s; the checks must run on exactly those", id, p.Revision, p.Base, p.Policy)
		}
	}
	var p *policy.Policy
	if intake && control == "" {
		// Data-only hubs need just the applied declarations for fields. Evaluate
		// refuses all other gates in intake mode, before executing anything.
		p = &policy.Policy{Revision: s.Policy.Revision}
		p.Mode = kernel.Mode(s.Policy.Mode)
		p.Workflows, p.Gates, p.Shapes = s.Policy.Workflows, s.Policy.Gates, s.Policy.Shapes
		if p.Gates == nil {
			return nil, errors.New("applied snapshot lacks gate definitions; apply a new policy revision")
		}
	} else {
		p, err = policy.Load(control, s.Policy.Revision)
		if err != nil {
			return nil, err
		}
	}
	if p.Revision != s.Policy.Revision {
		return nil, errors.New("applied revision changed")
	}
	if st.PresentsRecords() && !intake {
		if ctx, err = presentedRecords(ctx, s, f.Blob, id); err != nil {
			return nil, err
		}
	}
	results, err := Evaluate(WithQuarantine(ctx, QuarantineFor(s, it), true), f, control, it, p, st.Gates, base, revision, intake)
	if err != nil || len(results) == 0 {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := f.RecordChecks(s, id, results); err != nil {
		return nil, err
	}
	return results, nil
}

// Blobs stores evidence: a local factory, or a joined replica's hub.
type Blobs interface {
	PutBlob(data []byte) (string, error)
}

// Evaluate runs just the checks of a station without advancing it. The local
// runner records them together with any reviews in one guarded transaction.
func Evaluate(ctx context.Context, f Blobs, control string, it *factory.Item, p *policy.Policy, names []string, base, revision string, intake bool) ([]factory.CheckResult, error) {
	flow := p.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	var err error
	checks := make([]check, 0, len(names))
	for _, name := range names {
		g := p.Gates[name]
		if intake && g.Builtin != "fields" && g.Kind != kernel.AssessKind {
			return nil, nil
		}
		c := check{name: name, definition: g, timeout: factory.DefaultGateTimeout, mode: kernel.EffectiveMode(p.Mode, flow.Mode, st.Mode, g.Mode)}
		if g.Shape {
			shape, ok := p.Shapes[it.Kind]
			if !ok {
				return nil, fmt.Errorf("%s: kind %s declares no shape", name, it.Kind)
			}
			c.shape = &shape
		}
		if g.Kind == kernel.AssessKind {
			checks = append(checks, c)
			continue
		}
		if g.Kind != "check" {
			return nil, fmt.Errorf("%s is not a check", name)
		}
		if g.Timeout != "" {
			c.timeout, err = time.ParseDuration(g.Timeout)
			if err != nil || c.timeout <= 0 {
				return nil, fmt.Errorf("%s: invalid timeout %q", name, g.Timeout)
			}
		}
		switch g.Builtin {
		case "fields":
		case "scope":
			c.scope = writerScope(flow, it.Station)
		case "weakening":
			// Compares the applied policy with the revision's (weakening.go).
			c.applied = p
		case "":
			c.command = p.Members[it.Member].Commands[g.Command]
			if strings.TrimSpace(c.command) == "" {
				return nil, fmt.Errorf("%s: missing member command %s", name, g.Command)
			}
			if g.Rerun != "" {
				c.rerunCommand = p.Members[it.Member].Commands[g.Rerun]
				if strings.TrimSpace(c.rerunCommand) == "" {
					return nil, fmt.Errorf("%s: missing member command %s", name, g.Rerun)
				}
			}
			scope := quarantineOf(ctx)
			c.quarantined, c.owned, c.fresh = scope.Held, scope.Owned, scope.fresh
		default:
			return nil, fmt.Errorf("%s: unsupported builtin %s", name, g.Builtin)
		}
		if g.Builtin != "fields" && (!commitID.MatchString(base) || !commitID.MatchString(revision) && !(revision == "" && st.PresentsRecords())) {
			return nil, errors.New("checks require full base and revision commit IDs, or a full base under records presented with no revision")
		}
		checks = append(checks, c)
	}
	if intake && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return executeSuite(ctx, f, control, it, checks, factory.CheckResult{Kind: "check", Policy: p.Revision, Revision: revision, Base: base, Result: "pass", Fallback: FallbackOf(ctx)})
}

// Only command checks queue, each on its resource's slot (the default host
// check slot when it names none). Builtin checks (fields, scope, weakening) are quick and
// read-only, so they run without holding any slot. Consecutive command checks
// on one resource share one admission and report that same delay, outside their
// timeout; a suite holds at most one slot at a time, so suites taking
// resources in different orders never deadlock. Each admission waits in the
// class ctx carries (WithPriority), and its key (the one ctx carries,
// WithQueueKey, else the item and revision) keeps its place in that
// resource's queue for the next sweep's retry.
func executeSuite(ctx context.Context, f Blobs, control string, it *factory.Item, checks []check, seed factory.CheckResult) ([]factory.CheckResult, error) {
	type admission struct {
		err      error
		queuedMS int64
	}
	var slot *os.File
	held, heldMS := "", int64(0)
	failed := map[string]admission{}
	defer func() {
		if slot != nil {
			slot.Close()
		}
	}()
	results := make([]factory.CheckResult, 0, len(checks))
	for _, c := range checks {
		r := seed
		r.Mode = c.mode
		r.Gate, r.GateDigest, r.Command = c.name, c.digest(), c.command
		var queueErr error
		if c.definition.Builtin == "" && c.definition.Kind != kernel.AssessKind {
			resource := c.definition.Resource
			if a, ok := failed[resource]; ok {
				queueErr, r.QueuedMS = a.err, a.queuedMS
			} else if slot != nil && held == resource {
				r.QueuedMS = heldMS
			} else {
				if slot != nil {
					slot.Close()
					slot = nil
				}
				queued := time.Now()
				key := cmp.Or(QueueKeyOf(ctx), queueKey(it, seed.Revision))
				slot, queueErr = AcquireSlot(ctx, resource, c.definition.Slots(), Ticket{Priority: PriorityOf(ctx), Key: key}, QueueWait)
				r.QueuedMS = time.Since(queued).Milliseconds()
				if queueErr != nil {
					slot = nil
					failed[resource] = admission{queueErr, r.QueuedMS}
				} else {
					held, heldMS = resource, r.QueuedMS
				}
			}
		} else if slot != nil {
			// A builtin never runs under a slot, not even one a preceding
			// command check still holds.
			slot.Close()
			slot = nil
		}
		var output []byte
		if queueErr != nil {
			if w := (*QueueWaitError)(nil); errors.As(queueErr, &w) {
				slots := w.Slots()
				r.Slots = &slots
			}
			output = unavailable(&r, "queue", queueErr)
		} else {
			output = c.execute(ctx, control, it, &r)
		}
		sum, err := f.PutBlob(output)
		if err != nil {
			return nil, err
		}
		r.Output = sum
		citedOnly(&r, it)
		results = append(results, r)
	}
	return results, nil
}

// queueKey names a suite's place in the gate queue: the item's checks of
// one revision. An item without an ID keeps no place.
func queueKey(it *factory.Item, revision string) string {
	if it == nil || it.ID == "" {
		return ""
	}
	return QueueKey(it.ID, revision)
}

// QueueKey is the key item id's checks of revision keep their place in the
// gate queue by (when the context names none, WithQueueKey).
func QueueKey(id, revision string) string {
	return id + "@" + revision
}

// Diagnose allows the scope gate to follow its writer in a separate station.
func WriterScope(flow kernel.Flow, at string) (string, kernel.Scope) {
	st := flow.Stations[at]
	if st.Worktree || len(st.Scope.Write)+len(st.Scope.Deny) > 0 {
		return at, st.Scope
	}
	writer, scope := at, kernel.Scope{}
	for _, name := range factory.Route(flow) {
		if name == at {
			break
		}
		if w := flow.Stations[name]; w.Worktree {
			writer, scope = name, w.Scope
		}
	}
	return writer, scope
}

func writerScope(flow kernel.Flow, at string) kernel.Scope {
	_, scope := WriterScope(flow, at)
	return scope
}

type check struct {
	name, command string
	rerunCommand  string
	definition    kernel.Gate
	shape         *kernel.Shape // the item kind's shape, for a fields gate with shape = true
	mode          kernel.Mode
	scope         kernel.Scope
	timeout       time.Duration
	applied       *policy.Policy // the applied policy, for the weakening builtin
	quarantined   []factory.Quarantine
	owned         []factory.Quarantine
	fresh         bool
	repo          string
}

func (c check) digest() string {
	// Include what the gate resolves to, not just the command's symbolic name.
	if c.rerunCommand != "" {
		return intake.Digest(c.name, c.definition, c.command+"\x00"+c.rerunCommand, c.scope, c.shape)
	}
	return intake.Digest(c.name, c.definition, c.command, c.scope, c.shape)
}

func (c check) execute(ctx context.Context, control string, it *factory.Item, r *factory.CheckResult) []byte {
	start := time.Now()
	defer func() { r.MS = time.Since(start).Milliseconds() }()
	if c.definition.Kind == kernel.AssessKind {
		return assessed(r, it)
	}
	if c.definition.Builtin == "fields" {
		return fields(r, c.definition, c.shape, it)
	}
	repo, err := Checkout(control, it.Member)
	if err != nil {
		return unavailable(r, "launch", err)
	}
	if c.definition.Builtin == "scope" {
		ctx, cancel := context.WithTimeout(ctx, c.timeout)
		defer cancel()
		paths, err := git(ctx, repo, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", r.Base+".."+Tree(*r), "--")
		if err != nil {
			return unavailable(r, "launch", err)
		}
		return scopeOutput(r, c.scope, paths)
	}
	if c.definition.Builtin == "weakening" {
		return weakeningOutput(r, c.applied, repo)
	}
	return c.detached(ctx, control, repo, r)
}

// Checkout resolves a member on the serve host, never in the story tree.
func Checkout(control, member string) (string, error) {
	repo := control
	if member != "self" {
		local, err := policy.LoadLocal(control)
		if err != nil {
			return "", err
		}
		repo = local.Members[member].Checkout
		if !filepath.IsAbs(repo) {
			return "", fmt.Errorf("member %s needs an absolute checkout in members.local.toml", member)
		}
	}
	return repo, nil
}

func scopeOutput(r *factory.CheckResult, scope kernel.Scope, paths []byte) []byte {
	compile := func(globs []string) func(string) bool {
		var patterns []*regexp.Regexp
		for _, g := range globs {
			patterns = append(patterns, kernel.ScopePattern(g))
		}
		return func(path string) bool {
			for _, p := range patterns {
				if p.MatchString(path) {
					return true
				}
			}
			return false
		}
	}
	allow, deny := compile(scope.Write), compile(scope.Deny)
	var out bytes.Buffer
	for path := range strings.SplitSeq(string(paths), "\x00") {
		if path != "" && (deny(path) || len(scope.Write) > 0 && !allow(path)) {
			fmt.Fprintf(&out, "outside scope: %q\n", path)
		}
	}
	if out.Len() > 0 {
		reject(r, 1, "scope", "changed paths outside station scope")
	}
	return out.Bytes()
}

func unavailable(r *factory.CheckResult, cause string, err error) []byte {
	r.Result, r.Cause, r.Exit = "wait", cause, -1
	return []byte(err.Error())
}

// The fields check and its helpers are shared with satelle-server (package intake).
var (
	fields     = intake.Fields
	assessed   = intake.Assessed
	fieldsOnly = intake.FieldsOnly
	reject     = intake.Reject
	citedOnly  = intake.CitedOnly
)

func CheckDigests(p *policy.Policy, it *factory.Item, flow kernel.Flow, stations []string) map[string]string {
	out := map[string]string{}
	for _, station := range stations {
		for _, name := range flow.Stations[station].Gates {
			g := p.Gates[name]
			if g.Kind != "check" {
				continue
			}
			c := check{name: name, definition: g}
			if g.Shape {
				if shape, ok := p.Shapes[it.Kind]; ok {
					c.shape = &shape
				}
			}
			switch g.Builtin {
			case "scope":
				c.scope = writerScope(flow, station)
			case "":
				c.command = p.Members[it.Member].Commands[g.Command]
				if g.Rerun != "" {
					c.rerunCommand = p.Members[it.Member].Commands[g.Rerun]
				}
			}
			out[station+"/"+name] = c.digest()
		}
	}
	return out
}
