package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpStoryKept       = "story.kept"
	OpStoryStale      = "story.stale"
	OpStaleBacklog    = "flow.stale-backlog"
	StaleBacklogCause = "stale-backlog"
	StaleKeep         = "keep"
	StaleArchive      = "archive"
	WhereUnconfirmed  = "unconfirmed"
	WhereQueued       = "queued"

	staleEvidenceStories = 4
)

type StaleSettle struct {
	Answer string   `json:"answer"`
	IDs    []string `json:"ids"`
	Why    string   `json:"why"`
}

type StaleSettled struct {
	Settled []string `json:"settled"`
	Skipped []string `json:"skipped,omitempty"`
}

func (s *State) StaleAfterLimit() (time.Duration, string) {
	if s.Policy == nil || s.Policy.StaleAfter == "" {
		return 0, ""
	}
	d, err := kernel.ParseWindow(s.Policy.StaleAfter)
	if err != nil || d <= 0 {
		return 0, ""
	}
	return d, s.Policy.StaleAfter
}

func StaleSettleAct(answer string, ids []string, why string) []string {
	return append([]string{"story", "stale", answer, "--why", why}, ids...)
}

func (s *State) unstartedWhere(it *Item, started bool) string {
	if it == nil || it.Kind != StoryKind || it.Finished() != "" || it.Lease != nil || it.Hold != nil || it.CheckWait != nil || started {
		return ""
	}
	if it.AwaitsConfirmation() {
		return WhereUnconfirmed
	}
	if flow, ok := s.Policy.Workflow(it.Workflow); ok && it.Station == flow.Start {
		return WhereQueued
	}
	return ""
}

func (s *State) unstartedSince() (map[string]time.Time, map[string]bool) {
	since, started := map[string]time.Time{}, map[string]bool{}
	for _, r := range s.IndexByOperation("story.new", OpStoryConfirm, "item.place", OpStoryKept, OpAdvance) {
		if r.Operation == OpAdvance {
			started[r.Item] = true
			continue
		}
		if at, ok := eventTime(r.At); ok && at.After(since[r.Item]) {
			since[r.Item] = at
		}
	}
	return since, started
}

func (s *State) StaleUnstarted(now time.Time) []StaleItem {
	limit, _ := s.StaleAfterLimit()
	if limit <= 0 {
		return nil
	}
	since, started := s.unstartedSince()
	request := s.OpenStaleRequest()
	var out []StaleItem
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		where := s.unstartedWhere(it, started[id])
		at, ok := since[id]
		if where == "" || !ok || now.Sub(at) <= limit {
			continue
		}
		x := StaleItem{Aged: *aged(it, at, now), Where: where,
			Recovery: fmt.Sprintf("keep it (satelle story stale keep --why REASON %s) or archive it (satelle story stale archive --why REASON %s)", id, id)}
		if x.Station == "" {
			x.Station = InboxStation
		}
		if request != "" {
			x.Recovery = fmt.Sprintf("satelle answer %s %s|%s", request, StaleKeep, StaleArchive)
		}
		out = append(out, x)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seconds > out[j].Seconds })
	return out
}

func (s *State) OpenStaleRequest() string {
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == RequestKind && it.Andon != nil && it.Andon.Cause == StaleBacklogCause && !it.Done && it.Andon.Status == "forwarded" {
			return id
		}
	}
	return ""
}

func (s *State) ownerDecisionPolicy() (string, string, error) {
	if s.Policy == nil {
		return "", "", errors.New("no policy is applied; requests.toml is not in force")
	}
	for _, name := range slices.Sorted(maps.Keys(s.Policy.Requests.Policies)) {
		if p := s.Policy.Requests.Policies[name]; p.Mode == "decision" && p.Role == OwnerRole {
			return name, p.Mode, nil
		}
	}
	return "", "", fmt.Errorf("no request policy of mode decision for role %s is declared, so the owner's keep or archive cannot be offered", OwnerRole)
}

