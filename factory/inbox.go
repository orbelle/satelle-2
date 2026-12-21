package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const OpStoryRevise = "story.revise"

const FrozenOnPlacement = "acceptance is frozen once placed; raise a new story and cancel this one with satelle story cancel ID --superseded-by NEW"

var ErrFrozen = errors.New(FrozenOnPlacement)

var ReviserRoles = []string{IntakeRole, "operator"}

func (it *Item) InInbox() bool {
	return it != nil && it.Kind == StoryKind && it.Station == "" && !it.Done && !it.Cancelled
}

func (it *Item) ParkedInInbox() bool {
	return it.InInbox() && it.Hold != nil && it.Hold.Obligation == Parked
}

func (it *Item) InboxRevision() int { return it.Revised + 1 }

func requireReviser(auth kernel.Authority, actor string) error {
	p, ok := auth[actor]
	switch {
	case actor == "" || !ok:
		return fmt.Errorf("principal %q is not declared; story revise needs a person with role intake or operator", actor)
	case !p.Person:
		return fmt.Errorf("principal %q is not a person; story revise needs a person's sign-in with role intake or operator", actor)
	case !slices.ContainsFunc(ReviserRoles, func(r string) bool { return slices.Contains(p.Roles, r) }):
		return fmt.Errorf("principal %q lacks role intake or operator, which story revise needs", actor)
	}
	return nil
}

func (f *Factory) ReviseStory(actor string, st StoryFile, why string) (Result, error) {
	why = strings.TrimSpace(why)
	if why == "" {
		return Result{}, errors.New("story revise needs --why REASON")
	}
	if st.ID == "" {
		return Result{}, errors.New("the story file carries no id; story revise revises the story its id names (satelle story export ID writes it)")
	}
	if st.Member == "" {
		st.Member = "self"
	}
	if err := st.check(); err != nil {
		return Result{}, fmt.Errorf("story: %w", err)
	}
	if st.State != "" {
		return Result{}, errors.New("a revision cannot record state; only story new records a bootstrap story done")
	}
	var r Result
	err := f.update(func(s *State) error {
		r = Result{}
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; story revise needs a ledger created by satelle init")
		}
		if err := requireReviser(s.Authority, actor); err != nil {
			return err
		}
		if ledger.CheckPrefix(StoryKind, s.Prefix(StoryKind), st.ID) != nil {
			return idNotMinted(st.ID)
		}
		it := s.Items[st.ID]
		switch {
		case it == nil || it.Kind != StoryKind:
			return idNotMinted(st.ID)
		case it.Finished() != "":
			return fmt.Errorf("story %s is %s; %s", it.ID, it.Finished(), FrozenOnPlacement)
		case it.Station != "":
			return fmt.Errorf("story %s is placed at %s: %w", it.ID, it.Station, ErrFrozen)
		case it.HeldInInbox():
			return fmt.Errorf("story %s is held in the inbox: its start station's rounds are spent; %s", it.ID, it.Hold.Recovery)
		case st.HasDigest(it.SourceDigest):
			return fmt.Errorf("the file is revision %d of %s unchanged; a revision changes the story", it.InboxRevision(), it.ID)
		}
		if err := checkRevisedFollowUp(it, st.Tags); err != nil {
			return err
		}
		if cycle := s.dependencyCycle(it.ID, itemNames(it), st.Fields(), st.Tags); cycle != nil {
			return cycleError(it.ID, cycle)
		}
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			if other := s.Items[id]; id != it.ID && st.HasDigest(other.SourceDigest) {
				return fmt.Errorf("the same story was already raised as %s", id)
			}
		}
		if p := s.Policy; p != nil {
			if _, ok := p.Members[st.Member]; !ok {
				return fmt.Errorf("member %q is not declared in the applied policy %s (members: %s)",
					st.Member, short(p.Revision), strings.Join(slices.Sorted(maps.Keys(p.Members)), ", "))
			}
		}
		if err := kernel.CheckServiceTags(st.Member, s.Policy.MemberServices(st.Member), st.Tags); err != nil {
			return err
		}
		workflow, err := s.Policy.workflowFor(StoryKind, st.Member, st.Category, st.Workflow)
		if err != nil {
			return err
		}
		var shape kernel.Shape
		if k, _ := s.Policy.Shape(StoryKind); k != nil {
			shape = *k
		}
		body, err := f.PutBlob(s.RaisedStory(it, shape).Render())
		if err != nil {
			return err
		}
		previous := it.SourceDigest
		it.Member, it.Workflow, it.Fields = st.Member, st.Workflow, st.Fields()
		it.SourceDigest, it.Tags, it.Category, it.Risk = st.Digest(), withFollowUpTag(st.Tags, it.FollowUpOf), st.Category, st.Risk
		it.Revised++
		revised := map[string]any{
			"why": why, "revision": it.InboxRevision(), "previous": previous, "sha256": it.SourceDigest,
			"fields": digest(it.Fields), "previous_body": body, "member": st.Member, "workflow": st.Workflow}
		if len(it.Tags) > 0 {
			revised["tags"] = it.Tags
		}
		if it.Category != "" {
			revised["category"] = it.Category
		}
		if it.Risk != "" {
			revised["risk"] = it.Risk
		}
		s.record(actor, OpStoryRevise, it.ID, "", mustJSON(revised))
		if workflow != "" && it.Hold == nil {
			s.submitInbox(actor, it, workflow)
		}
		r = Result{ID: it.ID, Item: it}
		return nil
	})
	return r, err
}

func (s *State) parkAtSubmission(actor string, it *Item) {
	s.parkInbox(actor, it, "parked at submission by "+actor)
}

func (s *State) parkInbox(actor string, it *Item, why string) {
	it.Hold = &Hold{Obligation: Parked, Evidence: cmpOr(why, "parked by "+actor), Recovery: "satelle unpark " + it.ID}
	s.record(actor, OpPark, it.ID, "", mustJSON(map[string]string{"why": it.Hold.Evidence}))
}

func (s *State) unparkInbox(actor string, it *Item, why string) (bool, error) {
	it.Hold = nil
	s.record(actor, OpUnpark, it.ID, "", mustJSON(map[string]string{"why": why}))
	if p := s.Policy; p == nil {
		return false, nil
	} else if _, ok := p.Members[it.Member]; !ok {
		return false, nil
	}
	workflow, err := s.Policy.workflowFor(it.Kind, it.Member, it.Category, it.Workflow)
	if err != nil || workflow == "" {
		return false, err
	}
	return s.submitInbox(actor, it, workflow), nil
}
