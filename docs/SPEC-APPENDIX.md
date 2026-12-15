# Satelle 2 specification: appendix

Companion to [SPEC.md](SPEC.md). Section numbers refer to SPEC.md.

## Appendix A. File formats

### A.1 Repository declarations (sections 4, 5)

    # satelle.toml after a blank satelle init
    name = "my-repo"
    mode = "observe"
    [members.self]
    origin = "git@github.com:me/my-repo.git"

    # satelle.toml of satelle-2-factory
    name = "satelle-2-factory"
    hub = "https://factory-host.lan:7443"    # omit on a single machine: the CLI opens the local store
    mode = "observe"                         # default; overridden per workflow, station, gate, [hooks.<harness>]
    packs = { jidoka-delivery = "1.0.0", kaikaku = "1.0.0", andon = "1.0.0", release-train = "1.0.0" }

    [members.self]
    origin = "git@github.com:orbelle/satelle-2-factory.git"
    [members.satelle-2]
    origin = "git@github.com:orbelle/satelle-2.git"
    main = "main"
    default_workflow = "delivery"
    [members.satelle-2.commands]            # named commands, run with sh -c in a worktree
    test = "go test -race -count=1 ./..."
    vet  = "go vet ./..."
    integration = "go test -race -count=1 -tags integration ./..."

    [hooks.claude]
    mode = "observe"                         # promoted per harness (SPEC 10.2)

    [jidoka]
    repeat = 2                               # same fault signature twice in window opens a correction
    window = "14d"
    refusals = 3                             # refusals in one lease before a fault (enforce only)
    correction = "correction"                # workflow for correction items; unset: advisory no-process-route

    # members.local.toml (machine-local, written by satelle member add)
    [members.satelle-2]
    checkout  = "/home/bob/Development/orbelle/satelle-2"
    worktrees = "/home/bob/Development/orbelle/satelle-2-wt"

    # hub.local.toml (machine-local)
    token_file = "~/.config/satelle/tokens/satelle-2-factory"

    # factory.toml in a member (tracked)
    factory = "git@github.com:orbelle/satelle-2-factory.git"
    hub = "https://factory-host.lan:7443"

    # agents.toml (launch commands are illustrative; doctor --live checks them)
    [agents.claude]
    harness = "claude"
    family = "anthropic"
    max_parallel = 4
    launch = ["claude", "-p", "{prompt}", "--permission-mode", "acceptEdits", "--settings", "{settings}"]
    [agents.gemini]
    harness = "agy"
    family = "google"
    launch = ["agy", "-p", "{prompt}"]
    read_only = true
    [agents.grok]
    harness = "grok"
    family = "xai"
    launch = ["grok", "-p", "{prompt}"]
    read_only = true

    [rosters]                                # ordered; the first legal entry judges (SPEC 12.2)
    code-review = ["gemini", "grok"]
    screener = ["grok", "gemini"]

Principals are not in any tracked file. The hub holds them, and a person sets them with satelle principal add
(person, OS user, roles; agent principals with roles; one token per principal per machine).

### A.2 Story file

    +++
    title = "Report lease holder in status"
    member = "satelle-2"
    +++
    ## Intent
    Operators can see which agent holds each story.
    ## Acceptance
    - Given a leased story, when I run satelle status, then holder, station and epoch are shown.

### A.3 The jidoka-delivery workflow and gates (sections 6, 11, 12)

    # workflows/delivery.toml
    name = "delivery"
    kind = "story"
    prefix = "sto"
    version = 1
    start = "intake"

    [stations]
    intake = { gates = ["story-shape"], next = "plan" }
    plan = { role = "planner", agent = "claude", skill = "plan", outputs = ["plan"], next = "implement" }
    settle = { action = "rebase", gates = ["unit", "vet"], return = "implement", rounds = 2, next = "review" }
    review = { gates = ["cold-review", "approve"], return = "implement", rounds = 3, next = "approved" }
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
    rounds = 3                               # rejected presentations before a fault
    next = "settle"

    # gates.toml
    [gates]
    story-shape = { kind = "check", builtin = "fields", fields = [
      { field = "intent", op = "present" }, { field = "acceptance", op = "matches", value = "(?m)^- Given .+ when .+ then " } ] }
    scope = { kind = "check", builtin = "scope" }              # git diff base..revision within the station scope
    unit = { kind = "check", command = "test", timeout = "15m" }
    vet = { kind = "check", command = "vet" }
    cold-review = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all" }
    approve = { kind = "approval", role = "reviewer" }         # distinct from every performer of the item
    owner-word = { kind = "word", role = "operator" }

    # skills/code-review.md front matter: the rubric's finding IDs
    +++
    rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
    +++