func (f *Factory) RaiseStaleBacklog(actor string) (string, bool, error) {
	var id string
	var wrote bool
	err := f.update(func(s *State) error {
		id, wrote = "", false
		if err := s.MayHoldDriverLease(actor); err != nil {
			return fmt.Errorf("the stale backlog request is raised by the driver: %w", err)
		}
		if id = s.OpenStaleRequest(); id != "" {
			return errUnchanged
		}
		stale := s.StaleUnstarted(f.now())
		if len(stale) == 0 {
			return errUnchanged
		}
		name, mode, err := s.ownerDecisionPolicy()
		if err != nil {
			return err
		}
		if id, err = s.newID(s.Prefix(RequestKind)); err != nil {
			return err
		}
		_, after := s.StaleAfterLimit()
		ids := make([]string, len(stale))
		for i, x := range stale {
			ids[i] = x.ID
		}
		why := fmt.Sprintf("answered on %s: unstarted past [flow] stale_after %s", id, after)
		question := fmt.Sprintf("%s waited unstarted past the factory's stale age %s: keep them or archive them?", stories(len(ids)), after)
		evidence := make([]string, 0, staleEvidenceStories+1)
		for i, x := range stale {
			if i == staleEvidenceStories {
				evidence = append(evidence, fmt.Sprintf("and %d more: %s", len(stale)-i, strings.Join(ids[i:], " ")))
				break
			}
			evidence = append(evidence, clipLine(fmt.Sprintf("%s %s %s: %s", x.ID, x.Where, x.Age, x.Title)))
		}
		options := []AndonOption{
			{ID: StaleKeep, Label: "keep every story listed", Consequence: "each stays where it waits and its stale age starts again",
				Act: StaleSettleAct(StaleKeep, ids, why)},
			{ID: StaleArchive, Label: "archive every story listed", Consequence: "each is cancelled, and satelle story archive removes its file",
				Act: StaleSettleAct(StaleArchive, ids, why)},
		}
		reason := fmt.Sprintf("the backlog grows with work nobody started: %s unstarted longer than %s", stories(len(ids)), after)
		s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": question}, Andon: &Andon{
			Policy: name, Mode: mode, Role: OwnerRole, Kind: "decision", Question: question, Why: reason, Options: options,
			Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened", Unscreened: true,
			Cause: StaleBacklogCause, Evidence: evidence,
		}}
		s.record("satelle", "request.new", id, "", mustJSON(map[string]any{
			"policy": name, "mode": mode, "kind": "decision", "question": question, "why_unsettled": reason,
			"asker": "satelle", "cause": StaleBacklogCause, "stories": ids, "stale_after": after, "options": options, "evidence": evidence,
		}))
		s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{"verdict": "forward", "screener": "unscreened", "unscreened": true, "family": ""}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return id, wrote, err
}

func stories(n int) string {
	if n == 1 {
		return "1 story"
	}
	return fmt.Sprintf("%d stories", n)
}

func clipLine(line string) string {
	if len(line) > maxEvidenceLine {
		return line[:maxEvidenceLine]
	}
	return line
}

func (f *Factory) SettleStale(actor string, in StaleSettle) (StaleSettled, error) {
	var out StaleSettled
	in.Why = strings.TrimSpace(in.Why)
	err := f.update(func(s *State) error {
		out = StaleSettled{Settled: []string{}}
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; story stale needs a ledger created by satelle init")
		}
		if err := requirePerson(s.Authority, actor, OwnerRole, "keeping or archiving a stale story"); err != nil {
			return err
		}
		if in.Answer != StaleKeep && in.Answer != StaleArchive {
			return fmt.Errorf("story stale %q: answer %s or %s", in.Answer, StaleKeep, StaleArchive)
		}
		if in.Why == "" {
			return errors.New("story stale needs --why, the reason the ledger records")
		}
		if len(in.IDs) == 0 {
			return errors.New("story stale names at least one story")
		}
		_, started := s.unstartedSince()
		for _, id := range in.IDs {
			it := s.Items[id]
			if s.unstartedWhere(it, started[id]) == "" {
				out.Skipped = append(out.Skipped, id)
				continue
			}
			if slices.Contains(out.Settled, id) {
				continue
			}
			out.Settled = append(out.Settled, id)
			s.touch(id)
			if in.Answer == StaleKeep {
				s.record(actor, OpStoryKept, id, it.Station, mustJSON(map[string]string{"why": in.Why}))
				continue
			}
			it.Cancelled = true
			s.record(actor, OpStoryCancel, id, it.Station, mustJSON(map[string]string{"why": in.Why, "archived": "stale"}))
		}
		if len(out.Settled) == 0 {
			return fmt.Errorf("no story named waits unstarted: %s", strings.Join(in.IDs, ", "))
		}
		return nil
	})
	return out, err
}
