package engine

import (
	"cmp"
	"slices"
)

const InInbox = "inbox"

func (a Applied) Inbox() *Inbox {
	if set := a.Sets[a.Current]; set != nil {
		return set.Inbox
	}
	return nil
}

func (in *Inbox) Label() string { return cmp.Or(in.Name, "Inbox") }

func (in *Inbox) Holds(it *Item) bool {
	return in != nil && it.Workflow == in.Workflow && !it.IsTask()
}

func (in *Inbox) Standing(it *Item) InboxStatus {
	for _, s := range in.Status {
		if slices.Contains(s.Steps, it.Step) {
			return s
		}
	}
	return InboxStatus{Name: it.Step}
}

func NewRequests(applied Applied, state State) *View {
	in := applied.Inbox()
	if in == nil {
		return nil
	}
	view := &View{Kind: InInbox, Label: in.Label()}
	for _, id := range state.Order {
		if it := state.Items[id]; in.Holds(it) && !it.Ended && in.Standing(it).New {
			view.Entries = append(view.Entries, Entry{ID: it.ID, Title: it.Title, Step: it.Step})
		}
	}
	return view
}
