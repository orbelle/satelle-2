# Satelle 2 specification

Status: proposal for owner review, revision 2. Where it disagrees with other files in docs/, this is the direction
and they describe the current code. docs/GOALS.md changes only on owner approval of section 19. File formats, the
sync protocol, per-harness hook detail, the packs and the 1.x migration, the gap table and the full goal scenarios
are in [SPEC-APPENDIX.md](SPEC-APPENDIX.md).

## 1. Purpose and non-goals

Satelle is a kernel for running coding agents in Git repositories under Jidoka and Kaikaku. It exists to make two
things cheap: **stopping abnormal work at its source** (Jidoka: a gate failure, scope breach or fault holds only
the affected item, with evidence, and a repeated fault raises a process correction) and **changing the process as
governed work** (Kaikaku: workflows, gates and skills change through an item judged by the policy in force, and
in-flight items migrate). Normal work runs without a person: a driver claims work, prepares a worktree, starts an
agent with its station's context and moves the work on when gates pass.

**Satelle is a kernel; all configuration is substrate.** Workflows, stations, gates, skills, principles, agents,
judge rosters, request policies, members and modes are tracked files in the repository. Nothing about a
particular process is compiled in: the binary knows how to run a workflow, not which workflow to run. Reference
processes ship as packs of substrate files (section 4.3) that a repository copies and owns.

Operators supply judgement, reserved authority and person-only actions through the Andon cord (section 15). They
do not claim work, bind sessions, run tests, commit or type transitions.

Non-goals: 1.x compatibility; OS isolation (Level 0/1 in docs/BRIEF.md; section 9 says what holds without it); a
daemon on worker machines; a second scheduler beside the driver; merging divergent ledgers.

## 2. Why we are here

In 5.5 days (2026-12-10 to 12-15) Satelle 1.x closed 230 stories and cancelled 171. About 86% of the done stories
repaired, tuned or realigned the factory itself; about 12% changed what a user sees. Two thirds were rejected at
least once; the worst fixes to the machinery took 15 to 16 rejections, three holds and 27 to 36 hours. On 12-13
the operator cancelled 155 backlog stories in an hour, paused every factory and set the milestone "a trustworthy
factory that improves itself". The causes recurred daily:

| 1.x failure | Satelle 2 response |
|---|---|
| Judge quota exhausted (977 gate notes, 116 stories); fallback order rewritten four times | One ordered judge roster per gate; quota moves to the next legal judge and records a wait, never a round (12) |
| A security judge found a new shell bypass each round (sto_25ac5d0f: 16 rejections) | No shell-string scanning; rounds on every judging station; diff verification at the gate (9, 12) |
| Suite-lock waits and "database busy" counted as rejections | Per-host gate queue outside the timeout and round count (12) |
| Stalls of 24 to 42h before a first seat; 21 written handovers | The driver is satelle serve, not a chat; heartbeat leases; abandonment is a fault (8) |
| Stale bases, merge-main resets, candidates failing only together | Rebase to main before review, no round spent; one candidate at a time; culprit isolation (11, 14) |
| A branch could edit the gate judging it (sto_572e7f33, 36h) | Policy and hook wiring from the applied revision; process items judged by the policy in force (9, 13) |
| 34 drift stories for 33 releases; substrate copied per product | One policy in the control repo; members carry none; pack versions are a doctor finding, not a story (4, 5) |
| Every event carried one identity | Events record actor, actor kind (person, agent, satelle), harness session and host |
| Ownership lost between machines; satelled mirrors, sync timers, divergent chains | One hub per factory serialises claims; machines hold a verified replica; divergence stops, never merges (7) |
| 155 cancels each through gates; 24 requests opened, none answered | Bulk cancel is one recorded act; requests screened, capped and round-limited (15) |
| 13 of 17 operator requests settled by a ruling, a duplicate, a one-option question or quota | The screener checks whether a request is really unsettled, and settles or returns the rest (15) |
| Satelle 2 itself bootstrapped with hooks parked | Hooks never fail closed; observe before enforce; escape is a person's recorded act (9, 10) |

## 3. Kernel and substrate

### 3.1 What the kernel provides

| Mechanism | What it does |
|---|---|
| Ledger | Items (prefixed IDs), hash-chained events with actor, actor kind, session and host; content-addressed blobs |
| Hub and replicas | One writer per factory; claims serialised; machines pull a verified replica for fast reads (section 7) |
| Workflow interpreter | Stations, routes (next, return), rounds, waits, holds, modes; validate and diagnostics (section 6) |
| Leases | Exclusive, fenced claims with epochs and heartbeats; a fenced holder cannot commit, push or present |
| Gate kinds | check (named command or builtin), judge (panel from a roster), approval, word; evidence bound to revision |
| Git actions | worktree, rebase, select, merge, isolate, land: the steps a workflow composes (sections 11, 14) |
| Harness hooks | Per-repo wiring for Claude Code (incl. Code Mode), Grok, pi, Cursor; context, recording, refusals (section 9) |
| Jidoka | Faults, item-scoped holds, recovery, fault signatures and repeat counting (section 12) |
| Kaikaku | Applied policy revision, apply transaction, migration of in-flight items (section 13) |
| Andon cord | Request items, screening, answers with scope and receipts (section 15) |
| Help, packs, tui | Agent-oriented help, pack listing and copying, the monitor (sections 4, 16) |

### 3.2 What is substrate

Everything that names a process: which workflows exist, their stations and order, item kinds beyond requests,
which gates run where, commands, skills, principles, the constitution, agents and their families, judge rosters,
request policies and the screener, jidoka limits and the correction workflow, members, modes and the candidate
trigger. The kernel ships no default workflow. Principals and their roles are not substrate: they are trust, held
by the hub and set by a person, so that no branch can grant itself authority (question 3).

### 3.3 Vocabulary

