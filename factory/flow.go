package factory

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// OpFlowDeferred records a story new by an agent that an earlier limit on
// open work deferred: its evidence names the story file's source and content
// digest, the open count and the limit. Nothing was raised. Story new no
// longer defers; the events already recorded are still listed while waiting.
const OpFlowDeferred = "flow.deferred"

// DependsOnField is the field of a "## Depends on" section.
const DependsOnField = "depends-on"

const DependsOnTagPrefix = DependsOnField + ":"

// UnstartedStories counts the stories the factory has not started: those
// waiting in the inbox, unconfirmed included, and those queued at their
// workflow's start station. A story at a later station is not counted.
func (s *State) UnstartedStories() int {
	n := 0
	for _, it := range s.Items {
		if it.Kind == StoryKind && it.Finished() == "" && s.inBacklog(it) {
			n++
		}
	}
	return n
}

const ThroughputWindow = 7 * 24 * time.Hour

type OpenLimitInForce struct {
	Limit  int `json:"limit,omitempty"`
	Floor  int `json:"open_limit,omitempty"`
	Days   int `json:"open_days,omitempty"`
	Done   int `json:"done_last_7_days"`
	Scaled int `json:"scaled,omitempty"`
}

func (s *State) OpenLimit() int {
	return s.OpenLimitAt(s.wallNow()).Limit
}

func (s *State) OpenLimitAt(now time.Time) OpenLimitInForce {
	if s.Policy == nil || s.Policy.OpenLimit <= 0 {
		return OpenLimitInForce{}
	}
	l := OpenLimitInForce{Limit: s.Policy.OpenLimit, Floor: s.Policy.OpenLimit, Days: s.Policy.OpenDays}
	if l.Days <= 0 {
		return l
	}
	l.Done = s.StoriesDoneSince(now.Add(-ThroughputWindow))
	l.Scaled = (l.Days*l.Done + 6) / 7
	l.Limit = max(l.Floor, l.Scaled)
	return l
}

func (l OpenLimitInForce) Computed() string {
	switch {
	case l.Limit <= 0:
		return "no limit"
	case l.Days <= 0:
		return fmt.Sprintf("[flow] open_limit %d", l.Floor)
	}
	return fmt.Sprintf("the larger of [flow] open_limit %d and open_days %d times %d stories done in the last 7 days / 7 (%d)", l.Floor, l.Days, l.Done, l.Scaled)
}

func (s *State) StoriesDoneSince(since time.Time) int {
	last := map[string]time.Time{}
	for _, r := range s.IndexByOperation(OpAdvance, OpStoryDone, OpStoryClose) {
		it := s.Items[r.Item]
		if it == nil || it.Kind != StoryKind || !it.Done || it.Cancelled {
			continue
		}
		if at, ok := eventTime(r.At); ok && at.After(last[r.Item]) {
			last[r.Item] = at
		}
	}
	n := 0
	for _, at := range last {
		if at.After(since) {
			n++
		}
	}
	return n
}

func (s *State) OverLimitRoles() []string {
	if s.Policy == nil || len(s.Policy.OverLimitRoles) == 0 {
		return slices.Clone(kernel.DefaultOverLimitRoles)
	}
	return slices.Clone(s.Policy.OverLimitRoles)
}

func (s *State) overLimitReason(unstarted int, limit OpenLimitInForce) string {
	return fmt.Sprintf("the factory's unstarted backlog is at its limit: %d stories not started, limit %d (%s, [flow] in satelle.toml); raised by an agent, it waits unconfirmed in the inbox until a principal with role %s confirms it (satelle story confirm ID)",
		unstarted, limit.Limit, limit.Computed(), strings.Join(s.OverLimitRoles(), " or "))
}

func (s *State) checkOpenLimit(actor string, st *StoryFile) error {
	if st.Superseding != "" {
		switch other := s.Items[st.Superseding]; {
		case other == nil || other.Kind != StoryKind:
			return fmt.Errorf("--superseding %s: no story %s in the ledger", st.Superseding, st.Superseding)
		case other.Finished() != "":
			return fmt.Errorf("--superseding %s: %s is already %s; only an open story is superseded", st.Superseding, st.Superseding, other.Finished())
		}
	}
	p, ok := s.Authority[actor]
	switch {
	case s.Policy == nil || s.Policy.OpenLimit <= 0, !ok, p.Person, st.State == StateDone, st.Superseding != "":
		return nil
	}
	limit := s.OpenLimitAt(s.wallNow())
	unstarted := s.UnstartedStories()
	if unstarted < limit.Limit || s.namedAsDependency(*st) != "" {
		return nil
	}
	st.overLimit = s.overLimitReason(unstarted, limit)
	return nil
}

// namedAsDependency returns the ID of an open story whose dependencies name
// st, else "". Dependencies are a story's "## Depends on" section and any
// line starting "Depends on:" in its fields; st is named by its id, its
// source path (with or without .md) or its file name (with or without .md).
func (s *State) namedAsDependency(st StoryFile) string {
	names := storyNames(st)
	if len(names) == 0 {
		return ""
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" {
			continue
		}
		deps := dependencyText(it.Fields, it.Tags)
		for _, name := range names {
			if mentions(deps, name) {
				return id
			}
		}
	}
	return ""
}

