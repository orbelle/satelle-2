# Satelle 2 specification: appendix

Companion to [SPEC.md](SPEC.md). Section numbers refer to SPEC.md.

## Appendix A. File formats

### A.1 Control repo declarations (section 4)

# satelle.toml
    name = "satelle-2-factory"
    mode = "observe"                       # factory default; overridden per workflow, station, gate

    [members.self]
    origin = "git@github.com:orbelle/satelle-2-factory.git"
    [members.satelle-2]
    origin = "git@github.com:orbelle/satelle.git"
    main = "main"
    default_workflow = "delivery"
    [members.satelle-2.commands]          # named commands, run with sh -c in a worktree
    test = "go test -race -count=1 ./..."
    vet  = "go vet ./..."

    [jidoka]
    repeat = 2              # same fault signature twice in window raises a correction
    window = "14d"
    refusals = 3            # refusals in one lease before a fault (enforce only)

    # members.local.toml (machine-local, written by satelle member add)
    [members.satelle-2]
    checkout  = "/home/bob/Development/orbelle/satelle-2"
    worktrees = "/home/bob/Development/orbelle/satelle-2-wt"

    # agents.toml (launch commands are illustrative; doctor --live checks them)
    [agents.claude]
    harness = "claude"
    family = "anthropic"
    max_parallel = 4
    launch = ["claude", "-p", "{prompt}", "--permission-mode", "acceptEdits"]
    [agents.grok]
    harness = "grok"
    family = "xai"
    launch = ["grok", "-p", "{prompt}"]

    # authority.toml (machine-local, written once by the host)
    [principals]
    bob = { person = true, os_user = "bob", roles = ["admin", "operator"] }
    "agent:claude" = { roles = ["planner", "developer"] }
    "agent:grok" = { roles = ["reviewer", "judge"] }

Stories are Markdown with TOML front matter:

    +++
    title = "Report lease holder in status"
    member = "satelle-2"
    +++
    ## Intent
    Operators can see which agent holds each story.
    ## Acceptance
    - Given a leased story, when I run satelle status, then holder, station and epoch are shown.

### A.2 Workflow and gates (section 5)

# workflows/delivery.toml
    name = "delivery"
    kind = "story"
    version = 1
    start = "intake"

    [stations]
    intake = { gates = ["story-shape"], next = "plan" }
    plan = { role = "planner", agent = "claude", skill = "plan", outputs = ["plan"], next = "implement" }
    review = { gates = ["cold-review", "approve"], return = "implement", next = "approved" }
    approved = { wait = "candidate", next = "done" }
    done = { terminal = true }

    [stations.implement]
    role = "developer"
    agent = "claude"
    skill = "coder"
    worktree = true
    scope.write = ["**"]
    scope.deny = [".satelle/**", ".claude/**", ".grok/**", ".pi/**", ".cursor/**"]
    commands = ["test", "vet"]
    gates = ["scope", "unit", "vet"]
    rounds = 3                             # failed presentations before a fault
    next = "review"

    # gates.toml
    [gates]
    story-shape = { kind = "check", builtin = "story-shape", mode = "enforce" }  # intent, Given/When/Then, member
    scope = { kind = "check", builtin = "scope" }            # git diff base..revision within the station scope
    unit = { kind = "check", command = "test", timeout = "15m" }
    cold-review = { kind = "judge", skill = "code-review", panel = ["grok"], combine = "all" }  # all|any|majority
    approve = { kind = "approval", role = "reviewer" }       # distinct from every performer of the item
    owner-word = { kind = "word", role = "operator" }        # a person's word since the item entered the station

Plan writes nothing (no scope.write) and must attach its named output before presenting. A judge's family must
differ from the performer's.

### A.3 Request policies and the screener (section 13)

    # requests.toml; mode is delegated | decision | approval | person
    [policies]
    scope-extension = { mode = "approval", role = "operator", version = 1 }
    product-choice = { mode = "decision", role = "operator", version = 1 }
    rotate-credential = { mode = "person", role = "operator", version = 1 }

    # agents.toml addition
    [agents.screener]
    harness = "grok"
    family = "xai"
    launch = ["grok", "-p", "{prompt}"]
    read_only = true

## Appendix B. Gap table

