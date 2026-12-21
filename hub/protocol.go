// Package hub exposes the factory's transactions to authenticated replicas.
package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const Protocol = 3

const OldestProtocol = 1

func servedProtocol(header string, oldest int) (int, error) {
	v, err := strconv.Atoi(header)
	switch {
	case header == "":
		return Protocol, nil
	case err != nil || v < 1 || v > Protocol:
		return Protocol, fmt.Errorf("protocol mismatch: client %s, hub %d", header, Protocol)
	case v < oldest:
		return v, fmt.Errorf("protocol %d is no longer served: this hub speaks protocol %d; upgrade satelle on this machine to a build of protocol %d (satelle update)", v, Protocol, Protocol)
	}
	return v, nil
}

func sealRefusal(v int, release string) error {
	if v != 2 {
		return nil
	}
	reads := fmt.Sprintf("a satelle of /v1 protocol %d", Protocol)
	if release != "" {
		reads = "satelle " + release
	}
	return fmt.Errorf("this hub seals its ledger with seal %d, which %s reads; this satelle speaks protocol 2 and reads seal 2 only: upgrade satelle on this machine (satelle update)", factory.SealVersion, reads)
}

// OpUpgradeOverdue asks the hub to hold a candidate whose upgrade was not
// settled within the infrastructure bound (factory.HoldOverdueUpgrade).
const OpUpgradeOverdue = "train.upgrade-overdue"

const OpObserveBatch = "observe.batch"

const OpHostBatch = "host.batch"

type BatchEntry struct {
	Origin      factory.Origin       `json:"origin"`
	Observation *factory.Observation `json:"observation,omitempty"`
	Report      *factory.DriverClaim `json:"report,omitempty"`
}

const MaxObservationBatch = 500
const MaxBlob = blobstore.MaxSize
const PageSize = 1000

var ErrDiverged = errors.New("replica history diverged")

type Head struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

type Position struct {
	Hub  string `json:"hub"`
	Head Head   `json:"head"`
}

func At(s *factory.State) Position {
	seq, hash := s.Head()
	return Position{s.HubID, Head{seq, hash}}
}

func (p Position) Check(s *factory.State) error {
	if p.Hub != s.HubID || p.Head.Seq > s.Sequence || p.Head.Seq == 0 && p.Head.Hash != "" {
		return ErrDiverged
	}
	if p.Head.Seq == 0 {
		return nil
	}
	if row, ok := s.IndexAt(p.Head.Seq); !ok || row.Hash != p.Head.Hash {
		return ErrDiverged
	}
	return nil
}

type Event struct {
	ledger.Envelope
	Hash string `json:"hash"`
}

type Reply struct {
	Protocol int `json:"protocol"`
	Commands int `json:"commands,omitempty"`
	Position
	Principal    string           `json:"principal"`
	Integrity    string           `json:"integrity,omitempty"`
	State        *factory.State   `json:"state,omitempty"`
	Events       []Event          `json:"events,omitempty"`
	Prev         string           `json:"prev,omitempty"`
	Result       *Result          `json:"result,omitempty"`
	Identity     *Identity        `json:"identity,omitempty"`
	Grants       []GrantInfo      `json:"grants,omitempty"`
	Info         *HubInfo         `json:"info,omitempty"`
	Invitation   *Invitation      `json:"invitation,omitempty"`
	Members      []Member         `json:"members,omitempty"`
	Active       *ActiveFold      `json:"active,omitempty"`
	Changes      *ActiveChanges   `json:"changes,omitempty"`
	Item         *factory.Item    `json:"item,omitempty"`
	Digest       string           `json:"digest,omitempty"`
	Blobs        []BlobRef        `json:"blobs,omitempty"`
	Observations *ObserveReport   `json:"observations,omitempty"`
	Committed    *Head            `json:"committed,omitempty"`
	Replayed     bool             `json:"replayed,omitempty"`
	Error        string           `json:"error,omitempty"`
	Now          int64            `json:"now,omitempty"`
	Expiries     factory.Expiries `json:"expiries,omitempty"`
}

