package replica

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

// Store routes existing CLI and hook operations. A joined machine has no
// local writer, even if its network or credential becomes unavailable.
type Store struct {
	Local       *factory.Factory
	remote      *remote
	Principal   string
	Origin      factory.Origin
	LeaseItem   string
	Epoch       uint64
	Clock       func() time.Time
	Timeout     time.Duration
	Poll        time.Duration
	DriverEpoch uint64
	// Deadline, when set, ends every hub command and refresh this store
	// sends, whatever their own budget: a hook's harness kills it at its
	// timeout, so its hub calls end before that (hook.HubBudget).
	Deadline time.Time
	// NoShedRetry tells the caller the hub is busy at its first shed instead
	// of waiting and sending again: the driver ends its sweep and waits the
	// Retry-After itself.
	NoShedRetry bool
	after       func(time.Duration) <-chan time.Time
}

func Open(dir string) (*Store, error) { return open(dir, false) }

// Reset must also work when corruption prevents opening the old snapshot.
func Reset(ctx context.Context, dir string) error {
	s, err := open(dir, true)
	if err != nil {
		return err
	}
	return s.Sync(ctx, true)
}

func open(dir string, reset bool) (*Store, error) {
	project := filepath.Dir(dir)
	var cfg policy.HubSettings
	b, err := os.ReadFile(filepath.Join(project, "hub.local.toml"))
	if err == nil {
		if err := toml.Unmarshal(b, &cfg); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if cfg.Hub == "" {
		if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("replica without pinned hub.local.toml; restore machine settings")
		}
		f, err := factory.Open(dir)
		if err != nil {
			return nil, err
		}
		return &Store{Local: f}, nil
	}
	r := &remote{dir: dir, url: cfg.Hub, tokenFile: cfg.TokenFile, ca: cfg.CA, leaseFile: os.Getenv("SATELLE_TOKEN_FILE"), auth: cfg.Auth}
	if reset {
		return &Store{remote: r}, nil
	}
	if r.legacy() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := r.migrate(ctx)
		cancel()
		if err != nil {
			return nil, err
		}
	}
	m, err := r.readMeta()
	if err != nil {
		return nil, r.quarantine(view{}, hub.Position{}, err)
	}
	r.principal = m.Principal
	timeout, err := hubTimeout(cfg.Timeout)
	if err != nil {
		return nil, err
	}
	return &Store{remote: r, Principal: m.Principal, Timeout: timeout}, nil
}

const DefaultTimeout = 10 * time.Second

func hubTimeout(setting string) (time.Duration, error) {
	if setting == "" {
		return DefaultTimeout, nil
	}
	d, err := time.ParseDuration(setting)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("hub.local.toml timeout %q is not a positive duration such as \"30s\"", setting)
	}
	return d, nil
}

func (s *Store) local() *factory.Factory {
	f := *s.Local
	f.Origin = s.Origin
	f.Clock = s.Clock
	return &f
}

func (s *Store) Snapshot() (*factory.State, error) {
	if s.Local != nil {
		return s.Local.Snapshot()
	}
	v, err := s.remote.load()
	if err != nil {
		return nil, s.remote.quarantine(v, hub.Position{}, err)
	}
	return s.remote.leased(v), nil
}

func (s *Store) Expiries() (factory.Expiries, error) {
	if s.Local != nil {
		return s.Local.Expiries()
	}
	return s.remote.expiries(), nil
}

func (s *Store) Head() (hub.Position, error) {
	if s.Local != nil {
		h, err := s.Local.Head()
		return hub.Position{Head: hub.Head{Seq: h.Seq, Hash: h.Hash}}, err
	}
	return s.remote.position()
}

var ErrHubUnreachable = errors.New("the hub is unreachable")

func (s *Store) HubSnapshot(ctx context.Context) (*factory.State, error) {
	if s.Local != nil {
		return s.Local.Snapshot()
	}
	c, err := s.remote.client()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHubUnreachable, err)
	}
	rep, err := c.Snapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHubUnreachable, err)
	}
	if err := factory.VerifyReplica(rep.State); err != nil {
		return nil, err
	}
	if hub.At(rep.State) != rep.Position {
		return nil, hub.ErrDiverged
	}
	s.remote.keepExpiries(rep.Expiries)
	return factory.Overlaid(rep.State, rep.Expiries), nil
}

func Snapshot(dir string) (*factory.State, error) {
	s, err := Open(dir)
	if err != nil {
		return nil, err
	}
	return s.Snapshot()
}

