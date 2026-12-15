# Satelle 2 specification

Status: proposal for owner review. Where it disagrees with other files in docs/, this is the direction and they
describe the current code. docs/GOALS.md changes only on owner approval of section 15.

## 1. Purpose and non-goals

Satelle is a Jidoka software factory for coding agents in Git repositories. **Normal work runs without a
person:** Satelle claims work, prepares a worktree, starts an agent session with its station's context and moves
the work on when gates pass. **Abnormal work stops at its source:** a gate failure, scope breach or fault holds
only the affected item, with evidence; a repeated fault raises a process correction. **Process change is
governed work (Kaikaku):** workflows, gates, skills and principles change through a story, take effect when it
is done, and in-flight items migrate.

One model serves a single repository and a factory controlling several; a single repository is a factory whose
only member is itself. Operators supply judgement, reserved authority and person-only actions. They do not claim
work, bind sessions, run tests, commit or type transitions.

Satelle is adopted in **observe** mode, tightened gate by gate to **enforce**, and escapable when broken
(section 6). Non-goals: matching 1.x commands, formats or behaviour; OS isolation (Level 0/1 in docs/BRIEF.md;
section 5.6 says what Satelle enforces without it); a second scheduler or approval service; ledger replication;
the satelle.dev web UI, accounts and MCP intake until the wire API is stable (section 13).

## 2. Concepts and vocabulary

| Term | Meaning |
|---|---|
| Factory | One authority plus its tracked process, governing one or more member repositories. |
| Control repo | The repository whose .satelle/ holds the factory's process. In a single repo, the repo itself. |
| Member | A repository the factory governs. Its checkout and worktree root are declared by the factory. |
| Authority | Ledger, lock and principals of one factory. Machine-local, or served over HTTP. |
| Principal | A person or agent identity with roles. Supplied by the host, never by a workflow. |
| Item | A ledger unit: story (sto_), goal (gol_), request (req_), candidate (cnd_: approved stories merged for testing). |
| Story | A proposed outcome in one member, with frozen acceptance criteria; owns one branch and worktree. A process story changes process files. |
| Goal | An original objective covering several stories. Cannot close on child status alone. |
| Workflow / station | A versioned state graph for one item kind / one step in it. |
| Gate | An obligation checked when a station presents: check, judge, approval or word. |
| Mode | observe (record and report, refuse nothing) or enforce. Set per workflow, station, gate and hook. |
| Evidence | A gate or hook result bound to the exact Git revision and policy revision. |
| Lease | An exclusive, fenced claim on an item's current station, with an epoch. |
| Hold / fault | A stop on one item with station, obligation, evidence, role and recovery / the abnormality causing it. |
| Escape | A recorded bypass of a defective Satelle. Never blocks; always raises a correction. |
| Request | A decision, approval or person action addressed to a role, scoped to subject and revision. |
| Skill, constitution, principles | Station instructions; the governing charter; narrower standards. All given as context. |
| Policy revision | The control repo commit whose .satelle/ governs. Changes only by applying a process story. |
| Harness | An agent client: Claude Code (including Code Mode), Grok, pi, Cursor. |

**Kept from v2:** the transactional ledger; leases and epochs with fencing; authority separate from workflow;
hold/fault/resume scoped to the item; independent approval; goals that cannot close on child status;
decision/approval/person-action; diagnostics with location, consequence and repair.

