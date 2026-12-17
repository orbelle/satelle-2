package factory

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const (
	OpPrioritySet   = "priority.set"
	OpPriorityClear = "priority.clear"
	priorityPrefix  = "priority:"
	NoPriority      = "none"
)

var PriorityLevels = []string{"urgent", "high", "low"}

type TagPriority struct {
	Level string
	By    string
	At    string
}

type TagPriorityRow struct {
	Tag   string `json:"tag"`
	Level string `json:"level"`
	By    string `json:"set_by"`
	At    string `json:"at"`
	Open  int    `json:"open"`
}

func PriorityLevel(level string) (string, error) {
	bare := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(level)), priorityPrefix)
	if !slices.Contains(PriorityLevels, bare) {
		return "", fmt.Errorf("priority level %q is not one of %s", level, strings.Join(PriorityLevels, ", "))
	}
	return bare, nil
}

func PriorityName(rank int) string {
	for tag, r := range priorityRanks {
		if r == rank {
			return strings.TrimPrefix(tag, priorityPrefix)
		}
	}
	return NoPriority
}

func (s *State) PriorityOf(it *Item) int {
	tags := slices.Clone(it.Tags)
	for _, tag := range it.Tags {
		if p, ok := s.TagPriorities[tag]; ok {
			tags = append(tags, priorityPrefix+p.Level)
		}
	}
	return PriorityRank(tags)
}

func StoryPriorityChange(it *Item, level string) (add, rm []string) {
	for _, tag := range it.Tags {
		if _, ok := priorityRanks[tag]; ok && tag != priorityPrefix+level {
			rm = append(rm, tag)
		}
	}
	if level != "" && !slices.Contains(it.Tags, priorityPrefix+level) {
		add = []string{priorityPrefix + level}
	}
	return add, rm
}

func checkPriorityTag(tag string) error {
	switch {
	case !kernel.ValidLabel(tag):
		return fmt.Errorf("tag %q must be a plain name (letters, digits and . _ - : /)", tag)
	case strings.HasPrefix(tag, priorityPrefix):
		return fmt.Errorf("tag %q is a priority itself; a priority is set on a set's tag, such as epic:NAME or sprint:NAME", tag)
	}
	return nil
}

func (s *State) TagPriorityRows() []TagPriorityRow {
	out := []TagPriorityRow{}
	for _, tag := range slices.Sorted(maps.Keys(s.TagPriorities)) {
		p := s.TagPriorities[tag]
		row := TagPriorityRow{Tag: tag, Level: p.Level, By: p.By, At: p.At}
		for _, it := range s.Items {
			if it.Kind == StoryKind && it.Finished() == "" && slices.Contains(it.Tags, tag) {
				row.Open++
			}
		}
		out = append(out, row)
	}
	return out
}

func (f *Factory) SetTagPriority(actor, tag, level string) (TagPriority, error) {
	var out TagPriority
	now := f.now()
	err := f.update(func(s *State) error {
		if err := s.requireScheduler(actor, "priority set", now.UnixMilli()); err != nil {
			return err
		}
		if err := checkPriorityTag(tag); err != nil {
			return err
		}
		bare, err := PriorityLevel(level)
		if err != nil {
			return err
		}
		if p, ok := s.TagPriorities[tag]; ok && p.Level == bare {
			return fmt.Errorf("tag %s already has priority %s, set by %s: nothing changes", tag, bare, p.By)
		}
		if s.TagPriorities == nil {
			s.TagPriorities = map[string]TagPriority{}
		}
		out = TagPriority{Level: bare, By: actor, At: s.wallNow().UTC().Format(time.RFC3339Nano)}
		s.TagPriorities[tag] = out
		s.record(actor, OpPrioritySet, "", "", mustJSON(map[string]string{"tag": tag, "level": bare}))
		return nil
	})
	return out, err
}

func (f *Factory) ClearTagPriority(actor, tag string) (TagPriority, error) {
	var out TagPriority
	now := f.now()
	err := f.update(func(s *State) error {
		if err := s.requireScheduler(actor, "priority clear", now.UnixMilli()); err != nil {
			return err
		}
		p, ok := s.TagPriorities[tag]
		if !ok {
			return fmt.Errorf("tag %s has no priority: nothing to clear", tag)
		}
		delete(s.TagPriorities, tag)
		if len(s.TagPriorities) == 0 {
			s.TagPriorities = nil
		}
		out = p
		s.record(actor, OpPriorityClear, "", "", mustJSON(map[string]string{"tag": tag, "level": p.Level}))
		return nil
	})
	return out, err
}
