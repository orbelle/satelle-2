package frame

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	Queued      = "queued"
	Unconfirmed = "unconfirmed"
	Unplaced    = "unplaced"
	Running     = "running"
	Gates       = "gates"
	Waiting     = "waiting"
	Held        = "held"
	Parked      = "parked"
	Done        = "done"
	Cancelled   = "cancelled"
)

var States = []string{Queued, Unconfirmed, Unplaced, Running, Gates, Waiting, Held, Parked, Done, Cancelled}

func CheckState(state string) error {
	if !slices.Contains(States, state) {
		return fmt.Errorf("unknown state %q; states: %s", state, strings.Join(States, ", "))
	}
	return nil
}

func StateOf(s *factory.State, it *factory.Item, now time.Time) string {
	_, presented := s.PresentedRevision(it.ID)
	switch {
	case it.Cancelled:
		return Cancelled
	case it.Done:
		return Done
	case it.Kind == "" && terminal(substrateFlow(s, it), it.Station):
		return Done
	case it.AwaitsConfirmation():
		return Unconfirmed
	case it.Hold != nil && it.Hold.Obligation == factory.Parked:
		return Parked
	case it.Hold != nil:
		return Held
	case it.CheckWait != nil && len(it.CheckWait.WaitsFor) == 0, it.Train != nil && it.Train.Starved != nil:
		return Waiting
	case live(it, now):
		return Running
	case s.DependencyWait(it) != nil:
		return Waiting
	case it.Kind != "" && it.Station == "":
		return Unplaced
	case presented:
		return Gates
	}
	return Queued
}

func live(it *factory.Item, now time.Time) bool {
	return it.Lease != nil && it.Lease.Until > now.UnixMilli()
}

func substrateFlow(s *factory.State, it *factory.Item) kernel.Flow {
	if s.Config.Substrate == factory.Workflows {
		return s.Config.Workflows[it.Repo]
	}
	return s.Config.Flow
}

func terminal(flow kernel.Flow, station string) bool {
	st, declared := flow.Stations[station]
	return declared && st.Next == ""
}

type Parent struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	State string `json:"state"`
}

func ParentOf(s *factory.State, it *factory.Item, now time.Time) *Parent {
	if it == nil || it.FollowUpOf == "" {
		return nil
	}
	p := s.Items[it.FollowUpOf]
	if p == nil {
		return &Parent{ID: it.FollowUpOf, State: "unknown"}
	}
	return &Parent{ID: p.ID, Title: p.Fields["title"], State: StateOf(s, p, now)}
}

func ParentLine(p *Parent) string {
	line := p.ID + " (" + p.State + ")"
	if p.Title != "" {
		line += " " + p.Title
	}
	return line
}