**Kept from 1.x:** stories with frozen acceptance; repo-owned TOML workflows; gate kinds (deterministic check,
cold judge of another model family, operator's recorded word); skills, constitution, principles; parallel
stories in worktrees; per-repo harness wiring; doctor; intake; ID prefixes.

**Dropped, and why:**

| Dropped | From | Reason |
|---|---|---|
| Host types transitions as JSON (do), binds session IDs by hand, runs tests and commits | v2 | Operator became the throughput limit. Not kept as a fallback. |
| Two substrates: field-check workflows and the file-map delivery pack with forge directories | v2 | They never met; result=pass was a typed string. One substrate on Git. |
| Exact-path Tools, no shell, a session per station, fixed 20-minute leases | v2 | Unworkable for coding; excluded Code Mode. Globs, named commands, heartbeat leases. |
| Station adapter executables (work -adapter) | v2 | Agents perform stations; gates run checks. |
| A new workflow key for every incompatible change | v2 | Versioned workflows with declared migration. |
| Tasks, executions, queues; seats and liveness guessing | 1.x | Stranded runs blocked batches; seats were ambiguous. Candidates are items; leases bind worktree and session. |
| Category routing rules, part overlays | 1.x | Order-dependent and drifting. Intake names a workflow; per-repo defaults. |
| Per-item hash chains, sync to satelle.dev | 1.x | Divergent chains, coordinated rollouts. One authority, served when pooled. |
| Shell-write inference in the edit gate | 1.x | Noisy, best-effort. Diff verification at the gate and a post-tool tripwire. |
| Parking rounds, block-breaker task | 1.x | Rounds raise a fault; delegated recovery; repeat-fault correction. |
| User-level hooks and auto-mode guidance; epic; update/upgrade | 1.x | Hooks per repo only; goal replaces epic; doctor and install replace update. |

## 3. Repository layout

### 3.1 Control repo (a single repo is the same, with itself as member self)
    .satelle/satelle.toml        tracked  name, members, commands, jidoka limits
    .satelle/agents.toml         tracked  harness launch commands, model families
    .satelle/gates.toml          tracked  gate definitions and modes
    .satelle/requests.toml       tracked  decision/approval/person policies
    .satelle/constitution.md, principles/*.md, workflows/*.toml   tracked
    .satelle/skills/<name>.md    tracked  (or skills/<name>/SKILL.md with scripts)
    .satelle/.gitignore          tracked  ignores the local entries below
    .satelle/members.local.toml  local    member checkout and worktree paths on this host
    .satelle/authority.toml      local    principals (or a host path outside the repo)
    .satelle/runtime/            local    ledger, lock, leases, evidence blobs, context, logs
    .claude/settings.json, .grok/hooks/satelle.json, .pi/extensions/satelle.ts, .cursor/hooks.json   tracked

### 3.2 Member repo
    .satelle/authority.toml      tracked  identifies the factory: factory = "<control repo origin>"
    .satelle/authority.local.toml local   written by satelle install: factory checkout or server URL
    .satelle/.gitignore          tracked
    harness wiring as in 3.1     tracked

Members carry no workflows, skills or ledger. The factory declares where each member lives; no sibling names are
assumed. Hooks find the authority from SATELLE_AUTHORITY (set by dispatch), else the member's
authority.local.toml, found from any worktree via git rev-parse --git-common-dir; else the session is unleased.

### 3.3 Formats
    # satelle.toml
    name = "satelle-2-factory"
    mode = "observe"                       # factory default; overridden per workflow, station, gate

    [members.self]
    origin = "git@github.com:orbelle/satelle-2-factory.git"
    [members.satelle-2]
    origin = "git@github.com:orbelle/satelle-2.git"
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

## 4. Workflows, stations and gates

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

A judge's family must differ from the performer's. plan writes nothing (no scope.write) and must attach its
named output before presenting. A rejection at review returns the item to implement with findings.

A station with an agent is dispatched; one without is evaluated by Satelle. return defaults to the station
itself. A hold is a state of an item, not a station. satelle validate refuses, with file, location, consequence
and repair: undeclared routes, unreachable required stations, an agent role no agent principal holds, a judge
panel sharing the performer's family, an approval role only performers hold, a gate naming an undeclared
command, and a tree-writing station not followed by a scope gate.

## 5. The agent boundary

### 5.1 Dispatch

satelle dispatch (once, or --loop) is the only scheduler. Each pass:

1. Finds eligible items: not held, not leased, the station has an agent, within max_parallel.
2. Claims a lease for the agent principal (epoch+1, expiry now+90s) and writes the station context to
   runtime/context/<item>-<epoch>.md.
3. For a worktree station, ensures the story worktree under the member's declared worktree root, recording the
   base once: `git -C <checkout> worktree add <worktrees>/sto_1a2b3c4d -b story/sto_1a2b3c4d origin/main`.
4. Launches the agent's launch command in the worktree (or the control checkout for stations without one) with
   SATELLE_ITEM, SATELLE_EPOCH and SATELLE_AUTHORITY; output to runtime/logs/<item>-<epoch>.log.
5. Supervises: hook events and a live child renew the lease. An exit without done or fault re-dispatches once
   with the log tail in context; a second records a fault with cause abandoned.

An orchestrator session (e.g. a person's Claude Code session in the factory) runs satelle dispatch --loop in the
background, raises stories and relays requests; it never answers them. satelle open <story> starts an
interactive harness under a lease for a person to steer.

### 5.2 Binding

Satelle binds the session it started; no person handles session IDs. The lease names the story's exclusive
worktree; the first hook event from it during the lease records the session ID, and other sessions there are
refused writes. Environment variables are only a cross-check, so hooks without inherited environment still bind.

### 5.3 Context

The context file, also the initial prompt, holds: the constitution; principles named by the station or skill;
the skill; the story (title, intent, acceptance); this station's scope and commands; findings from the last
failed presentation; open requests; and the agent commands of 5.4. Harnesses with SessionStart injection also
get a pointer; a compacted session rereads it with satelle context.

### 5.4 Scopes and commands

scope.write and scope.deny are doublestar globs relative to the member root; deny wins. Reads are the whole
worktree. Process files are writable only at a substrate workflow station. Agents have shell. Satelle adds named
actions that act on the lease found from the working directory:

| Command | Effect |
|---|---|
| satelle context | Print the station context again. |
| satelle run NAME | Run a named command from the station's list; advisory evidence, not gate evidence. |
| satelle commit -m MSG | Check staged paths against scope, then commit on the story branch. |
| satelle push | Push the story branch, and only that branch, to origin. |
| satelle attach NAME FILE | Store a named attachment (station outputs). |
| satelle done | Present: require a clean worktree, record HEAD as the revision, run gates. |
| satelle fault --cause C --evidence E | Report an abnormality; holds the item (enforce) or records it (observe). |
| satelle ask decision\|approval\|action ... | Open a request; the item waits and the session may end. |
| satelle escape --reason R | Record that Satelle is in the way and continue (section 6.3). |

### 5.5 Hooks per harness

satelle install --harness claude,grok,pi,cursor writes the repo's own files of section 3 and nothing else: it
merges into existing settings, keeps unrelated keys, refuses targets under the user's home configuration, and
refuses to replace a Satelle registration it did not write. Each hook runs satelle hook <harness> <event>, reads
the harness's JSON on stdin and answers in its format. Event names follow 1.x; doctor --live confirms them.

| Harness | Events | Pre-action veto sees | After-action check |
|---|---|---|---|
| Claude Code | SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop | file tools with paths; Bash text | PostToolUse tripwire |
| Claude Code Mode | same | the REPL tool's JavaScript source only | PostToolUse tripwire |
| Grok | .grok/hooks/satelle.json lifecycle and pre-tool, aliases normalised | file tools; shell text | Stop tripwire |
| pi | .pi/extensions/satelle.ts session_start, tool_call, agent_settled | edit, write, bash | agent_settled tripwire |
| Cursor | .cursor/hooks.json sessionStart, beforeSubmitPrompt, preToolUse, stop | Write, Delete, Shell | stop tripwire |

### 5.6 What hooks can and cannot enforce

A hook can: refuse file-tool writes with no lease, outside scope, into .satelle/ or the runtime or another
checkout, and from an unbound session. It cannot: control what shell or Code Mode REPL commands write. Hooks do
not parse shell or JavaScript for meaning; they flag a few recognisable violations (git push to a ref other than
the story branch, git -C into another checkout, runtime paths) as an early warning only.

Enforcement that does not depend on interception:

- **Tripwire.** After each tool call (or at stop, where no post-tool event exists) Satelle runs git status in
  the worktree and the control checkout. Out-of-scope changes, or any change to the control checkout's .satelle/
  or runtime, are recorded against the lease.
- **Diff verification.** The scope gate checks git diff --name-only base..revision against the scope.
- **Clean-checkout gates.** Checks run on the committed revision in a fresh detached worktree; untracked and
  uncommitted files cannot influence them.
- **Main moves only by landing.** An origin/main move without a recorded land is recorded as an escape (section
  6.3). Forge branch protection (Level 0) is the preventive control.

### 5.7 Refusal

In enforce mode a refusal tells the agent what was refused, why, and what it may do instead, and is recorded on
the lease. After jidoka.refusals refusals in one lease, or a tripwire hit in the control checkout, the item is
held with a fault (cause scope or control) and the session told to stop; the worktree is kept as evidence. In
observe mode the same events are recorded as would_refuse and nothing stops.

## 6. Enforcement modes and escape

Dogfooding must never block the work, in the factory or in a member. Every enforcement point has a mode.

### 6.1 Observe and enforce

    mode = "observe"                                   # satelle.toml, a workflow, a station, or [hooks]
    unit = { kind = "check", command = "test", mode = "enforce" }   # in [gates]; the most specific wins

- **observe:** Satelle does everything it would in enforce (stories, worktrees, leases, dispatch, context,
  gates, tripwire, scope checks) and records the results. Where enforce would refuse, hold or return, it records
  a would_refuse event with obligation and evidence, and work continues. Hooks allow; faults do not hold.
- **enforce:** refusals, returns and holds take effect as specified in sections 5 and 8.

status --observe lists runs and would-refuse events per gate and hook check, each classified true positive,
false positive or unknown.

### 6.2 Promotion

A gate moves to enforce by a process story whose evidence is its observe report. Proposed default: at least 10
runs over 3 stories, every would-refuse classified, no unexplained false positive in the last 10. Demotion is
also a process story, but an escape against a gate (6.3) demotes it at once, to be confirmed afterwards.

### 6.3 Escape when Satelle is broken

Satelle never holds Git. A person or an agent can always continue:

1. **satelle escape --reason R [--item ID | --gate G | --all]** switches the named scope to observe for 24
   hours, records an escape event (actor, scope, reason, revision), and continues.
2. **If satelle cannot run at all** (crash, broken policy, unreadable ledger), write one line of reason to
   satelle-escape in the checkout's Git directory (reachable from every worktree, never tracked). Hooks are
   registered so that a broken satelle does not block while it exists; in observe mode they fail open anyway:

       satelle hook claude PreToolUse || test -e "$(git rev-parse --git-common-dir)/satelle-escape" || exit 2

3. **Work done without Satelle** (commits, pushes, a main move) is detected at the next satelle run by comparing
   Git with the ledger and recorded as an escape with cause untracked.

Every escape is recorded by the next run able to, and raises a process story with signature escape:<component>
(deduplicated as in section 8). Escaped items are flagged; their skipped enforce gates rerun on the current
revision once the correction lands, before landing. The correction's apply removes the escape file.

## 7. Story lifecycle, worktrees and parallelism

1. **Intake.** satelle story new story.md creates sto_<8 hex> and runs intake gates at once. A malformed story
   is held (or, in observe, flagged) before any worktree exists. Acceptance is frozen; changing it needs a
   superseding story.
2. **Plan, then implement.** The planner attaches a plan. The developer works in the story worktree on
   story/<id>, commits and calls satelle done.
3. **Gates.** Satelle records revision = HEAD, creates runtime/gates/<sha> as a detached worktree, and runs the
   station's gates. A failure returns to the station with findings; after rounds failures, a fault.
4. **Review, approved.** Judges and approval on the same revision; a new commit invalidates them. Approved
   stories wait for a candidate (section 10). Approval is not landing.

Each story has its own worktree and branch, so many stories in one or several members run at once within
max_parallel. Leases are per item, so a hold never blocks another story. Stale bases are found at the candidate
merge, which returns a conflicting story to implement with the merge output. doctor --fix removes worktrees of
done or cancelled stories; branches stay until landed.

## 8. Jidoka

**Fault sources:** rounds exceeded, check or judge infrastructure error, refusals beyond the limit, a tripwire
hit in the control checkout, an abandoned session, an unattributable merge conflict, or satelle fault. In
enforce mode the item is held before its next side effect: the lease is fenced (epoch+1), so a still-running
session can no longer commit through Satelle, push or present.

**Containment.** Only the item stops; goals and candidates that need it wait at that point; everything else
continues. A station-wide stop applies only where a workflow declares andon = "station" (question 5).

**Recovery.** The hold names a recovery role. If an agent principal holds it, dispatch starts a recovery session
at the held station with the fault evidence and skill recover. A person may run satelle resume ID --evidence E.
Resume rechecks the failed obligation on the current revision; it never supplies one.

**Repeat-fault correction.** Signature = sha256(workflow, station, source), where source is the gate, refusal
kind, escape component or the agent's declared cause. Observe-mode would-refuse events count. When a signature
reaches jidoka.repeat within jidoka.window, Satelle opens one process story (idempotent per open signature),
linking every faulted item and its evidence. Its acceptance requires a change at the responsible station (gate,
skill or intake) and a regression check that replays the original input and stops it at the source.

## 9. Kaikaku

Process files (control repo .satelle/** and harness wiring in every member) change only through stories on the
substrate workflow: intake, change (worktree in the control repo or member, scope limited to process files,
gates scope, policy-validate, migration-preview), review (constitution judge, approval, owner word when a gate
is removed, weakened or demoted), apply, done.

**The candidate cannot judge itself.** A process story is gated by the policy in force, not the one it proposes.
policy-validate runs satelle validate --rev <revision>; migration-preview runs 9.1 on a copy of the ledger and
attaches the report. A builtin compares gate sets and modes per station to detect weakening.

**Apply.** Lands the revision on the control repo's main (fast-forward), then in one transaction migrates
in-flight items and records policy = <main sha>. If migration fails, nothing changes and the story is held at
apply with the report. Editing or pulling .satelle/ never changes live policy; doctor reports main ahead of the
applied policy as drift, and the next process story applies it.

### 9.1 Migration of in-flight items

A changed workflow increments version and may map stations; unchanged names map to themselves:

    [migrate.from.1]
    stations = { test = "implement" }

For each item on it: map the current station (no mapping: apply refused, naming item, station and a suggested
map); fence its lease so dispatch restarts it with new context; carry evidence of passed stations whose gate
digests are unchanged; run new or changed gates on the current revision (checks at once, judges and approvals by
returning the item to that gate's station); keep holds, recovered under the new policy. No new workflow key is
needed for incompatible change.

## 10. Shared delivery and goals on Git

    # workflows/release.toml (abridged)
    kind = "candidate"
    start = "build"
    [stations]
    build = { select = { station = "approved", min = 1, max = 5 }, next = "integrate" }
    integrate = { gates = ["integration"], next = "validate" }
    validate = { gates = ["objective"], next = "land" }
    land = { command = "land", next = "done" }   # default: git push origin <sha>:refs/heads/main, fast-forward only
    done = { terminal = true }

- **build** creates candidate/<id> from origin/main and merges each approved revision with --no-ff. A conflict
  returns that story to implement and rebuilds without it.
- **integrate** runs the integration check on the candidate commit. On failure the v2 isolation rule applies on
  Git: one failing singleton with a passing complement is a culprit, returned to implement with approval
  revoked; all singletons passing is an interaction; several failing is a multiple failure; a runner error is an
  infrastructure hold. Only the culprit case blames a story. The held candidate is replaced by a new one, tested
  again.
- **validate** runs the objective gate for each overlapping goal by an evaluator who performed or approved none
  of its stories, returning the behaviours demonstrated.
- **land** must land exactly the tested sha; member stories move to done.

A goal holds objective text, required behaviours and coverage by story IDs (future IDs allowed). It closes only
when each behaviour has a currently approved, landed, uncancelled covering story and independent demonstration
on a landed candidate. There is no waive command.

## 11. Decisions

    # requests.toml; mode is delegated | decision | approval | person
    [policies]
    scope-extension = { mode = "approval", role = "operator", version = 1 }

delegated applies the declared remedy once. decision offers two or more distinct options with evidence and
consequences; a person with the role picks one. approval is go/no-go by a principal with the role other than the
asker. person is an action only a person can perform; the answer carries a receipt bound to scope, actor and
answer, as in v2. A request puts only its item in a waiting state, which is not a fault. Answers are scoped to
policy, subject and revision (G07); satelle ask returns an existing valid answer instead of opening a duplicate
(G05). Persons answer with satelle answer req_x <answer>. Locally that requires an interactive terminal, an OS
user mapped to a person principal and no SATELLE_ITEM in the environment: attribution, not strong
authentication. A person token on the server is the stronger boundary.

## 12. CLI surface

    Host and operator
      satelle init [--factory]             create .satelle/, runtime, authority; record policy = main
      satelle member add NAME --checkout P --worktrees W   declare a member on this host
      satelle install --harness LIST       write per-repo hook wiring (control repo and members)
      satelle doctor [--live] [--fix]      install, wiring, policy drift, worktrees, escapes
      satelle validate [--rev REV]         policy diagnostics, no writes
      satelle policy apply SHA             bootstrap only, until the substrate apply station exists
      satelle story new FILE | goal new FILE
      satelle dispatch [--loop] [--member M] [--max N]
      satelle open STORY                   interactive session under a lease
      satelle status [ID] [--observe] | log ID | answer REQ ANSWER [--receipt]
      satelle resume ID --evidence E | cancel ID --reason R
      satelle serve
    Agent, inside a lease
      satelle context | run NAME | commit -m M | push | attach NAME FILE
      satelle done | fault --cause C --evidence E | ask KIND ... | escape --reason R
    Harness
      satelle hook HARNESS EVENT

--server URL and --token-file PATH select a remote authority. --json on read commands. Exit 0 success, 2 refusal
or hold, 1 other failure. The raw do command is removed; the JSON protocol stays internal to server and tests.

## 13. Server boundary

The server is factory.Do over HTTP, as pool does now: POST /v1/command, GET /v1/snapshot, Basic auth per
principal, TLS off loopback. It adds no logic. Dispatch hosts are clients that hold checkouts and worktrees,
claim leases through it, and upload evidence blobs with gate results (size-limited). The CLI and server stay in
this repository and module. satelle.dev attaches later, once the API is versioned, at intake (MCP create story
maps to story new), requests (person accounts answer with person tokens) and read models (status).

## 14. Gap table

| Section | Exists in current Go code | Must be built |
|---|---|---|
| 2 Ledger, leases | factory/store.go (atomic snapshot, lock); factory/commands.go (lease, fence) | Item kinds and prefixed IDs; heartbeat; schema 3 with policy revision |
| 3 Layout, formats | cmd/satelle/project.go (find .satelle, init); factory.json loading | package policy: TOML at a Git revision; members, members.local, authority, member pointer |
| 4 Workflows, gates | kernel: Flow, Station, Validate, Diagnose, GuardRoute, Require | Station agent/skill/scope/commands/gates/rounds/return/wait/mode; gate declarations; validate rules |
| 5.1-5.4 Dispatch, binding, context, scopes | worker/ (adapter loop); bind-agent in cmd/satelle/agents.go; kernel.GuardTool (exact names) | package dispatch (launch, supervise, re-dispatch); worktree binding; package context; glob scopes; agent subcommands |
| 5.5-5.6 Hooks | cmd/satelle/agent_events.go, hook.go (Claude and Grok file tools, pre-action launcher) | package harness: Claude incl. Code Mode, Grok, pi, Cursor; install; tripwire |
| 6 Modes, escape | none | Mode resolution; would_refuse events; observe report; escape command, file and Git reconciliation |
| 7 Stories on Git | factory/story.go (file maps, forge proposals) | package gitx (worktree, branch, diff, merge, detached checkout); story handler on revisions |
| 7-8 Gates, evidence | factory/runner.go ExecRunner; evidence binding in factory/delivery.go | package gate: check, judge, approval, word; evidence blobs |
| 8 Jidoka | hold/fault/resume in factory/story.go, factory/workflows.go | Signatures, repeat counting, correction stories, refusal limits, delegated recovery |
| 9 Kaikaku | factory/workflows.go configureWorkflows (refuses incompatible change) | Substrate workflow, policy revision, apply transaction, versioned migration |
| 10 Delivery, goals | factory/delivery.go (file-map candidates, isolation, coverage), dispatch.go | Candidates on Git branches, land; reuse isolation and coverage logic |
| 11 Decisions | factory/decision.go (four modes, scopes, receipts) | requests.toml; ask and answer; waiting state |
| 12 CLI | cmd/satelle/main.go | New command set; remove do, work, bind-agent, install-hook, example |
| 13 Server | pool/, cmd/satelle-server-2 | New ops in the protocol; evidence upload |
| doctor | factory/adopt.go (adoption preview) only | Doctor checks; --fix for machine-local repairs |

## 15. Proposed release contract additions

For owner approval before docs/GOALS.md changes. Same rules as GOALS.md. The agent is an external boundary:
tests use a fixture harness that speaks a real harness's hook protocol. G09 to G12 move to Git (question 9).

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

**G17 Independent judgement and recorded word.** validate refuses a judge panel of the performer's family. A
judge that cannot run holds as infrastructure, not rejection. A performer's approval is refused. A word gate
refuses an answer older than the item's entry to the station and an answer from an agent.

**G18 Parallel stories in two members.** Three stories across two members run at once, each in its own worktree.
One check fails: the other two reach approved. A fourth story faults: only it stops. Members hold no workflow
files; their hooks reach the factory through the member pointer.

**G19 Process change is a story.** A process story adds a gate to implement and remaps a station while items are
in flight. Its own gates are the old policy's. Before apply nothing changes. At apply, mapped items continue,
items past implement run the new gate on their revision, and an unmappable item makes apply refuse without
partial change. Removing a gate needs the operator's word. Editing .satelle/ outside a story changes nothing and
doctor reports drift.

**G20 A repeated fault corrects the process.** Two stories fault with one signature: exactly one process story
opens, linking both. With it landed and its regression check in place, replaying the original input stops at the
source station. A different signature opens a separate correction.

**G21 Harness wiring is per repository.** install writes only the repo's files, keeps unrelated settings and
refuses a home-directory target. doctor reports a missing registration, a user-level Satelle hook and a version
mismatch. For Claude, Claude Code Mode, Grok, pi and Cursor, fixture events show no writes without a lease, and
Code Mode REPL allowed under a lease with its changes checked by the tripwire.

**G22 Shared delivery on Git.** Three approved stories form a candidate branch. One fails only in integration:
it is isolated and returned, a candidate of the other two is tested, and main fast-forwards to exactly the
tested commit once. An interaction or infrastructure failure blames no story. A goal stays open until
independent demonstration on a landed candidate.

**G23 Observe never blocks; escape is recorded.** Run G15's violations and G16's failing check with those gates
in observe: every story reaches approved, and status --observe reports each would-refuse with evidence. Promote
one gate by a process story: the same violation is now refused. Make satelle unable to run and create the escape
file: the fixture session still edits and commits; the next satelle run records the escape, opens one correction
story, flags the item and reruns its skipped gates once the correction lands.

## 16. Bootstrap: dogfood from stage 1, observe before enforce

This replaces "ungated until the exit test". From stage 1, Satelle 2 development runs as stories through
satelle-2-factory, with the product registered as member satelle-2 and its checkout and worktree root declared
in members.local.toml. All modes start at observe, so a defect in the new Satelle cannot stop development (6.3
covers one that cannot run). Until dispatch exists (stage 4) the orchestrator session starts workers itself in
the worktrees Satelle created, and the workers call satelle done. Stage 1, built before Satelle can record
anything, is recorded once landed as a story with an escape of cause bootstrap. Until apply exists (stage 7), a
landed process story is applied with satelle policy apply <sha>, recorded against that story.

The exit test is the condition for turning enforcement on: one real Satelle 2 story goes from intake to approved
in satelle-2-factory with no person typing a transition. After it passes, gates are promoted to enforce one at a
time by process stories (6.2). The test is repeated on satelle-content-test (single repo) and
satelle-content-factory (two members, retiring its cmd/guard) before enforcement is used there.

## 17. Staged build order

[go] = self-contained Go verifiable by go test -race ./... with fixtures, suitable for an unattended remote
session working from this spec. [local] = needs real harness sessions on the owner's host.

1. [go] **Dogfood core.** policy (TOML at a Git revision, validate), members and members.local, authority.toml,
   ledger schema 3 with stories and policy revision, satelle story new, worktree creation from the declared
   checkout, satelle done recording revision, observe mode with would_refuse events, status --observe, satelle
   escape and the escape file, Git reconciliation of untracked work. v2.1 state stays readable. [local]
   commission satelle-2-factory with it.
2. [go] **Gates.** check gates in a detached worktree, scope builtin, approval, word, evidence blobs. (G16)
3. [go] **Harness protocol, Claude first.** satelle hook claude for Claude Code and Code Mode, tripwire,
   install, agent subcommands, all against recorded event fixtures. (G15, G21 for Claude) [local] install in the
   factory and member; confirm events with real Claude Code and Code Mode sessions.
4. [go] **Dispatch and context** with a fixture harness: launch, binding, heartbeat, re-dispatch, limits. (G14)
   [local] real claude -p launches in story worktrees.
5. [go] judge panel logic with fixture judges; [local] **judge gate** with a real other-family harness. (G17)
6. [local] **Exit test** (section 16). Then promote gates to enforce, one process story each.
7. [go] **Kaikaku and migration** (G19), **repeat-fault correction** (G20), **decisions** on the new item model,
   **shared delivery on Git** (G18, G22), **doctor**, observe/escape scenario (G23).
8. [go] protocol fixtures for Grok, pi and Cursor; [local] confirm each with a real client. (G21)
9. [local] Exit test on satelle-content-test, then satelle-content-factory.

## 18. Open questions for the owner

1. **Format.** TOML (1.x, comments, one dependency) or JSON (stdlib)? This spec assumes TOML.
2. **Approval in the exit test.** Is approval by an agent principal of another family enough to reach approved,
   or must the operator's word also be recorded (a person action, not a typed transition)?
3. **Promotion criterion.** Is the proposed default in 6.2 (10 runs, 3 stories, no unexplained false positive)
   right, and does promotion of every gate need the operator's word?
4. **Escape window.** Is 24 hours of observe after satelle escape right, and may an agent escape a gate in
   enforce mode without a person, given the escape is recorded and raises a correction?
5. **Andon scope.** On a repeated fault, hold only affected items (default) or also stop dispatch into the
   station until the correction lands? Threshold 2 in 14 days?
6. **Headless permissions.** May dispatch run Claude Code with acceptEdits in story worktrees without OS
   isolation (given 5.6), or is a separate OS user or container required first?
7. **Local person authentication.** Is OS user plus interactive terminal enough for answer and word gates?
8. **Landing.** Fast-forward main directly, or open and merge a GitHub pull request (branch protection)?
9. **Existing goals.** Re-implement G09 to G12 on Git with the same outcomes, and redefine G13 as adoption of a
   v2.1 workflows installation into schema 3?
10. **Server packaging.** Keep the separate satelle-server-2 binary (docs/HOSTING.md) or fold it into serve?
11. **Default judge.** Which non-Anthropic harness and model is the default cold judge on this host?
