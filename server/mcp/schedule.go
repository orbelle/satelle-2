package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/intake"
)

var ScheduleRoles = []string{factory.OrchestratorRole, "operator"}

type Scheduled struct {
	ID      string `json:"id"`
	Op      string `json:"op"`
	State   string `json:"state"`
	Inbox   string `json:"inbox"`
	Station string `json:"station"`
	Member  string `json:"member"`
	Warning string `json:"warning,omitempty"`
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
	place, err := c.Factory(args.Factory)
	if err != nil {
		return Scheduled{}, err
	}
	if place.Apply == nil {
		return Scheduled{}, fmt.Errorf("factory %q takes no writes here", place.Factory)
	}
	by := c.caller(place)
	by.Roles = ScheduleRoles
	result, err := place.Apply(ctx, by, hub.Command{Op: op, Item: id, Evidence: why})
	if err != nil {
		return Scheduled{}, fmt.Errorf("refused: %w", err)
	}
	out := Scheduled{ID: id, Op: op, Warning: result.Warning}
	if place.Current != nil {
		if after, err := place.Current(); err == nil {
			o := intake.Outcome(after, id)
			out.State, out.Station, out.Inbox = o.State, o.Station, o.Inbox
			if it := after.Items[id]; it != nil {
				out.Member = it.Member
			}
		}
	}
	return out, nil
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