| Term | Meaning |
|---|---|
| Factory | One hub plus the process in one control repo, governing one or more members. A single repo is a factory whose only member is itself. There is no other model. |
| Control repo / member | The repository whose .satelle/ holds the process / a repository the factory governs. |
| Hub | The one process that writes a factory's ledger: satelle serve on the factory host, or satelle.dev for a factory hosted in a workspace. |
| Driver | The loop that claims, launches, runs gates, sweeps waits and triggers candidates: satelle serve (and satelle work on extra machines). |
| Item | A ledger unit. request (req_) is the kernel's own kind; packs declare others, e.g. story (sto_), goal (gol_), candidate (cnd_). |
| Workflow / station | A versioned state graph for one item kind / one step in it. |
| Gate | An obligation checked when a station presents: check, judge, approval or word. |
| Mode | observe (record what would be refused, refuse nothing) or enforce; per workflow, station, gate and harness. |
| Hold / fault | A stop on one item with station, obligation, evidence, role and recovery / the abnormality causing it. |
| Escape | A person's recorded act switching a scope to observe because Satelle is wrong. Raises a correction. |
| Request | A decision, approval or person action for the operator: the Andon cord, screened before a person sees it. |
| Pack | A directory of substrate files (workflows, gates, skills, principles, agents) with a manifest and questions. |
| Policy revision | The control repo commit whose .satelle/ governs. Changes only by applying a process item. |

What is kept from v2 and 1.x, and what is dropped and why, is in appendix I. In short: v2's store, leases, fencing,
request modes, diagnostics, isolation verdicts and /v1 transport are kept; its compiled process, typed transitions,
exact tool grants and the "never sync ledgers" rule are dropped, as are 1.x's tasks, queues, seats, routing rules,
part overlays, drift workflows, satelled, per-item chains, shell-string scanning and fail-closed hooks.

## 4. Out of the box

### 4.1 What a blank install does

satelle init in any Git repository, empty or existing, writes:

    .satelle/satelle.toml     tracked   name = "<dir>", mode = "observe", [members.self] origin = <origin URL>
    .satelle/.gitignore       tracked   ignores runtime/ and *.local.toml
    .satelle/runtime/         local     this machine's ledger (the repo is its own hub until one is named)
    .claude/settings.json etc tracked   satelle install --harness for each harness found on PATH (section 9)

The hub records the person running init as principal owner (person, roles owner and operator). No workflow, gate,
skill, agent or request policy is written and none is compiled in. With no applied policy Satelle refuses nothing.
Its hooks do exactly three things:

1. **Context.** At session start (and after compaction) the agent gets about 20 lines: that this repository uses
   Satelle, that it has no workflow yet, what Jidoka and Kaikaku mean here in one sentence each, and the commands
   satelle help, satelle pack list and satelle validate.
2. **Recording.** Each session is recorded once (session.seen: harness, session, host, start and end HEAD, commits
   made, files changed). No per-tool-call records; nothing is uploaded anywhere.
3. **Allow.** Every tool call is allowed. The hooks are shims; a crash or a missing binary also allows (9.3).

satelle tui shows "no workflows" and the recorded sessions. satelle doctor reports the install and suggests a pack.

### 4.2 Satelle for agents

satelle help is written for an agent reader: short topics (start, workflows, gates, judges, packs, jidoka, kaikaku,
andon, hooks, sync, commands), each with mechanism, format, one complete example and the diagnostics that apply. With
it an agent can build any workflow a user describes (a docs review, a deployment promotion), not only code delivery.

### 4.3 Packs and diagnostics

satelle pack list | show NAME | add NAME... [--set KEY=VALUE] [--dry-run] copies pack files into .satelle/ (never
overwriting a file it did not write), asks the pack's declared questions (test command, landing, judge harnesses)
and prints validate --plan. Packs ship in the binary as files (embedded, also readable with satelle pack show
--files) and can be added from a Git URL. A copied pack belongs to the repository; the pack version it came from is
recorded in satelle.toml and doctor reports newer versions as information, never as work.

Packs (appendix F): starter, jidoka-delivery, kaikaku, andon, release-train, and the reference packs
satelle-factory and id4me-factory, built from those plus what each factory needs.

**Diagnostics steer toward Jidoka and Kaikaku.** satelle validate reports errors (contradictions that stop
loading) and advisories (gaps a person may accept, recorded once acknowledged). Errors and advisories come from
kernel.Diagnose, extended; there is no second route checker.

| Advisory | Raised when |
|---|---|
| no-stop-at-source | A tree-writing station has no scope check, or a station with gates declares no rounds |
| no-return-path | A gated station's rejection can only hold, never return the item for correction |
| no-independent-check | No judge of a family other than the performer's, or an approval role held only by performers |
| no-process-route | No workflow may change .satelle/ through policy-validate and apply, or jidoka.correction names none |
| no-andon | No request policy, so agents cannot ask and will guess |

### 4.4 The first conversation

Appendix G gives a full transcript. In outline, for "make changes here planned, tested and reviewed":

1. The agent reads the hook context, runs satelle help start and satelle pack list, and asks the user which
   harnesses of another model family are installed (satelle doctor --agents lists them) and how work lands.
2. satelle pack add jidoka-delivery kaikaku andon --set test="go test ./..." --dry-run shows the files, the
   per-station posture (scope, commands, permission mode, gates) and the advisories. The user agrees.
3. The agent writes the files on a branch and commits. satelle validate --rev HEAD shows no errors.
4. The person runs satelle policy apply BRANCH at an interactive terminal: the **first apply** fast-forwards main
   to the branch and records the policy revision. Once the applied policy contains a substrate workflow,
   satelle policy apply is refused and only that workflow applies process changes.
5. The person starts satelle serve. The agent raises the first story with satelle story new. Everything runs in
   observe until a process story promotes a gate (10.2).

