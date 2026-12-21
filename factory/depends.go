package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	DependencyCancelled = "dependency-cancelled"
	OpDependencyCleared = "dependency.cleared"
)

type DependencyBlock struct {
	WaitsFor  []string `json:"waits_for,omitempty"`
	Cancelled string   `json:"cancelled,omitempty"`
	Wrote     bool     `json:"wrote,omitempty"`
}

func (b DependencyBlock) Blocked() bool { return len(b.WaitsFor) > 0 || b.Cancelled != "" }

func DependencyWaitCause(ids []string) string {
	return "waits for the stories it depends on to be done: " + strings.Join(ids, ", ")
}

func itemNames(it *Item) []string {
	return storyNames(StoryFile{ID: it.ID, Source: it.Source})
}

func (s *State) dependsOn(selfID string, fields map[string]string, tags []string) []string {
	text := dependencyText(fields, tags)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		other := s.Items[id]
		if id == selfID || other.Kind != StoryKind {
			continue
		}
		for _, name := range itemNames(other) {
			if mentions(text, name) {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

func (s *State) Dependencies(id string) []string {
	it := s.Items[id]
	if it == nil {
		return nil
	}
	return s.dependsOn(id, it.Fields, it.Tags)
}

type supersessionScan struct {
	n         int
	last      string
	cancelled map[string]string
	raised    map[string]string
}

func (s *State) recordedSupersessions() supersessionScan {
	events := s.bodies()
	sc := s.supersedes
	if sc.n > len(events) || sc.n > 0 && events[sc.n-1].Hash != sc.last {
		sc = supersessionScan{}
	}
	cloned := false
	add := func(m *map[string]string, k, v string) {
		if !cloned {
			sc.cancelled, sc.raised, cloned = maps.Clone(sc.cancelled), maps.Clone(sc.raised), true
		}
		if *m == nil {
			*m = map[string]string{}
		}
		(*m)[k] = v
	}
	for _, e := range events[sc.n:] {
		switch e.Operation {
		case OpStoryCancel:
			if !strings.Contains(e.Evidence, `"superseded_by"`) {
				continue
			}
			var ev struct {
				SupersededBy string `json:"superseded_by"`
			}
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.SupersededBy != "" {
				add(&sc.cancelled, e.Subject, ev.SupersededBy)
			}
		case "story.new":
			if !strings.Contains(e.Evidence, `"superseding"`) {
				continue
			}
			var ev struct{ Superseding string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Superseding != "" {
				add(&sc.raised, e.Subject, ev.Superseding)
			}
		}
	}
	sc.n = len(events)
	if sc.n > 0 {
		sc.last = events[sc.n-1].Hash
	}
	s.supersedes = sc
	return sc
}

func (s *State) supersededBy(id string) string {
	it := s.Items[id]
	if it == nil {
		return ""
	}
	recorded := s.recordedSupersessions()
	if by := cmpOr(it.SupersededBy, recorded.cancelled[id]); by != "" && s.Items[by] != nil {
		return by
	}
	for _, other := range slices.Sorted(maps.Keys(s.Items)) {
		x := s.Items[other]
		if cmpOr(x.Supersedes, recorded.raised[other]) == id && x.Kind == StoryKind && !x.Cancelled {
			return other
		}
	}
	return ""
}

func (s *State) successor(id string) string {
	seen := map[string]bool{}
	for {
		next := s.supersededBy(id)
		if next == "" || seen[id] {
			return id
		}
		seen[id] = true
		id = next
	}
}

func (s *State) DependencyBlockOf(id string) DependencyBlock {
	var b DependencyBlock
	for _, dep := range s.Dependencies(id) {
		dep = s.successor(dep)
		if dep == id {
			continue
		}
		switch other := s.Items[dep]; {
		case other.Done:
		case other.Cancelled:
			if b.Cancelled == "" {
				b.Cancelled = dep
			}
		case !slices.Contains(b.WaitsFor, dep):
			b.WaitsFor = append(b.WaitsFor, dep)
		}
	}
	return b
}

func (it *Item) WaitsForDependencies() bool {
	return it != nil && it.CheckWait != nil && len(it.CheckWait.WaitsFor) > 0
}

func (s *State) DependencyWait(it *Item) *CheckWait {
	if it == nil {
		return nil
	}
	recorded := it.CheckWait
	if recorded != nil && len(recorded.WaitsFor) == 0 {
		return recorded
	}
	if it.Hold != nil || !s.DependencyGated(it) {
		return nil
	}
	b := s.DependencyBlockOf(it.ID)
	if b.Cancelled != "" || len(b.WaitsFor) == 0 {
		return nil
	}
	w := &CheckWait{Cause: DependencyWaitCause(b.WaitsFor), WaitsFor: slices.Clone(b.WaitsFor)}
	if recorded != nil {
		w.Since = recorded.Since
	}
	return w
}

func (s *State) DependencyGated(it *Item) bool {
	if it == nil || it.Kind != StoryKind || it.Station == "" || it.Finished() != "" || s.Policy == nil {
		return false
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	if !ok {
		return false
	}
	st, declared := flow.Stations[it.Station]
	return declared && !st.Terminal && !TrainStation(flow, st)
}

func (s *State) DependencyBlocked(it *Item) bool {
	return s.DependencyGated(it) && s.DependencyBlockOf(it.ID).Blocked()
}

func (f *Factory) RecordDependencies(id string) (DependencyBlock, error) {
	var out DependencyBlock
	err := f.update(func(s *State) error {
		out = DependencyBlock{}
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || !s.DependencyGated(it) {
			return errUnchanged
		}
		out = s.DependencyBlockOf(id)
		switch {
		case out.Cancelled != "":
			evidence := mustJSON(map[string]any{"cause": DependencyCancelled, "cancelled": out.Cancelled,
				"why": fmt.Sprintf("%s depends on %s, which was cancelled without a superseding story", id, out.Cancelled)})
			role := s.Policy.Workflows[it.Workflow].Stations[it.Station].Role
			it.Hold = &Hold{Station: it.Station, Obligation: DependencyCancelled, Evidence: evidence, Role: role,
				Recovery: "raise a story without the dependency on " + out.Cancelled + " and cancel this one as superseded by it (satelle story cancel " + id + " --superseded-by NEW --why REASON)"}
			it.CheckWait = nil
			s.record("satelle", OpHold, id, it.Station, evidence)
			out.Wrote = true
		case len(out.WaitsFor) > 0:
			if w := it.CheckWait; w != nil && w.Gate == "" && slices.Equal(w.WaitsFor, out.WaitsFor) {
				return errUnchanged
			}
			cause := DependencyWaitCause(out.WaitsFor)
			s.record("satelle", OpDriverWait, id, it.Station, mustJSON(map[string]any{"cause": cause, "waits_for": out.WaitsFor}))
			at := s.wallNow()
			it.CheckWait = &CheckWait{Cause: cause, Since: at, WaitsFor: slices.Clone(out.WaitsFor)}
			out.Wrote = true
		case it.WaitsForDependencies():
			it.CheckWait = nil
			s.record("satelle", OpDependencyCleared, id, it.Station, mustJSON(map[string]string{"cleared": "its dependencies are done"}))
			out.Wrote = true
		default:
			return errUnchanged
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return out, err
}

func (s *State) openDependencies(selfID string, fields map[string]string, tags []string) []string {
	var out []string
	for _, dep := range s.dependsOn(selfID, fields, tags) {
		dep = s.successor(dep)
		if it := s.Items[dep]; it.Finished() == "" && !slices.Contains(out, dep) {
			out = append(out, dep)
		}
	}
	return out
}

func (s *State) dependencyCycle(selfID string, names []string, fields map[string]string, tags []string) []string {
	start := s.openDependencies(selfID, fields, tags)
	path := []string{}
	seen := map[string]bool{}
	var walk func(id string) bool
	walk = func(id string) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		path = append(path, id)
		it := s.Items[id]
		deps := dependencyText(it.Fields, it.Tags)
		for _, name := range names {
			if mentions(deps, name) {
				return true
			}
		}
		for _, next := range s.openDependencies(id, it.Fields, it.Tags) {
			if selfID != "" && next == selfID || slices.Contains(names, next) || walk(next) {
				return true
			}
		}
		path = path[:len(path)-1]
		return false
	}
	for _, id := range start {
		if id == selfID || slices.Contains(names, id) {
			continue
		}
		if walk(id) {
			return path
		}
	}
	return nil
}

func cycleError(source string, path []string) error {
	name := cmpOr(source, "the story")
	return fmt.Errorf("%s depends on %s, which depends on %s again: a dependency cycle (%s -> %s -> %s); remove one of the Depends on entries",
		name, path[0], name, name, strings.Join(path, " -> "), name)
}

func (s *State) DependencyCycles() [][]string {
	var out [][]string
	seen := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind || it.Finished() != "" || seen[id] {
			continue
		}
		if cycle := s.dependencyCycle(id, itemNames(it), it.Fields, it.Tags); cycle != nil {
			full := append([]string{id}, cycle...)
			for _, c := range full {
				seen[c] = true
			}
			out = append(out, full)
		}
	}
	return out
}
