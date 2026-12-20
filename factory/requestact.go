package factory

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	Approved = "approved"
	Denied   = "denied"

	OpRequestAct   = "request.act"
	OpRequestActed = "request.acted"

	maxEvidenceLines = 5
	maxEvidenceLine  = 160
	maxActOutput     = 2000
)

var PersonActs = []string{
	"principal add", "story stale", "story cancel", "story close", "story done", "advisory accept",
	"policy apply --cancel", "policy apply", "hub seed", "hub members", "hub grants",
}

var CredentialActs = []string{"hub token", "hub invite"}

func PersonAct(argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("an act needs a satelle command")
	}
	line := strings.Join(argv, " ")
	if argv[0] == "satelle" {
		return "", fmt.Errorf("act %q: give the words after satelle", line)
	}
	for _, w := range argv {
		if strings.TrimSpace(w) == "" || strings.ContainsAny(w, "\n\r\x00") {
			return "", fmt.Errorf("act %q has a blank or multi-line word", line)
		}
	}
	for _, cmd := range CredentialActs {
		if slices.Equal(prefix(argv, len(strings.Fields(cmd))), strings.Fields(cmd)) {
			return "", fmt.Errorf("act %q prints a credential, which a request would record in the ledger; a person runs satelle %s at their own terminal", line, cmd)
		}
	}
	for _, cmd := range PersonActs {
		words := strings.Fields(cmd)
		if !slices.Equal(prefix(argv, len(words)), words) {
			continue
		}
		if cmd == "story cancel" && slices.ContainsFunc(argv, func(w string) bool {
			flag := strings.TrimLeft(strings.SplitN(w, "=", 2)[0], "-")
			return flag == "superseded-by" || flag == "landed-at"
		}) {
			return "", fmt.Errorf("act %q is not a person's act: an orchestrator cancels a superseded story, or one that landed elsewhere, itself", line)
		}
		return cmd, nil
	}
	for _, g := range Guards {
		words := strings.Fields(g.Command)
		if g.Role != OwnerRole && slices.Equal(prefix(argv, len(words)), words) {
			return "", fmt.Errorf("act %q is not a person's act: role %s runs satelle %s itself (person's acts: %s)", line, g.Role, g.Command, strings.Join(PersonActs, ", "))
		}
	}
	return "", fmt.Errorf("act %q is not a satelle command a request can carry (person's acts: %s)", line, strings.Join(PersonActs, ", "))
}

func prefix(argv []string, n int) []string {
	if len(argv) < n {
		return nil
	}
	return argv[:n]
}

func (a *Andon) ActFor(answer string) []string {
	switch {
	case answer == Denied:
		return nil
	case len(a.Act) > 0 && answer == Approved:
		return a.Act
	}
	for _, o := range a.Options {
		if o.ID == answer {
			return o.Act
		}
	}
	return nil
}

func (ask AskFile) acts() error {
	if ask.Kind == "decision" && len(ask.Act) > 0 {
		return errors.New("a decision's acts belong to its options")
	}
	if len(ask.Act) > 0 && ask.Kind != "action" {
		return fmt.Errorf("a request of kind %q carries no act; an act is an action's, or a decision option's", ask.Kind)
	}
	carries := len(ask.Act) > 0
	if carries {
		if _, err := PersonAct(ask.Act); err != nil {
			return err
		}
	}
	for _, o := range ask.Options {
		if len(o.Act) == 0 {
			continue
		}
		carries = true
		if _, err := PersonAct(o.Act); err != nil {
			return fmt.Errorf("option %s: %w", o.ID, err)
		}
	}
	if !carries {
		return nil
	}
	if ask.Why == "" {
		return errors.New("a request with an act needs why_unsettled, the brief text a person reads")
	}
	if len(ask.Evidence) > maxEvidenceLines {
		return fmt.Errorf("a request with an act carries at most %d lines of evidence, not %d", maxEvidenceLines, len(ask.Evidence))
	}
	for _, line := range ask.Evidence {
		if len(line) > maxEvidenceLine || strings.ContainsAny(line, "\n\r") {
			return fmt.Errorf("evidence %q is not one short line (at most %d characters)", line, maxEvidenceLine)
		}
	}
	return nil
}

