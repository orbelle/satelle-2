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
	for id, it := range state.Items {
		if aside, ok := SetAside(a, state, id); ok && aside.For == ForHold {
			i.OnHold++
		}
		switch {
		case it.Queue != "":
		case !it.Ended:
			if it.Paused == nil && it.Step == a.set(it.Version).Workflows[it.Workflow].Place() {
				i.Waiting++
			}
		case (it.Last.Cause == CausePass || it.Last.Cause == CauseSkip) && now.Sub(it.Entered) < time.Duration(w.Window):
			i.Finished++
		}
	}
	i.Limit = w.limit(i.Finished)
	return &i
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

func (d decider) room(refusal, category string, tags []string) (note string, err error) {
	i := d.applied.Intake(d.state, d.now)
	if i == nil || i.Waiting < i.Limit {
		return "", nil
	}
	rule := d.applied.set(d.applied.Current).Waiting.letsIn(category, tags)
	if rule == "" {
		return "", refuse("%s: %s; %s", refusal, i, i.again())
	}
	return fmt.Sprintf("let in above the limit, %s; %s", rule, i), nil
}

func (v view) joins(flow Workflow, to, category string, tags []string) (note string, err error) {
	if s := flow.Steps[to]; !v.held() || s.End || s.Park || flow.Before(to) {
		return "", nil
	}
	return v.room("no place at "+to, category, tags)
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
