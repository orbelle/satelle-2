package mcp

import (
	"context"
	"slices"
)

const Guide = `Satelle runs coding agents in Git repositories under two rules: every move of a story is gated, and every act is an event in one hash-chained ledger per factory.

A factory is the online connection to one or more repositories (its members); its control repository holds the process (workflows, gates, skills). A story is one behaviour with frozen acceptance criteria; the kernel places it on a workflow and only recorded gate results move it between stations. Neither you nor any tool moves, advances or closes a story.

This connection reaches the factories you ticked when you consented, with the scope you granted: satelle.read reads, satelle.write also allows the tools that write. Every tool names a factory and acts as the principal your account is bound to there, with that principal's roles. A refusal by role is a tool result with isError; a tool needing more scope is refused with HTTP 403 so your client can ask you to consent again.

Call get_guide with a factory to see the principal and roles you act as there.`

func Tools() []Tool { return []Tool{GetGuide()} }

func GetGuide() Tool {
	return Tool{
		Name:        "get_guide",
		Title:       "Guide",
		Description: "What Satelle and these tools do, in factory terms; with a factory, the principal and roles you act as there.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"factory": map[string]any{"type": "string", "description": "A factory this connection reaches (optional)."},
			},
			"additionalProperties": false,
		},
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			out := map[string]any{
				"guide":     Guide,
				"factories": slices.Clone(c.Grant.Factories),
				"scope":     c.Grant.Scope,
			}
			if args.Factory != "" {
				place, err := c.Factory(args.Factory)
				if err != nil {
					return nil, err
				}
				out["factory"], out["principal"], out["roles"] = place.Factory, place.Principal, place.Roles
			}
			return out, nil
		},
	}
}
