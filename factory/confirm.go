package factory

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpStoryConfirm   = "story.confirm"
	InboxUnconfirmed = "unconfirmed"
	OperatorRole     = "operator"
)

var ConfirmerRoles = []string{OperatorRole, OrchestratorRole}

type Unconfirmed struct {
	RaisedBy  string `json:"raised_by"`
	At        string `json:"at"`
	OverLimit string `json:"over_limit,omitempty"`
}

func (u *Unconfirmed) RaisedOverLimit() bool { return u != nil && u.OverLimit != "" }

func (it *Item) AwaitsConfirmation() bool {
	return it.InInbox() && it.Unconfirmed != nil
}

func Confirms(p kernel.Principal) bool {
	return p.Person && slices.Contains(p.Roles, OwnerRole) ||
		slices.ContainsFunc(ConfirmerRoles, func(r string) bool { return slices.Contains(p.Roles, r) })
}

func (s *State) raisedUnconfirmed(actor string, st StoryFile) bool {
	if st.State == StateDone {
		return false
	}
	if st.FollowUpOf != "" || st.overLimit != "" {
		return true
	}
	if _, declared := s.Authority[actor]; declared {
		return true
	}
	return st.Origin == OriginImprovement
}

func (s *State) requireConfirmer(actor string, now int64) error {
	p, ok := s.Authority[actor]
	switch {
	case actor == "" || !ok:
		return fmt.Errorf("principal %q is not declared; story confirm needs role %s or %s", actor, OperatorRole, OrchestratorRole)
	case !p.Person && s.leaseHolder(actor, now) != "":
		return fmt.Errorf("principal %q holds the lease of %s: a session bound to a story does not schedule work; story confirm is an operator's or the orchestrator's act", actor, s.leaseHolder(actor, now))
	}
	return nil
}

func (s *State) CanConfirm(actor string, it *Item) bool {
	p, ok := s.Authority[actor]
	if !ok {
		return false
	}
	if it != nil && it.Unconfirmed.RaisedOverLimit() {
		return slices.ContainsFunc(s.OverLimitRoles(), func(r string) bool { return slices.Contains(p.Roles, r) })
	}
	return Confirms(p)
}

func (s *State) confirmRefusal(actor, id string, it *Item) error {
	if it.Unconfirmed.RaisedOverLimit() {
		roles := strings.Join(s.OverLimitRoles(), " or ")
		return fmt.Errorf("principal %q lacks role %s, which confirming story %s needs: it was raised over the factory's limit on unstarted work (%s); a principal with role %s runs satelle story confirm %s",
			actor, roles, id, it.Unconfirmed.OverLimit, roles, id)
	}
	return fmt.Errorf("principal %q lacks role %s or %s, which story confirm needs; raising a story (role intake) is not confirming it; a principal with one of them runs satelle story confirm %s", actor, OperatorRole, OrchestratorRole, id)
}

func (f *Factory) ConfirmStory(actor, id string) (Result, error) {
	var r Result
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		r = Result{}
		if err := s.requireConfirmer(actor, now); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind != StoryKind:
			return fmt.Errorf("no story %s", id)
		case it.Finished() != "":
			return fmt.Errorf("story %s is %s: there is nothing to confirm", id, it.Finished())
		case it.Unconfirmed == nil:
			return fmt.Errorf("story %s is already confirmed", id)
		case !s.CanConfirm(actor, it):
			return s.confirmRefusal(actor, id, it)
		}
		raised := *it.Unconfirmed
		it.Unconfirmed = nil
		s.record(actor, OpStoryConfirm, id, "", mustJSON(map[string]any{
			"confirmed_by": actor, "raised_by": raised.RaisedBy, "raised_at": raised.At, "revision": it.InboxRevision(), "over_limit": raised.OverLimit}))
		if it.Hold == nil && s.Policy != nil {
			if _, ok := s.Policy.Members[it.Member]; ok {
				workflow, err := s.Policy.workflowFor(it.Kind, it.Member, it.Category, it.Workflow)
				if err != nil {
					return err
				}
				if workflow != "" {
					s.submitInbox(actor, it, workflow)
				}
			}
		}
		r = Result{ID: id, Item: it}
		return nil
	})
	return r, err
}

func (s *State) markUnconfirmed(actor string, it *Item) {
	it.Unconfirmed = &Unconfirmed{RaisedBy: actor, At: s.wallNow().UTC().Format(time.RFC3339Nano)}
}
