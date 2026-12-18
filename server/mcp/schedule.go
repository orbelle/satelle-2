package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/intake"
)

var ScheduleRoles = []string{factory.OrchestratorRole, "operator"}

type Scheduled struct {
	ID      string   `json:"id"`
	Op      string   `json:"op"`
	State   string   `json:"state"`
	Inbox   string   `json:"inbox"`
	Station string   `json:"station"`
	Member  string   `json:"member"`
	Tags    []string `json:"tags"`
	Warning string   `json:"warning,omitempty"`
}

type scheduleArgs struct {
	Factory string `json:"factory"`
	ID      string `json:"id"`
	Why     string `json:"why"`
}

func scheduleSchema(idDesc string) map[string]any {
	return object(map[string]any{
		"factory": factoryArg,
		"id":      str(idDesc),
		"why":     str("The reason, recorded on the event as the command line's --why is."),
	}, "factory", "id", "why")
}

func schedule(ctx context.Context, c Call, op string) (Scheduled, error) {
	var args scheduleArgs
	if err := c.Bind(&args); err != nil {
		return Scheduled{}, err
	}
	id, why := strings.TrimSpace(args.ID), intake.Normal(args.Why)
	if id == "" {
		return Scheduled{}, errors.New("name the id of a story")
	}
	if why == "" {
		return Scheduled{}, fmt.Errorf("say why: %s records the reason", op)
	}
	return applySchedule(ctx, c, args.Factory, hub.Command{Op: op, Item: id, Evidence: why})
}

func applySchedule(ctx context.Context, c Call, name string, cmd hub.Command) (Scheduled, error) {
	place, err := c.Factory(name)
	if err != nil {
		return Scheduled{}, err
	}
	if place.Apply == nil {
		return Scheduled{}, fmt.Errorf("factory %q takes no writes here", place.Factory)
	}
	by := c.caller(place)
	by.Roles = ScheduleRoles
	result, err := place.Apply(ctx, by, cmd)
	if err != nil {
		return Scheduled{}, fmt.Errorf("refused: %w", err)
	}
	out := Scheduled{ID: cmd.Item, Op: cmd.Op, Tags: []string{}, Warning: result.Warning}
	if place.Current != nil {
		if after, err := place.Current(); err == nil {
			o := intake.Outcome(after, cmd.Item)
			out.State, out.Station, out.Inbox = o.State, o.Station, o.Inbox
			if it := after.Items[cmd.Item]; it != nil {
				out.Member = it.Member
				out.Tags = append(out.Tags, it.Tags...)
			}
		}
	}
	return out, nil
}

type tagArgs struct {
	Factory string   `json:"factory"`
	ID      string   `json:"id"`
	Add     []string `json:"add"`
	Remove  []string `json:"remove"`
}

func TagStory() Tool {
	tags := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return Tool{
		Name:  "tag_story",
		Title: "Tag story",
		Description: "Add and remove a story's tags (story.tag), as satelle story tag ID --add TAG --rm TAG does, as the principal your account is bound to there; needs scope satelle.write and role orchestrator or operator. " +
			"Tags are how stories are grouped: epic:NAME, sprint:NAME and priority:urgent, priority:high or priority:low. A finished story's tags no longer change, and a change that changes nothing is refused. " +
			"The answer names id, state, inbox state, station and the tags the story carries after.",
		Write: true,
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"id":      str("The id of an active story, for example sto_1a2b3c4d."),
			"add":     withDescription(tags, "Tags to add, as --add gives them."),
			"remove":  withDescription(tags, "Tags to remove, as --rm gives them."),
		}, "factory", "id"),
		Run: func(ctx context.Context, c Call) (any, error) {
			var args tagArgs
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			id := strings.TrimSpace(args.ID)
			if id == "" {
				return nil, errors.New("name the id of a story")
			}
			if len(args.Add) == 0 && len(args.Remove) == 0 {
				return nil, errors.New("name tags to add or remove")
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpStoryTag, Item: id, Add: args.Add, Remove: args.Remove})
		},
	}
}

func withDescription(schema map[string]any, description string) map[string]any {
	out := maps.Clone(schema)
	out["description"] = description
	return out
}

func ParkStory() Tool {
	return Tool{
		Name:  "park_story",
		Title: "Park story",
		Description: "Park a story (park), as satelle park ID --why REASON does, as the principal your account is bound to there; needs scope satelle.write and role orchestrator or operator. " +
			"A parked story waits, in the inbox or held at its station, and the driver leaves it alone until it is unparked. A story under a live lease is refused as the command line refuses it. " +
			"The answer names id, state, inbox state and station.",
		Write:       true,
		InputSchema: scheduleSchema("The id of an active story, for example sto_1a2b3c4d."),
		Run: func(ctx context.Context, c Call) (any, error) {
			return schedule(ctx, c, factory.OpPark)
		},
	}
}

func UnparkStory() Tool {
	return Tool{
		Name:  "unpark_story",
		Title: "Unpark story",
		Description: "Release a parked story (unpark), as satelle unpark ID --why REASON does, as the principal your account is bound to there; needs scope satelle.write and role orchestrator or operator. " +
			"A story parked in the inbox is submitted to its start gates; one parked at a station is queued there again. " +
			"The answer names id, state, inbox state and station.",
		Write:       true,
		InputSchema: scheduleSchema("The id of a parked story."),
		Run: func(ctx context.Context, c Call) (any, error) {
			return schedule(ctx, c, factory.OpUnpark)
		},
	}
}
