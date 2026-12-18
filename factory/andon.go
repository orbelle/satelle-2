package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// RequestKind is an Andon request (prefix req). It is not placed on a workflow.
const RequestKind = "request"

// AskFile is a request file (appendix A.4). Item, when set, is the work that
// waits until a person answers; the CLI fills it from --item or SATELLE_ITEM.
type AskFile struct {
	Kind     string        `toml:"kind"`
	Policy   string        `toml:"policy"`
	Question string        `toml:"question"`
	Why      string        `toml:"why_unsettled"`
	Checked  []string      `toml:"checked"`
	Evidence []string      `toml:"evidence"`
	Options  []AndonOption `toml:"options"`
	Item     string        `toml:"-"`
	// Epoch is the lease epoch when Item has a live lease. The CLI sets it
	// from SATELLE_EPOCH; a request file cannot.
	Epoch uint64 `toml:"-"`
}

// ParseAsk reads a request file. Unknown keys are refused.
func ParseAsk(data []byte) (AskFile, error) {
	var ask AskFile
	dec := toml.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ask); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return AskFile{}, fmt.Errorf("request file: unknown keys: %s", strict.String())
		}
		return AskFile{}, fmt.Errorf("request file: %w", err)
	}
	ask.Kind = strings.TrimSpace(ask.Kind)
	ask.Policy = strings.TrimSpace(ask.Policy)
	ask.Question = strings.TrimSpace(ask.Question)
	ask.Why = strings.TrimSpace(ask.Why)
	return ask, nil
}

// Ask raises a request against the applied policy. Decision, approval and
// person requests are forwarded unscreened: this stage declares the screener
// and does not launch it, and the cord is never cut (SPEC 15.2). A delegated
// policy is settled without the operator. An exact duplicate (same item,
// policy and question) while one is open is refused, as is a request past
// the open cap (default 3).
func (f *Factory) Ask(actor string, ask AskFile) (Result, error) {
	var r Result
	err := f.update(func(s *State) error {
		r = Result{} // a stale-head retry starts over (transact)
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; ask needs a ledger created by satelle init")
		}
		if s.Policy == nil {
			return errors.New("no policy is applied; requests.toml is not in force")
		}
		if _, ok := s.Authority[actor]; !ok && !slices.Contains(ReservedActors, actor) {
			return fmt.Errorf("principal %q is not declared", actor)
		}
		for i := range ask.Options {
			ask.Options[i].ID = strings.TrimSpace(ask.Options[i].ID)
		}
		pol, ok := s.Policy.Requests.Policies[ask.Policy]
		if !ok {
			return fmt.Errorf("policy %q is not declared (policies: %s)", ask.Policy, strings.Join(slices.Sorted(maps.Keys(s.Policy.Requests.Policies)), ", "))
		}
		if ask.Question == "" {
			return errors.New("a request needs a question")
		}
		if err := ask.matches(pol.Mode); err != nil {
			return err
		}
		var linked *Item
		if ask.Item != "" {
			linked = s.Items[ask.Item]
			if linked == nil || linked.Kind == RequestKind || !active(linked) {
				return fmt.Errorf("item %s is not in flight", ask.Item)
			}
			if w := linked.CheckWait; w != nil && w.Gate != "andon" {
				return fmt.Errorf("%s is already waiting on %s", ask.Item, w.Gate)
			}
			now := f.now().UnixMilli()
			if linked.Lease != nil && linked.Lease.Until > now {
				if _, err := s.held(actor, ask.Item, ask.Epoch, now); err != nil {
					return err
				}
			} else if err := requirePerson(s.Authority, actor, pol.Role, "linking an item to a request"); err != nil {
				return err
			}
		}
		if err := ask.capacity(s, actor); err != nil {
			return err
		}
		id, err := s.newID(s.Prefix(RequestKind))
		if err != nil {
			return err
		}
		forward := pol.Mode != "delegated"
		status, verdict, screener := "delegated", "settle", "policy"
		if forward {
			status, verdict, screener = "forwarded", "forward", "unscreened"
		}
		it := &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": ask.Question}, Andon: &Andon{
			Policy: ask.Policy, Mode: pol.Mode, Role: pol.Role, Kind: ask.Kind,
			Question: ask.Question, Why: ask.Why, Options: slices.Clone(ask.Options),
			Item: ask.Item, Asker: actor, Status: status, Verdict: verdict, Screener: screener, Unscreened: forward,
		}}
		s.Items[id] = it
		fenced := uint64(0)
		if forward && linked != nil && linked.Lease != nil {
			fenced = linked.Lease.Epoch
		}
		evidence := map[string]any{
			"policy": ask.Policy, "mode": pol.Mode, "kind": ask.Kind, "question": ask.Question,
			"why_unsettled": ask.Why, "item": ask.Item, "asker": actor, "checked": ask.Checked, "evidence": ask.Evidence,
		}
		if fenced != 0 {
			evidence["fenced_epoch"] = fenced
		}
		s.record(actor, "request.new", id, "", mustJSON(evidence))
		s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{
			"verdict": verdict, "screener": screener, "unscreened": forward, "family": "",
		}))
		if !forward {
			it.Done = true
		} else if linked != nil {
			linked.CheckWait = &CheckWait{Gate: "andon", Cause: id}
			if linked.Lease != nil {
				linked.Lease = nil
				linked.Epoch++
			}
		}
		r = Result{ID: id, Item: it}
		return nil
	})
	return r, err
}

