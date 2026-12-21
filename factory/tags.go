package factory

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpStoryTag = "story.tag"

var TaggerRoles = []string{OrchestratorRole, "operator"}

const (
	PriorityUrgent = "priority:urgent"
	PriorityHigh   = "priority:high"
	PriorityLow    = "priority:low"
)

var priorityRanks = map[string]int{PriorityUrgent: 0, PriorityHigh: 1, PriorityLow: 3}

const unprioritised = 2

func PriorityRank(tags []string) int {
	rank := unprioritised
	for _, t := range tags {
		if r, ok := priorityRanks[t]; ok && (rank == unprioritised || r < rank) {
			rank = r
		}
	}
	return rank
}

func (s *State) Queue() []*Item {
	out := s.Stories()
	sort.SliceStable(out, func(i, j int) bool { return s.PriorityOf(out[i]) < s.PriorityOf(out[j]) })
	return out
}

func (s *State) requireTagger(actor string, now int64) error {
	return s.requireScheduler(actor, "story tag", now)
}

func (s *State) requireScheduler(actor, act string, now int64) error {
	p, ok := s.Authority[actor]
	switch {
	case actor == "" || !ok:
		return fmt.Errorf("principal %q is not declared; %s needs role %s or operator", actor, act, OrchestratorRole)
	case !p.Person && s.leaseHolder(actor, now) != "":
		return fmt.Errorf("principal %q holds the lease of %s: a session bound to a story does not reorder the queue; %s is the orchestrator's or an operator's act", actor, s.leaseHolder(actor, now), act)
	case p.Person && slices.Contains(p.Roles, OwnerRole):
		return nil
	case slices.ContainsFunc(TaggerRoles, func(r string) bool { return slices.Contains(p.Roles, r) }):
		return nil
	}
	return fmt.Errorf("principal %q lacks role %s or operator, which %s needs", actor, OrchestratorRole, act)
}

func (s *State) leaseHolder(actor string, now int64) string {
	var held []string
	for id, it := range s.Items {
		if it.Lease != nil && it.Lease.Owner == actor && it.Lease.Until > now && it.Finished() == "" {
			held = append(held, id)
		}
	}
	slices.Sort(held)
	return strings.Join(held, ", ")
}

func checkTagChange(shape *kernel.Shape, add, rm []string) error {
	if len(add) == 0 && len(rm) == 0 {
		return errors.New("story tag needs --add TAG or --rm TAG")
	}
	for _, list := range [][]string{add, rm} {
		for _, tag := range list {
			if !kernel.ValidLabel(tag) {
				return fmt.Errorf("tag %q must be a plain name (letters, digits and . _ - : /)", tag)
			}
			if IsFollowUpTag(tag) {
				return fmt.Errorf("tag %q links a follow-up to the story it came from: it is fixed when the story is raised, so story tag neither adds nor removes it", tag)
			}
		}
	}
	for _, tag := range add {
		if slices.Contains(rm, tag) {
			return fmt.Errorf("tag %q is both added and removed", tag)
		}
		if shape != nil && len(shape.Tags) > 0 && !slices.Contains(shape.Tags, tag) {
			return fmt.Errorf("tag %q is not one the policy's story shape allows (%s)", tag, strings.Join(shape.Tags, ", "))
		}
	}
	return nil
}

func (f *Factory) TagStory(actor, id string, add, rm []string) (*Item, error) {
	var out *Item
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		out = nil
		if err := s.requireTagger(actor, now); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind != StoryKind:
			return fmt.Errorf("no story %s", id)
		case it.Finished() != "":
			return fmt.Errorf("story %s is %s: its tags no longer change", id, it.Finished())
		}
		shape, _ := s.Policy.Shape(it.Kind)
		if err := checkTagChange(shape, add, rm); err != nil {
			return err
		}
		tags := slices.Clone(it.Tags)
		var added, removed []string
		for _, tag := range rm {
			if i := slices.Index(tags, tag); i >= 0 {
				tags = slices.Delete(tags, i, i+1)
				removed = append(removed, tag)
			}
		}
		for _, tag := range add {
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
				added = append(added, tag)
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			return fmt.Errorf("story %s already carries tags %s: nothing changes", id, cmpOr(strings.Join(it.Tags, ", "), "(none)"))
		}
		if touchesServices(it.Tags, add, rm) {
			if err := kernel.CheckServiceTags(it.Member, s.Policy.MemberServices(it.Member), tags); err != nil {
				return err
			}
		}
		if len(tags) == 0 {
			tags = nil
		}
		it.Tags = tags
		s.record(actor, OpStoryTag, id, it.Station, mustJSON(map[string]any{
			"added": orEmpty(added), "removed": orEmpty(removed), "tags": orEmpty(tags)}))
		out = it
		return nil
	})
	return out, err
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func touchesServices(tags, add, rm []string) bool {
	return len(kernel.ServiceTags(tags)) != 0 || len(kernel.ServiceTags(add)) != 0 || len(kernel.ServiceTags(rm)) != 0
}