func (s *Store) Sync(ctx context.Context, reset bool) error {
	if s.remote == nil {
		return errors.New("no remote hub; use satelle login URL or satelle hub join URL --token-file FILE")
	}
	if reset {
		return s.remote.reset(ctx)
	}
	_, err := s.remote.sync(ctx, nil)
	return err
}

func (s *Store) Age() (time.Duration, bool) {
	if s.remote == nil {
		return 0, true
	}
	m, err := s.remote.readMeta()
	checked := m.Checked
	if seen := time.UnixMilli(s.remote.confirmed.Load()); seen.After(checked) {
		checked = seen
	}
	return max(0, time.Since(checked)), err == nil && !s.remote.quarantined()
}

func (s *Store) Refresh(budget time.Duration, force bool) error {
	if s.remote == nil {
		return nil
	}
	age, ok := s.Age()
	if !ok {
		return ErrQuarantined
	}
	if !force && age < 2*time.Second && !s.remote.hasOutbox() {
		return nil
	}
	if !s.Deadline.IsZero() {
		budget = min(budget, time.Until(s.Deadline))
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	return s.Sync(ctx, false)
}

func (s *Store) run(actor string, c hub.Command) (hub.Result, error) {
	c.Origin = s.Origin
	if c.DriverEpoch == 0 && !hub.DriverLeaseOp(c.Op) {
		c.DriverEpoch = s.DriverEpoch
	}
	if s.Local != nil {
		return c.Apply(*s.local(), actor)
	}
	if actor != "" && actor != s.Principal {
		return hub.Result{}, errors.New("actor does not match hub token")
	}
	c.Expected = s.Principal
	res, err := s.sendCommand(c)
	if res.Warning != "" {
		fmt.Fprintln(os.Stderr, "intake checks pending:", res.Warning)
	}
	return res, err
}

// ShedRetries is how many times a command the hub shed (503 with
// Retry-After) is sent again, after the wait the hub named.
const ShedRetries = 3

// CommandBudget bounds one command, every send and wait together (or one
// and a half of the store's timeout, when that is longer): hooks and
// renewals call it, so a hub that sheds everything answers its caller in
// this time, never after minutes.
const CommandBudget = 30 * time.Second

// minSend is the least time left worth sending a command again.
const minSend = time.Second

// sendCommand sends c to the hub, each try bounded by the store's timeout and
// the whole call by its budget. A try the hub refused without running it,
// naming when to retry, is sent again after that wait under the same
// idempotency key, so the command is committed at most once however many
// times it is sent. A try whose own deadline passed is sent once more under
// the same key: the hub may have committed it after the client gave up, and
// then it answers with the reply it kept, so the caller is not told a
// committed command failed. A renewal is never sent again past its lease.
func (s *Store) sendCommand(c hub.Command) (hub.Result, error) {
	key, err := hub.NewCommandKey()
	if err != nil {
		return hub.Result{}, err
	}
	end := time.Now().Add(max(CommandBudget, s.Timeout*3/2))
	if !s.Deadline.IsZero() && s.Deadline.Before(end) {
		end = s.Deadline
	}
	sheds, resent := 0, false
	for {
		ctx, cancel := context.WithTimeout(context.Background(), min(s.Timeout, time.Until(end)))
		cmd := c
		cmd.Key = key
		res, err := s.remote.sync(ctx, &cmd)
		expired := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		if err == nil {
			return res, nil
		}
		wait, shed := hub.RetryAfter(err)
		switch {
		case shed && !s.NoShedRetry && sheds < ShedRetries:
			sheds++
		case !shed && expired && !resent && !hub.AcceptedUnread(err) && (hub.Unreachable(err) || errors.Is(err, context.DeadlineExceeded)):
			resent, wait = true, 0
		default:
			return res, err
		}
		if time.Until(end)-wait < minSend || s.pastLease(c, wait) {
			return res, err
		}
		if wait > 0 {
			after := s.after
			if after == nil {
				after = time.After
			}
			<-after(wait)
		}
	}
}

// pastLease reports whether c renews a lease that has ended, or ends,
// before it could be sent again after wait: such a renewal is not sent
// again, as the hub would refuse it.
func (s *Store) pastLease(c hub.Command, wait time.Duration) bool {
	var until int64
	switch c.Op {
	case "renew", "renew.bound", factory.OpDriverRenew:
	default:
		return false
	}
	st, err := s.Snapshot()
	if err != nil {
		return true
	}
	switch c.Op {
	case factory.OpDriverRenew:
		if l := st.DriverLease; l != nil && l.Epoch == c.Epoch {
			until = l.Until
		}
	default:
		if it := st.Items[c.Item]; it != nil && it.Lease != nil && it.Lease.Epoch == c.Epoch {
			until = it.Lease.Until
		}
	}
	return s.Now().Add(wait+minSend).UnixMilli() >= until
}

func (s *Store) AddPrincipal(actor, name string, p kernel.Principal) error {
	_, err := s.run(actor, hub.Command{Op: "principal.add", Item: name, Grant: &p})
	return err
}

func (s *Store) Tokens(actor, action, target string) (hub.Result, error) {
	switch action {
	case "add", "rm", "ls":
	default:
		return hub.Result{}, errors.New("unknown token operation")
	}
	return s.run(actor, hub.Command{Op: "token." + action, Item: target})
}

func (s *Store) NewStory(actor string, st factory.StoryFile) (factory.Result, error) {
	r, err := s.run(actor, hub.Command{Op: "story.new", Story: &st})
	return r.Result, err
}

func (s *Store) ImportStories(actor string, ins []factory.Import) ([]factory.ImportOutcome, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpStoryImport, Imports: ins})
	if err == nil && len(r.Imported) != len(ins) {
		return nil, fmt.Errorf("the hub answered %d of %d 1.x items", len(r.Imported), len(ins))
	}
	return r.Imported, err
}