type Result struct {
	Token   string               `json:"token,omitempty"`
	Tokens  []factory.Token      `json:"tokens,omitempty"`
	Applied *factory.ApplyReport `json:"applied,omitempty"`
	factory.Result
	Presented    *factory.Presentation       `json:"presented,omitempty"`
	Warning      string                      `json:"warning,omitempty"`
	Wrote        bool                        `json:"wrote,omitempty"`
	Unavailable  *factory.Unavailable        `json:"unavailable,omitempty"`
	Results      []factory.CheckResult       `json:"results,omitempty"`
	Improvement  *factory.ImprovementOutcome `json:"improvement,omitempty"`
	Imported     []factory.ImportOutcome     `json:"imported,omitempty"`
	DriverLease  *factory.DriverLease        `json:"driver_lease,omitempty"`
	FlowLimits   []factory.FlowBreach        `json:"flow_limits,omitempty"`
	Dependencies *factory.DependencyBlock    `json:"dependencies,omitempty"`
	Refused      *PendingRefusal             `json:"pending_refused,omitempty"`
	Closed       []string                    `json:"closed,omitempty"`
	Data         json.RawMessage             `json:"data,omitempty"`
}

type Command struct {
	Tree   string            `json:"tree,omitempty"`
	Upload map[string][]byte `json:"-"`
	// Key is the idempotency key the client sends the command under; ""
	// sends it under a fresh one. A command sent again after a 503 with
	// Retry-After keeps its key, so it is committed at most once.
	Key      string `json:"-"`
	checkout string
	Grant    *kernel.Principal `json:"grant,omitempty"`
	Op       string            `json:"op"`
	Item     string            `json:"item,omitempty"`
	Epoch    uint64            `json:"epoch,omitempty"`
	Origin   factory.Origin    `json:"origin"`
	Base     *Position         `json:"base,omitempty"`
	// Expected is a precondition, never the source of identity.
	Expected    string             `json:"expected,omitempty"`
	Story       *factory.StoryFile `json:"story,omitempty"`
	Imports     []factory.Import   `json:"imports,omitempty"`
	Member      string             `json:"member,omitempty"`
	Station     string             `json:"station,omitempty"`
	Interactive bool               `json:"interactive,omitempty"`
	// For names the agent principal a driver claims for (claim): the lease's
	// owner, with the claiming driver principal as its dispatcher.
	For          string                    `json:"for,omitempty"`
	Policy       string                    `json:"policy,omitempty"`
	Branch       string                    `json:"branch,omitempty"`
	Revision     string                    `json:"revision,omitempty"`
	From         string                    `json:"from,omitempty"`
	To           string                    `json:"to,omitempty"`
	Evidence     string                    `json:"evidence,omitempty"`
	Observation  *factory.Observation      `json:"observation,omitempty"`
	Observations []factory.LateObservation `json:"observations,omitempty"`
	Batch        []BatchEntry              `json:"batch,omitempty"`
	Event        uint64                    `json:"event,omitempty"`
	Ask          *factory.AskFile          `json:"ask,omitempty"`
	Answer       string                    `json:"answer,omitempty"`
	Receipt      string                    `json:"receipt,omitempty"`
	Gate         string                    `json:"gate,omitempty"`
	Findings     []string                  `json:"findings,omitempty"`
	Cause        string                    `json:"cause,omitempty"`
	// Workflow names a release train's workflow (train.open).
	Workflow string             `json:"workflow,omitempty"`
	Train    *factory.TrainStep `json:"train,omitempty"`
	// SupersededBy names the story that supersedes a cancelled one (story.cancel).
	SupersededBy string               `json:"superseded_by,omitempty"`
	WhenClear    bool                 `json:"when_clear,omitempty"`
	Selection    string               `json:"selection,omitempty"`
	Dispatched   bool                 `json:"dispatched,omitempty"`
	Act          *Act                 `json:"act,omitempty"`
	Main         string               `json:"main,omitempty"`
	Seeded       *Position            `json:"seeded,omitempty"`
	Host         string               `json:"host,omitempty"`
	DriverEpoch  uint64               `json:"driver_epoch,omitempty"`
	Driver       *factory.DriverClaim `json:"driver,omitempty"`
	Add          []string             `json:"add,omitempty"`
	Remove       []string             `json:"remove,omitempty"`
	Tag          string               `json:"tag,omitempty"`
	Level        string               `json:"level,omitempty"`
	Rework       bool                 `json:"rework,omitempty"`
	Recovery     *factory.Recovery    `json:"recovery,omitempty"`
	Args         json.RawMessage      `json:"args,omitempty"`
}