## 5. Repository layout

### 5.1 Control repo (a single repo is the same, with itself as member self)
    .satelle/satelle.toml            tracked  name, hub, mode, members (origin, main), commands, jidoka, packs
    .satelle/agents.toml             tracked  harness launch commands, families, judge rosters
    .satelle/gates.toml, requests.toml, constitution.md, principles/*.md, workflows/*.toml   tracked
    .satelle/skills/<name>.md        tracked  (or skills/<name>/SKILL.md with scripts)
    .satelle/members.local.toml      local    member checkout and worktree paths on this host
    .satelle/hub.local.toml          local    hub URL override and token file path for this machine
    .satelle/runtime/                local    replica, leases, outbox, blobs, context, logs; on the hub host, the ledger
    .claude/settings.json, .grok/hooks/satelle.json, .pi/extensions/satelle.ts, .cursor/hooks.json   tracked shims

### 5.2 Member repo
    .satelle/factory.toml            tracked  factory = "<control repo origin>", hub = "<URL>"
    .satelle/.gitignore and harness shims as in 5.1

Members carry no workflows, skills or ledger. Hooks find the factory from SATELLE_HUB (set by the driver), else
factory.toml via git rev-parse --git-common-dir from any worktree; else the session is unleased and only recorded.

### 5.3 Formats

All tracked declarations are TOML; stories are Markdown with TOML front matter. Appendix A gives every file.

## 6. Workflows, stations and gates

A workflow (workflows/<name>.toml) has a name, an item kind and ID prefix, a version, a start station and stations.
A station declares: role and agent (who performs it; without an agent the driver performs it), skill, worktree
(tree writing), scope.write and scope.deny globs, commands it may run, outputs (named attachments required to
present), gates, rounds, return (where a rejection goes), action (a kernel Git action), wait, next, terminal and
mode. A hold is a state of an item, not a station.

In the kernel this extends kernel.Flow: Next stays; Failure becomes return and may name any station (the current
rule that a failure leads to a passive stop, factory/workflows.go:45-49, is removed); kernel.Check field predicates
are kept as the fields builtin; command and judge gates are added beside them, not by overloading Check.

Gates (gates.toml) have a kind, a command or builtin for checks (fields, scope, policy-validate, migration-preview,
weakening, coverage), a skill and roster for judges, a role for approvals and words, a timeout and a mode.

satelle validate refuses, with file, location, consequence and repair: undeclared routes, unreachable required
stations, an agent role no agent principal holds, a judge roster with no entry outside the performer's family, an
approval role only performers hold, a gate naming an undeclared command, a tree-writing station not followed by a
scope gate, and **a station with a check or judge gate and a return route but no rounds**. satelle validate --plan
prints, per station, scope, commands, harness permission mode and gates.

## 7. Machines, the hub and sync

Many machines work for one factory. Each needs fresh stories and ledger state, and a fast local CLI. No machine but
the hub runs a long-lived Satelle process; satelled and its sync timer are not carried forward.

**One hub writes.** Every factory has exactly one hub: satelle serve on the factory host (pool.NewHandler over
factory.Factory, the store's flock and atomic rename as the transaction), or satelle.dev for a factory hosted in a
workspace (the same /v1 protocol). satelle.toml names it (hub = URL); on a single machine with no hub named, the CLI
opens the local store directly and is its own hub. Every write is a command applied in one transaction at the hub:
story new, claim, renew, present, attach, fault, ask, answer, cancel, resume, escape, apply. Identity comes from
per-principal credentials (pool's Basic auth, a token file per machine), never from the command body.

**Each machine holds, locally:** a replica of the event log up to sequence N with its head hash, and the snapshot
folded from it (runtime/replica/); the control repo at the applied policy revision (an ordinary git fetch); a lease
file per live worktree (item, epoch, expiry, session); an outbox of observations; evidence blobs not yet uploaded.
Reads (status, tui, context, help, hooks) use only these, so they are fast and work without the network.

**Pull** is GET /v1/events?after=N, returning the following events and the head; the client verifies the chain
(each event carries the hash of its predecessor) and folds them. The CLI pulls before any command that reads state
when the replica is older than 2s; satelle tui long-polls (wait=25s). Hooks never pull, except SessionStart, which
pulls once with a 1s budget. **Push** is the command itself (POST /v1/command); its result names the new head, so
the client pulls to it. Blobs go first with PUT /v1/blobs/<sha256> (size-limited). Code never moves through the
hub: story branches move through the Git remote, and the hub records revisions.

**Claims are serialised at the hub.** claim picks an eligible item, increments its epoch and records the lease
under the store's exclusive lock, so two machines can never hold the same item; the second sees it leased. Every
later command carries the epoch and a stale one is refused (factory/commands.go fence). satelle push uses
git push --force-with-lease=story/<id>:<last recorded revision>, so a fenced machine cannot overwrite the new
holder's branch. Leases last 300s by default (as now) and are renewed at a third of their length by whatever
supervises the agent (8.2); an interactive session's hooks renew once a third has elapsed (one call, 1s budget).

**Offline**, a machine can read its replica (shown with its age), commit in a worktree, run named commands
(advisory), and keep editing under its lease until the cached expiry. It cannot claim, present, ask, answer, raise
stories, apply policy or renew. Hook observations (would-refuse, tripwire hits, session.seen) go to the outbox with
the lease epoch and are pushed by the next command that reaches the hub; the hub records them as late, and as stale
if the epoch has been fenced. When a lease lapses offline, enforce mode refuses further file-tool writes in that
worktree; on reconnection unpushed commits are kept as the branch orphan/<id>-<epoch> and recorded, never merged.

**Divergence is detected, not merged.** The hub has an ID minted at init. A replica whose hub ID differs, or whose
hash at its own sequence differs from the hub's (a restored backup, a second hub), is quarantined: that machine
refuses commands until a person runs satelle pull --reset, which archives the old replica and records
replica.diverged at the hub with both heads. A story branch whose origin tip is not a descendant of the recorded
revision is a fault with cause diverged. A machine whose fetched policy revision differs from the hub's does not
claim until it has fetched.

Reused: pool's handler, client, credentials, prohibited-operation list and body limit; store.go's lock, update and
atomic save; the Sequence counter as the event sequence. New: the event hash, /v1/events, /v1/blobs, the replica,
the outbox and quarantine. Appendix D gives the protocol.

## 8. The driver

### 8.1 satelle serve and satelle work

The authority is the driver. satelle serve runs on the factory host outside any chat session, as a user service or
in a terminal, and survives the sessions it starts. It is the hub (unless the hub is satelle.dev, when serve is
only the driver) and runs a sweep every 5s and on every hub event:

1. **Agent stations.** For each eligible item (not held, not leased, its station has an agent, within the agent's
   max_parallel) it claims a lease, prepares the worktree and launches the agent (8.2).
2. **Driver stations.** Stations without an agent (gates, rebase, select, merge, integrate, land) run in the
   per-host gate queue (12.2).
3. **Waits.** Typed waits (a judge's quota reset, a request, a candidate, a gate queue slot) are revisited.
4. **Expired leases.** The item is re-dispatched once with the log tail in context; a second lapse is a fault with
   cause abandoned.
5. **Candidates.** The release trigger and lock (section 14).

satelle work --hub URL runs the same loop on another machine for agent stations only (worker.Once's claim, renew,
fence and run, without the adapter executable). It is started by a person when a machine should contribute and
stopped when it should not; leases it held lapse and serve re-dispatches them. Gates and candidates run only on the
serve host, so evidence has one environment (question 9).

### 8.2 Dispatch, binding and context

For a worktree station the driver ensures the item's worktree under the member's declared worktree root:
git -C <checkout> worktree add <worktrees>/sto_1a2b3c4d -b story/sto_1a2b3c4d origin/main, recording the base. It
writes the context to runtime/context/<item>-<epoch>.md and launches the agent's launch command there with
SATELLE_ITEM, SATELLE_EPOCH and SATELLE_HUB, the harness settings from the applied policy revision (9.2), and
output to runtime/logs/<item>-<epoch>.log. It renews the lease while the child lives.

Satelle binds the session it started: the first hook event from the lease's worktree during the lease records the
session ID, and other sessions there are refused writes (observe: recorded). Environment variables are a
cross-check only. satelle open ITEM starts an interactive harness under a lease for a person to steer.

The context, also the initial prompt, holds the constitution, principles named by the station or skill, the skill,
the item (title, intent, acceptance), scope and commands, findings from the last failed presentation, open requests
and the agent commands. It has a situation (fresh, resume, recovery, post-compaction) selecting what is repeated.

### 8.3 Agent commands

They act on the lease found from the working directory:

| Command | Effect |
|---|---|
| satelle context | Print the station context again. |
| satelle run NAME | Run a named command from the station's list; advisory evidence, not gate evidence. |
| satelle commit -m MSG | Check staged paths against scope, then commit on the item branch. |
| satelle push | Push the item branch, and only that branch, with --force-with-lease. |
| satelle attach NAME FILE | Store a named attachment (station outputs). |
| satelle done | Present: require a clean, pushed worktree, record HEAD as the revision, and return at once. The driver runs the gates; the session may end. |
| satelle fault --cause C --evidence E | Report an abnormality, including "satelle is wrong"; holds the item (enforce) or records it (observe). |
| satelle ask --file F | Raise an Andon request (section 15); the item waits and the session may end. |

Agents have no escape command (10.3).

## 9. Hooks and what they can enforce

### 9.1 What each hook sees

A hook sees one tool invocation's declared input, never the files that invocation then writes. satelle install
--harness claude,grok,pi,cursor writes only repository files: it merges into existing settings, keeps unrelated
keys, refuses targets under the user's home configuration and refuses to replace a registration it did not write.

| Harness | Pre-action input the hook sees | Invisible to the pre-action hook | After-action point |
|---|---|---|---|
| Claude Code file tools | tool_input.file_path | bytes written | PostToolUse |
| Claude Code Bash | tool_input.command (text) | every path the command writes | PostToolUse |
| Claude Code Mode | tool_input of the REPL tool: one JavaScript source string | every path the script writes, in any repo or home | PostToolUse |
| Grok | file tool path (toolInput.path); shell command text | shell writes | Stop only |
| pi | edit/write path and bash text at tool_call | bash writes | agent_settled |
| Cursor | Write/Delete path; Shell command text | shell writes; with sandboxing the hub may be unreachable | stop |

Field names are confirmed per harness version by doctor --live; appendix E gives payloads. Hooks do not parse shell
or JavaScript for meaning. So **pre-action refusal covers file-tool writes only**: no lease, outside scope, into
.satelle/ or the runtime, into another checkout, or from an unbound session. Shell and Code Mode writes are caught
after the fact, as below, or not at all.

### 9.2 Wiring comes from the applied policy

The tracked wiring files are shims that run satelle hook <harness> <event>; every decision is made by the binary
from the applied policy revision (git show <policy>:.satelle/...), never from files in the worktree. Where the
harness takes a settings path at launch (Claude Code --settings), the driver passes runtime/harness/<policy>/
generated from the applied revision. Elsewhere the driver writes the applied wiring into the worktree when it
creates it, scope denies those paths, and the tripwire reports any difference. A process item's own edits to
wiring are therefore inert until apply: the sto_572e7f33 hole closed for hooks. A leased session that produces no
hook events within its first minute is a fault with cause hook-silent.

### 9.3 One fail-open rule

**A hook never blocks by failing.** Only an explicit refusal, in enforce mode, blocks. A missing binary, a crash,
a timeout or an unreadable policy allows the action and is recorded (by the next satelle run when the hook could
not). Per harness:

- Claude Code: no exit 2 and no blocking-on-failure setting; refusals are permissionDecision deny in the JSON
  output with exit 0; any other failure is a non-blocking hook error.
- Grok: failClosed false; refusals are its decision JSON.
- pi: the extension calls satelle with a 2s timeout and allows on spawn error, timeout or unparsable output (1.x
  failed closed).
- Cursor: refusals are permission deny JSON; command failure proceeds (doctor --live confirms per version).

The checks that do not depend on interception are the backstop: a crashed hook loses refusals, not correctness.

### 9.4 Enforcement without interception

- **Tripwire.** At each after-action point Satelle runs git status in the worktree, and git status --ignored
  limited to .satelle/ in the control checkout and in each member checkout declared on this host. Out-of-scope
  worktree changes and any control-checkout change are recorded against the lease. A change in a checkout no lease
  covers is attributed to the one lease live on the host if there is exactly one, else recorded as a host fault.
- **Store integrity.** The hub keeps the digest of what it last wrote; a ledger file changed by anything else is
  recorded as tampering and the store refuses writes until a person runs satelle doctor --fix.
- **Diff verification.** The scope gate checks git diff --name-only base..revision against the station scope.
- **Clean-checkout gates.** Checks run on the committed revision in a fresh detached worktree.
- **Main moves only by landing.** An origin/main move without a recorded land is recorded as untracked work and
  raises a correction. Forge branch protection (Level 0) is the preventive control.

Writes by shell or Code Mode **outside every declared checkout** (home, other repositories) are seen by nothing
Satelle runs. Only OS isolation stops them (question 6). Goals do not claim otherwise.

### 9.5 Refusal

An enforce refusal says what was refused, why and what to do instead. After jidoka.refusals refusals in one lease,
or a control-checkout tripwire hit, the item is held (cause scope or control) and the worktree kept as evidence.

## 10. Modes, promotion and escape

### 10.1 Observe and enforce

    mode = "observe"                                   # satelle.toml, a workflow, a station, or [hooks.<harness>]
    unit = { kind = "check", command = "test", mode = "enforce" }   # in gates.toml; the most specific wins

Observe does everything enforce does (items, worktrees, leases, dispatch, gates, tripwire) and records, where
enforce would refuse, hold or return, a would_refuse event with obligation and evidence; work continues. Hook
refusals have a mode per harness. satelle status --observe lists runs and would-refuse events per gate and hook
check, each classified true positive, false positive or unclassified (classified in satelle tui or with satelle
classify, by a person or the screener).

### 10.2 Promotion

A gate or hook check moves to enforce by a process item whose evidence is its observe report. Proposed default: at
least 10 runs over 3 items, every would-refuse classified, no false positive in the last 10. **A hook check is
promoted per harness, and only with observe evidence from that harness**: validate refuses enforce for a harness
with too few observed runs. Demotion is also a process item.

### 10.3 Escape is a person's act

satelle escape --reason R (--item ID | --gate G | --all) [--for 24h] requires a person principal: at an interactive
terminal on the hub host, or a person token at a remote hub. It switches the scope to observe for the window,
records actor, scope, reason and revision, and opens a correction (signature escape:<scope>). A gate escape is the
operator's word that the gate is defective, not a waiver of an item's acceptance; it reverts at the end of the
window unless a process item demotes the gate. Agents report "Satelle is in the way" with satelle fault --cause
satelle; they cannot switch enforcement off.

If satelle cannot run at all, hooks already allow (9.3), so no escape file is needed. Work done without Satelle
(commits, pushes, a main move) is detected at the next run by comparing Git with the ledger and recorded as
untracked; escaped and untracked items rerun their skipped enforce gates on the current revision before landing.

## 11. Item lifecycle on Git

Using jidoka-delivery as the example: satelle story new story.md creates sto_<8 hex> and runs intake gates at once,
so a malformed story is held (observe: flagged) before any worktree exists; acceptance is frozen and changing it
needs a superseding story. The planner attaches a plan; the developer commits in the story worktree and presents.
**Before review the settle station rebases** the branch onto the member's current main (kernel action rebase),
records that as the base and reruns the check gates on the new revision. A conflict returns the item to implement
with the conflict output and counts no round. Judges and approval then see base..revision on a current base, and a
new commit invalidates them. Approval is not landing.

Each item with a worktree station owns one worktree and branch, so many run at once within max_parallel; leases are
per item, so a hold never blocks another item. doctor --fix removes worktrees of done or cancelled items.

## 12. Gates, evidence and Jidoka

### 12.1 Gate kinds and evidence

| Kind | Who acts | Passes when |
|---|---|---|
| check | The driver runs a named command or builtin in a clean detached checkout of the revision | exit 0 within the timeout |
| judge | The driver launches the panel read-only with rubric, item, diff and evidence; never the performer's conversation | each verdict is valid JSON and the combine rule holds |
| approval | A principal with the role, distinct from every performer of the item | it approves the exact revision |
| word | A person principal with the role | it answers after the item entered the station |

Evidence is separate from the verdict and stored as a blob; a result event names item, station, gate, revision,
base, policy, gate digest, actor and actor kind, command, exit, queue time and run time (appendix A.5). Evidence is
valid while revision, policy and gate digest are unchanged.

**Findings have stable IDs.** A judge returns {"verdict":"reject","findings":[{"id":"scope-creep","text":...}]},
where each id is a rubric item declared in the skill's front matter; an undeclared id is recorded as unclassified.
A check may print lines SATELLE-FINDING <id> <text>; otherwise its finding id is the gate name and exit class.

### 12.2 Infrastructure is not a verdict

A judge quota error, a launch failure, a service reporting busy or a wait for resources gives result wait, never
reject, and counts no round. **Judges come from an ordered roster** (agents.toml [rosters]): the driver asks the
first legal entry (family different from every performer's, installed, not waiting on a reset); when it reports
quota or cannot launch, the driver records judge.unavailable with the reset time and asks the next legal entry at
once. A judge that returned a verdict is final for that round: fallback is for inability to run, not for a
different verdict. The item waits only when no legal entry remains, until the earliest reset; after a bounded wait
(default 6h) with none available the gate holds as infrastructure, naming the roster. Gate runs take a slot in a
per-host queue (default one full suite at a time); queue time is outside the timeout and the round count.

### 12.3 Faults, containment and recovery

A station's rounds is the number of rejected presentations before a fault; validate requires it on every station
whose gates can return the item, including review and the screener's station for requests (15.3). Rounds count only
real rejections. **Fault sources:** rounds exceeded, an infrastructure wait beyond its bound, refusals beyond the
limit, a tripwire hit in the control checkout, a silent hook, abandonment, an unattributable conflict, divergence,
or satelle fault. In enforce mode the item is held before its next side effect: the lease is fenced, so a running
session can no longer commit through Satelle, push or present. Only the item stops; goals and candidates that need
it wait; everything else continues (station-wide stop: question 5). The hold names a recovery role: if an agent
holds it, the driver starts a recovery session with the fault evidence and the recover skill; a person may run
satelle resume ID --evidence E. Resume rechecks the failed obligation on the current revision; it never supplies it.

### 12.4 Repeat-fault correction, without turning rejections into process work

A rejection within rounds is normal work and raises nothing. **Signature** = sha256(workflow, station, gate, sorted
finding IDs of the faulting presentation), or for other sources (workflow, station, source, cause). Counted: faults,
and observe would-refuse events only once classified true positive; unclassified events and unclassified findings
never count. When a signature reaches jidoka.repeat within jidoka.window, the kernel opens one item on the workflow
named by jidoka.correction (idempotent per open signature), linking every faulted item and its evidence. Its
acceptance requires a change at the responsible station and a regression check that replays the original input
and stops it at the source. With jidoka.correction unset, the count is reported and validate advises no-process-route.

## 13. Kaikaku

Process files (control repo .satelle/** and harness wiring in every member) change only through items on a
substrate workflow (the kaikaku pack: change → review → apply → done). Its change station is a worktree in the
control repo or a member, scope limited to process files, with gates scope, policy-validate (satelle validate --rev
<revision>), migration-preview and weakening (compares gate sets and modes per station); review adds the
constitution judge, an approval, and the owner's word when a gate is removed, weakened or demoted.

**The candidate cannot judge itself.** Process items are gated by the policy in force, and their hooks run from it
(9.2). **Apply** rebases the revision onto the control repo's current main (a conflict returns it to change with no
round; a policy that moved underneath reruns policy-validate and migration-preview), fast-forwards main, then in one
transaction migrates in-flight items and records policy = <main sha>. Two parallel process items therefore both
land, one after the other. If migration fails nothing changes and the item holds at apply with the report. Editing
or pulling .satelle/ never changes live policy; doctor reports main ahead of the applied policy as drift.

**Migration.** A changed workflow increments version and may map stations ([migrate.from.1] stations = {test =
"implement"}). For each item on it: map the station (no mapping: apply refused, naming item, station and a suggested
map); fence its lease; carry evidence whose gate digests are unchanged; run new or changed gates; keep holds.

## 14. Shared delivery and goals on Git

The release-train pack's candidate workflow (appendix A.6) composes the kernel actions:

- **select** with a trigger: the driver builds a candidate when at least min items are approved, or the oldest has
  waited max_wait. **One candidate per member main at a time**: while one is between build and land, approved
  items wait; the lock is the hub's item state, not a file.
- **merge** creates candidate/<id> from origin/main and merges each approved revision with --no-ff. If main moved
  but an item's patch is unchanged (equal git patch-id), its approval carries; a conflict returns that item to
  implement with no round, the candidate is rebuilt without it, and only the conflict resolution is re-reviewed.
- **integrate** runs the integration check on the candidate commit. On failure the existing isolation verdicts
  apply (factory/delivery.go:194-240): one failing singleton with a passing complement is a culprit, returned to
  implement with approval revoked; otherwise interaction, multiple failure or infrastructure, blaming no item.
- **replace, not idle.** A held candidate releases the lock: the driver builds the next candidate from the
  remaining approved items at once (factory/dispatch.go:71-72, which idles while a candidate is held, is replaced).
- **validate** runs each overlapping goal's objective gate by an evaluator who performed or approved none of its
  items. **land** pushes exactly the tested sha (fast-forward, or the pack's landing command, e.g. a PR merge) and
  verifies main contains it; member items move to done.

A goal holds objective text, required behaviours and coverage by item IDs. It closes only when each behaviour has a
currently approved, landed, uncancelled covering item and independent demonstration on a landed candidate (builtin
coverage). There is no waive command.

## 15. The Andon cord: operator requests

### 15.1 Requests

When work needs the operator (a decision, an approval or a person-only action) the line stops for that item only:
it enters waiting, its lease ends and a request is raised; everything else keeps moving. Policies (requests.toml)
keep the v2 modes: delegated, decision, approval and person, with answers scoped to policy, subject and revision
(G07) and person answers carrying a receipt. The agent writes a request file (appendix A.4: kind, policy, question,
why_unsettled, checked sources, evidence, options with consequences) and runs satelle ask --file F.

### 15.2 Screening

Every request first goes to the screener: an agent with role screener, of a family other than the asker's, run cold
with the request, the item, its workflow, the constitution, principles and every answer in scope. It checks, in
order: (1) not already settled by acceptance, workflow, constitution, principles or an answer in scope; (2) not
settleable by a delegated remedy or a workflow route; (3) the right kind (a decision has two or more genuine
options; an approval asks for reserved authority; an action is something only a person can do); (4) evidence and
consequences attached; (5) not a waiver of a gate or criterion (that is a process item); (6) not a duplicate and
within the per-item cap (default 3 open); (7) not an approval in disguise (one option, or a recommendation whose only
alternative is cancel or "leave held", proceeds with the recommendation). Quota, lock and service errors are waits,
never requests. Risk is rated by the stakes of the choice (spend, security, scope), not by "amends the story".

The verdict is forward, settle (citing the source; the item resumes with a delegated answer recorded as such),
return (to the asker with findings) or refuse (a waiver). Each screening is a request.screened event with screener,
family, verdict, deciding check, findings, cited sources and an input digest. If the screener cannot run, the
request is forwarded marked unscreened: the cord is never cut. In observe mode every request is forwarded, flagged
with what the screener would have done. The operator can reopen a settled or returned request; the reopening is
recorded as data for the screener's observe report, not as a fault.

### 15.3 Rounds on the cord

A request returned and raised again counts a round for the asker's station; after its rounds (default 2) the item
faults with cause andon and a person sees a held item, not another request. The screener's station has rounds too.

### 15.4 Answering

The operator answers in satelle tui (Approvals), with satelle answer REQ ANSWER, or online. At a remote hub a
person token is required and agent tokens are refused. Locally, answering requires an interactive terminal, an OS
user mapped to a person principal and no SATELLE_ITEM: attribution, not authentication, because an agent running
as the same OS user can imitate it (question 7). Goals state this limit.

## 16. Monitoring: satelle tui

satelle tui, run inside the repository (or with --hub), reads the local replica and long-polls the hub. Two views:

    satelle-2-factory  policy c03e1a  observe  hub ok  4 running  1 held  2 approvals   [Stories] Approvals  mine
    sto_1a2b3c4d  Report lease holder in status   running    implement ███████░░░░░  claude@nuc 7f3a
    sto_0b3f2d11  Doctor reports drift            held       implement ██████░░░░░░  -  unit: TestDrift
    sto_9c41a0e2  Correct process: unit repeated  approval   review    ████░░░░░░░░  req_5d1e

- **Stories:** one line per story: id, title, state (queued, running, gates, waiting with what, approval, held with
  the obligation, escaped, done), a progress bar through its workflow (the current station's index on the normal
  route over the route's length; a return moves it back) and who is working it (agent@host and session, or a
  person). Enter shows events, gate results, evidence and the log tail.
- **Approvals:** forwarded requests oldest first: kind, story, question, options and the screening summary. Enter
  shows the evidence; a key answers through satelle answer, under 15.4.

One toggle: mine (stories I raised, requests addressed to my roles) or all. The view writes nothing but answers and
classifications. satelle tui --json writes the same model as newline-delimited JSON, one frame per change
(appendix A.7); satelle status --json prints one frame. Any other monitor (a Herdr mod, the web view) wraps this
output and the answer command and never reimplements the read model.

## 17. satelle.dev and MCP

A workspace on satelle.dev holds factories; a single repository is a factory of one, so there is no second model.
For a factory hosted in a workspace, satelle.dev is its hub: it serves /v1 (commands, events, blobs) with person
and machine tokens, and satelle serve on the factory host is then only the driver. MCP tools are the same commands:
list_factories, list_stories, get_story, create_story (intake role), list_requests and answer_request (person
accounts only), status (one tui frame). Dispatch, gates and process change stay with the driver (stage 17).

## 18. CLI surface

    Setup      satelle init | install --harness LIST | member add NAME --checkout P --worktrees W
               satelle pack list | show NAME | add NAME... [--set K=V] [--dry-run]
               satelle validate [--rev REV] [--plan] | doctor [--live] [--agents] [--fix] | help [TOPIC] [--json]
               satelle policy apply REV          first apply only, a person; refused once a substrate workflow applies
    Driver     satelle serve [--hub URL] | work --hub URL [--max N]
    Operator   satelle story new FILE | goal new FILE | open ITEM | answer REQ ANSWER [--receipt]
               satelle resume ID --evidence E | cancel (ID... | --before DATE --state S) --reason R   one recorded act
               satelle escape --reason R (--item ID | --gate G | --all) [--for D] | classify EVENT (tp|fp)
    Read       satelle tui [--json] [--all] | status [ID] [--observe] [--json] | log ID | pull [--reset]
    Agent      satelle context | run NAME | commit -m M | push | attach NAME FILE | done | fault ... | ask --file F
    Harness    satelle hook HARNESS EVENT

--hub URL and --token-file PATH select a remote hub. Exit 0 success, 2 refusal or hold, 1 other failure. The v2
commands not listed are removed (appendix B). Appendix H compares Satelle with Warp Factories and OpenRig.

## 19. Proposed release contract additions

For owner approval before docs/GOALS.md changes; scenarios in appendix C. The agent is an external boundary: tests
use a fixture harness speaking a real harness's hook protocol. G09 to G12 are re-specified on Git (question 8).

| Goal | Observable outcome |
|---|---|
| G14 Dispatch without a person | With satelle serve running and no chat session, a story reaches approved; no event is a person's |
| G15 Scope holds in enforce | With scope checks in enforce, out-of-scope file-tool writes are refused; shell writes in declared checkouts are caught by tripwire and scope gate |
| G16 Gates execute their own checks | Agent-recorded results are ignored; evidence binds revision, policy and gate |
| G17 Independent judgement and recorded word | Same-family rosters refused; quota moves to the next judge with no round; agent tokens cannot answer at a hub |
| G18 Parallel stories in two members | Failures and faults stop only their story; members hold no process |
| G19 Process change is an item | Old policy and old hooks judge; two parallel process items both apply; migration is atomic |
| G20 Faults, not rejections, correct the process | Rejections within rounds raise nothing; one correction per repeated signature with finding IDs |
| G21 Harness wiring per repository | install writes only repo files; wiring from the applied revision; a crashed hook allows and is recorded |
| G22 Shared delivery on Git | Trigger and one-candidate lock; culprit isolated; a held candidate is replaced; main lands the tested sha once |
| G23 Observe never blocks; escape is a person's | Observe completes and reports; an agent cannot escape; a person's escape is recorded and raises a correction |
| G24 The Andon cord is screened and bounded | Settleable, waiver and duplicate requests never reach the operator; re-asking is round-limited |
| G25 One monitor model | satelle tui and tui --json show the same frame; answering from the view equals satelle answer |
| G26 Many machines, one hub | Two machines claim concurrently and one wins; an offline holder is fenced; divergence quarantines, never merges |
| G27 A blank kernel that leads to Jidoka | A blank install allows and records only; diagnostics name what a workflow lacks; pack add and apply run a story |

## 20. Bootstrap and build order

From stage 1, Satelle 2 development is recorded as stories in satelle-2-factory (member satelle-2 declared in
members.local.toml), and everything is in observe: nothing Satelle builds can refuse until a process item promotes
it, and hooks never fail closed (9.3). Work landed before the ledger exists is recorded later as stories with origin
bootstrap; until the driver exists (stage 7) the orchestrator session starts workers in Satelle's worktrees. satelle
policy apply is used once, for the first policy (stage 2); from stage 10 the kaikaku pack is the only policy writer.

[go] = Go verifiable by go test -race ./... with fixtures, suitable for an unattended session working from this
spec. [local] = needs real harness sessions, machines or a person on the owner's host.

1. [go] Ledger schema 3: prefixed IDs, actor kind, session and host, event hash chain; satelle story new, status
   --json; blank init. [local] init satelle-2-factory; record current work as stories.
2. [go] Policy at a revision: TOML via git show, validate on kernel.Diagnose with the new errors and advisories,
   first apply, help topics. [local] apply the factory's first policy (observe).
3. [go] Claude hook protocol, observe only: context, session.seen, would_refuse decisions, fail-open, install
   shims, --settings from the applied revision (G21 for Claude). [local] real Claude Code and Code Mode sessions.
4. [go] Worktrees and leases: worktree creation, satelle open, commit, push, done (records only), tripwire, store
   integrity (G15 in observe). [local] stories worked in worktrees.
5. [go] Check gates: detached checkout, scope and fields builtins, gate queue, evidence blobs, waits, status
   --observe, classify (G16).
6. [go] Hub and sync: /v1/events and /v1/blobs, replica, outbox, quarantine, two-process claim race (G26).
   [local] a second machine pulls and works.
7. [go] Driver: serve sweep, dispatch with a fixture harness, binding, context, re-dispatch, settle rebase, work
   loop (G14). [local] serve on the factory host launches real claude -p.
8. [go] Judge gates with fixture judges, rosters and fallback (G17). [local] a real judge of another family.
9. [go] tui model and --json frames (G25). [local] the screen, checked by the operator.
10. [go] Kaikaku: the kaikaku pack, apply transaction, migration, parallel process items (G19).
11. [local] **Exit test:** one real story from intake to approved in satelle-2-factory with no person typing a
    transition and no chat session driving. Then promote Claude hook checks and gates one process item each.
12. [go] Faults, signatures with finding IDs, corrections, recovery (G20); observe/escape scenario (G23).
13. [go] Andon requests and screening with a fixture screener (G24). [local] a real screener.
14. [go] Shared delivery: trigger, lock, merge, isolation, replacement, land, goals (G18, G22).
15. [go] Grok, pi and Cursor protocols (G21). [local] each in observe on real clients; promotion per harness only
    after its own observe evidence.
16. [local] Reference packs migrated (appendix F); pack add and apply in a blank repo (G27); exit test on
    satelle-content-test and satelle-content-factory.
17. [go] satelle.dev hosted hub and MCP, once /v1 is stable.

## 21. Open questions for the owner

1. **Format.** TOML (1.x, comments, one dependency) or JSON (stdlib)? This spec assumes TOML.
2. **Exit-test approval.** Is approval by an agent of another family enough to reach approved, or must the
   operator's word also be recorded?
3. **Principals outside substrate.** Roles are held by the hub and set by a person, not tracked. Agreed?
4. **Promotion criterion.** 10 runs over 3 items, no false positive in the last 10; does every promotion need the
   operator's word? Is an escape window of 24 hours right?
5. **Stop scope.** On a repeated fault, hold only affected items (default) or also stop the station until the
   correction lands? Threshold 2 in 14 days?
6. **Headless permissions.** May the driver run Claude Code with acceptEdits in story worktrees without OS
   isolation, given that writes outside declared checkouts are unseen (9.4)?
7. **Local person authentication.** Is OS user plus interactive terminal enough for answers, words and escapes, or
   must they go through a hub with person tokens?
8. **Existing goals.** Re-specify G09 to G12 on Git with the same outcomes; drop G13 (adopting v2.1 state), since
   v2 has no compatibility obligation?
9. **Where gates run.** Only on the serve host (one environment, one queue), or may satelle work hosts run checks?
10. **Landing.** Fast-forward main, or a pull request merge under branch protection (the id4me pack needs the latter)?
11. **Hub hosting.** Build the satelle.dev hub here or in satelle-server? Fold cmd/satelle-server-2 into serve?
12. **Packs.** Embedded in the binary, fetched from a Git URL, or both? Who owns the id4me pack?
13. **Default roster and screener.** Which harnesses and models, in which order, on this host? Is a cap of 3 open
    requests and 2 request rounds per item right?
14. **Offline edits.** Should enforce refuse file-tool writes once a lease lapses offline, as specified, or allow
    and rely on fencing at push?