func (s *Store) Claim(actor string, c factory.Claim) (*factory.Item, error) {
	if s.Local == nil && c.For == "" && actor != "" && (actor != s.Principal || c.Selection != "") {
		actor, c.For = s.Principal, actor
	}
	cmd := hub.Command{Op: factory.OpClaim, Item: c.Item, Member: c.Member, Station: c.Station, Interactive: c.Interactive, For: c.For, Selection: c.Selection}
	d := *s
	if c.For != "" || c.Selection != "" {
		d.Origin.Host = cmp.Or(s.Origin.Host, hostname())
	}
	r, err := d.run(actor, cmd)
	return r.Item, err
}

func (s *Store) Present(actor, id string, n uint64, rev string) (factory.Presentation, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpPresent, Item: id, Epoch: n, Revision: rev})
	if err != nil {
		return factory.Presentation{}, err
	}
	if r.Presented == nil {
		return factory.Presentation{}, errors.New("missing presentation")
	}
	return *r.Presented, nil
}

func (s *Store) Bind(id string, n uint64, session string) (*factory.Item, error) {
	s2 := *s
	s2.Origin.Session = session
	r, err := s2.run("", hub.Command{Op: factory.OpBind, Item: id, Epoch: n})
	return r.Item, err
}

func (s *Store) RenewBound(id string, n uint64, session string) (*factory.Item, error) {
	s2 := *s
	s2.Origin.Session = session
	r, err := s2.run("", hub.Command{Op: "renew.bound", Item: id, Epoch: n})
	return r.Item, err
}

func (s *Store) RecordDone(actor, id, rev string) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: "story.done", Item: id, Revision: rev})
	return r.Item, err
}

// CloseStory records a story whose work landed outside the factory as done
// (factory.CloseStory).
func (s *Store) CloseStory(actor, id, rev, why string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpStoryClose, Item: id, Revision: rev, Evidence: why})
	return err
}

// CancelStory cancels a story, optionally superseded by another
// (factory.CancelStory).
func (s *Store) CancelStory(actor, id, why, supersededBy string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpStoryCancel, Item: id, Evidence: why, SupersededBy: supersededBy})
	return err
}

func (s *Store) CancelLandedStory(actor, id, why, landedAt string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpStoryCancel, Item: id, Evidence: why, Revision: landedAt})
	return err
}

func (s *Store) Classify(actor string, seq uint64, class string) error {
	_, err := s.run(actor, hub.Command{Op: "classify", Event: seq, Evidence: class})
	return err
}

// ClassifyObservation classifies a would_refuse in the hub's observation
// log by its observation ID (factory.ClassifyObservation): the hub command
// classify naming the ID as its item and no event.
func (s *Store) ClassifyObservation(actor, id, class string) error {
	_, err := s.run(actor, hub.Command{Op: "classify", Item: id, Evidence: class})
	return err
}

