package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/intake"
)

type cleanupArgs struct {
	Factory      string `json:"factory"`
	ID           string `json:"id"`
	Why          string `json:"why"`
	SupersededBy string `json:"superseded_by"`
	Return       bool   `json:"return"`
}

func bindCleanup(c Call, tool string, allowed ...string) (cleanupArgs, error) {
	var args cleanupArgs
	var keys map[string]json.RawMessage
	if len(c.Arguments) > 0 && string(c.Arguments) != "null" {
		if err := json.Unmarshal(c.Arguments, &keys); err != nil {
			return args, fmt.Errorf("arguments: %w", err)
		}
	}
	for k := range keys {
		known := k == "factory" || k == "id" || k == "why"
		for _, a := range allowed {
			known = known || k == a
		}
		if !known {
			return args, fmt.Errorf("unknown argument %q: %s takes factory, id, why%s", k, tool, strings.Join(append([]string{""}, allowed...), ", "))
		}
	}
	if err := c.Bind(&args); err != nil {
		return args, err
	}
	args.ID, args.Why, args.SupersededBy = strings.TrimSpace(args.ID), intake.Normal(args.Why), strings.TrimSpace(args.SupersededBy)
	if args.ID == "" {
		return args, errors.New("name the id")
	}
	if args.Why == "" {
		return args, fmt.Errorf("say why: %s records the reason", tool)
	}
	return args, nil
}

func cleanupSchema(idDesc string, extra map[string]any) map[string]any {
	props := map[string]any{
		"factory": factoryArg,
		"id":      str(idDesc),
		"why":     str("The reason, recorded on the event as the command line's --why is."),
	}
	for k, v := range extra {
		props[k] = v
	}
	return object(props, "factory", "id", "why")
}

const cleanupRoles = "needs scope satelle.write and role orchestrator or operator"

func CancelStory() Tool {
	return Tool{
		Name:  "cancel_story",
		Title: "Cancel story",
		Description: "Cancel a story (story.cancel), as satelle story cancel ID --why REASON [--superseded-by OTHER] does, as the principal your account is bound to there; " + cleanupRoles + ". " +
			"An unconfirmed, parked, waiting or held story under no live lease is cancelled with the reason, and the event names who cancelled it. A story under a live lease, or carried by a release train, is refused as the command line refuses it. " +
			"The answer names id, state, inbox state and station.",
		Write: true,
		InputSchema: cleanupSchema("The id of a story, for example sto_1a2b3c4d.", map[string]any{
			"superseded_by": str("The id of the story that supersedes it, as --superseded-by gives it; optional."),
		}),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCleanup(c, "cancel_story", "superseded_by")
			if err != nil {
				return nil, err
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpStoryCancel, Item: args.ID, Evidence: args.Why, SupersededBy: args.SupersededBy})
		},
	}
}

func ResumeStory() Tool {
	return Tool{
		Name:  "resume_story",
		Title: "Resume story",
		Description: "Resume a held item (resume), as satelle resume ID --why REASON [--return] does, as the principal your account is bound to there; " + cleanupRoles + ". " +
			"A held item is queued again at its held station, or with return at that station's declared return. A hold resume does not release, a live lease and a rebase hold (resumed from the control checkout, which checks the branch against main) are refused. " +
			"The answer names id, state, inbox state and station.",
		Write: true,
		InputSchema: cleanupSchema("The id of a held item, for example sto_1a2b3c4d.", map[string]any{
			"return": map[string]any{"type": "boolean", "description": "Queue the item at its held station's declared return, as --return does."},
		}),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCleanup(c, "resume_story", "return")
			if err != nil {
				return nil, err
			}
			if place, s, err := c.state(args.Factory); err == nil && place.Apply != nil {
				if factory.ResumeCause(s.Items[args.ID]) == factory.ResumeRebase {
					return nil, fmt.Errorf("%s is held for a rebase; satelle resume %s --why REASON in the control checkout checks its branch against main", args.ID, args.ID)
				}
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpResume, Item: args.ID, Evidence: args.Why, Rework: args.Return})
		},
	}
}

func RetryStory() Tool {
	return Tool{
		Name:  "retry_story",
		Title: "Retry story",
		Description: "Offer a story that hosts returned with satelle done --cannot to every host again (item.retry), as satelle retry ID --why REASON does, as the principal your account is bound to there; " + cleanupRoles + ". " +
			"The returns at its station are cleared, it is queued there for every host, and the reason is recorded and carried in the next session's context. A story no host returned at its station, a held story and a live lease are refused. " +
			"The answer names id, state, inbox state and station.",
		Write:       true,
		InputSchema: cleanupSchema("The id of a story hosts returned, for example sto_1a2b3c4d.", nil),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCleanup(c, "retry_story")
			if err != nil {
				return nil, err
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpRetry, Item: args.ID, Evidence: args.Why})
		},
	}
}

func CloseCandidate() Tool {
	return Tool{
		Name:  "close_candidate",
		Title: "Close candidate",
		Description: "Close a landed release candidate held at a post-land station (candidate.close), as satelle candidate close CANDIDATE --why REASON does, as the principal your account is bound to there; " + cleanupRoles + ". " +
			"The hold ends with the reason, the post-land command does not run again, the landing and its stories stand, and the candidate leaves the attention check. A candidate that has not landed is refused: satelle candidate abandon ends it. " +
			"The answer names id and state.",
		Write:       true,
		InputSchema: cleanupSchema("The id of a landed, held release candidate, for example cnd_1a2b3c4d.", nil),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCleanup(c, "close_candidate")
			if err != nil {
				return nil, err
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpCandidateClose, Item: args.ID, Evidence: args.Why})
		},
	}
}

func CloseRequest() Tool {
	return Tool{
		Name:  "close_request",
		Title: "Close request",
		Description: "Close an open request satelle raised (request.close), as satelle request close REQ --why REASON does, as the principal your account is bound to there; " + cleanupRoles + ". " +
			"The request is closed with the reason and no longer waits on anyone. A request an agent or a person raised is answered, not closed, and is refused. " +
			"The answer names id and state.",
		Write:       true,
		InputSchema: cleanupSchema("The id of an open request satelle raised, for example req_1a2b3c4d.", nil),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCleanup(c, "close_request")
			if err != nil {
				return nil, err
			}
			return applySchedule(ctx, c, args.Factory, hub.Command{Op: factory.OpRequestClose, Item: args.ID, Evidence: args.Why})
		},
	}
}