func (s *State) openForAnswer(actor, id, answer, verb string) (*Item, error) {
	if !s.Blank {
		return nil, fmt.Errorf("this ledger runs the v2 compiled substrate; %s needs a ledger created by satelle init", verb)
	}
	it := s.Items[id]
	if it == nil || it.Kind != RequestKind || it.Andon == nil {
		return nil, fmt.Errorf("no request %s", id)
	}
	a := it.Andon
	switch {
	case a.Status == "answered" || it.Done && a.Status == "forwarded":
		return nil, fmt.Errorf("%s is already answered", id)
	case a.Status != "forwarded":
		return nil, fmt.Errorf("%s was settled by its policy and is not waiting for an operator", id)
	}
	if err := requirePerson(s.Authority, actor, a.Role, "answering "+id); err != nil {
		return nil, err
	}
	if a.Mode == "decision" && answer != Denied && !slices.ContainsFunc(a.Options, func(o AndonOption) bool { return o.ID == answer }) {
		ids := make([]string, len(a.Options))
		for i, o := range a.Options {
			ids[i] = o.ID
		}
		return nil, fmt.Errorf("%q is not an option of %s (%s)", answer, id, strings.Join(ids, ", "))
	}
	return it, nil
}

func (f *Factory) AnswerAct(actor, id, answer string) error {
	answer = strings.TrimSpace(answer)
	return f.update(func(s *State) error {
		it, err := s.openForAnswer(actor, id, answer, "answer")
		if err != nil {
			return err
		}
		a := it.Andon
		act := a.ActFor(answer)
		if len(act) == 0 {
			return fmt.Errorf("answer %q to %s runs no act", answer, id)
		}
		s.record(actor, "request.answered", id, "", mustJSON(map[string]any{
			"answer": answer, "act": act, "policy": a.Policy, "item": a.Item, "acting": true}))
		a.Answer, a.AnsweredBy, a.Acting, a.Failure = answer, actor, s.Sequence, ""
		return nil
	})
}

type ActOutcome struct {
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
}

type ActEvent struct {
	Seq     uint64 `json:"seq"`
	Op      string `json:"op"`
	Subject string `json:"subject,omitempty"`
}

func (f *Factory) RecordAct(actor, id string, out ActOutcome) ([]ActEvent, error) {
	var linked []ActEvent
	err := f.update(func(s *State) error {
		linked = nil
		it := s.Items[id]
		if it == nil || it.Kind != RequestKind || it.Andon == nil {
			return fmt.Errorf("no request %s", id)
		}
		a := it.Andon
		if a.Acting == 0 || a.AnsweredBy != actor || it.Done || a.Status != "forwarded" {
			return fmt.Errorf("%s has no act %s is running", id, actor)
		}
		for _, e := range s.bodies() {
			if e.Sequence > a.Acting && e.Actor == actor && !strings.HasPrefix(e.Operation, "request.") {
				linked = append(linked, ActEvent{Seq: e.Sequence, Op: e.Operation, Subject: e.Subject})
			}
		}
		act := a.ActFor(a.Answer)
		output := strings.TrimSpace(out.Output)
		if len(output) > maxActOutput {
			output = output[:maxActOutput]
		}
		evidence := map[string]any{"answer": a.Answer, "act": act, "answered": a.Acting, "ok": out.Error == "",
			"events": linked, "output": output, "policy": a.Policy, "item": a.Item}
		if out.Error != "" {
			evidence["error"] = out.Error
			s.record(actor, OpRequestActed, id, "", mustJSON(evidence))
			a.Answer, a.AnsweredBy, a.Acting, a.Failure = "", "", 0, out.Error
			return nil
		}
		s.record(actor, OpRequestActed, id, "", mustJSON(evidence))
		receipts := make([]string, len(linked))
		for i, e := range linked {
			receipts[i] = fmt.Sprintf("#%d %s %s", e.Seq, e.Op, e.Subject)
		}
		answer := a.Answer
		a.Status, a.Receipt, a.Acting, a.Failure = "answered", "act: "+strings.TrimSpace(strings.Join(receipts, ", ")), 0, ""
		it.Done = true
		return s.releaseAnswered(actor, it, answer)
	})
	return linked, err
}

func (s *State) releaseAnswered(actor string, it *Item, answer string) error {
	a := it.Andon
	linked := s.Items[a.Item]
	if linked != nil && a.Cause == FailureUntraceable && approvedAnswer(answer) {
		s.recordLanding(linked.Member, a.Revision, false)
	}
	if linked == nil || linked.CheckWait == nil || linked.CheckWait.Gate != "andon" || linked.CheckWait.Cause != it.ID {
		return nil
	}
	s.touch(linked.ID)
	linked.CheckWait = nil
	if a.Revision != "" {
		return s.answerRiskAndon(actor, it, answer)
	}
	return nil
}
