package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type PriorityArgs struct {
	Factory string `json:"factory"`
	Tag     string `json:"tag"`
	Story   string `json:"story"`
	Level   string `json:"level"`
}

type PrioritySet struct {
	Factory  string `json:"factory"`
	Tag      string `json:"tag,omitempty"`
	Story    string `json:"story,omitempty"`
	Level    string `json:"level"`
	SetBy    string `json:"set_by"`
	Open     *int   `json:"open,omitempty"`
	Priority string `json:"priority,omitempty"`
}

var priorityChoices = append(slices.Clone(factory.PriorityLevels), factory.NoPriority)

func PriorityCommand(s *factory.State, args PriorityArgs) (hub.Command, string, error) {
	tag, story := strings.TrimSpace(args.Tag), strings.TrimSpace(args.Story)
	if (tag == "") == (story == "") {
		return hub.Command{}, "", errors.New("name a tag or a story, not both")
	}
	level := strings.TrimSpace(args.Level)
	if level != factory.NoPriority {
		bare, err := factory.PriorityLevel(level)
		if err != nil {
			return hub.Command{}, "", fmt.Errorf("%w (or %s to clear it)", err, factory.NoPriority)
		}
		level = bare
	}
	if tag != "" {
		if level == factory.NoPriority {
			return hub.Command{Op: factory.OpPriorityClear, Tag: tag}, level, nil
		}
		return hub.Command{Op: factory.OpPrioritySet, Tag: tag, Level: level}, level, nil
	}
	it := s.Items[story]
	if it == nil || it.Kind != factory.StoryKind {
		return hub.Command{}, "", fmt.Errorf("no story %s", story)
	}
	own := level
	if own == factory.NoPriority {
		own = ""
	}
	add, rm := factory.StoryPriorityChange(it, own)
	if len(add) == 0 && len(rm) == 0 {
		return hub.Command{}, "", fmt.Errorf("story %s already has priority %s: nothing changes", story, level)
	}
	return hub.Command{Op: factory.OpStoryTag, Item: story, Add: add, Remove: rm}, level, nil
}

func SetPriority() Tool {
	return Tool{
		Name:  "set_priority",
		Title: "Set a priority",
		Description: "Set the priority of every story carrying a tag (priority.set, or priority.clear with level none), or of one story (story.tag on its priority tag), " +
			"as the principal your account is bound to there; needs scope satelle.write and role orchestrator or operator. " +
			"Drivers claim queued stories by priority then age, a story's priority being the highest of its own priority tag and the priorities on the tags it carries; " +
			"a story raised later with the tag takes the tag's priority. list_items rows show each story's effective priority.",
		Write: true,
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"tag":     str("A tag naming a set of stories, such as epic:NAME or sprint:NAME (give a tag or a story)."),
			"story":   str("A story's ID (give a tag or a story)."),
			"level":   map[string]any{"type": "string", "enum": priorityChoices, "description": "The priority; none clears it."},
		}, "factory", "level"),
		Run: func(ctx context.Context, c Call) (any, error) {
			var args PriorityArgs
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			cmd, level, err := PriorityCommand(s, args)
			if err != nil {
				return nil, err
			}
			if place.Apply == nil {
				return nil, fmt.Errorf("factory %q takes no writes here", place.Factory)
			}
			if _, err := place.Apply(ctx, c.caller(place), cmd); err != nil {
				return nil, fmt.Errorf("refused by the hub: %w", err)
			}
			out := PrioritySet{Factory: place.Factory, Tag: cmd.Tag, Story: cmd.Item, Level: level, SetBy: place.Principal}
			if place.Current != nil {
				if after, err := place.Current(); err == nil {
					if it := after.Items[cmd.Item]; it != nil {
						out.Priority = factory.PriorityName(after.PriorityOf(it))
					}
					for _, row := range after.TagPriorityRows() {
						if row.Tag == cmd.Tag {
							out.Open = &row.Open
						}
					}
				}
			}
			return out, nil
		},
	}
}