func (c Command) Blobs() []string {
	var out []string
	add := func(sum string) {
		if factory.ValidBlobDigest(sum) && !slices.Contains(out, sum) {
			out = append(out, sum)
		}
	}
	add(c.Tree)
	add(c.Evidence)
	for _, in := range c.Imports {
		add(in.History)
		for _, a := range in.Attachments {
			add(a.SHA256)
		}
	}
	if c.Train != nil {
		add(c.Train.Evidence)
		add(c.Train.Output)
		for _, r := range c.Train.Results {
			add(r.Output)
		}
	}
	if c.Recovery != nil {
		for _, sum := range c.Recovery.Blobs() {
			add(sum)
		}
	}
	for _, sum := range c.actBlobs() {
		if !slices.Contains(out, sum) {
			out = append(out, sum)
		}
	}
	return out
}

// Apply dispatches to the existing kernel transactions, not the retired
// compiled delivery commands in Factory.Do. There is no generic event append.
func (c Command) Apply(f factory.Factory, actor string) (r Result, err error) {
	f.Origin = c.Origin
	f.DriverEpoch = c.DriverEpoch
	id, n := c.Item, c.Epoch
	if field := c.namedTarget(); field != "" {
		return r, fmt.Errorf("%w: %s carries no target, and this one names %s", ErrMalformed, c.Op, field)
	}
	if op, ok := registeredOp(c.Op); ok {
		return op.Apply(c, f, actor)
	}
	switch c.Op {
	case factory.OpDriverClaim, factory.OpDriverRenew, factory.OpDriverRelease, factory.OpDriverReport:
		return c.applyDriverLease(f, actor)
	case "principal.add":
		if c.Grant == nil {
			return r, errors.New("missing principal grant")
		}
		err = f.AddPrincipal(actor, id, *c.Grant)
	case "token.add":
		r.Token, err = AddToken(&f, actor, id)
	case "token.rm":
		err = f.ChangeToken(actor, factory.Token{ID: id}, true)
	case "token.ls":
		r.Tokens, err = f.ListTokens(actor)
	case "story.new":
		if c.Story == nil {
			return r, errors.New("missing story")
		}
		st := *c.Story
		r.Result, err = f.NewStory(actor, st)
	case factory.OpStoryImport:
		r.Imported, err = f.ImportStories(actor, c.Imports)
	case factory.OpStoryRevise:
		if c.Story == nil {
			return r, errors.New("missing story")
		}
		r.Result, err = f.ReviseStory(actor, *c.Story, c.Evidence)
	case "story.done":
		r.Item, err = f.RecordDone(actor, id, c.Revision)
	case factory.OpStoryClose:
		err = f.CloseStory(actor, id, c.Revision, c.Evidence)
	case factory.OpStoryRecovered:
		if c.Recovery == nil {
			return r, fmt.Errorf("%w: %s carries no recovery", ErrMalformed, c.Op)
		}
		r.Item, err = f.RecordRecovery(actor, id, *c.Recovery)
	case factory.OpStoryCancel:
		if c.Revision != "" {
			if c.SupersededBy != "" {
				return r, fmt.Errorf("%w: story.cancel names a superseding story or a landed commit, not both", ErrMalformed)
			}
			err = f.CancelLandedStory(actor, id, c.Evidence, c.Revision)
			break
		}
		err = f.CancelStory(actor, id, c.Evidence, c.SupersededBy)
	case factory.OpClaim:
		r.Item, err = f.Claim(actor, factory.Claim{Item: id, Member: c.Member, Station: c.Station, Interactive: c.Interactive, For: c.For, Selection: c.Selection})
		if err == nil {
			r.ID = r.Item.ID
			r.LeaseSeconds = factory.LeaseSeconds
		}
	case factory.OpRenew:
		r.Item, err = f.Renew(actor, id, n)
	case factory.OpRelease:
		err = f.Release(actor, id, n)
	case "lease.check":
		r.Item, err = f.CheckLease(actor, id, n)
	case factory.OpWorktree:
		err = f.RecordWorktree(actor, id, n, c.Branch, c.Revision)
	case factory.OpBind:
		r.Item, err = f.Bind(id, n, c.Origin.Session)
	case "renew.bound":
		r.Item, err = f.RenewBound(id, n, c.Origin.Session)
	case factory.OpPush:
		err = f.Push(actor, id, n, c.From, c.To)
	case factory.OpPushed:
		err = f.PushConfirmed(actor, id, n, c.To)
	case "push.diverged":
		err = f.PushDiverged(actor, id, n, c.To, c.Branch)
	case factory.OpPresent:
		var p factory.Presentation
		p, err = f.Present(actor, id, n, c.Revision)
		r.Presented = &p
	case factory.OpClassify:
		if c.Event == 0 && id != "" {
			// A would_refuse in the observation log, named by its ID.
			err = f.ClassifyObservation(actor, id, c.Evidence)
		} else {
			err = f.Classify(actor, c.Event, c.Evidence)
		}
	case "advisory.accept":
		err = f.AcceptAdvisory(actor, id, c.Evidence)
	case "observe":
		if c.Observation == nil {
			return r, errors.New("missing observation")
		}
		err = f.RecordLate(actor, *c.Observation)
	case OpObserveBatch:
		if len(c.Observations) == 0 || len(c.Observations) > MaxObservationBatch {
			return r, fmt.Errorf("%w: %s carries 1 to %d observations, and this one carries %d", ErrMalformed, c.Op, MaxObservationBatch, len(c.Observations))
		}
		err = f.RecordLateBatch(actor, c.Observations)
	case OpHostBatch:
		return c.applyHostBatch(f, actor)
	case factory.OpLaunch, factory.OpRunState:
		if c.Dispatched {
			return c.applyDriver(f)
		}
		if c.Op == factory.OpRunState {
			return c.applyRunState(f, actor)
		}
		var run factory.Run
		if err := json.Unmarshal([]byte(c.Evidence), &run); err != nil {
			return r, fmt.Errorf("session.launch: %w", err)
		}
		err = f.LaunchInteractive(actor, id, n, run)
	case "lease.orphan":
		err = f.RecordOrphan(actor, id, n, c.Revision, c.Branch)
	case "replica.diverged":
		err = f.RecordDivergence(actor, c.Evidence)
	case "request.ask":
		if c.Ask == nil {
			return r, errors.New("missing request")
		}
		ask := *c.Ask
		if ask.Epoch == 0 {
			ask.Epoch = c.Epoch
		}
		r.Result, err = f.Ask(actor, ask)
	case "request.answer":
		err = f.Answer(actor, id, c.Answer, c.Receipt)
	case factory.OpRequestAct:
		err = f.AnswerAct(actor, id, c.Answer)
	case factory.OpRequestActed:
		var out factory.ActOutcome
		if err := json.Unmarshal([]byte(c.Evidence), &out); err != nil {
			return r, fmt.Errorf("%s: %w", c.Op, err)
		}
		_, err = f.RecordAct(actor, id, out)
	case "fault.record":
		r.ID, err = f.RecordFault(actor, id, factory.FaultReport{Gate: c.Gate, Findings: c.Findings, Cause: c.Cause, Evidence: c.Evidence, Epoch: n})
	case "item.land":
		err = f.RecordLanding(actor, id, n, c.Revision)
	case factory.OpApplyCancel:
		var p factory.PendingApply
		p, err = f.CancelPendingApply(actor, c.Evidence)
		r.Applied = &factory.ApplyReport{Revision: p.Revision, Pending: &p}
	case factory.OpPark:
		err = f.Park(actor, id, c.Evidence)
	case factory.OpStoryTag:
		r.Item, err = f.TagStory(actor, id, c.Add, c.Remove)
	case factory.OpStoryConfirm:
		r.Result, err = f.ConfirmStory(actor, id)
	case factory.OpPrioritySet:
		_, err = f.SetTagPriority(actor, c.Tag, c.Level)
	case factory.OpPriorityClear:
		_, err = f.ClearTagPriority(actor, c.Tag)
	case factory.OpUnpark:
		r.Result, err = f.UnparkItem(actor, id, c.Evidence)
	case factory.OpTrainAbandon:
		r.Item, err = f.AbandonTrain(actor, id, c.Evidence)
	case factory.OpCandidateClose:
		r.Item, err = f.CloseCandidate(actor, id, c.Evidence)
	case factory.OpRequestClose:
		err = f.CloseRequest(actor, id, c.Evidence)
	case factory.OpReturn:
		err = f.Return(actor, id, c.Evidence)
	case factory.OpResume:
		err = f.Resume(actor, id, factory.Resume{Rework: c.Rework, Why: c.Evidence, Tip: c.Revision, Main: c.Main})
	case factory.OpTrainOpen:
		var step factory.TrainStep
		if c.Train != nil {
			step = *c.Train
		}
		r.Item, err = f.OpenTrain(actor, c.Workflow, c.Member, step)
		if err == nil {
			r.ID = r.Item.ID
		}
	case factory.OpTrainClaim:
		r.Item, err = f.ClaimTrain(actor, id)
	case factory.OpTrainStep:
		if c.Train == nil {
			return r, errors.New("missing train step")
		}
		err = f.RecordTrain(actor, id, n, *c.Train)
	case factory.OpDriverUpgraded, factory.OpDriverRolledBack:
		var u factory.Upgrade
		if err := json.Unmarshal([]byte(c.Evidence), &u); err != nil {
			return r, fmt.Errorf("%s: %w", c.Op, err)
		}
		if c.Op == factory.OpDriverUpgraded {
			err = f.Upgraded(actor, u)
		} else {
			err = f.RolledBack(actor, u)
		}
	case OpUpgradeOverdue:
		_, err = f.HoldOverdueUpgrade(actor, id)
	case OpHubRetire:
		if c.Seeded == nil {
			return r, errors.New("hub retire names the seeded head")
		}
		err = f.RetireHosted(actor, c.Seeded.Hub, factory.Head{Seq: c.Seeded.Head.Seq, Hash: c.Seeded.Head.Hash}, c.Host)
	case factory.OpContainment:
		_, err = f.HoldContained(id, n, c.Evidence)
	case factory.OpTrainCleaned:
		err = f.TrainCleaned(actor, id)
	default:
		return c.applyDriver(f)
	}
	return r, err
}