| Section | Exists in current Go code | Must be built |
|---|---|---|
| 3 Ledger, leases | factory/store.go (atomic snapshot, lock); factory/commands.go (lease, fence) | Item kinds and prefixed IDs; heartbeat; schema 3 with policy revision |
| 4 Layout, formats | cmd/satelle/project.go (find .satelle, init); factory.json loading | package policy: TOML at a Git revision; members, members.local, authority, member pointer |
| 5 Workflows, gates | kernel: Flow, Station, Validate, Diagnose, GuardRoute, Require | Station agent/skill/scope/commands/gates/rounds/return/wait/mode; gate declarations; validate rules |
| 6.1-6.4 Dispatch, binding, context, scopes | worker/ (adapter loop); bind-agent in cmd/satelle/agents.go; kernel.GuardTool (exact names) | package dispatch (launch, supervise, re-dispatch); worktree binding; package context; glob scopes; agent subcommands |
| 6.5-6.6 Hooks | cmd/satelle/agent_events.go, hook.go (Claude and Grok file tools, pre-action launcher) | package harness: Claude incl. Code Mode, Grok, pi, Cursor; install; tripwire |
| 7 Modes, escape | none | Mode resolution; would_refuse events; observe report; escape command, file and Git reconciliation |
| 8 Stories on Git | factory/story.go (file maps, forge proposals) | package gitx (worktree, branch, diff, merge, detached checkout); story handler on revisions |
| 9 Gates, evidence | factory/runner.go ExecRunner; evidence binding in factory/delivery.go | package gate: check, judge, approval, word; evidence blobs; infrastructure waits; per-host gate queue |
| 10 Jidoka | hold/fault/resume in factory/story.go, factory/workflows.go | Signatures, repeat counting, correction stories, refusal limits, delegated recovery |
| 11 Kaikaku | factory/workflows.go configureWorkflows (refuses incompatible change) | Substrate workflow, policy revision, apply transaction, versioned migration |
| 12 Delivery, goals | factory/delivery.go (file-map candidates, isolation, coverage), dispatch.go | Candidates on Git branches, land; reuse isolation and coverage logic |
| 13 Andon requests | factory/decision.go (four modes, scopes, receipts) | requests.toml; request files; screener gate and request.screened; caps; waiting state |
| 14 Monitor | cmd/satelle/views.go (report) only | package watch: frame model, TUI with Stories and Approvals tabs, --json stream |
| 15 Server, workspace | pool/, cmd/satelle-server-2 | New ops; evidence upload; satelle link (outbound push of watch model, intent pull); MCP tools |
| 16 CLI | cmd/satelle/main.go | New command set; remove do, work, bind-agent, install-hook, example |
| doctor | factory/adopt.go (adoption preview) only | Doctor checks; --fix for machine-local repairs |

## Appendix C. Proposed goals G14 to G25 (full scenarios)

**G14 Dispatch without a person.** Submit a well-formed story. With no further command, observe a lease, a
worktree on story/<id> under the member's declared worktree root, a fixture session whose context contains the
constitution, skill, acceptance and scope, a session bound at its first hook event, and the story at approved
after the fixture commits and presents. No ledger event is attributed to a person. A second session in the same
worktree is refused writes.

**G15 Scope holds without intercepting every call.** With implement scope src/**, an in-scope file-tool edit
succeeds and an out-of-scope one is refused by the hook. An out-of-scope shell write is caught by the tripwire;
committed, it fails the scope gate and returns the story. Exceeding the refusal limit holds the item while an
unrelated story continues. No out-of-scope path reaches approved.

**G16 Gates execute their own checks.** An agent-recorded result=pass with a failing check fails the gate. An
untracked file that would make the check pass is ignored. A new commit after a passing check invalidates it;
presenting again reruns it. Evidence names revision, policy and gate digest.

**G17 Independent judgement and recorded word.** validate refuses a judge panel of the performer's family. A judge
that cannot run is a wait, not a rejection, and counts no round. A performer's approval is refused. A word gate
refuses an answer older than the item's entry to the station and an answer from an agent.

**G18 Parallel stories in two members.** Three stories across two members run at once, each in its own worktree.
One check fails: the other two reach approved. A fourth story faults: only it stops. Members hold no workflow
files; their hooks reach the factory through the member pointer.

**G19 Process change is a story.** A process story adds a gate to implement and remaps a station while items are
in flight. Its own gates are the old policy's. Before apply nothing changes. At apply, mapped items continue,
items past implement run the new gate on their revision, and an unmappable item makes apply refuse without partial
change. Removing a gate needs the operator's word. Editing .satelle/ outside a story changes nothing and doctor
reports drift.

**G20 A repeated fault corrects the process.** Two stories fault with one signature: exactly one process story
opens, linking both. With it landed and its regression check in place, replaying the original input stops at the
source station. A different signature opens a separate correction.

**G21 Harness wiring is per repository.** install writes only the repo's files, keeps unrelated settings and
refuses a home-directory target. doctor reports a missing registration, a user-level Satelle hook and a version
mismatch. For Claude, Claude Code Mode, Grok, pi and Cursor, fixture events show no writes without a lease, and
Code Mode REPL allowed under a lease with its changes checked by the tripwire.

**G22 Shared delivery on Git.** Three approved stories form a candidate branch. One fails only in integration: it
is isolated and returned, a candidate of the other two is tested, and main fast-forwards to exactly the tested
commit once. An interaction or infrastructure failure blames no story. A goal stays open until independent
demonstration on a landed candidate.

**G23 Observe never blocks; escape is recorded.** Run G15's violations and G16's failing check with those gates in
observe: every story reaches approved, and status --observe reports each would-refuse with evidence. Promote one
gate by a process story: the same violation is now refused. Make satelle unable to run and create the escape file:
the fixture session still edits and commits; the next satelle run records the escape, opens one correction story,
flags the item and reruns its skipped gates once the correction lands.

**G24 The Andon cord is screened.** Raise four requests: one settled by an existing answer in scope, one asking to
waive a gate, one duplicate and one genuine decision with evidence. Only the last reaches Approvals. The first
resumes its item with a delegated answer citing the source; the second is refused and counted; the third is
returned. Each has a request.screened event with screener, family, verdict and findings. Make the screener
unavailable: the next genuine request is forwarded marked unscreened, and the item's line stops only for itself.

**G25 One monitor model.** For a fixture factory with running, waiting, held and escaped stories, satelle watch
renders the frame that satelle watch --json emits (same rows, progress and states, including over --server).
Answering a request from the Approvals tab records the same event as satelle answer; an agent session cannot
answer from the view.