func (s *Store) AcceptAdvisory(actor, key, why string) error {
	_, err := s.run(actor, hub.Command{Op: "advisory.accept", Item: key, Evidence: why})
	return err
}

// LaunchInteractive records the harness satelle open is about to start
// (factory.LaunchInteractive).
func (s *Store) LaunchInteractive(actor, id string, n uint64, run factory.Run) error {
	b, err := json.Marshal(run)
	if err != nil {
		return err
	}
	_, err = s.run(actor, hub.Command{Op: factory.OpLaunch, Item: id, Epoch: n, Evidence: string(b)})
	return err
}

func (s *Store) SetOwnRunState(actor, id string, n uint64, state string, pid int, why string) error {
	b, _ := json.Marshal(map[string]any{"state": state, "pid": pid, "why": why})
	_, err := s.run(actor, hub.Command{Op: factory.OpRunState, Item: id, Epoch: n, Evidence: string(b)})
	return err
}

func (s *Store) Renew(actor, id string, n uint64) (*factory.Item, error) {
	r, err := s.run(s.asDispatcher(actor), hub.Command{Op: "renew", Item: id, Epoch: n})
	return r.Item, err
}

func (s *Store) Release(actor, id string, n uint64) error {
	_, err := s.run(s.asDispatcher(actor), hub.Command{Op: "release", Item: id, Epoch: n})
	return err
}

func (s *Store) CheckLease(actor, id string, n uint64) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: "lease.check", Item: id, Epoch: n})
	return r.Item, err
}

func (s *Store) RecordWorktree(actor, id string, n uint64, branch, base string) error {
	_, err := s.run(s.asDispatcher(actor), hub.Command{Op: "worktree", Item: id, Epoch: n, Branch: branch, Revision: base})
	return err
}

func (s *Store) Push(actor, id string, n uint64, from, to string) error {
	_, err := s.run(actor, hub.Command{Op: "push", Item: id, Epoch: n, From: from, To: to})
	return err
}

func (s *Store) PushConfirmed(actor, id string, n uint64, to string) error {
	_, err := s.run(actor, hub.Command{Op: "push.confirm", Item: id, Epoch: n, To: to})
	return err
}

func (s *Store) PushDiverged(actor, id string, n uint64, tip, orphan string) error {
	_, err := s.run(actor, hub.Command{Op: "push.diverged", Item: id, Epoch: n, To: tip, Branch: orphan})
	return err
}

func (s *Store) ApplyPolicy(actor, branch string, load factory.PolicySource) (factory.ApplyReport, error) {
	if s.Local != nil {
		return s.local().ApplyPolicy(actor, branch, load)
	}
	return s.applyRemote(actor, "", 0, branch, false, load)
}

func (s *Store) ApplyPolicyWhen(actor string, req factory.ApplyRequest, load factory.PolicySource) (factory.ApplyReport, error) {
	if s.Local != nil {
		return s.local().ApplyPolicyWhen(actor, req, load)
	}
	return s.applyRemote(actor, req.Via, req.Epoch, req.Branch, req.WhenClear, load)
}

func (s *Store) CancelPendingApply(actor, why string) (factory.PendingApply, error) {
	if s.Local != nil {
		return s.local().CancelPendingApply(actor, why)
	}
	r, err := s.run(actor, hub.Command{Op: factory.OpApplyCancel, Evidence: why})
	if err != nil || r.Applied == nil || r.Applied.Pending == nil {
		return factory.PendingApply{}, err
	}
	return *r.Applied.Pending, nil
}

func (s *Store) applyRemote(actor, item string, epoch uint64, branch string, whenClear bool, load factory.PolicySource) (factory.ApplyReport, error) {
	var report factory.ApplyReport
	state, err := s.Snapshot()
	if err != nil {
		return report, err
	}
	if err := state.MayApply(actor, item); err != nil {
		return report, err
	}
	control := branch
	if state.Policy != nil {
		control = state.Policy.Branch
		if control == "" {
			control = factory.DefaultBranch
		}
		if branch != "" && branch != control {
			return report, fmt.Errorf("the control branch is %s, recorded at the first apply", control)
		}
	}
	if control == "" {
		control = factory.DefaultBranch
	}
	_, rev, err := load(state.Authority, control)
	if err != nil {
		return report, err
	}
	report.Revision = rev
	files, sha, err := policy.RevisionFiles(s.controlCheckout(), rev)
	if err != nil {
		return report, err
	}
	if sha != rev {
		return report, errors.New("policy commit changed")
	}
	upload := *s
	upload.Timeout = time.Minute
	r, err := upload.run(actor, hub.Command{Op: "policy.apply", Item: item, Epoch: epoch, Branch: control, Revision: rev, Upload: files, WhenClear: whenClear})
	if err != nil {
		return report, err
	}
	if r.Applied == nil {
		return report, errors.New("missing apply report")
	}
	return *r.Applied, nil
}