var ErrMalformed = errors.New("malformed command")

var settledByKernel = []string{"request.ask", "fault.record", factory.OpPresent, factory.OpReturn, factory.OpResume, factory.OpRetry}

func (c Command) namedTarget() string {
	if !slices.Contains(settledByKernel, c.Op) {
		return ""
	}
	switch {
	case c.To != "":
		return "to " + c.To
	case c.Station != "":
		return "station " + c.Station
	case c.Act != nil:
		return "an act"
	case c.Story != nil:
		return "a story"
	}
	return ""
}

func (c Command) applyRunState(f factory.Factory, actor string) (r Result, err error) {
	var st struct {
		State string `json:"state"`
		Pid   int    `json:"pid"`
		Why   string `json:"why"`
	}
	if err := json.Unmarshal([]byte(c.Evidence), &st); err != nil {
		return r, fmt.Errorf("session.state: %w", err)
	}
	_, err = f.SetOwnRunState(actor, c.Item, c.Epoch, st.State, st.Pid, st.Why)
	return r, err
}

func (c Command) applyHostBatch(f factory.Factory, actor string) (r Result, err error) {
	if len(c.Batch) == 0 || len(c.Batch) > MaxObservationBatch {
		return r, fmt.Errorf("%w: %s carries 1 to %d entries, and this one carries %d", ErrMalformed, c.Op, MaxObservationBatch, len(c.Batch))
	}
	for i, e := range c.Batch {
		if (e.Observation == nil) == (e.Report == nil) {
			return r, fmt.Errorf("%w: %s entry %d carries one observation or one report", ErrMalformed, c.Op, i+1)
		}
	}
	entries := make([]factory.HostEntry, len(c.Batch))
	for i, e := range c.Batch {
		entries[i] = factory.HostEntry{Origin: e.Origin, Observation: e.Observation, Report: e.Report}
	}
	refused, err := f.RecordHostBatch(actor, entries)
	if len(refused) > 0 {
		r.Warning = fmt.Sprintf("%s refused %d of its reports: %s", c.Op, len(refused), strings.Join(refused, "; "))
	}
	return r, err
}

func DriverLeaseOp(op string) bool {
	return op == factory.OpDriverClaim || op == factory.OpDriverRenew || op == factory.OpDriverRelease || op == factory.OpDriverReport
}

func (c Command) applyDriverLease(f factory.Factory, actor string) (r Result, err error) {
	if c.Driver == nil {
		return r, fmt.Errorf("%s: missing host and build", c.Op)
	}
	claim := *c.Driver
	claim.Epoch = c.Epoch
	var l factory.DriverLease
	switch c.Op {
	case factory.OpDriverClaim:
		l, err = f.ClaimDriver(actor, claim)
	case factory.OpDriverRenew:
		l, err = f.RenewDriver(actor, claim)
	case factory.OpDriverReport:
		return r, f.ReportDriver(actor, claim)
	default:
		return r, f.ReleaseDriver(actor, claim)
	}
	if err == nil {
		r.DriverLease = &l
	}
	return r, err
}
