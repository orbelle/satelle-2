package engine

import (
	"fmt"
	"slices"
	"time"
)

type Intake struct {
	Waiting  int
	Limit    int
	Finished int
	Window   Duration
}

func (a Applied) Intake(state State, now time.Time) *Intake {
	w := a.set(a.Current).Waiting
	if w == nil {
		return nil
	}
	i := Intake{Window: w.Window}
	for _, it := range state.Items {
		switch {
		case it.Queue != "" || it.Trial != nil:
		case !it.Ended:
			if it.Step == a.set(it.Version).Workflows[it.Workflow].Start {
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

func (i Intake) String() string {
	return fmt.Sprintf("waiting at the first step: %d, limit: %d, finished in the last %s: %d", i.Waiting, i.Limit, i.Window, i.Finished)
}

func (i Intake) again() string {
	n := i.Waiting - i.Limit + 1
	if i.Finished == 0 {
		return fmt.Sprintf("try again when %d of them have gone on; nothing finished, so no time can be given", n)
	}
	minutes := (time.Duration(float64(n)*float64(i.Window)/float64(i.Finished)) + time.Minute - 1) / time.Minute
	return fmt.Sprintf("try again in about %s, when %d of them have gone on", minutes*time.Minute, n)
}