The fields builtin is kernel.Check (present, equal, matches) reused. plan writes nothing and must attach its named
output before presenting. validate requires rounds on implement, settle and review, because each has gates and a
return route.

### A.4 Requests and the screener (section 15)

    # requests.toml; mode is delegated | decision | approval | person
    [policies]
    scope-extension = { mode = "approval", role = "operator", version = 1 }
    product-choice = { mode = "decision", role = "operator", version = 1 }
    rotate-credential = { mode = "person", role = "operator", version = 1 }
    [screening]
    roster = "screener"
    open_cap = 3
    rounds = 2

    # a request file, raised with satelle ask --file req.toml (item, revision and asker come from the lease)
    kind = "decision"                        # decision | approval | action
    policy = "scope-extension"
    question = "Extend implement scope to cmd/satelle/serve.go?"
    why_unsettled = "Acceptance 2 needs a server flag; the station scope excludes cmd/."
    checked = ["requests.toml: no delegated remedy for scope", "no answer in scope for sto_1a2b3c4d"]
    evidence = ["attachment:plan", "evidence:unit@9f2c"]
    [[options]]
    id = "extend"
    label = "Allow cmd/satelle/serve.go in this story"
    consequence = "One story; the scope gate checks the wider scope."
    [[options]]
    id = "split"
    label = "Raise a separate story for the flag"
    consequence = "This story lands without acceptance 2 and is superseded."

An approval has no options; an action names what the person must do and the receipt expected.

### A.5 Evidence and verdicts (section 12)

    {"seq":1042,"prev":"sha256:8e1c…","item":"sto_1a2b3c4d","station":"implement","gate":"unit","kind":"check",
     "result":"reject","findings":[{"id":"TestLeaseHolder","text":"holder missing"}],
     "revision":"9f2c…","base":"41ab…","policy":"c03e…","gate_digest":"sha256:…",
     "actor":"satelle","actor_kind":"satelle","host":"factory-host","command":"go test -race -count=1 ./...",
     "exit":1,"output":"sha256:5d1e…","queued_ms":61000,"ms":48211}

    # a judge's verdict, on stdout as the last JSON object
    {"verdict":"reject","findings":[{"id":"untested-path","text":"No test covers an expired lease in status."}]}

result is pass, reject or wait. A wait names its cause (quota, launch, busy, queue) and, when known, the reset time.

### A.6 The release-train candidate workflow (section 14)

    name = "release"
    kind = "candidate"
    prefix = "cnd"
    version = 1
    start = "build"
    [stations]
    build = { action = "select", select = { kind = "story", station = "approved", min = 1, max = 5, max_wait = "2h" },
              lock = "member", next = "merge" }
    merge = { action = "merge", next = "integrate" }          # conflicts return items to implement, no round
    integrate = { gates = ["integration"], action = "isolate", next = "validate" }
    validate = { gates = ["objective"], next = "land" }
    land = { action = "land", command = "land", next = "done" } # default: git push origin <sha>:refs/heads/main, ff only
    done = { terminal = true }

The id4me pack sets command = "land" to a script that opens or completes an Azure DevOps pull request; the kernel
then verifies that main contains the tested sha before moving member items to done.

### A.7 The tui frame (section 16)

    {"factory":"satelle-2-factory","policy":"c03e1a","mode":"observe","hub":{"ok":true,"age_ms":400},
     "at":"2026-12-15T12:41:07Z","view":"mine",
     "stories":[{"id":"sto_1a2b3c4d","member":"satelle-2","title":"Report lease holder in status",
       "state":"running","station":"implement","round":2,
       "route":["intake","plan","implement","settle","review","approved","done"],"progress":0.33,
       "who":{"agent":"claude","host":"nuc","session":"7f3a…"},"waiting":null,"would_refuse":1}],
     "approvals":[{"id":"req_5d1e","kind":"approval","item":"sto_9c41a0e2","question":"…","options":[],
       "screening":{"verdict":"forward","screener":"agent:grok","family":"xai"}}]}

