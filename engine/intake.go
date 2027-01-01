package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type Intake struct {
	Waiting  int
	Limit    int
	Finished int
	Window   Duration
	OnHold   int `json:",omitempty"`
}

func (a Applied) Intake(state State, now time.Time) *Intake {
	w := a.set(a.Current).Waiting
	if w == nil {
		return nil
	}
	i := Intake{Window: w.Window}
	for _, id := range state.Live {
		if aside, ok := SetAside(a, state, id); ok && aside.For == ForHold {
			i.OnHold++
		}
		if a.waits(state.Items[id]) {
			i.Waiting++
		}
	}
	since := now.Add(-time.Duration(w.Window))
	i.Finished = len(state.back(func(e End) bool { return e.since(since) }, func(it *Item) bool { return it.Finished() && it.Entered.After(since) }))
	i.Limit = w.limit(i.Finished)
	return &i
}

func (a Applied) waits(it *Item) bool { return it.Paused == nil && a.stays(it) }

func (a Applied) stays(it *Item) bool {
	return !it.IsTask() && !it.Process && it.Trial == nil && !it.Ended && it.Step == a.set(it.Version).Workflows[it.Workflow].Place()
}

type Waited struct {
	ID      string
	Title   string
	Step    string
	Raised  time.Time
	Looked  *time.Time `json:",omitempty"`
	Verdict Verdict    `json:",omitempty"`
	Answer  string     `json:",omitempty"`
}

func WaitingStories(applied Applied, state State) (all []Waited) {
	for _, id := range state.Order {
		it := state.Items[id]
		if !applied.stays(it) || it.Paused != nil && applied.set(it.Version).Workflows[it.Workflow].Look == nil {
			continue
		}
		w := Waited{ID: id, Title: it.Title, Step: it.Step, Raised: it.Raised.At}
		if l := it.Look; l != nil {
			w.Looked, w.Verdict, w.Answer = &l.At, l.Verdict, l.Answer
		}
		all = append(all, w)
	}
	return all
}

func (w Waiting) limit(finished int) int {
	most := float64(finished) * float64(w.Last) / float64(w.Window)
	return int(min(max(most, float64(w.Min)), float64(w.Max)))
}

func (w Waiting) letsIn(category string, tags []string) string {
	if category != "" && slices.Contains(w.Categories, category) {
		return "category = " + category
	}
	for _, tag := range tags {
		if slices.Contains(w.Tags, tag) {
			return "tag = " + tag
		}
	}
	return ""
}

func (d decider) room(refusal, category string, tags []string, ahead int) (note string, err error) {
	if d.applied.set(d.applied.Current).Waiting == nil || d.falls() {
		return "", nil
	}
	i := d.applied.Intake(d.state, d.now)
	if i.Waiting += ahead; i.Waiting < i.Limit {
		return "", nil
	}
	rule := d.applied.set(d.applied.Current).Waiting.letsIn(category, tags)
	if rule == "" {
		return "", Crowded{Refusal(fmt.Sprintf("%s: %s; %s", refusal, i, i.again()))}
	}
	return fmt.Sprintf("let in above the limit, %s; %s", rule, i), nil
}

func (v view) joins(flow Workflow, to, category string, tags []string) (note string, err error) {
	if s := flow.Steps[to]; !v.held() && !v.step.End || v.it.Trial != nil || s.End || s.Park || flow.Before(to) {
		return "", nil
	}
	return v.room("no place at "+to, category, tags, 0)
}

func (v view) judgesRoom(groups [][]string) string {
	if len(groups) == 0 {
		return ""
	}
	name := groups[len(groups)-1][0]
	if g := v.set.Gates[name]; g.Room == 0 || v.unmet(g.When) != "" {
		return ""
	}
	return name
}

func noted(reason, note string) string {
	if note == "" {
		return reason
	}
	return strings.TrimPrefix(reason+"; "+note, "; ")
}

func (i Intake) String() string {
	text := fmt.Sprintf("waiting to start: %d, limit: %d, finished in the last %s: %d", i.Waiting, i.Limit, i.Window, i.Finished)
	if i.OnHold != 0 {
		text += fmt.Sprintf(", on hold: %d", i.OnHold)
	}
	return text
}

func (i Intake) again() string {
	n := i.Waiting - i.Limit + 1
	if i.Finished == 0 {
		return fmt.Sprintf("try again when %d of them have gone on; nothing finished, so no time can be given", n)
	}
	minutes := (time.Duration(float64(n)*float64(i.Window)/float64(i.Finished)) + time.Minute - 1) / time.Minute
	return fmt.Sprintf("try again in about %s, when %d of them have gone on", minutes*time.Minute, n)
}
