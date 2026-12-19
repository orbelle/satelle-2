package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpStoryRecovered = "story.recovered"
	OriginRecovery   = "recovery"
	RecoveryPrefix   = "rcv_"
)

type RecoveryRequest struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Question   string   `json:"question"`
	Evidence   []string `json:"evidence,omitempty"`
	Raised     string   `json:"raised"`
	Approver   string   `json:"approver,omitempty"`
	ApprovedAt string   `json:"approved_at,omitempty"`
	Answer     string   `json:"answer,omitempty"`
}

type RecoverySession struct {
	Agent    string `json:"agent"`
	Family   string `json:"family"`
	Epoch    uint64 `json:"epoch"`
	Started  string `json:"started"`
	Ended    string `json:"ended,omitempty"`
	Exit     int    `json:"exit"`
	Revision string `json:"revision,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	Log      string `json:"log,omitempty"`
}

type Recovery struct {
	Story       string            `json:"story"`
	Member      string            `json:"member"`
	Workflow    string            `json:"workflow"`
	Policy      string            `json:"policy"`
	Step        string            `json:"step"`
	Spell       *StoppedSpell     `json:"spell,omitempty"`
	Request     RecoveryRequest   `json:"request"`
	Branch      string            `json:"branch,omitempty"`
	Base        string            `json:"base,omitempty"`
	Revision    string            `json:"revision,omitempty"`
	Sessions    []RecoverySession `json:"sessions,omitempty"`
	Checks      []CheckResult     `json:"checks,omitempty"`
	Reviews     []CheckResult     `json:"reviews,omitempty"`
	PullRequest *PullRequest      `json:"pull_request,omitempty"`
	Merge       *RecoveryRequest  `json:"merge,omitempty"`
	Main        string            `json:"main,omitempty"`
	Merged      string            `json:"merged,omitempty"`
	Recorded    string            `json:"recorded,omitempty"`
}

func (r Recovery) Blobs() []string {
	var out []string
	add := func(sum string) {
		if ValidBlobDigest(sum) && !slices.Contains(out, sum) {
			out = append(out, sum)
		}
	}
	for _, s := range r.Sessions {
		add(s.Prompt)
		add(s.Log)
	}
	for _, c := range slices.Concat(r.Checks, r.Reviews) {
		add(c.Output)
		for _, a := range c.Reviews {
			add(a.Prompt)
			add(a.Context)
			add(a.Output)
		}
	}
	if r.PullRequest != nil {
		add(r.PullRequest.Body)
		add(r.PullRequest.Output)
	}
	return out
}

func (r Recovery) Passed() bool {
	for _, c := range slices.Concat(r.Checks, r.Reviews) {
		if c.Revision != r.Revision || c.Result != "pass" && (c.Result != "reject" || c.Mode != kernel.Observe) {
			return false
		}
	}
	return slices.ContainsFunc(r.Reviews, r.crossFamilyPass)
}

func (r Recovery) crossFamilyPass(c CheckResult) bool {
	if c.Kind != "judge" || c.Result != "pass" {
		return false
	}
	return slices.ContainsFunc(c.Reviews, func(a ReviewAttempt) bool {
		return a.Result == "pass" && !a.Tampered && a.Family != "" &&
			!slices.ContainsFunc(r.Sessions, func(s RecoverySession) bool { return s.Family == a.Family })
	})
}

func (r Recovery) check() error {
	switch {
	case r.Story == "":
		return errors.New("a recovery names its story")
	case r.Request.ID == "" || r.Request.Approver == "":
		return errors.New("a recovery needs its request approved by the owner")
	case !commitShape.MatchString(r.Revision):
		return fmt.Errorf("the recovered revision %q must be a full commit ID", r.Revision)
	case !commitShape.MatchString(r.Merged):
		return fmt.Errorf("the merge revision %q must be a full commit ID", r.Merged)
	case len(r.Sessions) == 0:
		return errors.New("a recovery records the session that built it")
	case slices.ContainsFunc(r.Sessions, func(s RecoverySession) bool { return s.Family == "" }):
		return errors.New("a recovery session names its model family")
	case !r.Passed():
		return errors.New("a recovery is recorded only after its checks and review passed on its revision, the review by another model family than its sessions'")
	case r.PullRequest == nil || r.PullRequest.Exit != 0 || r.PullRequest.Action != "open":
		return errors.New("a recovery is recorded only after its pull request was opened")
	case r.PullRequest.Revision != r.Revision:
		return fmt.Errorf("the pull request opened %s, not the recovered revision %s", r.PullRequest.Revision, r.Revision)
	}
	for _, sum := range r.Blobs() {
		if !blobName.MatchString(sum) {
			return fmt.Errorf("evidence %q is not a blob digest", sum)
		}
	}
	return nil
}

func (s *State) recovers(actor string, r Recovery) error {
	p, ok := s.Authority[actor]
	switch {
	case ok && p.Person && slices.Contains(p.Roles, OwnerRole):
	case ok && !p.Person && kernel.Require(s.Authority, actor, DriverRole) == nil:
	default:
		return fmt.Errorf("principal %q may not record a recovery: it needs the driver role or the owner", actor)
	}
	return requirePerson(s.Authority, r.Request.Approver, OwnerRole, "approving a recovery story")
}

func (f *Factory) RecordRecovery(actor, id string, r Recovery) (*Item, error) {
	now := f.now().UnixMilli()
	var out *Item
	err := f.update(func(s *State) error {
		out = nil
		if r.Story != id {
			return fmt.Errorf("the recovery names %s, not %s", r.Story, id)
		}
		if err := r.check(); err != nil {
			return err
		}
		if err := s.recovers(actor, r); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind != StoryKind:
			return fmt.Errorf("no story %s", id)
		case it.Done && it.Revision == r.Merged && s.recoveredBy(id):
			out = cloneItem(it)
			return errUnchanged
		case it.Done:
			return fmt.Errorf("%s is already done at %s", id, cmpOr(it.Revision, "no revision"))
		case it.Cancelled:
			return fmt.Errorf("%s is cancelled", id)
		case it.Lease != nil && it.Lease.Until > now:
			return fmt.Errorf("%s is leased by %s until %d; its recovery is recorded once that lease ends", id, it.Lease.Owner, it.Lease.Until)
		}
		for _, other := range s.Items {
			if other.Train != nil && active(other) && slices.Contains(other.Train.Stories, id) {
				return fmt.Errorf("%s is carried by release train %s; settle the train first", id, other.ID)
			}
		}
		station := it.Station
		s.record(actor, OpStoryRecovered, id, station, mustJSON(r))
		it.Hold, it.CheckWait, it.Lease = nil, nil, nil
		it.Done, it.Revision = true, r.Merged
		s.recordLanding(it.Member, r.Merged, false)
		if flow, ok := s.Policy.Workflow(it.Workflow); ok && station != "" {
			it.Route = Route(flow)
		}
		s.record(actor, OpStoryDone, id, station, mustJSON(map[string]string{
			"origin": OriginRecovery, "revision": r.Merged, "request": r.Request.ID, "approver": r.Request.Approver,
			"recorded_by": actor}))
		out = cloneItem(it)
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return out, err
}

func (s *State) recoveredBy(id string) bool {
	for _, e := range s.ItemEvents(id) {
		if e.Operation == OpStoryRecovered && e.Subject == id {
			return true
		}
	}
	return false
}

func (s *State) Recovery(id string) (Recovery, bool) {
	var r Recovery
	found := false
	for _, e := range s.ItemEvents(id) {
		if e.Operation == OpStoryRecovered && e.Subject == id && json.Unmarshal([]byte(e.Evidence), &r) == nil {
			found = true
		}
	}
	return r, found
}

func RecoveryID(id string) bool {
	return strings.HasPrefix(id, RecoveryPrefix)
}
