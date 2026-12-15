package factory

import (
	"errors"

	"github.com/orbelle/satelle/v2/kernel"
)

// guardAgent is a read-only decision about one impending tool invocation.
// It cannot claim, advance, recover or grant authority.
func guardAgent(s *State, actor string, c Command, now int64) (Result, error) {
	it := s.Items[c.ID]
	if it == nil || it.Cancelled || it.Hold != nil || it.Repo != c.Repo || it.Station != c.Station || it.Lease == nil || c.Epoch == 0 {
		return Result{}, errors.New("hook requires a live assignment at the exact repository and station")
	}
	if err := fence(it, actor, c.Epoch, now); err != nil {
		return Result{}, err
	}
	st := s.Config.flowFor(it.Repo).Stations[it.Station]
	if st.Next == "" || s.Authority[actor].Person {
		return Result{}, errors.New("station is not available for agent work")
	}
	if err := kernel.GuardTool(s.Authority, actor, st, c.Tool); err != nil {
		return Result{}, err
	}
	if s.Config.Substrate == Workflows {
		if err := workflowReady(s, it); err != nil {
			return Result{}, err
		}
	} else {
		if err := storyReady(s, it); err != nil {
			return Result{}, err
		}
		if it.WorkflowScope != storyScope(s, it) {
			return Result{}, errors.New("assignment workflow changed")
		}
		if err := completedStory(s, it, true); err != nil {
			return Result{}, err
		}
	}
	return Result{ID: it.ID, Message: "allowed"}, nil
}