func (s *Store) controlCheckout() string {
	return filepath.Dir(filepath.Dir(s.remote.dir))
}

func (s *Store) ApplyFromStation(actor, item string, epoch uint64, branch string, load factory.PolicySource) (factory.ApplyReport, error) {
	if s.Local != nil {
		return s.local().ApplyFromStation(actor, item, epoch, branch, load)
	}
	if item == "" {
		return factory.ApplyReport{}, errors.New("policy apply from a station needs the item")
	}
	return s.applyRemote(actor, item, epoch, branch, false, load)
}

// OpenTrain opens a member's release train at the hub (factory.OpenTrain).
func (s *Store) OpenTrain(actor, workflow, member string, sel factory.TrainStep) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpTrainOpen, Workflow: workflow, Member: member, Train: &sel})
	return r.Item, err
}

// ClaimTrain claims a candidate's train lease at the hub (factory.ClaimTrain).
func (s *Store) ClaimTrain(actor, id string) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpTrainClaim, Item: id})
	return r.Item, err
}

// RecordTrain records a candidate's step at the hub (factory.RecordTrain).
func (s *Store) RecordTrain(actor, id string, n uint64, step factory.TrainStep) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpTrainStep, Item: id, Epoch: n, Train: &step})
	return err
}

// Upgraded records driver.upgraded at the hub (factory.Upgraded).
func (s *Store) Upgraded(actor string, u factory.Upgrade) error {
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.run(actor, hub.Command{Op: factory.OpDriverUpgraded, Item: u.Candidate, Evidence: string(b)})
	return err
}

// RolledBack records driver.rolled-back at the hub (factory.RolledBack).
func (s *Store) RolledBack(actor string, u factory.Upgrade) error {
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.run(actor, hub.Command{Op: factory.OpDriverRolledBack, Item: u.Candidate, Evidence: string(b)})
	return err
}

func (s *Store) TrainCleaned(actor, id string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpTrainCleaned, Item: id})
	return err
}

// HoldOverdueUpgrade asks the hub to hold a candidate whose upgrade is
// overdue (factory.HoldOverdueUpgrade). It reports whether the candidate
// is held now.
func (s *Store) HoldOverdueUpgrade(actor, id string) (bool, error) {
	if _, err := s.run(actor, hub.Command{Op: hub.OpUpgradeOverdue, Item: id}); err != nil {
		return false, err
	}
	st, err := s.Snapshot()
	if err != nil {
		return false, err
	}
	it := st.Items[id]
	return it != nil && it.Hold != nil, nil
}

func (s *Store) HoldContained(id string, epoch uint64, evidence string) (bool, error) {
	if _, err := s.run("", hub.Command{Op: factory.OpContainment, Item: id, Epoch: epoch, Evidence: evidence}); err != nil {
		return false, err
	}
	st, err := s.Snapshot()
	if err != nil {
		return false, err
	}
	it := st.Items[id]
	return it != nil && it.Hold != nil && it.Hold.Obligation == factory.Containment, nil
}

// PutBlob stores evidence: at the hub for a joined replica, else locally.
func (s *Store) PutBlob(data []byte) (string, error) {
	if s.Local != nil {
		return s.local().PutBlob(data)
	}
	c, err := s.remote.client()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	defer cancel()
	return c.PutBlob(ctx, data)
}

func (s *Store) RecordLanding(actor, id string, epoch uint64, rev string) error {
	_, err := s.run(actor, hub.Command{Op: "item.land", Item: id, Epoch: epoch, Revision: rev})
	return err
}

func (s *Store) Ask(actor string, ask factory.AskFile) (factory.Result, error) {
	r, err := s.run(actor, hub.Command{Op: "request.ask", Epoch: ask.Epoch, Ask: &ask})
	return r.Result, err
}

func (s *Store) Answer(actor, id, answer, receipt string) error {
	_, err := s.run(actor, hub.Command{Op: "request.answer", Item: id, Answer: answer, Receipt: receipt})
	return err
}