### A.8 Pack manifest

    # packs/jidoka-delivery/pack.toml
    name = "jidoka-delivery"
    version = "1.0.0"
    description = "Plan, implement, rebase, independent review, approve; stops at source."
    requires = ["kaikaku"]                   # added together; validate advises no-process-route without it
    files = ["workflows/delivery.toml", "gates.toml", "skills/plan.md", "skills/coder.md", "skills/code-review.md"]
    [[questions]]
    key = "test"
    prompt = "Command that runs the unit tests"
    [[questions]]
    key = "judges"
    prompt = "Installed harnesses of another model family, in order of preference"

Files use {{key}} placeholders. pack add refuses to overwrite a file it did not write and records the version.

## Appendix B. Gap table

Checked against the current tree (kernel/, factory/, cmd/satelle/, pool/, worker/, substrate/).

| Section | Exists in the current Go code | Must be built or changed |
|---|---|---|
| 3 Compiled process | substrate/delivery embeds a workflow.json and Validate enforces its action order; factory/story.go implements plan, code, unit, propose and approve actions; Config.Substrate selects delivery or workflows | Move both into packs as files. Keep the mechanisms they use. The kernel ships no workflow. |
| 3, 7 Ledger | factory/store.go: whole-state snapshot (state.json), flock, atomic rename, Sequence; schema 2 (store.go:21); events have Actor only (types.go:73-76) | Schema 3: prefixed IDs, actor kind, session, host, event hash chain; items by declared kind |
| 4 Blank install, help, packs | cmd/satelle/project.go finds .satelle and inits blank state; no help topics or packs | Blank init as 4.1; context and session.seen hooks; help topics; pack list/show/add; Jidoka/Kaikaku advisories |
| 5 Layout | factory.json loading | Package policy: TOML at a Git revision; members, members.local, factory.toml, hub.local |
| 6 Workflows, gates | kernel: Flow, Station, Validate, Diagnose (validate.go:18-58), GuardRoute, Require; Check is a field predicate (types.go:23-24); factory/workflows.go:45-49 requires Failure to lead to a passive stop | Station agent, skill, scope, commands, gates, rounds, return, action, wait, mode; Failure becomes return (drop the passive-stop rule); command and judge gates beside Check; new validate errors and advisories inside Diagnose |
| 7 Hub and sync | pool/: POST /v1/command, GET /v1/snapshot, per-principal Basic auth, prohibited ops, body limit, client (pool.go:21-22) | /v1/events, /v1/blobs, event hash, replica, outbox, quarantine, hub ID |
| 8 Leases | factory/commands.go lease: claim, renew (extends Until), fence; default 300s when LeaseSeconds is 0 (commands.go:204-206), maximum 86400 (store.go:164-165) | Renewal by the driver for a live child and by hooks for interactive sessions |
| 8 Driver | worker/worker.go Once: claim, renew on a timer (96-107), run an adapter, fence (69-120); factory/dispatch.go chooses delivery operations | satelle serve sweep and satelle work, replacing Once's adapter with an agent launch; dispatch of agent and driver stations; settle rebase |
| 8 Binding, context | cmd/satelle bind-agent: a person binds a session ID by hand | Binding by first hook event from the leased worktree; package context with situations |
| 9 Hooks | install-hook and agent-hooks (main.go:79-80) write Claude and Grok project files (agents.go:29-64) for the factory checkout or a sibling only (43-48), with failure set to block (55-60); agent_events.go reads file_path or path, rejects REPL and shell (44-50) and unknown phases (149) | Shims for Claude incl. Code Mode, Grok, pi, Cursor; fail-open; wiring from the applied revision; home-directory refusal; tripwire; store integrity |
| 10 Modes, escape | none | Mode resolution; would_refuse; observe report and classify; person-only escape; Git reconciliation |
| 11 Items on Git | factory/story.go stores file maps and forge proposals (395-408) | Package gitx: worktree, branch, rebase, diff, merge, detached checkout, land |
| 12 Gates, evidence | The story unit station accepts the agent's own result=pass (story.go:409-416); ExecRunner (runner.go:19) runs the delivery probe adapter; delivery.go binds digests of file-map artifacts (126, 519) | Package gate: check in a clean checkout, judge with roster, approval, word; finding IDs; evidence blobs; waits; per-host queue |
| 12 Jidoka | hold, fault, resume in story.go and workflows.go | Signatures with finding IDs, classification rule, correction items, refusal limits, delegated recovery |
| 13 Kaikaku | configureWorkflows refuses incompatible change | Policy revision, apply transaction with rebase, versioned migration |
| 14 Delivery, goals | delivery.go isolation verdicts (194-240) and coverage; dispatch.go:71-72 idles while a candidate is held | Candidates on Git branches with trigger and lock; reuse the verdicts; replace a held candidate instead of idling |
| 15 Andon | factory/decision.go: four modes, scopes, receipts (48-67) | requests.toml, request files, screening with rounds, caps, waiting state |
| 16 Monitor | cmd/satelle/views.go: a report only (37-57) | satelle tui and --json frame |
| 17 satelle.dev | cmd/satelle-server-2 serves pool | Hosted hub and MCP tools (later) |
| 18 CLI | main.go: init, install-hook, hook, agent-hooks, check-agent, bind-agent, commission, diagnose, configure, example, commission-example, do, status, report, work, preview, stage, rollback | The section 18 set. Removed: do, bind-agent, install-hook, agent-hooks, check-agent, example, commission-example, configure, commission, diagnose, report, work -adapter, preview, stage, rollback |
| doctor | factory/adopt.go previews, stages and rolls back schema 1 to 2 adoption (29-39); no doctor checks | doctor checks and --fix for machine-local repairs; adoption of v2.1 state only if question 8 keeps G13 |