func (ask AskFile) matches(mode string) error {
	want := map[string]string{"decision": "decision", "approval": "approval", "person": "action"}[mode]
	switch {
	case mode == "delegated":
		if !slices.Contains([]string{"decision", "approval", "action"}, ask.Kind) {
			return fmt.Errorf("policy %q is delegated; kind must be decision, approval or action", ask.Policy)
		}
	case want == "":
		return fmt.Errorf("policy %q has unknown mode %q", ask.Policy, mode)
	case ask.Kind != want:
		return fmt.Errorf("policy %q is a %s; the request kind is %q", ask.Policy, mode, ask.Kind)
	}
	if mode == "decision" || ask.Kind == "decision" {
		seen := map[string]bool{}
		for _, o := range ask.Options {
			id := strings.TrimSpace(o.ID)
			if id == "" || seen[id] {
				return fmt.Errorf("policy %q: each option needs its own id", ask.Policy)
			}
			seen[id] = true
		}
		if mode == "decision" && len(seen) < 2 {
			return fmt.Errorf("policy %q is a decision; it needs at least two options", ask.Policy)
		}
	}
	return nil
}

func (ask AskFile) capacity(s *State, asker string) error {
	open := 0
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != RequestKind || it.Andon == nil || it.Done || it.Cancelled {
			continue
		}
		if it.Andon.Policy == ask.Policy && it.Andon.Item == ask.Item && it.Andon.Question == ask.Question {
			return fmt.Errorf("an open request %s already asks %q on policy %s", id, ask.Question, ask.Policy)
		}
		same := it.Andon.Item == "" && it.Andon.Asker == asker
		if ask.Item != "" {
			same = it.Andon.Item == ask.Item
		}
		if same {
			open++
		}
	}
	capn := s.Policy.Requests.Screening.OpenCap
	if capn <= 0 {
		capn = 3
	}
	if open >= capn {
		return fmt.Errorf("%d requests are open; the cap is %d", open, capn)
	}
	return nil
}

// Answer resolves a forwarded request. The actor is a person holding the
// policy's role. A decision answer is an option id; a person action needs a
// receipt; an approval is any non-blank answer. The linked item stops waiting.
func (f *Factory) Answer(actor, id, answer, receipt string) error {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return errors.New("an answer is required")
	}
	return f.update(func(s *State) error {
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; answer needs a ledger created by satelle init")
		}
		it := s.Items[id]
		if it == nil || it.Kind != RequestKind || it.Andon == nil {
			return fmt.Errorf("no request %s", id)
		}
		a := it.Andon
		switch {
		case a.Status == "answered":
			return fmt.Errorf("%s is already answered", id)
		case a.Status != "forwarded":
			// Delegated requests are done without an operator. Say so before
			// the role check: the caller may not hold that role.
			return fmt.Errorf("%s was settled by its policy and is not waiting for an operator", id)
		case it.Done:
			return fmt.Errorf("%s is already answered", id)
		}
		if err := requirePerson(s.Authority, actor, a.Role, "answering "+id); err != nil {
			return err
		}
		switch {
		case a.Mode == "person" && strings.TrimSpace(receipt) == "":
			return fmt.Errorf("policy %q is a person action; the answer needs a receipt", a.Policy)
		case a.Mode == "decision" && !slices.ContainsFunc(a.Options, func(o AndonOption) bool { return o.ID == answer }):
			ids := make([]string, len(a.Options))
			for i, o := range a.Options {
				ids[i] = o.ID
			}
			return fmt.Errorf("%q is not an option of %s (%s)", answer, id, strings.Join(ids, ", "))
		}
		a.Status, a.Answer, a.AnsweredBy, a.Receipt = "answered", answer, actor, strings.TrimSpace(receipt)
		it.Done = true
		waiting := false
		if linked := s.Items[a.Item]; linked != nil && linked.CheckWait != nil && linked.CheckWait.Gate == "andon" && linked.CheckWait.Cause == id {
			linked.CheckWait = nil
			waiting = true
		}
		answered := map[string]any{"answer": answer, "receipt": a.Receipt, "policy": a.Policy, "item": a.Item}
		if a.Revision != "" {
			answered["revision"], answered["station"] = a.Revision, a.Station
		}
		s.record(actor, "request.answered", id, "", mustJSON(answered))
		if waiting && a.Revision != "" {
			return s.answerRiskAndon(actor, it, answer)
		}
		return nil
	})
}