// storyNames are the names an open story's dependencies may use for st.
func storyNames(st StoryFile) []string {
	var out []string
	add := func(n string) {
		if n = strings.TrimSpace(n); n != "" && n != "." && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	add(st.ID)
	if st.Source != "" && st.Source != "-" {
		src := path.Clean(st.Source)
		add(src)
		add(strings.TrimSuffix(src, ".md"))
		add(path.Base(src))
		add(strings.TrimSuffix(path.Base(src), ".md"))
	}
	return out
}

// dependencyText gathers what a story names as its dependencies.
func dependencyText(fields map[string]string, tags []string) string {
	var b strings.Builder
	b.WriteString(fields[DependsOnField])
	for _, tag := range tags {
		if dep, ok := strings.CutPrefix(tag, DependsOnTagPrefix); ok {
			b.WriteString("\n")
			b.WriteString(dep)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		for line := range strings.SplitSeq(fields[k], "\n") {
			line = strings.TrimLeft(line, " \t>*-")
			if len(line) >= len("depends on:") && strings.EqualFold(line[:len("depends on:")], "depends on:") {
				b.WriteString("\n")
				b.WriteString(line[len("depends on:"):])
			}
		}
	}
	return b.String()
}

// mentions reports whether text names name as a whole word: the characters
// either side of it are not letters, digits, '_' or '-'.
func mentions(text, name string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(name)
		if (start == 0 || !nameByte(text[start-1])) && (end == len(text) || !nameByte(text[end])) {
			return true
		}
		i = start + 1
	}
}

func nameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// DeferredStory is a story file a flow.deferred recorded that is still waiting:
// no story has been raised from its source or with its content since.
type DeferredStory struct {
	Source string `json:"source"`
	SHA256 string `json:"sha256"`
	Title  string `json:"title,omitempty"`
	// At is when it was first deferred; Actor is who raised it then.
	At    string `json:"at"`
	Actor string `json:"actor"`
	// Times counts its deferrals.
	Times int `json:"times"`
}

// DeferredStories lists the deferred story files still waiting, oldest
// first. One file deferred again is listed once, at its first deferral, with
// the content digest of its latest deferral.
func (s *State) DeferredStories() []DeferredStory {
	var waiting []deferral
	if sum := s.historySummary(); sum != nil {
		waiting = sum.waiting
	} else {
		waiting = s.waitingDeferrals(s.PinnedEvents(OpFlowDeferred))
	}
	out := make([]DeferredStory, len(waiting))
	for i, x := range waiting {
		out[i] = x.d
	}
	return out
}

type deferral struct {
	d    DeferredStory
	seq  uint64
	seqs []uint64
}

func (s *State) waitingDeferrals(events []Event) []deferral {
	byKey := map[string]*deferral{}
	for _, e := range events {
		if e.Operation != OpFlowDeferred {
			continue
		}
		var ev struct {
			Source, SHA256, Title string
		}
		if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			continue
		}
		key := ev.Source
		if key == "" || key == "-" {
			key = "sha256:" + ev.SHA256
		}
		if x, ok := byKey[key]; ok {
			x.d.SHA256, x.d.Title = ev.SHA256, ev.Title
			x.d.Times++
			x.seqs = append(x.seqs, e.Sequence)
			continue
		}
		byKey[key] = &deferral{d: DeferredStory{Source: ev.Source, SHA256: ev.SHA256, Title: ev.Title, At: e.At, Actor: e.Actor, Times: 1},
			seq: e.Sequence, seqs: []uint64{e.Sequence}}
	}
	return waitingOf(s, byKey)
}

// waitingOf is the deferrals of byKey no story has been raised from since:
// none from the same source, none with the same content, oldest first.
func waitingOf(s *State, byKey map[string]*deferral) []deferral {
	if len(byKey) == 0 {
		return nil
	}
	raisedSource, raisedDigest := make(map[string]bool, len(byKey)), make(map[string]bool, len(byKey))
	for _, x := range byKey {
		if x.d.Source != "" && x.d.Source != "-" {
			raisedSource[x.d.Source] = false
		}
		raisedDigest[x.d.SHA256] = false
	}
	for _, it := range s.Items {
		if it.Kind != StoryKind {
			continue
		}
		if _, waits := raisedSource[it.Source]; waits && it.Source != "" && it.Source != "-" {
			raisedSource[it.Source] = true
		}
		if _, waits := raisedDigest[it.SourceDigest]; waits && it.SourceDigest != "" {
			raisedDigest[it.SourceDigest] = true
		}
	}
	var waiting []deferral
	for _, x := range byKey {
		if (x.d.Source != "" && x.d.Source != "-" && raisedSource[x.d.Source]) || raisedDigest[x.d.SHA256] {
			continue
		}
		waiting = append(waiting, *x)
	}
	sort.Slice(waiting, func(i, j int) bool { return waiting[i].seq < waiting[j].seq })
	return waiting
}

type AwaitingPerson struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	RaisedBy string `json:"raised_by"`
	At       string `json:"at"`
	Reason   string `json:"reason"`
}

func (s *State) AwaitingPersonStories() []AwaitingPerson {
	var out []AwaitingPerson
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if !it.AwaitsConfirmation() || !it.Unconfirmed.RaisedOverLimit() {
			continue
		}
		out = append(out, AwaitingPerson{ID: id, Title: it.Fields["title"], RaisedBy: it.Unconfirmed.RaisedBy, At: it.Unconfirmed.At, Reason: it.Unconfirmed.OverLimit})
	}
	sort.SliceStable(out, func(i, j int) bool { return raisedAt(out[i].At).Before(raisedAt(out[j].At)) })
	return out
}

func raisedAt(at string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, at)
	return t
}
