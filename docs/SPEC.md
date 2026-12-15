# Satelle 2 specification

Status: proposal for owner review. Where it disagrees with other files in docs/, this is the direction and they
describe the current code. docs/GOALS.md changes only on owner approval of section 18. File formats, the gap table
and the full text of the proposed goals are in [SPEC-APPENDIX.md](SPEC-APPENDIX.md).

## 1. Purpose and non-goals

Satelle is a Jidoka software factory for coding agents in Git repositories. **Normal work runs without a person:**
Satelle claims work, prepares a worktree, starts an agent session with its station's context and moves the work on
when gates pass. **Abnormal work stops at its source:** a gate failure, scope breach or fault holds only the
affected item, with evidence; a repeated fault raises a process correction. **Process change is governed work
(Kaikaku):** workflows, gates, skills and principles change through a story, take effect when it is done, and
in-flight items migrate.

One model serves a single repository and a factory controlling several; a single repository is a factory whose
only member is itself. Operators supply judgement, reserved authority and person-only actions. They do not claim
work, bind sessions, run tests, commit or type transitions.

Satelle is adopted in **observe** mode, tightened gate by gate to **enforce**, and escapable when broken (section
7). Non-goals: matching 1.x commands, formats or behaviour; OS isolation (Level 0/1 in docs/BRIEF.md; section 6.6
says what Satelle enforces without it); a second scheduler or approval service; ledger replication; the
satelle.dev web UI, accounts and MCP intake until the wire API is stable (section 15).

## 2. Why we are here

In 5.5 days (2026-12-10 to 12-15) Satelle 1.x closed 230 stories and cancelled 171. About 86% of the done stories
repaired, tuned or realigned the factory itself; about 12% changed what a user sees. Two thirds were rejected at
least once; the worst fixes to the machinery took 15 to 16 rejections, three holds and 27 to 36 hours. On 12-13
the operator cancelled 155 backlog stories in an hour, paused every factory and set the milestone "a trustworthy
factory that improves itself". The causes recurred daily:

| 1.x failure | Satelle 2 response |
|---|---|
| Judge quota exhausted (977 gate notes, 116 stories); fallback churn | Infrastructure is a wait, never a rejection round; reset-aware retry (9) |
| A security judge found a new shell bypass each round (sto_25ac5d0f: 16 rejections) | No shell-string scanning; diff verification and tripwire (6.6) |
| Suite-lock waits and "database busy" counted as rejections | Per-host gate queue outside the timeout and round count (9) |
| Stalls of 24 to 42h before a first seat; 21 written handovers | Heartbeat leases; dispatch re-dispatches; abandonment is a fault (6.1) |
| Stale bases, merge-main resets, candidates failing only together | Bases settled at the candidate; culprit isolation; one writer to main (12) |
| A branch could edit the gate judging it (sto_572e7f33, 36h) | Policy from the applied main revision; process stories judged by the policy in force (11) |
| 34 drift stories for 33 releases; substrate copied per product | One policy in the control repo; members carry none (4) |
| Every event carried one identity | Events record actor, actor kind (person, agent, satelle) and session |
| 155 cancels each through gates; 24 requests opened, none answered | Bulk cancel is one recorded act; requests screened and capped (13) |
| 17 requests reached the operator; 13 (76%) were settled by a ruling, a duplicate, a one-option question or quota; the request screen only rated risk and accepted all 17 | The screener checks whether a request is really unsettled, and settles or returns the rest (13) |
| Satelle 2 itself bootstrapped with hooks parked | Observe before enforce, with a recorded escape (7) |

## 3. Concepts and vocabulary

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
| Request | A decision, approval or person action for the operator: the Andon cord. Screened before it reaches a person. |
| Screener | A cold reviewer agent that checks every request before the operator sees it (section 13). |
| Workspace | The online and MCP connection to one or more repositories; a factory in it is its central repo (section 15). |
| Skill, constitution, principles | Station instructions; the governing charter; narrower standards. All given as context. |
| Policy revision | The control repo commit whose .satelle/ governs. Changes only by applying a process story. |
| Harness | An agent client: Claude Code (including Code Mode), Grok, pi, Cursor. |

**Kept from v2:** the transactional ledger; leases and epochs with fencing; authority separate from workflow;
hold/fault/resume scoped to the item; independent approval; goals that cannot close on child status;
decision/approval/person-action; diagnostics with location, consequence and repair.

