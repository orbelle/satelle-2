The Andon cord: requests to the operator, screened so that only real decisions reach a person.

MECHANISM

An agent that needs a decision with a price (spend, security, an outward-facing or irreversible act, a change to
frozen acceptance), reserved authority, or a person-only action raises a request with satelle ask --file F. Only
that item waits; everything else moves. A screener agent of another family checks first: already settled?
settleable by a workflow route or delegated remedy? a waiver of a gate (refused: that is a process item)? a
duplicate? an approval in disguise? Only forwarded requests reach the operator. Quota and lock errors are waits,
never requests.

The day-to-day flow is not a request. An agent principal with role orchestrator runs park, unpark, resume,
return, candidate abandon, story new, story cancel --superseded-by or --landed-at, and land and policy apply for an item whose every gated
station passed on the reviewed revision, recorded as itself (SATELLE_PRINCIPAL outside a lease), on work it did
not perform or review. A held or
superseded story never waits for the owner to type a command. What stays with the owner (a person with role
owner) is trust: principal add and any other grant, policy apply with no item at its apply station, story
cancel with neither a superseding story nor a landed commit, story close and done, and advisory accept. An orchestrator refused one of
these raises an action request that carries the act, instead of asking a person to type a command: the owner
reads a plain question with brief evidence in the Requests tab of satelle tui and approves it, and the kernel
runs the act as that person and records it. satelle help commands names each command's least role.

FORMAT (.satelle/requests.toml; the screener roster lives in agents.toml)

~~~toml
# .satelle/requests.toml
[policies]
paid-service = { mode = "decision", role = "operator", version = 1 }
rotate-credential = { mode = "person", role = "operator", version = 1 }
scope-extension = { mode = "delegated", role = "reviewer", version = 1 }

[screening]
roster = "screener"
forward = ["price", "authority", "person"]
open_cap = 3
rounds = 2
~~~

~~~toml
# .satelle/agents.toml
[agents.grok]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true

[rosters]
screener = ["grok"]
~~~

A request file: kind (decision | approval | action), policy, question, why_unsettled, checked, evidence and, for a
decision, two or more [[options]] with id, label and consequence. An action may carry act, one person's act as the
words after satelle; a decision's option may carry its own act. A request with an act needs why_unsettled and at
most five short lines of evidence; ask refuses an act that is not a satelle command or not a person's act
(principal add, story cancel without --superseded-by or --landed-at, story close, story done, advisory accept, policy apply,
policy apply --cancel, hub seed, hub members, hub grants). A request never carries hub token or hub invite: they
print a credential, which the recorded act would put in the ledger, so a person runs them at their own terminal.

~~~toml
kind = "action"
policy = "grant"
question = "Add the driver principal so satelle serve can claim work?"
why_unsettled = "a grant is a person's act; the orchestrator was refused principal add"
evidence = ["satelle hub seed --check: no principal holds role driver"]
act = ["principal", "add", "driver", "--kind", "agent", "--roles", "driver"]
~~~

satelle ask --file F records the request with its act and forwards it. The owner selects it in the Requests tab
of satelle tui: a approves, d denies, and o steps through a decision's options before a chooses one. Approving
runs satelle with the act as the OS user's person, records request.answered, then request.acted with the act's
result and the events it appended; the request is answered and its item stops waiting. A failing act records
the answer and the failure, shows it, and leaves the request open.

RECOVERY

A held story waits for a person; satelle show ITEM prints its recovery. Parked, not-built, launch and
infrastructure holds and held train candidates are released by satelle unpark ITEM; a held candidate that must
not run is ended by satelle candidate abandon CANDIDATE --why REASON, which returns its stories to their approved
station. A story held for rounds,
a rebase conflict, abandonment, an enforced fault or a check wait past its bound is released by satelle resume ITEM --why REASON
[--return] once its cause is fixed (role orchestrator, or a person with role owner): it is queued at the station it was held at,
or with --return at that station's declared return, with that station's rounds reset, and item.resume records the hold, the
station, the principal and the reason. For a rebase hold, merge main into the story branch in its worktree,
resolve the conflicts and push the branch first: resume refuses while the branch still conflicts with main,
naming the files, and otherwise records the pushed tip as the one the rebase station updates from.

DIAGNOSTICS

Advisory no-andon: no request policy, so agents cannot ask and will guess. Errors: a policy with an unknown mode,
no role or no version; a screening roster that is unknown or empty; screening without positive rounds.

STATUS IN THIS BUILD: satelle ask --file F raises a request and satelle answer REQ ANSWER resolves a forwarded
one (a person with the policy's role, and only when SATELLE_ITEM is unset); an answer whose act the request
carries is approved in satelle tui, or answered with --receipt by a person who ran the act. Answering in the
Requests tab is refused in an agent session (SATELLE_PRINCIPAL, CLAUDECODE or another agent variable set), when
SATELLE_ITEM is set, without an interactive terminal and on a --hub read. Decision, approval and person
requests are forwarded unscreened — the screener roster is declared and is not launched — so they show in the
frame's approvals and in the Requests tab of satelle tui. The open cap counts one item's open requests (or one asker's, when the
request names no item). A forwarded request ends the item's lease only when the asker holds that live lease
at its epoch (SATELLE_EPOCH); it cannot fence another session. Linking an item with no live lease needs a
person who holds the request policy's role. When SATELLE_ITEM is set, --item must equal it. A delegated
policy is settled without the operator and does not end a lease. An exact duplicate and a
request past that cap are refused. answer is the OS user's principal, on an interactive terminal; -actor cannot
name a different principal. A launched screener is a later stage.
