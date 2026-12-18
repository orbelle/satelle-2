package factory

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const FollowUpTagPrefix = "follow-up-of:"

func FollowUpTag(parent string) string { return FollowUpTagPrefix + parent }

func IsFollowUpTag(tag string) bool { return strings.HasPrefix(tag, FollowUpTagPrefix) }

func withFollowUpTag(tags []string, parent string) []string {
	out := slices.DeleteFunc(slices.Clone(tags), IsFollowUpTag)
	if parent != "" {
		out = append(out, FollowUpTag(parent))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func taggedParents(tags []string) ([]string, error) {
	var out []string
	for _, tag := range tags {
		if !IsFollowUpTag(tag) {
			continue
		}
		p := strings.TrimPrefix(tag, FollowUpTagPrefix)
		if p == "" {
			return nil, fmt.Errorf("the tag %s names no story: a follow-up tag is %sID", tag, FollowUpTagPrefix)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *State) heldStories(actor string, now int64) []string {
	if p, ok := s.Authority[actor]; !ok || p.Person {
		return nil
	}
	held := map[string]bool{}
	for id, it := range s.Items {
		if it.Kind == StoryKind && it.Lease != nil && it.Lease.Owner == actor && it.Lease.Until > now && it.Finished() == "" {
			held[id] = true
		}
	}
	return slices.Sorted(maps.Keys(held))
}

func (s *State) resolveFollowUp(actor string, st *StoryFile, now int64) error {
	tagged, err := taggedParents(st.Tags)
	if err != nil {
		return err
	}
	if len(tagged) > 1 {
		return fmt.Errorf("tags name %s: a follow-up names one story it came from", strings.Join(tagged, " and "))
	}
	parent := st.FollowUpOf
	switch {
	case parent != "" && len(tagged) == 1 && tagged[0] != parent:
		return fmt.Errorf("--follow-up-of %s disagrees with the tag %s", parent, FollowUpTag(tagged[0]))
	case parent == "" && len(tagged) == 1:
		parent = tagged[0]
	case parent == "":
		switch held := s.heldStories(actor, now); len(held) {
		case 0:
		case 1:
			parent = held[0]
		default:
			return fmt.Errorf("principal %q holds the leases of %s: name the story this one follows up with --follow-up-of ID", actor, strings.Join(held, ", "))
		}
	}
	if parent == "" {
		return nil
	}
	if it := s.Items[parent]; it == nil || it.Kind != StoryKind {
		return fmt.Errorf("--follow-up-of %s: no story %s in the ledger", parent, parent)
	}
	st.FollowUpOf = parent
	return nil
}

func checkRevisedFollowUp(it *Item, tags []string) error {
	tagged, err := taggedParents(tags)
	if err != nil {
		return err
	}
	for _, p := range tagged {
		if p != it.FollowUpOf {
			if it.FollowUpOf == "" {
				return fmt.Errorf("story %s follows up no story: the tag %s is set only when a story is raised", it.ID, FollowUpTag(p))
			}
			return fmt.Errorf("story %s follows up %s, fixed when it was raised: the tag %s cannot change it", it.ID, it.FollowUpOf, FollowUpTag(p))
		}
	}
	return nil
}