func (s *Store) AnswerAct(actor, id, answer string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpRequestAct, Item: id, Answer: answer})
	return err
}

func (s *Store) RecordAct(actor, id string, out factory.ActOutcome) error {
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	_, err = s.run(actor, hub.Command{Op: factory.OpRequestActed, Item: id, Evidence: string(data)})
	return err
}

func (s *Store) Park(actor, id, why string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpPark, Item: id, Evidence: why})
	return err
}

func (s *Store) AbandonTrain(actor, id, why string) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpTrainAbandon, Item: id, Evidence: why})
	return r.Item, err
}

func (s *Store) CloseCandidate(actor, id, why string) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpCandidateClose, Item: id, Evidence: why})
	return r.Item, err
}

func (s *Store) CloseRequest(actor, id, why string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpRequestClose, Item: id, Evidence: why})
	return err
}

func (s *Store) TagStory(actor, id string, add, rm []string) (*factory.Item, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpStoryTag, Item: id, Add: add, Remove: rm})
	return r.Item, err
}

func (s *Store) ConfirmStory(actor, id string) (factory.Result, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpStoryConfirm, Item: id})
	return r.Result, err
}

func (s *Store) SetTagPriority(actor, tag, level string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpPrioritySet, Tag: tag, Level: level})
	return err
}

func (s *Store) ClearTagPriority(actor, tag string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpPriorityClear, Tag: tag})
	return err
}

func (s *Store) Unpark(actor, id, why string) error {
	_, err := s.UnparkItem(actor, id, why)
	return err
}

func (s *Store) UnparkItem(actor, id, why string) (factory.Result, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpUnpark, Item: id, Evidence: why})
	return r.Result, err
}

func (s *Store) ReviseStory(actor string, st factory.StoryFile, why string) (factory.Result, error) {
	r, err := s.run(actor, hub.Command{Op: factory.OpStoryRevise, Item: st.ID, Story: &st, Evidence: why})
	return r.Result, err
}

// Return is satelle return: an owner moves an item back to an earlier station.
func (s *Store) Return(actor, id, why string) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpReturn, Item: id, Evidence: why})
	return err
}

func (s *Store) Resume(actor, id string, r factory.Resume) error {
	_, err := s.run(actor, hub.Command{Op: factory.OpResume, Item: id, Rework: r.Rework, Evidence: r.Why, Revision: r.Tip, Main: r.Main})
	return err
}

func (s *Store) RecordFault(actor, id string, in factory.FaultReport) (string, error) {
	r, err := s.run(actor, hub.Command{Op: "fault.record", Item: id, Epoch: in.Epoch, Gate: in.Gate, Findings: in.Findings, Cause: in.Cause, Evidence: in.Evidence})
	return r.ID, err
}

// Peek reads the ledger at dir and writes nothing: no lock file, no
// quarantine marker, no recovery rename and no upgrade on disk (satelle
// factory doctor). A joined replica is verified as Snapshot verifies it, and
// principal is the principal it joined as; a local ledger is read as
// factory.Open reads it ("" principal). A replica being published at the same
// moment may fail to read; the caller reports that and may run again.
func Peek(dir string) (state *factory.State, principal string, err error) {
	cfg, err := hubSettings(dir)
	if err != nil {
		return nil, "", err
	}
	if cfg.Hub == "" {
		if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
			return nil, "", errors.New("replica without pinned hub.local.toml; restore machine settings")
		}
		s, err := (&factory.Factory{Dir: dir}).Snapshot()
		return s, "", err
	}
	r := &remote{dir: dir, url: cfg.Hub}
	if _, err := os.Stat(r.path("replica/QUARANTINED")); err == nil {
		return nil, "", ErrQuarantined
	}
	var v view
	if err := r.read(&v); err != nil {
		return nil, "", fmt.Errorf("invalid replica: %w", err)
	}
	return r.leased(v), v.Principal, nil
}

func (s *Store) Joined() bool { return s.remote != nil }

func (s *Store) ObserveReport(ctx context.Context, item string) (*hub.ObserveReport, error) {
	if s.Local != nil {
		st, err := s.Local.Snapshot()
		if err != nil {
			return nil, err
		}
		return hub.ReportObservations(st, item)
	}
	c, err := s.remote.client()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHubUnreachable, err)
	}
	rep, err := c.Observations(ctx, item)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHubUnreachable, err)
	}
	return rep, nil
}
