package mcp

import (
	"context"
	"slices"
)

const Guide = `Satelle runs coding agents in Git repositories under two rules: every move of a story is gated, and every act is an event in one hash-chained ledger per factory.

A factory is the online connection to one or more repositories (its members); its control repository holds the process (workflows, gates, skills). A story is one behaviour with frozen acceptance criteria; the kernel places it on a workflow and only recorded gate results move it between stations. Neither you nor any tool moves or advances a story; cancel_story ends one as satelle story cancel does.

This connection reaches the factories you ticked when you consented, with the scope you granted: satelle.read reads, satelle.write also allows the tools that write. Every tool names a factory and acts as the principal your account is bound to there, with that principal's roles. A refusal by role is a tool result with isError; a tool needing more scope is refused with HTTP 403 so your client can ask you to consent again.

Tools, every one naming a factory except list_factories, get_guide and get_diagnostics:
- list_factories: the factories this connection reaches and your account is bound in, with hub ID, applied policy and mode, your principal and roles, and story counts. (1.x list_workspaces.)
- get_diagnostics: the server's own state and the infrastructure it runs on, for diagnosing and monitoring it without the Fly CLI: build version, commit and hub command set, the machine and its uptime, Postgres pool use and round-trip time, blob store round-trip time, request rate, latency, CPU and garbage collector CPU by route over the last 5 and 60 minutes, background CPU, commands by outcome, the heap in use, the request summary /healthz carries (requests per route by status, the median and p95 of total time and of each step, CPU per route, process CPU, heap in use and commands by outcome with each refusal's reason), and the ledger head. It names no secret, address or credential.
- list_members(factory): the members (repositories) the applied policy declares, with origin, host and default workflow; control marks the control repository. recorded false means the policy was applied before origins were kept. (1.x list_projects.)
- list_items(factory, filters, cursor, limit): the story list with the web list's filters; limit at most 200; pass next_cursor back as cursor.
- get_item(factory, item_id, after, limit): one item, its ledger events by sequence, and the blobs its events cite.
- get_attachment(factory, item_id, sha256): a blob the item's own events cite, as text or base64, up to 1 MiB.
- get_ledger(factory, after, limit): the hash-chained events, each with prev and hash, and the head.
- status(factory): the activity frame (in progress, held, approvals, next queued, counts).
- list_requests(factory): requests forwarded to a person, with their screening. (1.x list_requests, get_request and list_inbox.)
- story_template(factory): the applied story shape: each section's heading, whether it is required, its template and which holds the acceptance criteria (Intent and Acceptance when no shape applies), with the shape's categories, require_category and tags and the declared members.
- create_story(factory, title, sections, member, workflow, tags, category, park): a tool that writes. Needs scope satelle.write and role intake. Raises a story (story.new) with sections keyed by the headings story_template returns; the story waits unconfirmed in the inbox until confirm_story, and the answer names id, revision, state, inbox state, station and any shape findings. The same content raised twice is refused. park = true submits it parked. (1.x create_item.)
- revise_story(factory, id, title, sections, member, workflow, tags, category, why): a tool that writes. Needs scope satelle.write and role intake or operator. Records a new revision (story.revise) of a story still in the inbox, with why it was made; member, workflow, tags and category keep their current values when left out. A placed story is refused. (1.x update_item, for the inbox only.)
- set_priority(factory, tag or story, level): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Sets the priority (urgent, high or low; none clears it) of every story carrying a tag, an epic:NAME or sprint:NAME, in one priority.set or priority.clear event, or of one story through its priority tag (story.tag). Drivers pull queued stories by priority then age: a story's priority is the highest of its own priority tag and the priorities on its tags, a story raised later with the tag takes it, and list_items rows show it. Nothing is pushed to a worker and no priority names one.
- confirm_story(factory, id): a tool that writes. Needs scope satelle.write and role orchestrator, operator or owner. Confirms an unconfirmed story (story.confirm): the ledger records who confirmed it, who raised it and when, and the kernel submits it to its start gates and queues it. Raising never queues a story; confirm does, and the raiser may confirm their own story.
- tag_story(factory, id, add, remove): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Adds and removes a story's tags in one story.tag event, as satelle story tag ID --add TAG --rm TAG records it; a finished story's tags no longer change, and the answer names the tags it carries after.
- park_story(factory, id, why): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Parks a story as satelle park ID --why REASON does: it waits in the inbox or held at its station, and the driver leaves it alone. A story under a live lease is refused as the command line refuses it.
- unpark_story(factory, id, why): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Releases a parked story as satelle unpark ID --why REASON does: from the inbox it goes to its start gates, from a station it is queued there again.
- cancel_story(factory, id, why, superseded_by): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Cancels an unconfirmed, parked, waiting or held story under no live lease as satelle story cancel ID --why REASON [--superseded-by OTHER] does; the story.cancel event names who cancelled it and why.
- resume_story(factory, id, why, return): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Resumes a held item as satelle resume ID --why REASON [--return] does; a rebase hold is resumed from the control checkout.
- retry_story(factory, id, why): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Offers a story that hosts returned with satelle done --cannot to every host again as satelle retry ID --why REASON does: the returns at its station are cleared, it is queued there, and item.retry records the reason the next session's context carries. A story no host returned is refused.
- close_candidate(factory, id, why): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Closes a landed release candidate held at a post-land station as satelle candidate close CANDIDATE --why REASON does: the hold ends with the reason, the post-land command does not run again, and the landing and its stories stand.
- close_request(factory, id, why): a tool that writes. Needs scope satelle.write and role orchestrator or operator. Closes an open request satelle raised as satelle request close REQ --why REASON does. The primary driver closes a request satelle raised by itself once its condition no longer holds, naming why.

Scheduling: tags are how stories are grouped: epic:NAME, sprint:NAME and priority:urgent, priority:high or priority:low are tags like any other. tag_story changes the tags of one story, set_priority sets the priority of every story carrying a tag, and list_items with tag returns exactly the stories carrying every tag given, the rows satelle story list --tag prints. park_story holds a story back and unpark_story releases it.

The inbox: a raised story enters the factory's inbox. Raising never queues a story, whoever raised it: it waits unconfirmed, and no driver claims it, until a principal with role orchestrator, operator or owner confirms it with confirm_story, the story page's Confirm button or satelle story confirm ID. Confirm does queue it: the kernel places it on its workflow in the same transaction when its start gates pass and it is not parked; otherwise it waits there: parked (until a person unparks it with satelle unpark ID), returned (its start gates found something, with the findings and the revision they were found on), or held (its rounds are spent, until a person resumes it). While it waits, revise_story, the item page in the web UI or satelle story revise records a new revision, and each revision is submitted to the start gates again unless it is parked or unconfirmed; a revision leaves an unconfirmed story unconfirmed.

The freeze: acceptance is frozen once a story is placed. No tool edits a placed story.

Replacing a story: nothing in create_story links a new story to one it replaces. Raise the new story, then the orchestrator or an operator cancels the old one with cancel_story and superseded_by, or with satelle story cancel OLD --superseded-by NEW, which records the link.

1.x tools not offered, and why:
- answer_request: a request's answer is a person's word; answer it in the web UI, the tui or the CLI.
- update_item: revise_story revises a story in the inbox; once a story is placed its acceptance is frozen, and a change is a new story raised with create_story, linked by cancel_story or satelle story cancel OLD --superseded-by NEW.
- attach: no command lets a person attach a note to an item yet.
- migrate_items: items never move between factory ledgers; each factory is one chain.
- bind_repository, unbind_repository, move_project, delete_project, archive_project, set_intake_project: members change only by a process item in the control repository.
- create_workspace, rename_workspace, archive_workspace, list_workspaces, list_projects: there are no workspaces or projects; a factory and its members take their place.
- create_agent, list_agents, revoke_agent, trust_agent, list_agent_trusts, revoke_agent_trust: principals are added with satelle principal add and hub invite, machines by device grants.
- list_documents, get_document, get_setup_document, publish_setup_document: documents live in the repositories.
- marketplace_list, marketplace_get: process packs ship in the satelle binary.
- create_item: create_story raises a story; other kinds (goals, requests) are not raised here.

Call get_guide with a factory to see the principal and roles you act as there.`

func Tools() []Tool {
	return []Tool{GetGuide(), ListFactories(), ListMembers(), ListItems(), GetItem(), GetAttachment(), GetLedger(), Status(), ListRequests(), StoryTemplate(), CreateStory(), ReviseStory(), ConfirmStory(), SetPriority(), TagStory(), ParkStory(), UnparkStory(), CancelStory(), ResumeStory(), RetryStory(), CloseCandidate(), CloseRequest()}
}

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