**Kept from 1.x:** stories with frozen acceptance; repo-owned TOML workflows; gate kinds (deterministic check,
cold judge of another model family, operator's recorded word); skills, constitution, principles; parallel stories
in worktrees; per-repo harness wiring; doctor; intake; ID prefixes.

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
| Workspaces with projects, intake projects, item migration, chain sync | 1.x | Each layer needed its own rules and server work. A workspace connects repos; a factory is its centre (section 15). |

## 4. Repository layout

### 4.1 Control repo (a single repo is the same, with itself as member self)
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

### 4.2 Member repo
    .satelle/authority.toml      tracked  identifies the factory: factory = "<control repo origin>"
    .satelle/authority.local.toml local   written by satelle install: factory checkout or server URL
    .satelle/.gitignore          tracked
    harness wiring as in 4.1     tracked

Members carry no workflows, skills or ledger. The factory declares where each member lives; no sibling names are
assumed. Hooks find the authority from SATELLE_AUTHORITY (set by dispatch), else the member's
authority.local.toml, found from any worktree via git rev-parse --git-common-dir; else the session is unleased.

### 4.3 Formats

All tracked declarations are TOML; stories are Markdown with TOML front matter. Appendix A gives satelle.toml,
members.local.toml, agents.toml, authority.toml, a story file, workflows/delivery.toml, gates.toml, requests.toml
and workflows/release.toml in full.

## 5. Workflows, stations and gates

A workflow (workflows/<name>.toml) has a name, an item kind, a version, a start station and stations. A station
declares: role and agent (who performs it; without an agent Satelle evaluates it), skill, worktree (tree writing),
scope.write and scope.deny globs, commands it may run, outputs (named attachments required to present), gates,
rounds (failed presentations before a fault), return (where a rejection goes, default itself), wait (an external
event, such as a candidate), next, terminal and mode. A hold is a state of an item, not a station. The reference
story workflow is intake → plan → implement → review → approved → done; review returns to implement with findings.

Gates (gates.toml) have a kind (check, judge, approval, word), a command or builtin (story-shape, scope,
policy-validate, migration-preview, weakening) for checks, a skill (rubric), panel and combine rule for judges, a
role for approvals and words, a timeout and a mode.

satelle validate refuses, with file, location, consequence and repair: undeclared routes, unreachable required
stations, an agent role no agent principal holds, a judge panel sharing the performer's family, an approval role
only performers hold, a gate naming an undeclared command, and a tree-writing station not followed by a scope
gate. satelle validate --plan prints, per station, what it grants: scope, commands, harness permission mode and
gates, so an owner sees the posture before applying a policy.

## 6. The agent boundary

### 6.1 Dispatch

satelle dispatch (once, or --loop) is the only scheduler. Each pass:

1. Finds eligible items: not held, not leased, the station has an agent, within max_parallel.
2. Claims a lease for the agent principal (epoch+1, expiry now+90s) and writes the station context to
   runtime/context/<item>-<epoch>.md.
3. For a worktree station, ensures the story worktree under the member's declared worktree root, recording the
   base once: `git -C <checkout> worktree add <worktrees>/sto_1a2b3c4d -b story/sto_1a2b3c4d origin/main`.
4. Launches the agent's launch command in the worktree (or the control checkout for stations without one) with
   SATELLE_ITEM, SATELLE_EPOCH and SATELLE_AUTHORITY; output to runtime/logs/<item>-<epoch>.log.
5. Supervises: hook events and a live child renew the lease. An exit without done or fault re-dispatches once with
   the log tail in context; a second records a fault with cause abandoned.

An orchestrator session (e.g. a person's Claude Code session in the factory) runs satelle dispatch --loop in the
background, raises stories and relays requests; it never answers them. satelle open <story> starts an interactive
harness under a lease for a person to steer.

### 6.2 Binding

Satelle binds the session it started; no person handles session IDs. The lease names the story's exclusive
worktree; the first hook event from it during the lease records the session ID, and other sessions there are
refused writes. Environment variables are only a cross-check, so hooks without inherited environment still bind.

### 6.3 Context

The context file, also the initial prompt, holds: the constitution; principles named by the station or skill; the
skill; the story (title, intent, acceptance); this station's scope and commands; findings from the last failed
presentation; open requests; and the agent commands of 6.4. The context has a situation: fresh, resume (same
station, new session), recovery (after a hold) or post-compaction, each selecting what is repeated. Harnesses with
SessionStart injection also get a pointer; a compacted session rereads it with satelle context.

### 6.4 Scopes and commands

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
| satelle ask --file F | Raise an Andon request (section 13); the item waits and the session may end. |
| satelle escape --reason R | Record that Satelle is in the way and continue (section 7.3). |

### 6.5 Hooks per harness

satelle install --harness claude,grok,pi,cursor writes the repo's own files of section 4 and nothing else: it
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

### 6.6 What hooks can and cannot enforce

A hook can: refuse file-tool writes with no lease, outside scope, into .satelle/ or the runtime or another
checkout, and from an unbound session. It cannot: control what shell or Code Mode REPL commands write. Hooks do
not parse shell or JavaScript for meaning; they flag a few recognisable violations (git push to a ref other than
the story branch, git -C into another checkout, runtime paths) as an early warning only.

Enforcement that does not depend on interception:

- **Tripwire.** After each tool call (or at stop, where no post-tool event exists) Satelle runs git status in the
  worktree and the control checkout. Out-of-scope changes, or any change to the control checkout's .satelle/ or
  runtime, are recorded against the lease.
- **Diff verification.** The scope gate checks git diff --name-only base..revision against the scope.
- **Clean-checkout gates.** Checks run on the committed revision in a fresh detached worktree; untracked and
  uncommitted files cannot influence them.
- **Main moves only by landing.** An origin/main move without a recorded land is recorded as an escape (section
  6.3). Forge branch protection (Level 0) is the preventive control.

### 6.7 Refusal

In enforce mode a refusal tells the agent what was refused, why, and what it may do instead, and is recorded on
the lease. After jidoka.refusals refusals in one lease, or a tripwire hit in the control checkout, the item is
held with a fault (cause scope or control) and the session told to stop; the worktree is kept as evidence. In
observe mode the same events are recorded as would_refuse and nothing stops.

## 7. Enforcement modes and escape

Dogfooding must never block the work, in the factory or in a member. Every enforcement point has a mode.

### 7.1 Observe and enforce

    mode = "observe"                                   # satelle.toml, a workflow, a station, or [hooks]
    unit = { kind = "check", command = "test", mode = "enforce" }   # in [gates]; the most specific wins

- **observe:** Satelle does everything it would in enforce (stories, worktrees, leases, dispatch, context, gates,
  tripwire, scope checks) and records the results. Where enforce would refuse, hold or return, it records a
  would_refuse event with obligation and evidence, and work continues. Hooks allow; faults do not hold.
- **enforce:** refusals, returns and holds take effect as specified in sections 6 and 10.

status --observe lists runs and would-refuse events per gate and hook check, each classified true positive, false
positive or unknown.

### 7.2 Promotion

A gate moves to enforce by a process story whose evidence is its observe report. Proposed default: at least 10
runs over 3 stories, every would-refuse classified, no unexplained false positive in the last 10. Demotion is also
a process story, but an escape against a gate (7.3) demotes it at once, to be confirmed afterwards.

### 7.3 Escape when Satelle is broken

Satelle never holds Git. A person or an agent can always continue:

1. **satelle escape --reason R [--item ID | --gate G | --all]** switches the named scope to observe for 24 hours,
   records an escape event (actor, scope, reason, revision), and continues.
2. **If satelle cannot run at all** (crash, broken policy, unreadable ledger), write one line of reason to
   satelle-escape in the checkout's Git directory (reachable from every worktree, never tracked). Hooks are
   registered so that a broken satelle does not block while it exists; in observe mode they fail open anyway:

       satelle hook claude PreToolUse || test -e "$(git rev-parse --git-common-dir)/satelle-escape" || exit 2

3. **Work done without Satelle** (commits, pushes, a main move) is detected at the next satelle run by comparing
   Git with the ledger and recorded as an escape with cause untracked.

Every escape is recorded by the next run able to, and raises a process story with signature escape:<component>
(deduplicated as in section 10). Escaped items are flagged; their skipped enforce gates rerun on the current
revision once the correction lands, before landing. The correction's apply removes the escape file.

## 8. Story lifecycle, worktrees and parallelism

1. **Intake.** satelle story new story.md creates sto_<8 hex> and runs intake gates at once. A malformed story is
   held (or, in observe, flagged) before any worktree exists. Acceptance is frozen; changing it needs a
   superseding story.
2. **Plan, then implement.** The planner attaches a plan. The developer works in the story worktree on story/<id>,
   commits and calls satelle done.
3. **Gates.** Satelle records revision = HEAD, creates runtime/gates/<sha> as a detached worktree, and runs the
   station's gates. A failure returns to the station with findings; after rounds failures, a fault.
4. **Review, approved.** Judges and approval on the same revision; a new commit invalidates them. Approved stories
   wait for a candidate (section 12). Approval is not landing.

Each story has its own worktree and branch, so many stories in one or several members run at once within
max_parallel. Leases are per item, so a hold never blocks another story. Stale bases are found at the candidate
merge, which returns a conflicting story to implement with the merge output. doctor --fix removes worktrees of
done or cancelled stories; branches stay until landed.

## 9. Gates and evidence

| Kind | Who acts | Passes when |
|---|---|---|
| check | Satelle runs a named command or builtin in a clean detached checkout of the revision | exit 0 within the timeout |
| judge | Satelle launches each panel agent read-only with rubric, story, diff and evidence; never the performer's conversation | each verdict is valid JSON {"verdict":"accept","notes":...} and the combine rule holds |
| approval | A principal with the role, distinct from every performer of the item | it approves the exact revision |
| word | A person principal with the role | it answers since the item entered the station |

Evidence (check output, judge notes) is separate from the verdict: a passing test is not acceptance until the
gate's rule says so. Each result is an event with its output in a content-addressed blob:

    {"item":"sto_1a2b3c4d","station":"implement","gate":"unit","kind":"check","result":"pass",
     "revision":"9f2c…","base":"41ab…","policy":"c03e…","gate_digest":"sha256:…",
     "actor":"satelle","actor_kind":"satelle","command":"go test -race -count=1 ./...",
     "exit":0,"output":"sha256:5d1e…","queued_ms":61000,"ms":48211}

Evidence is valid while revision, policy and gate_digest are unchanged. Every ledger event records actor,
actor_kind (person, agent or satelle) and, for agents, the harness session.

**Infrastructure is not a verdict.** A judge quota error, a dispatch failure, a service reporting busy or a
timeout waiting for resources gives result wait, not reject: the item waits (typed, with the reported reset time
when known), is retried with backoff, and no round is counted. A fallback panel member may judge only if it keeps
family independence. After a bounded wait (default 6h) the gate holds as infrastructure, naming the component.
Gate runs take a slot in a per-host queue (default one full suite at a time); queue time is recorded but is
outside the gate timeout and the round count. Only real rejections count toward rounds.

## 10. Jidoka

**Fault sources:** rounds exceeded, an infrastructure wait beyond its bound (9), refusals beyond the limit, a
tripwire hit in the control checkout, an abandoned session, an unattributable merge conflict, or satelle fault. In
enforce mode the item is held before its next side effect: the lease is fenced (epoch+1), so a still-running
session can no longer commit through Satelle, push or present.

**Containment.** Only the item stops; goals and candidates that need it wait at that point; everything else
continues. A station-wide stop applies only where a workflow declares stop = "station" (question 5).

**Recovery.** The hold names a recovery role. If an agent principal holds it, dispatch starts a recovery session
at the held station with the fault evidence and skill recover. A person may run satelle resume ID --evidence E.
Resume rechecks the failed obligation on the current revision; it never supplies one.

**Repeat-fault correction.** Signature = sha256(workflow, station, source), where source is the gate, refusal
kind, escape component or the agent's declared cause. Observe-mode would-refuse events count. When a signature
reaches jidoka.repeat within jidoka.window, Satelle opens one process story (idempotent per open signature),
linking every faulted item and its evidence. Its acceptance requires a change at the responsible station (gate,
skill or intake) and a regression check that replays the original input and stops it at the source.

## 11. Kaikaku

Process files (control repo .satelle/** and harness wiring in every member) change only through stories on the
substrate workflow: intake, change (worktree in the control repo or member, scope limited to process files, gates
scope, policy-validate, migration-preview), review (constitution judge, approval, owner word when a gate is
removed, weakened or demoted), apply, done.

**The candidate cannot judge itself.** A process story is gated by the policy in force, not the one it proposes.
policy-validate runs satelle validate --rev <revision>; migration-preview runs 11.1 on a copy of the ledger and
attaches the report. A builtin compares gate sets and modes per station to detect weakening.

**Apply.** Lands the revision on the control repo's main (fast-forward), then in one transaction migrates
in-flight items and records policy = <main sha>. If migration fails, nothing changes and the story is held at
apply with the report. Editing or pulling .satelle/ never changes live policy; doctor reports main ahead of the
applied policy as drift, and the next process story applies it.

### 11.1 Migration of in-flight items

A changed workflow increments version and may map stations; unchanged names map to themselves:

    [migrate.from.1]
    stations = { test = "implement" }

For each item on it: map the current station (no mapping: apply refused, naming item, station and a suggested
map); fence its lease so dispatch restarts it with new context; carry evidence of passed stations whose gate
digests are unchanged; run new or changed gates on the current revision (checks at once, judges and approvals by
returning the item to that gate's station); keep holds, recovered under the new policy. No new workflow key is
needed for incompatible change.

## 12. Shared delivery and goals on Git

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
  Git: one failing singleton with a passing complement is a culprit, returned to implement with approval revoked;
  all singletons passing is an interaction; several failing is a multiple failure; a runner error is an
  infrastructure hold. Only the culprit case blames a story. The held candidate is replaced by a new one, tested
  again.
- **validate** runs the objective gate for each overlapping goal by an evaluator who performed or approved none of
  its stories, returning the behaviours demonstrated.
- **land** must land exactly the tested sha; member stories move to done.

A goal holds objective text, required behaviours and coverage by story IDs (future IDs allowed). It closes only
when each behaviour has a currently approved, landed, uncancelled covering story and independent demonstration on
a landed candidate. There is no waive command.

## 13. The Andon cord: operator requests

The Andon cord is the operator approval. When work needs the operator (a decision, an approval or a person-only
action) the line stops for that item only: it enters waiting, its lease ends, and a request is raised. Everything
else keeps moving. A screener protects the cord, so the operator is interrupted only for real judgement.

**Policies** (requests.toml) keep the v2 modes: delegated (the declared remedy is applied once by the asker),
decision (a person with the role picks one of two or more distinct options), approval (go/no-go by a principal
with the role other than the asker) and person (an action only a person can perform; the answer carries a receipt
bound to scope, actor and answer). Answers are scoped to policy, subject and revision (G07).

**Request format.** The agent writes a file and runs satelle ask --file req.toml; item, revision and asker are
filled from the lease.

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

**Screening.** Every request first goes to the screener: an agent principal with role screener, of a model family
other than the asker's, run cold with the request, the item, its workflow, the constitution, principles and every
answer in scope, but not the asker's conversation. It checks, in order:

1. **Unsettled.** Acceptance criteria, the workflow, the constitution, principles or an answer in scope do not
   already settle it.
2. **Not settleable by process.** No delegated remedy or workflow route applies.
3. **Right kind and role.** A decision has two or more genuine, distinct options (none manufactured); an approval
   asks for reserved authority; an action is something only a person can do.
4. **Evidence.** What the operator needs to answer is attached, with consequences; nothing has to be rebuilt.
5. **Not a waiver.** Requests to skip, weaken or waive a gate or acceptance criterion are refused: that is a
   process story.
6. **Not a duplicate**, and within the per-item cap of open requests (default 3).
7. **Not an approval in disguise.** One option, or a recommended option whose only alternative is cancel or "leave
   held", is not a decision: the item proceeds with the recommendation through its workflow, or, if it changes
   acceptance, a superseding story is raised. Quota, lock and service errors are infrastructure waits (9), never
   requests. Risk is not raised merely because an option touches the story's definition.

Its verdict is forward, settle (citing the source; the item resumes with a delegated answer recorded as such),
return (to the asker's station with findings) or refuse (a waiver; the refusal counts toward its fault signature).
The screening is an event request.screened with screener principal and family, verdict, the check that decided it,
findings, cited sources and a digest of the inputs, output in a blob. The operator sees forwarded requests with
the screening summary, and can reopen a settled or returned one; a reopened screening is a fault for the
screener's skill (section 10). In observe mode every request is forwarded, flagged with what the screener would
have done. If the screener cannot run, the request is forwarded marked unscreened: the cord is never cut.

The operator answers in satelle watch (Approvals tab), with satelle answer req_x <answer>, or later online.
Locally, answering requires an interactive terminal, an OS user mapped to a person principal and no SATELLE_ITEM
in the environment: attribution, not strong authentication. A person token on the server is stronger.

## 14. Monitoring: satelle watch

The monitor is Satelle's own terminal view, satelle watch. It reads the local authority or --server directly, so
it works in any terminal, over SSH and on any machine with the CLI. It has two tabs:

    satelle-2-factory  policy c03e1a  observe  4 running  1 held  2 approvals               [Stories] Approvals
    filter: active   group: repo   working only: off
    satelle-2
      sto_1a2b  Report lease holder in status   implement r2  ███████░░░░░  claude 7f3a  42m ♥3s   running
      sto_77e0  Candidate on Git branches       review        ██████████░░  grok 19c2    judge     gates
      sto_0b3f  Doctor reports drift            implement     ██████░░░░░░  -                      held: unit
    self
      sto_9c41  Correct process: unit repeated  change        ████░░░░░░░░  -                      approval req_5d1e

- **Stories:** one line per story: ID, title, station and round, a progress bar through its workflow, the agent
  and harness session working it with lease age and last heartbeat, and its state: queued, running, gates, waiting
  (with what it waits for), approval (a forwarded request), held (obligation), escaped, and a would-refuse count
  in observe mode. Filters: active, open, all, mine (stories I raised or must answer); group by repo; working
  (only stories with a live session).
- **Approvals:** the forwarded Andon requests waiting on the operator, oldest first, each with kind, story,
  question, options and the screening summary. Enter shows the evidence; a key answers it through the normal
  answer command, under the same rules as section 13.

Enter on a story shows its events, gate results, evidence and the session log tail. The view writes nothing except
answers.

**Data.** Everything is read from the ledger snapshot and the applied policy: items (kind, member, title, workflow
and version, station, completed stations, rounds, revision, escape flag), leases (principal, epoch, session,
renewed), holds, waits, requests with their screening, would-refuse counts, and the workflow route. Progress is
the index of the current station on the workflow's normal route (start through next to the terminal) over the
route's length; a return moves it back. Locally the view follows changes to the ledger file; remotely it polls GET
/v1/snapshot every 2s. Reads take no write lock.

**Machine-readable form.** satelle watch --json writes the same model as newline-delimited JSON, one full frame
per change:

    {"factory":"satelle-2-factory","policy":"c03e1a","at":"2026-12-15T12:41:07Z",
     "stories":[{"id":"sto_1a2b3c4d","member":"satelle-2","title":"Report lease holder in status",
       "station":"implement","round":2,"route":["intake","plan","implement","review","approved","done"],
       "progress":0.5,"state":"running","agent":"claude","session":"7f3a…","lease_age_s":2520,
       "heartbeat_age_s":3,"waiting":null,"would_refuse":1}],
     "approvals":[{"id":"req_5d1e","kind":"approval","item":"sto_9c41","question":"…",
       "options":[],"screening":{"verdict":"forward","screener":"agent:grok","family":"xai"}}]}

satelle status --json prints one frame. A Herdr mod, the online view or any other monitor is a thin wrapper over
this output and the answer command, never a second implementation of the read model.

## 15. Workspaces, server and MCP

**Server.** The server is factory.Do over HTTP, as pool does now: POST /v1/command, GET /v1/snapshot, Basic auth
per principal, TLS off loopback. It adds no logic. Dispatch hosts are clients that hold checkouts and worktrees,
claim leases through it and upload evidence blobs with gate results (size-limited). The CLI and server stay in
this repository and module.

**Workspace.** A workspace is the online (satelle.dev) and MCP connection to one or more repositories. If it
contains a factory, the factory's control repo is the workspace's central repo: a story raised in the workspace is
created in that factory's authority and names a member. A workspace without a factory connects single repos, each
its own authority, and a story names its repo. A repository is in at most one workspace and governed by at most
one factory.

This replaces the 1.x model of workspaces, projects bound to repositories, a nominated intake project per
workspace, item migration between projects, and chain sync with item summaries. There is no project level and no
intake setting: the central repo is the intake. Items never move between workspaces; they live in the authority
that governs their repo.

**Link.** The authority connects outbound: satelle link https://satelle.dev/w/<workspace> stores a link token
(machine-local). The dispatch loop or satelle serve pushes the watch model (section 14) and pulls queued intents
(new stories, answers). The authority applies each intent as its own transaction, attributed to the principal
mapped to the satelle.dev account (authority.toml account = "…"); unmapped accounts are refused. satelle.dev holds
a read model and an intent queue, never a ledger.

**Minimal surface**, the same operations over /v1 HTTP and as MCP tools:

| Operation | MCP tool | Allowed for |
|---|---|---|
| List the workspace's repos and the factory governing each | list_repos | workspace members |
| List stories and read one, as watch rows and events | list_stories, get_story | workspace members |
| Raise a story (Markdown with front matter; member required in a factory) | create_story | principals with the intake role |
| List forwarded requests | list_requests | person principals |
| Answer a request | answer_request | person accounts only; agent tokens are refused |
| Watch model frame | status | workspace members |

Nothing else is written remotely: dispatch, gates and process change stay with the authority. None of this is
built until the /v1 command protocol is stable.

## 16. CLI surface

    Host and operator
      satelle init [--factory]             create .satelle/, runtime, authority; record policy = main
      satelle member add NAME --checkout P --worktrees W   declare a member on this host
      satelle install --harness LIST       write per-repo hook wiring (control repo and members)
      satelle doctor [--live] [--fix]      install, wiring, policy drift, worktrees, escapes
      satelle validate [--rev REV] [--plan] policy diagnostics and station posture, no writes
      satelle policy apply SHA             bootstrap only, until the substrate apply station exists
      satelle story new FILE | goal new FILE
      satelle dispatch [--loop] [--member M] [--max N]
      satelle open STORY                   interactive session under a lease
      satelle watch [--json] | status [ID] [--observe] [--json] | log ID
      satelle answer REQ ANSWER [--receipt]
      satelle resume ID --evidence E | cancel (ID... | --before DATE --state S) --reason R   one recorded act
      satelle serve | link URL
    Agent, inside a lease
      satelle context | run NAME | commit -m M | push | attach NAME FILE
      satelle done | fault --cause C --evidence E | ask --file F | escape --reason R
    Harness
      satelle hook HARNESS EVENT

--server URL and --token-file PATH select a remote authority. --json on read commands. Exit 0 success, 2 refusal
or hold, 1 other failure. The raw do command is removed; the JSON protocol stays internal to server and tests.

## 17. Adopted from, distinct from

The direct competitor is Warp Factories (cloud control plane, prose blueprints judged by an LLM foreman, per-run
sandboxes). OpenRig is a local, open-source orchestrator of persistent CLI agent teams in tmux.

**Adopted:**

- From OpenRig: evidence separate from judgement (section 9); typed waits with a sweep, so a waiting item names
  what it waits for (request, quota reset time, gate queue) and dispatch revisits it (sections 6.1, 9); context by
  situation: fresh, resume, recovery, post-compaction (6.3); a pre-launch posture view (validate --plan, section
  5); reset-aware retry on provider quota (9); a terminal monitor with an operator feed (section 14).
- From Warp: outbound connection from the self-hosted side (satelle link, section 15); MCP intake (create_story);
  self-improvement that links each process fix to the failures it addresses, and pinned-revision replays as
  regression checks (correction stories, section 10).

**Distinct:**

- Gates are deterministic or independently judged and recorded against the revision; Warp's transitions are prose
  conditions judged by its coordinator, and OpenRig trusts an agent's self-reported workflow exit.
- Jidoka: holds scoped to the item, a candidate train with culprit isolation, and no guessing on interaction or
  infrastructure failures. Neither has a merge-candidate stage.
- One authority ledger binds every claim, gate, approval and landing; neither competitor's records are
  authoritative in this way.
- Kaikaku is governed: process change is a story judged by the policy in force, with migration of in-flight items.
  Warp applies on merge and pins runs; OpenRig edits live rigs.
- Independent judges of another family are a validate rule, not advice. Warp's worker review is advisory.
- Per-story worktrees are enforced, not a convention; local-first, MIT, no control plane or per-hour fee.
- The enforcement boundary is stated, adopted in observe mode and switched to enforce per gate, with a recorded
  escape. OpenRig's permission policies are launch flags; Warp states its gates do not enforce permissions.

## 18. Proposed release contract additions

For owner approval before docs/GOALS.md changes; full scenarios are in Appendix C. The agent is an external
boundary: tests use a fixture harness that speaks a real harness's hook protocol. G09 to G12 move to Git (question
9).

| Goal | Observable outcome |
|---|---|
| G14 Dispatch without a person | A story reaches approved with no event attributed to a person; Satelle binds the session |
| G15 Scope holds without intercepting every call | Out-of-scope writes are refused or caught by tripwire and scope gate |
| G16 Gates execute their own checks | Agent-recorded results are ignored; evidence binds revision, policy and gate |
| G17 Independent judgement and recorded word | Same-family panels refused; infrastructure is a wait; stale or agent words refused |
| G18 Parallel stories in two members | Failures and faults stop only their story; members hold no process |
| G19 Process change is a story | Old policy judges; apply migrates in-flight items atomically or not at all |
| G20 A repeated fault corrects the process | One correction story per signature; replay stops at the source |
| G21 Harness wiring is per repository | install writes only repo files; each harness's events enforce as specified |
| G22 Shared delivery on Git | Culprit isolated; main lands exactly the tested commit once; goals need demonstration |
| G23 Observe never blocks; escape is recorded | Observe completes and reports; escapes are recorded and raise a correction |
| G24 The Andon cord is screened | Settleable, waiver and duplicate requests never reach the operator; each screening is recorded |
| G25 One monitor model | watch and watch --json show the same frame; answering from the view equals satelle answer |

## 19. Bootstrap: dogfood from stage 1, observe before enforce

This replaces "ungated until the exit test". From stage 1, Satelle 2 development runs as stories through
satelle-2-factory, with the product registered as member satelle-2 and its checkout and worktree root declared in
members.local.toml. All modes start at observe, so a defect in the new Satelle cannot stop development (7.3 covers
one that cannot run). Until dispatch exists (stage 4) the orchestrator session starts workers itself in the
worktrees Satelle created, and the workers call satelle done. Stage 1, built before Satelle can record anything,
is recorded once landed as a story with an escape of cause bootstrap. Until apply exists (stage 7), a landed
process story is applied with satelle policy apply <sha>, recorded against that story.

The exit test is the condition for turning enforcement on: one real Satelle 2 story goes from intake to approved
in satelle-2-factory with no person typing a transition. After it passes, gates are promoted to enforce one at a
time by process stories (7.2). The test is repeated on satelle-content-test (single repo) and
satelle-content-factory (two members, retiring its cmd/guard) before enforcement is used there.

From stage 1 the operator watches this work in satelle watch, and the Herdr monitor, if kept, becomes a wrapper
over satelle watch --json.

## 20. Staged build order

[go] = self-contained Go verifiable by go test -race ./... with fixtures, suitable for an unattended remote
session working from this spec. [local] = needs real harness sessions on the owner's host.

1. [go] **Dogfood core.** policy (TOML at a Git revision, validate), members and members.local, authority.toml,
   ledger schema 3 with stories and policy revision, satelle story new, worktree creation from the declared
   checkout, satelle done recording revision, observe mode with would_refuse events, status --observe, satelle
   escape and the escape file, Git reconciliation of untracked work, satelle watch (Stories tab) and watch --json
   (G25). v2.1 state stays readable. [local] commission satelle-2-factory with it.
2. [go] **Gates.** check gates in a detached worktree, scope builtin, approval, word, evidence blobs,
   infrastructure waits and the per-host gate queue. (G16)
3. [go] **Harness protocol, Claude first.** satelle hook claude for Claude Code and Code Mode, tripwire, install,
   agent subcommands, all against recorded event fixtures. (G15, G21 for Claude) [local] install in the factory
   and member; confirm events with real Claude Code and Code Mode sessions.
4. [go] **Dispatch and context** with a fixture harness: launch, binding, heartbeat, re-dispatch, limits. (G14)
   [local] real claude -p launches in story worktrees.
5. [go] judge panel logic with fixture judges; [local] **judge gate** with a real other-family harness. (G17)
6. [local] **Exit test** (section 19). Then promote gates to enforce, one process story each.
7. [go] **Kaikaku and migration** (G19), **repeat-fault correction** (G20), **Andon requests, screening and the
   Approvals tab** (G24), **shared delivery on Git** (G18, G22), **doctor**, observe/escape scenario (G23).
8. [go] protocol fixtures for Grok, pi and Cursor; [local] confirm each with a real client. (G21)
9. [local] Exit test on satelle-content-test, then satelle-content-factory.
10. [go] **Workspace link and MCP surface** (section 15), once the /v1 protocol is stable.

## 21. Open questions for the owner

1. **Format.** TOML (1.x, comments, one dependency) or JSON (stdlib)? This spec assumes TOML.
2. **Approval in the exit test.** Is approval by an agent principal of another family enough to reach approved,
   or must the operator's word also be recorded (a person action, not a typed transition)?
3. **Promotion criterion.** Is the proposed default in 7.2 (10 runs, 3 stories, no unexplained false positive)
   right, and does promotion of every gate need the operator's word?
4. **Escape window.** Is 24 hours of observe after satelle escape right, and may an agent escape a gate in
   enforce mode without a person, given the escape is recorded and raises a correction?
5. **Stop scope.** On a repeated fault, hold only affected items (default) or also stop dispatch into the
   station until the correction lands? Threshold 2 in 14 days?
6. **Headless permissions.** May dispatch run Claude Code with acceptEdits in story worktrees without OS
   isolation (given 6.6), or is a separate OS user or container required first?
7. **Local person authentication.** Is OS user plus interactive terminal enough for answer and word gates?
8. **Landing.** Fast-forward main directly, or open and merge a GitHub pull request (branch protection)?
9. **Existing goals.** Re-implement G09 to G12 on Git with the same outcomes, and redefine G13 as adoption of a
   v2.1 workflows installation into schema 3?
10. **Server packaging.** Keep the separate satelle-server-2 binary (docs/HOSTING.md) or fold it into serve?
11. **Default judge.** Which non-Anthropic harness and model is the default cold judge on this host?
12. **Screener.** Which family screens requests, and is a cap of 3 open requests per item right? Should the
    operator see settled and returned requests by default, or only on demand?
13. **Interruptions.** Should Approvals have quiet hours (only holds break through), as OpenRig does?
14. **Workspace link.** Is an outbound link from the authority (satelle.dev holds a read model and an intent queue)
    acceptable, or must satelle.dev also be able to host an authority?