## Appendix C. Proposed goals G14 to G27 (full scenarios)

**G14 Dispatch without a person.** Start satelle serve; no chat session runs. Submit a well-formed story. Observe a
lease, a worktree on story/<id> under the member's declared root, a fixture session whose context holds the
constitution, skill, acceptance and scope, a session bound at its first hook event, satelle done returning at once,
gates run by the driver, and the story at approved. No event is attributed to a person. A second session in the same
worktree is refused writes. Kill the fixture session: the item is re-dispatched once, then faults as abandoned.

**G15 Scope holds in enforce.** With the scope hook check and scope gate in enforce and implement scope src/**, an
in-scope file-tool edit succeeds and an out-of-scope one is refused. An out-of-scope shell write inside the worktree
or a declared checkout is caught by the tripwire; committed, it fails the scope gate and returns the story. Exceeding
the refusal limit holds the item while an unrelated story continues. Writes outside declared checkouts are out of
scope for this goal.

**G16 Gates execute their own checks.** An agent-recorded pass with a failing check fails the gate. An untracked
file that would make the check pass is ignored. A new commit invalidates a passing check. Evidence names revision,
policy and gate digest.

**G17 Independent judgement and recorded word.** validate refuses a roster with no entry outside the performer's
family. When the first judge reports quota, the next legal entry judges at once and no round is counted; with none
left the item waits until the earliest reset. A performer's approval is refused. At a remote hub a word gate refuses
an agent token and an answer older than the item's entry to the station.

**G18 Parallel stories in two members.** Three stories across two members run at once, each in its own worktree.
One check fails: the other two reach approved. A fourth story faults: only it stops. Members hold no workflow files.

**G19 Process change is an item.** A process item adds a gate to implement, edits the hook wiring and remaps a
station while items are in flight. Its own gates and its session's hooks are the old policy's. Before apply nothing
changes. At apply, mapped items continue, items past implement run the new gate, and an unmappable item makes apply
refuse without partial change. A second process item started in parallel is rebased at apply and also lands.
Removing a gate needs the operator's word. Editing .satelle/ outside an item changes nothing; doctor reports drift.

**G20 Faults, not rejections, correct the process.** Twenty stories are rejected once each within rounds: no
correction opens. Two stories fault on the same gate with the same finding IDs: exactly one correction opens, linking
both. Unclassified observe events and unclassified findings do not count. With the correction landed, replaying the
original input stops at the source station.

**G21 Harness wiring per repository.** install writes only the repo's files, keeps unrelated settings and refuses a
home target. A worktree whose branch removes the PreToolUse registration still gets the applied wiring (Claude:
--settings; others: rewritten and tripwire-checked). With the binary removed, every fixture harness allows the tool
call, and the next run records hook.failed. Code Mode REPL is allowed under a lease with its changes checked by the
tripwire.

**G22 Shared delivery on Git.** Three approved stories and min = 3 trigger one candidate; a fourth approved story
waits for the lock. One story fails only in integration: it is isolated and returned, the held candidate is replaced
by one of the other two at once, and main fast-forwards to exactly the tested commit once. A story whose patch is
unchanged after main moved keeps its approval. An interaction or infrastructure failure blames no story. A goal stays
open until independent demonstration on a landed candidate.

**G23 Observe never blocks; escape is a person's.** Run G15's violations and G16's failing check in observe: every
story reaches approved and status --observe reports each would-refuse. Promote one gate by a process item: the same
violation is now refused. An agent's satelle escape is refused; the agent's satelle fault --cause satelle is
recorded. A person's escape of the gate is recorded, opens one correction and reverts at the end of its window.

**G24 The Andon cord is screened and bounded.** Raise four requests: one settled by an answer in scope, one asking to
waive a gate, one duplicate and one genuine decision. Only the last reaches Approvals; the first resumes its item
with a delegated answer citing the source; the second is refused; the third is returned. Raising the returned one
twice more faults the item with cause andon. Each screening is a request.screened event. With the screener
unavailable the next genuine request is forwarded marked unscreened.

**G25 One monitor model.** For a fixture factory with running, waiting, held and escaped stories, satelle tui
renders the frame tui --json emits, locally and with --hub. Answering from Approvals records the same event as
satelle answer; mine and all select the documented rows.

**G26 Many machines, one hub.** Two processes on separate replicas claim the same eligible story at once: one gets
the lease, the other none. A holder disconnected past its lease is fenced; its push is refused by force-with-lease,
its unpushed commits become orphan/<id>-<epoch>, and its outbox arrives as stale observations. A replica whose hub
was restored from an older backup is quarantined and no event is merged. Reads work offline from the replica.

**G27 A blank kernel that leads to Jidoka.** In an empty repository, satelle init and install leave no workflow;
a fixture session is allowed every tool call, gets the context, and is recorded once. satelle validate on a
workflow with no rounds, no return, no independent judge and no process route reports each advisory. pack add
jidoka-delivery kaikaku andon and a person's first apply produce a policy under which G14 passes; a second
policy apply is refused.

## Appendix D. Sync protocol (section 7)

**Endpoints**, all under per-principal credentials, TLS off loopback (pool's rule):

| Endpoint | Purpose |
|---|---|
| POST /v1/command | Every write (existing). The result names the new head {seq, hash}. |
| GET /v1/snapshot | Full folded state at a head (existing); used for a first pull and after --reset. |
| GET /v1/events?after=N[&wait=S] | Events N+1 to head, at most 1000 per reply, with {hub, head}; wait long-polls up to S seconds. |
| PUT /v1/blobs/sha256:<hex> | Upload a blob (default limit 16 MiB); idempotent; the hub verifies the digest. |
| GET /v1/blobs/sha256:<hex> | Read a blob (evidence output, attachments, logs). |

**Event.** {"seq":1042,"prev":"sha256:…","at":"…","actor":"agent:claude","actor_kind":"agent","session":"7f3a…",
"host":"nuc","op":"present","item":"sto_1a2b3c4d","epoch":7,"data":{…}}; hash = sha256(prev || canonical JSON of
the event without its hash). The hub ID is minted at init and returned with every reply.

**Replica layout** (runtime/, machine-local): replica/hub.json (hub ID, URL), replica/events.jsonl, replica/
snapshot.json, replica/head; leases/<item>.json (item, epoch, until, base, policy, session); outbox.jsonl;
blobs/<sha256>. On the hub host the ledger itself is the store directory and the replica is the store.

**When the CLI and hooks move data:**

| Moment | Pull | Push |
|---|---|---|
| A read command (status, context, log) | if the replica is older than 2s | flush the outbox if non-empty |
| A write command | after, to the head named in the result | blobs, then the command; flush the outbox |
| SessionStart hook | once, 1s budget; on failure use the replica and say how old it is | flush the outbox, same budget |
| PreToolUse hook | never: the decision uses the lease file and the replica | never |
| After-action hook | never | tripwire results to the outbox; renew when a third of an interactive lease has passed |
| satelle tui | long-poll with wait=25s | answers and classifications |
| satelle serve, satelle work | continuous | renewals on a timer at a third of the lease (worker.Once's ticker) |

**Claim.** claim {member, station?, agent} returns {item, epoch, until, base, policy} or nothing. The machine refuses
to launch if its fetched control repo is not at the returned policy, and releases the claim. The lease file is
written before launch and removed on release.

**Late observations.** Outbox entries carry local time and lease epoch. The hub records each as observed with late:
true, and stale: true if the epoch is fenced. A late tripwire hit under the current epoch has its normal effect.

**Quarantine.** On a hub ID mismatch, or a hash at the replica's own sequence that differs from the hub's, the CLI
writes replica/QUARANTINED with both heads and refuses every command but read-only ones (marked stale) and satelle
pull --reset, which a person runs: it archives runtime/replica to replica-<time>, pulls a snapshot, and records
replica.diverged at the hub with both heads and the archived path.

**Scale note.** Events live inside state.json today and every save rewrites the file. That is kept until it is
measured to matter; the events then move to an append-only file beside the snapshot without changing the protocol.

**Credentials.** Each machine holds one token per principal it acts for. The driver passes the agent principal's
token file to the session it launches (SATELLE_TOKEN_FILE). A person's token on the same OS user is readable by an
agent running as that user; this is the attribution limit of question 7.

## Appendix E. Hooks per harness (section 9)

| Harness | Wiring file | Events | Pre-action fields | Refusal | On hook failure | After-action |
|---|---|---|---|---|---|---|
| Claude Code | .claude/settings.json | SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop | session_id, cwd, tool_name, tool_input.file_path or .command | JSON hookSpecificOutput.permissionDecision = "deny", exit 0 | non-zero other than 2: non-blocking error | PostToolUse |
| Claude Code Mode | same | same | tool_name REPL; tool_input.code (the JavaScript source) | same | same | PostToolUse |
| Grok | .grok/hooks/satelle.json | lifecycle and pre-tool groups, aliases normalised | sessionId, workspaceRoot, toolName, toolInput.path or command text | decision JSON | failClosed = false | Stop |
| pi | .pi/extensions/satelle.ts | session_start, before_agent_start, tool_call, agent_settled | tool name, path, bash command | the extension's block result | 2s timeout; allow on error | agent_settled |
| Cursor | .cursor/hooks.json | sessionStart, beforeSubmitPrompt, preToolUse (Write, Delete, Shell), stop | tool, path, command | permission deny JSON | proceeds | stop |

Field names are as observed in 1.x and in agent_events.go, except the Code Mode field, which doctor --live must
confirm; each harness's names are rechecked per version by doctor --live against a recorded fixture. The current
registration (agents.go:52-61) appends "|| exit 2" and sets blocking on failure; both are removed. The Claude
settings file passed with --settings is generated from the applied policy revision under runtime/harness/<policy>/.

## Appendix F. Packs, and what migrates from 1.x

Packs live in this repository under packs/<name>/ (question 12), are embedded in the binary and can also be
added from a Git URL. The reference packs are the substrate of the Satelle factory and the id4me factories, rebuilt
on Jidoka workflows. Satelle 1.x is open source (orbelle/satelle; substrate in satelle-factory/.satelle); v2 has no
compatibility obligation, so content is migrated and mechanism is not.

### F.1 Pack contents

| Pack | Files |
|---|---|
| starter | workflows/story.toml (implement → review → done, rounds and returns declared), gates.toml (scope, test, one judge), skills coder and review |
| jidoka-delivery | A.3; skills plan, coder, code-review (rubric IDs); principles jidoka, story-shape |
| kaikaku | workflows/substrate.toml (change → review → apply → done), workflows/correction.toml (acceptance template with the regression replay), gates policy-validate, migration-preview, weakening, constitution judge, owner-word; skills substrate, recover, constitution-review; constitution.md template; principles mechanism-vs-substrate, reference-not-restate |
| andon | requests.toml (A.4), skills/screener.md (the seven checks as rubric IDs), principles/operator-rulings.md template the screener cites |
| release-train | workflows/release.toml (A.6), workflows/goal.toml (objective judge, coverage builtin), gates integration and objective, skill objective-review |
| satelle-factory | The five above, members self and satelle-2, Go commands (test, vet, race, integration), the 1.x principles and rubrics below, version-stamp and changelog checks, a land command that tags and publishes the satelle binary after main moves |
| id4me-factory | Members (admin.app, azure with stricter roles, pipelines, service.api, user.service and others), workflows intake (Jira-backed), delivery (PR landing on Azure DevOps), release (batch), promote-qa and promote-prd (production promotion is a person action with a receipt), docs; id4me skills and principles |

### F.2 From the 1.x satelle-factory substrate

| 1.x | Becomes |
|---|---|
| constitution.md | kaikaku template; satelle-factory constitution |
| principles: jidoka, story-shape, mechanism-vs-substrate, reviewer-order, agent-alt-reviewer, broken-windows, start-small, reference-not-restate, illegal-states, diagnostic-discipline, agile-increments, group-related-stories, no-comments, operator-rulings | Pack principles, text kept, references to seats, parks and sync removed |
| skills plan, coder, substrate | Pack skills of the same names |
| block-breaker | recover skill (delegated recovery at a hold) |
| story-review, story-plan-review, code-ac-review, reference-review, constitution-review, security-review | Judge skills with rubric IDs; security review no longer hunts shell bypasses |
| request-review, request-risk-review, independent-answerer | The screener skill (andon) |
| story-shape-check | fields gate (kernel.Check) |
| plan-touches-check, format-vet, build-unit, integration-check, version-stamp, changelog-entry | Named commands and check gates in satelle-factory |
| story-done-review, children-closed-check, epic-ready-review | Goal objective judge and coverage builtin |
| workflows delivery, substrate, epic; queues release-satelle and release; release skill | jidoka-delivery, kaikaku, goal, release-train with the land command |
| requests decision, approval, action | andon requests.toml |

**Replaced by kernel mechanism** (the skill is dropped): judge-differs-from-performer (validate rule), tree-unchanged
and definition-unchanged (clean checkout, frozen acceptance), replan-base and pr-ready (settle rebase), substrate-
validate (policy-validate), substrate-paths (scope), landed-check (land verification), verdict-notes and verdict-
reference (verdict JSON with finding IDs), review-select (rosters), tidy (doctor --fix), resolution-check and
resolution-review (resume rechecks), story-cancel-review and story-blocked-review (cancel and hold are recorded acts).

**Left behind:** tasks, executions, queues, standing and runbook; routing rules; repos/<target>/ part overlays (one
policy with per-member settings); drift, drift-node, release-node, probe, secret-probe, orchestrator-review,
problem-solve, idea and block-breaker workflows; session.md, auto-mode.md, session-exceptions.toml, volatile.toml,
doctor.toml, init.toml, harness.toml, remotes/; node and sprite skills; the verify-* mutation suite (a candidate for
a later pack); escaped-defect-check (the correction's regression replay covers it); gate-status-publish and
pr-gates (a land command may publish); judge-quota bookkeeping; seats; edit-gate shell scanning; satelled and sync.

### F.3 From the id4me factories

id4me.factory's intake, standing and substrate workflows and each member's overlay (delivery, docs, promote,
promote-qa, promote-prd, release, substrate) become one id4me-factory policy: intake and delivery as above;
promote-qa and promote-prd keep their waits on CD runs as typed waits, and the production step is a person request
with a receipt, never an agent action. Skills: jira-ensure, jira-check and jira-close become check commands
(credentials machine-local); pr-open-check, pr-land, pr-approved and pr-land-ready become the land command and an
approval gate; deploy-*, promote-*-route and release-* checks stay checks; story-blocked-review, story-cancel-review,
verdict-* and stale-story checks are replaced by kernel mechanism. Principles id4me-* are kept;
reviewer-model-independence becomes the validate rule; approvals-by-risk informs the screener's risk rating.
id4me.planning's default workflow and id4me.search.service's step/done workflows are not migrated.

## Appendix G. The first conversation

In an existing Go repository after satelle init and satelle install --harness claude. The session-start context
said: no workflows, Satelle records sessions and refuses nothing, see satelle help.

    User:  I want changes here planned, tested and independently reviewed before they reach main.
    Agent: (runs satelle help start, satelle pack list, satelle doctor --agents)
           Satelle has packs for this. jidoka-delivery plans, implements in a worktree, rebases, runs your tests
           and has a judge of another model family review; kaikaku lets the process itself change through
           reviewed items; andon screens questions before they reach you. Installed: claude (Anthropic) and
           grok (xAI), so grok can judge claude's work. What runs the tests, and should main be updated directly
           or through a pull request?
    User:  go test ./... and fast-forward is fine.
    Agent: (runs satelle pack add jidoka-delivery kaikaku andon --set test="go test ./..." --set judges=grok
           --dry-run) This adds 14 files. Implement may write anything except .satelle/ and harness files and
           may run test and vet; review needs grok's verdict and your approval; three failed rounds hold a story.
           Everything starts in observe: Satelle records what it would refuse. Advisory: no release-train, so
           approved stories need a landing step; add it now or later?
    User:  Later. Go ahead.
    Agent: (writes the files on branch satelle/setup, commits, runs satelle validate --rev HEAD: no errors,
           one advisory acknowledged) Ready. Please run satelle policy apply satelle/setup in a terminal, then
           satelle serve. I will raise the first story when you tell me what it is.

After the person's apply, satelle policy apply is refused: further process changes are kaikaku items.

## Appendix H. Adopted from, distinct from

The direct competitor is Warp Factories (cloud control plane, prose blueprints judged by an LLM foreman, per-run
sandboxes). OpenRig is a local, open-source orchestrator of persistent CLI agent teams in tmux.

**Adopted.** From OpenRig: evidence separate from judgement (12.1); typed waits with a sweep (8.1, 12.2); context
by situation (8.2); a pre-launch posture view (validate --plan); reset-aware provider retry (rosters, 12.2); a
terminal monitor (16). From Warp: MCP intake (17); self-improvement that links each process fix to the failures it
addresses, and pinned-revision replays as regression checks (12.4); process files in Git with pinned runs (13).

**Distinct.** Gates are deterministic or independently judged and recorded against the revision; Warp's transitions
are prose judged by its coordinator and OpenRig trusts an agent's self-reported exit. Holds are scoped to the item,
with a candidate train and culprit isolation; neither has a merge-candidate stage. One hub ledger binds every claim,
gate, approval and landing. Process change is governed and judged by the policy in force, with migration; Warp
applies on merge, OpenRig edits live rigs. Independent judges are a validate rule, not advice. Per-story worktrees
are enforced. Local-first, MIT, no per-hour fee. The enforcement boundary is stated per harness, adopted in observe
and promoted per gate and harness.

## Appendix I. Kept and dropped

**Kept from v2:** the transactional store and its lock (factory/store.go); leases, epochs and fencing; authority
separate from workflow; item-scoped hold, fault and resume; independent approval; goals that cannot close on child
status; the four request modes with scoped answers and receipts (factory/decision.go); kernel.Diagnose with
location, consequence and repair; the candidate isolation verdicts (factory/delivery.go); the /v1 HTTP transport
with per-principal credentials (pool/); worker.Once's claim, renew and fence loop.

**Kept from 1.x:** stories with frozen acceptance; repo-owned TOML workflows; gate kinds (deterministic check, cold
judge of another family, operator's word); skills, constitution, principles; parallel stories in worktrees;
per-repo harness wiring; doctor; ID prefixes; most substrate content, as packs (appendix F).

| Dropped | From | Reason |
|---|---|---|
| Compiled process: substrate/delivery's embedded workflow and action-order check; story.go's plan, code, unit, propose actions | v2 | Process is substrate. The mechanisms they used stay. |
| Host types transitions as JSON (do), binds session IDs by hand, runs tests and commits | v2 | The operator became the throughput limit. |
| Exact tool names per station (kernel.GuardTool), no shell, a session per station | v2 | Unworkable for coding; excluded Code Mode. Globs, named commands, heartbeat leases renewed by the driver. |
| Station adapter executables (work -adapter) | v2 | Agents perform stations; gates run checks. |
| A new workflow key for every incompatible change | v2 | Versioned workflows with declared migration. |
| "Never sync ledgers" | v2.1 | Many machines need the ledger. One hub writes; machines hold verified replicas. |
| Tasks, executions, queues, seats, liveness guessing | 1.x | Stranded runs blocked batches. Candidates are items; leases bind worktree and session. |
| Category routing rules, part overlays, drift workflows | 1.x | Order-dependent and drifting. Intake names a workflow; one policy. |
| satelled, per-item chains, sync timers, chain adoption | 1.x | A daemon per user and per-item forks. |
| Shell-write inference in the edit gate | 1.x | Noisy and endless. Diff verification and a tripwire. |
| Hooks that fail closed; the escape file | 1.x, rev 1 | A crash stopped work. Hooks fail open; gates are the backstop. |
| Parking rounds, block-breaker task, orchestrator review | 1.x | Rounds raise a fault; delegated recovery; the driver replaces the orchestrator. |
| User-level hooks, auto-mode guidance, epic, update and upgrade | 1.x | Hooks per repo; goal replaces epic; doctor and install replace update. |
| Projects, intake projects, item migration between projects; rev 1's outbound link with an intent queue | 1.x, rev 1 | A workspace holds factories; satelle.dev is a factory's hub or not involved. |
