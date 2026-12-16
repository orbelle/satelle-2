# Satelle 2 specification

Status: revision 5 (revision 3 was approved by an independent reviewer of another model family, decision 1; revision 4 added sign-in (17.3) and revision 5 adds the web UI, factories at the server and MCP (17.4), with the public site as its own binary (decision 17); each needs the same approval). Where it disagrees
with other files in docs/, this is the direction and they describe the current code. docs/GOALS.md changes by a
process item approved the same way (section 19). Formats, protocol, hook detail, packs, the gap table, the module layout, the CLI listing, apply and messaging detail (M) and the full goal scenarios are in [SPEC-APPENDIX.md](SPEC-APPENDIX.md).

## 1. Purpose and non-goals

Satelle is a kernel for running coding agents in Git repositories under Jidoka and Kaikaku. It exists to make two
things cheap: **stopping abnormal work at its source** (Jidoka: a gate failure, scope breach or fault holds only
the affected item, with evidence, and a repeated fault raises a process correction) and **changing the process as
governed work** (Kaikaku: workflows, gates and skills change through an item judged by the policy in force, and
in-flight items migrate). Normal work runs without a person: a driver claims work, prepares a worktree, starts an
agent with its station's context and moves the work on when gates pass.

**Two fundamentals.** *Gates:* every move from one station to the next is gated, and a gate resolves to pass, reject or wait by a shell command,
an agent review, an approval, or a Satelle builtin (a wait is not a failure); nothing moves on a claim, and placing an
unplaced story runs no gate. *The ledger:* every act is an event in one
hash-chained ledger and state is a fold of it, so what happened is verified, not trusted. Everything else is
substrate serving these two.

**Satelle is a kernel; all configuration is substrate.** Workflows, stations, gates, skills, principles, the agent pool, launchers, judge rosters, request policies, members and modes are tracked files in the repository. Nothing about a
particular process is compiled in: the binary knows how to run a workflow, not which workflow to run. Reference
processes ship as packs of substrate files (section 4.3) that a repository copies and owns.

Operators are reached only through the Andon cord (section 15), for decisions with a price, reserved authority and
person-only actions. Approvals of pull requests, release candidates and process changes are by default given by an
agent reviewer of another model family than the author's. Operators do not claim work, bind sessions, run tests,
commit, approve, merge or type transitions.

Non-goals: 1.x compatibility; OS isolation (Level 0/1, section 3.4; section 9 says what holds without it); a
daemon on worker machines; a second scheduler beside the driver; merging divergent ledgers.

## 2. Why we are here

In 5.5 days (2026-12-10 to 12-15) Satelle 1.x closed 230 stories and cancelled 171; about 86% of the done stories
repaired the factory itself and 12% changed what a user sees. Two thirds were rejected at least once; the worst
machinery fixes took 15 to 16 rejections and 27 to 36 hours. On 12-13 the operator cancelled 155 stories, paused
every factory and set the milestone "a trustworthy factory that improves itself". Appendix K maps each cause to
its Satelle 2 response.

## 3. Kernel and substrate

### 3.1 What the kernel provides

| Mechanism | What it does |
|---|---|
| Ledger | Items (prefixed IDs), hash-chained events with actor, actor kind, session and host; content-addressed blobs |
| Hub and replicas | One writer per factory; claims serialised; machines pull a verified replica for fast reads (section 7) |
| Workflow interpreter | Stations, routes (next, return), rounds, waits, holds, modes; validate and diagnostics (section 6) |
| Leases | Exclusive, fenced claims with epochs and heartbeats; a fenced holder cannot push (hub-checked) or present |
| Gate kinds | check (named command or builtin), judge (panel from a roster), approval, word; evidence bound to revision |
| Git actions | worktree, rebase, select, merge, isolate, land: the steps a workflow composes (sections 11, 14) |
| Harness hooks | Per-repo wiring for Claude Code (incl. Code Mode), Grok, pi, Cursor; context, recording, refusals (section 9) |
| Jidoka | Faults, item-scoped holds, recovery, fault signatures and repeat counting (section 12) |
| Kaikaku | Applied policy revision, apply transaction, migration of in-flight items (section 13) |
| Andon cord | Request items, screening, answers with scope and receipts (section 15) |
| Messages | Typed, allowlisted messages between sessions as ledger events, delivered by hooks, never authority (8.4) |
| Help, packs, tui | Agent-oriented help, pack listing and copying, the monitor (sections 4, 16) |

### 3.2 What is substrate

Everything that names a process: which workflows exist, their stations and order, item kinds beyond requests,
which gates run where, commands, skills, principles, the constitution, the agent pool (harness, model, family, cost, suited-to), launchers, judge rosters,
request policies and the screener, jidoka limits and the correction workflow, members, modes and the candidate
trigger. The kernel ships no default workflow. Principals and their roles are not substrate: they are trust, held
by the hub and set by a person, so that no branch can grant itself authority (decision 3).

### 3.3 Vocabulary

| Term | Meaning |
|---|---|
| Factory | One hub plus the process in one control repo, governing one or more members. A single repo is a factory whose only member is itself. There is no other model. At the server a factory is the online connection to its members; it replaces 1.x's workspace (17.4.1). |
| Control repo / member | The repository whose .satelle/ holds the process / a repository the factory governs. |
| Hub | The one process that writes a factory's ledger: satelle serve on the factory host, or satelle-dev (satelle.dev) for a hosted factory, where people sign in (17.3, 17.4). |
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

Appendix I lists what is kept from v2 and 1.x (store, leases, fencing, request modes, diagnostics, isolation
verdicts, /v1) and what is dropped (compiled process, typed transitions, tool grants, 1.x tasks, queues, seats,
satelled, shell-string scanning, fail-closed hooks), and why.

### 3.4 Responsibility layers

The layers of docs/BRIEF.md and this spec's parts in each. No layer grants itself another's rights.

| Layer | Owns | Does not own | Here |
|---|---|---|---|
| Level 0 | Infrastructure, underlying authority, isolation | The development workflow | Forge accounts and branch protection, OS users and isolation (9.4), credential issuing, the upstream identity provider's client registration and secret (17.3), satelle.dev hosting, DNS and TLS; satelle-server-infra (17.2) |
| Level 1 | Machines, agent images, installed tools, operating environment | Production policy | Factory host and worker machines, installed harnesses (doctor --agents, --live), the installed binaries, members.local.toml, hub.local.toml, sign-in credentials (hubs.toml), token files, runtime/ |
| Level 2 | Factory configuration, workflows, roles, gates | Infrastructure authority | Tracked .satelle/ substrate (3.2) and copied packs; principal-to-role grants, held at the hub |
| Kernel | Generic enforcement and evidence mechanisms | Domain-specific decisions | Ledger, hub protocol, leases and fencing, workflow interpreter, gate kinds, Git actions, hooks, validate, the Jidoka, Kaikaku and Andon mechanisms (3.1) |
| Orchestrator | Scheduling, coordination, recovery, optimisation | Waiving obligations | The driver in satelle serve and satelle work: sweep, dispatch, gate queue, roster fallback, re-dispatch, recovery sessions, candidate trigger (8, 14); it cannot pass a gate, approve, answer, escape or apply policy |
| Agent | Assigned work, detecting faults, proposing corrections | Certifying its own success | Performers, judges, reviewer-approvers, the screener, recovery sessions; done records a revision and the gates decide (8.3, 12) |

## 4. Out of the box

### 4.1 What a blank install does

satelle init in any Git repository, empty or existing, writes:

    .satelle/satelle.toml     tracked   name = "<dir>", mode = "observe", [members.self] origin = <origin URL>
    .satelle/.gitignore       tracked   ignores runtime/ and *.local.toml
    .satelle/runtime/         local     this machine's ledger (the repo is its own hub until one is named)
    .claude/settings.json etc tracked   satelle install --harness for each harness found on PATH (section 9)

The hub mints its ID (hub_<16 hex>) and records the person running init as a person principal named after their OS
user, with roles owner, operator and intake (so the owner can raise the first stories; a ledger made before intake existed gets it with satelle principal add). No workflow, gate,
skill, agent or request policy is written and none is compiled in. With no applied policy Satelle refuses nothing.
Its hooks do exactly three things:

1. **Context.** At session start and after compaction, about 20 lines: Satelle is here with no workflow yet, what
   Jidoka and Kaikaku mean in a sentence each, and satelle help, satelle pack list and satelle validate.
2. **Recording.** Each session is recorded once (session.seen: harness, session, host, start and end HEAD, commits, files changed; written at session end, and a session silent for 6h is recorded at the next session start). No per-tool-call records; nothing is uploaded.
3. **No decision.** Nothing is refused and nothing is allowed on Satelle's authority: in observe mode a hook prints no decision (a printed "allow" would bypass the harness's own permission prompts), so the harness decides. The hooks are shims; a crash or a missing binary also gives no decision (9.3).

satelle tui shows "no workflows" and the recorded sessions. satelle doctor reports the install and suggests a pack.

### 4.2 Satelle for agents

satelle help is written for an agent reader: short topics (start, stories, workflows, gates, judges, packs, jidoka, kaikaku, andon, hooks, sync, commands), each stating what this build lacks, with mechanism, format, one complete example and the diagnostics that apply. With
it an agent can build any workflow a user describes (a docs review, a deployment promotion), not only code delivery.

### 4.3 Packs and diagnostics

satelle pack list | show NAME | add NAME... [--set KEY=VALUE] [--dry-run] copies pack files into .satelle/ (never
overwriting a file it did not write), asks the pack's declared questions (test, pull request and land commands,
judge harnesses) and prints validate --plan. Packs ship in the binary as files (embedded, also readable with satelle
pack show --files); Git URL packs come later (decision 10). A copied pack belongs to the repository; the pack version
it came from is recorded in satelle.toml and doctor reports newer versions as information, never as work. **No
default pack names the operator as approver:** pull request, release candidate and process approvals are a reviewer
agent's of another family than the author's, and the operator is reached only through the Andon cord (15.2).

Packs (appendix F): starter, jidoka-delivery, kaikaku, andon, release-train, and the reference packs
satelle-factory and id4me-factory, built from those plus what each factory needs.

**Diagnostics steer toward Jidoka and Kaikaku.** satelle validate reports errors (contradictions that stop
loading) and advisories (gaps the owner may accept: satelle advisory accept KEY --why REASON records who accepted it and why in the ledger, and validate and apply then stop repeating that advisory, counting it as accepted; an error is never accepted away). Errors and advisories come from
kernel.Diagnose, extended; there is no second route checker.

| Advisory | Raised when |
|---|---|
| no-stop-at-source | A tree-writing station's output reaches a judge or approval with no named-command check before it |
| no-return-path | A gated station's rejection can only hold, never return the item for correction |
| no-independent-check | No judge of a family other than the performer's, or an approval role held only by performers |
| no-process-route | No workflow may change .satelle/ through policy-validate and apply, or jidoka.correction names none |
| no-andon | No request policy, so agents cannot ask and will guess |
| long-reviewer | A judge roster sets session = "long", so the reviewer is not cold |

### 4.4 The first conversation

Appendix G gives a full transcript. In outline, for "make changes here planned, tested and reviewed":

1. The agent reads the hook context, runs satelle help start and satelle pack list, and asks which harnesses of another
   model family are installed (satelle doctor --agents) and which forge holds PRs.
2. satelle pack add jidoka-delivery release-train kaikaku andon --set test="go test ./..." --dry-run shows the files,
   per-station posture and advisories; the user agrees; the agent writes them on a branch; satelle validate --rev HEAD.
3. The owner runs satelle policy apply REV: the **first apply** records the policy revision and places the unplaced
   stories. It is the policy writer until the applied policy has a workflow with an apply station (kaikaku's); then it
   is refused. Until landing is automated (stages 11, 14) apply lands nothing: the person merges first, and apply
   accepts only the merged tip of the control branch, which the owner names at the first apply and the ledger
   records; a candidate cannot move it (M.1).
4. The person starts satelle serve. The agent, whose principal holds role intake, raises the first story with
   satelle story new. Everything runs in observe until a process story promotes a gate (10.2).

## 5. Repository layout

The control repo's .satelle/ holds satelle.toml (name, hub, mode, members, commands, jidoka, packs), agents.toml
(harnesses, families, rosters), gates.toml, requests.toml, constitution.md, principles/, workflows/ and skills/, all
tracked TOML or Markdown; members.local.toml and hub.local.toml are machine-local and runtime/ holds the replica,
leases, outbox, blobs, context and logs (on the hub host, the ledger). A member carries only .satelle/factory.toml
(factory and hub) and the harness shims: no workflows, skills or ledger. Hooks find the factory from SATELLE_HUB
(set by the driver), else factory.toml via git rev-parse --git-common-dir; else the session is unleased and only
recorded. Stories are Markdown with TOML front matter. Appendix A gives every file.

## 6. Workflows, stations and gates

A workflow (workflows/<name>.toml) has a name, an item kind and ID prefix, a version, a start station and stations.
A station declares: role, and who performs it (a pinned agent, or a task and risk from which the pool selects one, 8.2; a station with neither is the driver's), skill, worktree
(tree writing), scope.write and scope.deny globs, commands it may run, outputs (named attachments required to
present), gates, rounds, return (where a rejection goes), extract (where an isolated culprit item goes), action (a
kernel Git action), wait, next, terminal and mode. A hold is a state of an item, not a station.

In the kernel this extends kernel.Flow: Next stays; Failure becomes return and may name any station (the current
rule that a failure leads to a passive stop, factory/workflows.go:45-49, is removed); kernel.Check field predicates
are kept as the fields builtin; command and judge gates are added beside them, not by overloading Check.

Gates (gates.toml) have a kind, a command or builtin for checks (fields, scope, policy-validate, migration-preview,
weakening, coverage), a skill and roster for judges, a role for approvals and words, a timeout and a mode.

satelle validate refuses, with file, location, consequence and repair: undeclared routes, unreachable required
stations, an agent role no agent principal holds, a judge roster with no entry outside the performer's family, an
approval role only performers hold, a gate naming an undeclared command, a tree-writing station not followed by a scope gate, a kind prefix that is not three lowercase letters or is shared (req stays on kind request, and sto is story's prefix until that kind is redeclared), and **a station with gates and a return route but no rounds** (every gated return, approval and word gates
included; 12.3). satelle validate --plan
prints, per station, scope, commands, harness permission mode and gates.

## 7. Machines, the hub and sync

Many machines work for one factory, each with fresh state and a fast local CLI; only the hub host runs serve.

**One hub writes.** Every factory has exactly one hub: satelle serve on the factory host (pool.NewHandler over
factory.Factory, the store's flock and atomic rename as the transaction), or satelle.dev for a hosted factory
(the same /v1 protocol). satelle.toml names it (hub = URL); on a single machine with no hub named, the CLI
opens the local store directly and is its own hub. Every write is a command applied in one transaction at the hub:
story new, claim, renew, push, present, attach, fault, ask, answer, cancel, resume, escape, apply. Identity comes from
per-principal credentials (a sign-in, device or lease credential at satelle-dev, 17.3; a token file per machine in
token-file mode), never from the command body.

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

**Claims are serialised at the hub.** claim picks an eligible item, increments its epoch and records the lease under
the store's exclusive lock, so two machines can never hold the same item; the second sees it leased. Every later
command carries the epoch and a stale one is refused (factory/commands.go fence). **satelle push is a hub command:**
the hub checks the epoch and records the revision, then the client runs git push --force-with-lease=story/<id>:<last
recorded revision>. A fenced holder's push and present are refused; at fence the hub records the branch tip as the
next holder's base. A raw git push that lands anyway (in the instant after the check, or outside satelle) fails the
next recorded push's lease: that is a fault with cause diverged, and the unrecorded tip is kept as
orphan/<id>-<epoch>, never merged. Commits are local Git acts and are not fenced; they reach the branch only through a
recorded push. Leases last 300s by default (as now) and are renewed at a third of their length by whatever supervises
the agent (8.2); an interactive session's hooks renew once a third has elapsed (one call, 1s budget).

**Offline**, a machine can read its replica (shown with its age), commit in a worktree, run named commands (advisory),
and keep editing under its lease until the cached expiry. It cannot claim, push, present, ask, answer, raise stories,
apply policy or renew. Hook observations (would-refuse, tripwire hits, session.seen) go to the outbox with the lease
epoch and are pushed by the next command that reaches the hub; the hub records them as late, and as stale if the epoch
has been fenced. When a lease lapses offline, enforce mode refuses further file-tool writes in that worktree; on
reconnection unpushed commits are kept as the branch orphan/<id>-<epoch> and recorded, never merged.

**Divergence is detected, not merged.** The hub has an ID, hub_<16 hex>, minted at init. A replica whose hub ID differs, or whose
hash at its own sequence differs from the hub's (a restored backup, a second hub), is quarantined: that machine
refuses commands and does not flush its outbox until a person runs satelle pull --reset, which archives the old
replica with its outbox and records replica.diverged at the hub with both heads; archived observations are evidence
on that event, never merged as events. A story branch whose origin tip is not a descendant of the recorded
revision is a fault with cause diverged. A machine whose fetched policy revision differs from the hub's does not
claim until it has fetched.

Appendix D gives the protocol; appendix B what is reused from pool/ and store.go.

## 8. The driver

### 8.1 satelle serve and satelle work

The authority is the driver. satelle serve runs on the factory host outside any chat session, as a user service or
in a terminal, and survives the sessions it starts. It is the hub (unless the hub is satelle.dev, when serve is
only the driver) and runs a sweep every 5s and on every hub event:

1. **Agent stations.** For each eligible item (not held, not leased, its station is an agent station, within the selected agent's max_parallel) it claims a lease, prepares the worktree and launches the agent (8.2).
2. **Driver stations.** Stations without an agent (gates, rebase, select, merge, integrate, land) run in the
   per-host gate queue (12.2).
3. **Waits.** Typed waits (a judge's quota reset, a request, a candidate, a gate queue slot) are revisited.
4. **Expired leases.** Re-dispatched once with the log tail in context; a second lapse is a fault (abandoned).
5. **Candidates.** The release trigger and lock (section 14).

satelle work --hub URL runs the same loop on another machine for agent stations only (worker.Once's claim, renew,
fence and run, without the adapter executable). A person starts and stops it; leases it held lapse and are
re-dispatched. Gates and candidates run only on the serve host, so evidence has one environment (decision 9).

### 8.2 Dispatch, binding and context

For a worktree station the driver ensures the item's worktree under the member's declared worktree root:
git -C <checkout> worktree add <worktrees>/sto_1a2b3c4d -b story/sto_1a2b3c4d origin/main, recording the base. It
writes the context to runtime/context/<item>-<epoch>.md and starts the selected agent through its launcher there with
SATELLE_ITEM, SATELLE_EPOCH and SATELLE_HUB, the harness settings from the applied policy revision (9.2), and
output to runtime/logs/<item>-<epoch>.log. It renews the lease while the child lives.

Satelle binds the session it started: the first hook event from the lease's worktree during the lease records the
session ID, and other sessions there are refused writes (observe: recorded). Environment variables are a
cross-check only. satelle open ITEM starts an interactive harness under a lease for a person to steer. Until a
hook binds the session, a local command records the session named by SATELLE_SESSION in its environment, if any.

**Agent selection.** agents.toml stays the visible file but declares a pool: per agent a harness, model, family, cost,
suited-to task types and the highest risk it may take. A station declares its task type and risk. At dispatch Satelle
selects by the declared rule (suited, risk allowed, installed, family constraint, under max_parallel, then cheapest, then least recently used; the other-family rule applies to judges and approvers only)
and records agent.selected with the candidates, the choice and why; a station may pin an agent (A.1).

**Launchers are substrate.** agents.toml declares how a session starts: in a terminal manager (Herdr's hc run, so the
operator can attach to the session and restart it) or headless, the fallback when no manager is present or it fails.
Reviews stay cold by default: a fresh session whose prompt and context Satelle builds from rubric, item, diff and
evidence. A long-running reviewer is allowed but weaker (validate advises long-reviewer). The exact prompt and context given to
every judge are evidence with the verdict (12.1).

The context, also the initial prompt, holds the constitution, principles named by the station or skill, the skill, the
item (title, intent, acceptance), scope and commands, findings from the last failed presentation, open requests and
the agent commands. It has a situation (fresh, rework, resume, recovery, post-compaction) selecting what is repeated.

### 8.3 Agent commands

They act on the lease found from the working directory:

| Command | Effect |
|---|---|
| satelle context | Print the station context again. |
| satelle run NAME | Run a named command from the station's list; advisory evidence, not gate evidence. |
| satelle commit -m MSG | Check staged paths against scope, then commit on the item branch (local; not fenced). |
| satelle push | Hub-checked against the epoch, then push the item branch, and only it, with --force-with-lease. |
| satelle attach NAME FILE | Store a named attachment (station outputs). |
| satelle done | Present: require a clean, pushed worktree, record HEAD as the revision, and return at once. The driver runs the gates; the session may end. |
| satelle fault --cause C --evidence E | Report an abnormality, including "satelle is wrong"; holds the item (enforce) or records it (observe). |
| satelle ask --file F | Raise an Andon request (section 15); the item waits and the session may end. |

Agents have no escape command (10.3).

### 8.4 Messages between sessions

Typed messages (satelle msg send, msg list) are ledger events, msg.sent and msg.delivered, so they replicate with the
ledger and need no keystrokes into a terminal. The hub accepts only allowlisted senders: the driver to any leased
item, a leased agent to its own item's next lease (delivered to any later epoch of to_item), a person to any item, and other pairs only where substrate
[messaging] allows (from_role, to_role, kind). **A performer never messages a judge, reviewer, screener or another
workflow's member** (G17, G28). Kinds are a closed list. Hooks deliver unread messages at the next
turn (SessionStart, after compaction, UserPromptSubmit, satelle context) inside a frame marked authority none;
msg.delivered records the hand-over, not compliance. **A peer's message is never authority:** none advances a station,
passes or waives a gate, widens scope, answers a request or changes a lease (M.2).

## 9. Hooks and what they can enforce

### 9.1 What each hook sees

A hook sees one tool invocation's declared input, never the files that invocation then writes. satelle install
--harness claude,grok,pi,cursor writes only repository files: it merges into existing settings, keeps unrelated
keys, refuses targets under the user's home configuration and refuses to replace a registration it did not write.

Appendix E gives, per harness, what the pre-action hook sees and its after-action point: shell text and Code Mode's JavaScript source are seen, the paths they write are not (but tool calls a Code Mode script makes through the harness reach hooks again under their usual names: Write, Bash, and so on). doctor --live confirms field names per harness version.
Hooks do not parse shell or JavaScript for meaning. So **pre-action refusal covers file-tool writes only** (in Code Mode too): no lease,
outside scope, into .satelle/ or the runtime, into another checkout, or from an unbound session. Shell writes and a Code Mode script's own direct filesystem writes are caught after the fact, as below, or not at all.

### 9.2 Wiring comes from the applied policy

The tracked wiring files are shims that run satelle hook <harness> <event>; every decision is made by the binary
from the applied policy revision (git show <policy>:.satelle/...), never from files in the worktree. Where the
harness takes a settings path at launch (Claude Code --settings), the driver passes runtime/harness/<policy>/
generated from the applied revision. Elsewhere the driver writes the applied wiring into the worktree when it
creates it, scope denies those paths, and the tripwire reports any difference. A process item's own edits to wiring are therefore inert until apply: the sto_572e7f33 hole closed for hooks. The ledger keeps a copy of the applied workflows for placement and the frame only; live decisions read git show at the revision. A leased session that produces no
hook events within its first minute is a fault with cause hook-silent.

### 9.3 One fail-open rule

**A hook never blocks by failing.** Only an explicit refusal, in enforce mode, blocks. A missing binary, a crash,
a timeout or an unreadable policy gives no refusal and is recorded: by the next satelle hook run, which drains the gap log, and by doctor. A checkout with no runtime/ ledger cannot record a gap. Per harness (appendix E): Claude Code refuses only by permissionDecision deny with exit 0 and never exit 2;
Grok has failClosed false; pi's extension allows on spawn error, a 2s timeout or unparsable output; Cursor proceeds
on command failure.

The checks that do not depend on interception are the backstop for what lands: the scope gate on base..revision,
done's clean pushed worktree, live policy by git show, land's check of the tested sha, and store integrity. A
crashed hook loses refusals, not the correctness of a landed revision. **Three claims depend on a live hook** and
lapse while it is dead: refusing a second session's writes in a leased worktree (8.2, G14; hook-silent covers only a
hook silent from the first minute), refusing file-tool writes after a lease lapses offline (7; a PreToolUse
decision), and holding the item on a control-checkout tripwire hit (9.5; the tripwire is the after-action hook).
Goals state them as hook-dependent.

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

Writes by shell, or directly by a Code Mode script, **outside every declared checkout** (home, other repositories) are seen by nothing
Satelle runs. Only OS isolation stops them; the prototype has none (decision 11). Goals do not claim otherwise.

### 9.5 Refusal

An enforce refusal says what was refused, why and what to do instead. After jidoka.refusals refusals in one lease,
or a control-checkout tripwire hit, the item is held (cause scope or control) and the worktree kept as evidence.

### 9.6 Auto mode and harness permissions

Claude Code auto mode blocks actions a workflow legitimately needs; 1.x answered with a user-level union of prose
scanned from skills and scripts (unbounded, cross-repository, stale). Satelle 2 generates permissions **only from
the applied policy revision's stations and their named commands**, never from prose or scripts. For Claude: narrow
permissions.allow and permissions.deny in the repository's .claude/settings.json, a Satelle-owned marked key set
with a manifest (A.9); and the autoMode block (environment, allow, soft_deny, hard_deny, each led by "$defaults"),
which Claude's classifier reads only from user, managed or --settings configuration and ignores in project settings, passed inline with --settings on every session Satelle launches.
Satelle never edits user-level settings. Rules are regenerated on policy apply (a pending revision generates
nothing), removed on uninstall by manifest match only, and bounded (40 allow entries, 8 KB of prose; apply fails
naming the station). Nothing is merged across repositories. The fixed never-list is not derived from policy: force push (also +refspec); pushing main (permissions.deny and hard_deny, unconditional: landing merges a pull request, never pushes main); merging into main at a station that names the command (soft_deny prose, since a permission rule cannot name a station); bypassing branch protection; production targets and
unnamed deploys; deleting remotes or cloud resources; secrets; approving as a person. A station command matching the never-list fails generation, naming the station. Project permissions.allow takes effect only once the user has trusted the workspace (deny applies at once), so allow entries are inert in an untrusted checkout; doctor says so. Other harnesses (A.9): agy
permissions, Cursor if verified; Grok and pi **none**, so the pre-action hook alone refuses the never-list there.
doctor reports, per declared station command, would-allow, would-prompt or blocked with the deciding rule, and
whether a session started outside Satelle sees the rules (it does not; doctor prints the snippet, edits nothing).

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

satelle escape --reason R (--item ID | --gate G | --all) [--for 24h] requires a person principal: a person token at a
remote hub, or locally an interactive terminal on the hub host, an OS user mapped to a person and no SATELLE_ITEM,
which is attribution, not authentication (15.4): an agent running as that OS user can imitate it. It switches the
scope to observe for the window, records actor, scope, reason and revision, and opens a correction (signature
escape:<scope>). A gate escape is the operator's word that the gate is defective, not a waiver of an item's
acceptance; it reverts at the end of the window unless a process item demotes the gate. Agents report "Satelle is in
the way" with satelle fault --cause satelle; they cannot switch enforcement off.

If satelle cannot run, hooks already allow (9.3). Work done without it (commits, pushes, a main move) is recorded as
untracked at the next run; escaped and untracked items rerun skipped enforce gates on the current revision.

## 11. Item lifecycle on Git

Using jidoka-delivery (A.3: backlog → plan → code → unit → pr → approval, rework to code): satelle story new
story.md creates sto_<8 hex> in backlog (a file already raised is refused, A.2) and runs its story-shape gate at once from stage 5, so a malformed story is held (observe: flagged) before any worktree exists. Before any policy is applied (or when the applied policy has no
workflow for the item's kind) a story is recorded **unplaced**, with no station, and the next policy apply places it at its workflow's start: the named workflow, else the member's default_workflow, else the only workflow of the kind, and only one whose commands the member declares; no gate runs at placement; this includes stories recorded with origin bootstrap (20); acceptance is frozen and changing it needs a superseding story. The
planner attaches a plan; the developer commits in the story worktree at code and presents; unit runs the named
checks on the clean revision. **The pr station rebases** the branch onto the member's current main (kernel action
rebase), records that as the base, reruns the checks on the new revision and opens or updates the story's pull
request with the pack's pr command; a conflict returns the item to code with the conflict output and counts no
round. At approval a judge and a reviewer agent of another family than the author's see base..revision on a current
base; the approval binds the exact revision and is posted to the pull request under the reviewer agent's own forge
identity, which branch protection counts. A new commit invalidates it. Any rejection returns the item to code
(rework) with findings, within rounds. Approval is not landing: story pull requests land only through a release
candidate (14), merged by the landing step, never by a person.

Each item with a worktree station owns one worktree and branch, so many run at once within max_parallel; leases are
per item, so a hold never blocks another item. doctor --fix removes worktrees of done or cancelled items.

## 12. Gates, evidence and Jidoka

### 12.1 Gate kinds and evidence

| Kind | Who acts | Passes when |
|---|---|---|
| check | The driver runs a named command or builtin in a clean detached checkout of the revision | exit 0 within the timeout |
| judge | The driver launches the panel read-only with rubric, item, diff and evidence; never the performer's conversation | each verdict is valid JSON and the combine rule holds |
| approval | A principal with the role, distinct from every performer; by default a reviewer agent of another family | it approves the exact revision |
| word | A person principal with the role | it answers after the item entered the station |

Evidence is separate from the verdict and stored as a blob (a judge's includes the exact prompt and context it was given, named by digest in the verdict); a result event names item, station, gate, revision,
base, policy, gate digest, actor and actor kind, command, exit, queue time and run time (appendix A.5). Evidence is
valid while revision, policy and gate digest are unchanged.

**Reviewer scope by round.** A first review may raise any finding. From the second round on a reviewer may only verify
its earlier findings and report defects the rework introduced; a new finding in code the rework left unchanged
becomes a follow-up story and is not another round (S03 took three rounds, each with new findings in old code). The
review skill says so, the driver gives the reviewer its earlier findings and the rework diff, and each finding carries
a scope (earlier, introduced, unchanged) that an unchanged finding cannot reject on. The verdict carries no paths, so the
driver drops unchanged findings itself, spends no round when none remain, and opens the follow-up story itself. Default packs' approval station
carries this rule (A.3).

**Findings have stable IDs.** A judge returns {"verdict":"reject","findings":[{"id":"scope-creep","text":...}]},
where each id is a rubric item declared in the skill's front matter; an undeclared id is recorded as unclassified.
A check may print lines SATELLE-FINDING <id> <text>; otherwise its finding id is the gate name and exit class.

### 12.2 Infrastructure is not a verdict

A judge quota error, a launch failure, a service reporting busy or a wait for resources gives result wait, never
reject, and counts no round. **Judges come from an ordered roster** (agents.toml [rosters]): the driver asks the first
legal entry (family different from every performer's, installed, not waiting on a reset); when it reports quota or
cannot launch, the driver records judge.unavailable with the reset time and asks the next legal entry at once. A
returned verdict is final for the round: fallback is for inability to run. The item waits only when no legal entry
remains, until the earliest reset; after a bounded wait (default 6h) with none available the gate holds as
infrastructure, naming the roster. Gate runs take a slot in a per-host queue (default one full suite at a time); queue
time is outside the timeout and the round count.

### 12.3 Faults, containment and recovery

A station's rounds is the number of rejected presentations before a fault; validate requires it on every station whose
gates can return the item, including approval and the screener's station for requests (15.3). Rounds count only real
rejections. **Fault sources:** rounds exceeded, an infrastructure wait beyond its bound, refusals beyond the limit, a
tripwire hit in the control checkout, a silent hook, abandonment, an unattributable conflict, divergence, or satelle
fault. In enforce mode the item is held before its next side effect: the lease is fenced, so a running session can no
longer push or present. Only the item stops; goals and candidates that need it wait; everything else continues (no
station-wide stop: decision 7). The hold names a recovery role: if an agent holds it, the driver starts a recovery
session with the fault evidence and the recover skill; a person may run satelle resume ID --evidence E. Resume
rechecks the failed obligation on the current revision; it never supplies it.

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
substrate workflow (the kaikaku pack: change → review → apply → done; a substrate workflow is any workflow with a station whose action is apply). Its change station is a worktree in the
control repo or a member, scope limited to process files, with gates scope, policy-validate (satelle validate --rev
<revision>), migration-preview and weakening (compares gate sets and modes per station); review adds the
constitution judge and an approval by a reviewer agent of another family than the author's; when weakening finds a
gate removed, weakened or demoted, a second reviewer of another family must also approve. No operator by default.

**The candidate cannot judge itself.** Process items are gated by the policy in force, and their hooks run from it
(9.2). **Apply** rebases the revision onto the control repo's current main (a conflict returns it to change with no
round; a policy that moved underneath reruns policy-validate and migration-preview), lands it on main with the land
command (a pull request merge), then in one transaction migrates in-flight items and records policy = <main sha>. Two
parallel process items therefore both land, one after the other. If migration fails nothing changes and the item holds
at apply with the report. Editing or pulling .satelle/ never changes live policy; doctor reports main ahead of the
applied policy as drift. Once a policy is applied, intake checks members, and the monitor shows the factory name and
mode, from the applied revision, never from the working tree.

**Migration.** A changed workflow increments version (apply refuses a changed workflow at the same version) and may
map stations ([migrate.from.1] stations = {test = "code"}). Until migration is built (stage 10), apply refuses any change to a workflow with items in flight (also removing a station an active item stands on, or changing the prefix of a kind with items), the removal of a member with items in flight, and dropping a command an
in-flight item's workflow needs from its member. Placement (named, member default or sole workflow) never puts a
member on a workflow whose commands, station or gate, it does not declare; such a waiting story stays unplaced. A
finished item keeps its last placement as history and is not read against later workflow versions. For each item on it: map the station (no mapping: apply refused, naming item, station and a suggested
map); fence its lease; carry evidence whose gate digests are unchanged; run new or changed gates; keep holds.

## 14. Shared delivery and goals on Git

The release-train pack (A.6) runs one shared release item per member main: approved-prs → merge-candidate →
integration-tests → release, composing the kernel actions:

- **select** at approved-prs, with a trigger: a fresh candidate is built when at least min stories are approved, or
  the oldest has waited max_wait. **One candidate per member main at a time**; the lock is the hub's item state. A
  rebuild after an extraction and a replacement for a held candidate are built at once from what remains, even below
  min (min and max_wait govern only a fresh candidate).
- **merge** at merge-candidate creates candidate/<id> from origin/main and merges each approved revision with --no-ff.
  If main moved but an item's patch is unchanged (equal git patch-id), its approval carries; a conflict returns that
  item to code with no round and the candidate is rebuilt without it.
- **isolate** at integration-tests runs the integration check on the candidate commit. On failure the existing
  isolation verdicts apply (factory/delivery.go:194-240). **Extract failure:** a failing singleton with a passing
  complement is a culprit, returned to code with approval revoked, and the candidate returns to merge-candidate to be
  rebuilt from the remaining stories and retested before release; evidence of the old commit does not carry.
  Interaction, multiple failure or infrastructure blames no story: the candidate holds, releases the lock and is
  replaced at once from the other approved stories (factory/dispatch.go:71-72's idling is removed).
- **land** at release: a reviewer agent of another family than the stories' authors approves the tested candidate (no
  operator). The land command opens the release pull request candidate/<id> → main, the driver posts the reviewer's
  approval to it, and the land command merges it under branch protection as the landing identity, closing the story
  pull requests it carries. The kernel verifies that main contains the tested sha with its tree; if main moved, the
  candidate is rebuilt. Items move to done.

A goal (release-train's goal workflow) holds objective text, required behaviours and coverage by item IDs. It closes
only when each behaviour has a currently approved, landed, uncancelled covering item and an objective gate passed on a
landed candidate by an evaluator who performed or approved none of its items. There is no waive command.

## 15. The Andon cord: operator requests

### 15.1 Requests

When work needs the operator (a decision, an approval or a person-only action) the line stops for that item only: it
enters waiting, its lease ends and a request is raised; everything else keeps moving. Policies (requests.toml) keep
the v2 modes: delegated, decision, approval and person, with answers scoped to policy, subject and revision (G07) and
person answers carrying a receipt. **Default posture** (starter, jidoka-delivery and andon packs): the cord reaches
the operator only for a decision with a price (spend, security, an outward-facing or irreversible act, a change to
frozen acceptance), reserved authority, or a person-only action; whatever a ruling, the workflow or the screener can
settle is settled without the operator ([screening] forward, A.4). The agent raises a request file (A.4) with satelle
ask --file F.

### 15.2 Screening

Every request first goes to the screener: an agent with role screener, of a family other than the asker's, run cold
with the request, the item, its workflow, the constitution, principles and every answer in scope. It checks, in order:
(1) not already settled by acceptance, workflow, constitution, principles or an answer in scope; (2) not settleable by
a delegated remedy or a workflow route; (3) forwardable (a decision with two or more genuine options and a price;
reserved authority; an action only a person can do; anything else is settled with the recommendation); (4) evidence
and consequences attached; (5) not a waiver of a gate or criterion (that is a process item); (6) not a duplicate and
within the per-item cap (default 3 open); (7) not an approval in disguise (one option, or a recommendation whose only
alternative is cancel or "leave held", proceeds with the recommendation). Quota, lock and service errors are waits,
never requests. Risk is rated by the stakes (spend, security, scope), not by "amends the story".

The verdict is forward, settle (citing the source; the item resumes with a delegated answer recorded as such), return
(to the asker with findings) or refuse (a waiver). Each screening is a request.screened event with screener, family,
verdict, deciding check, findings, cited sources and an input digest. If the screener cannot run, the request is
forwarded marked unscreened: the cord is never cut. In observe mode every request is forwarded, flagged with what the
screener would have done. A reopened settled or returned request is data for the screener's observe report, not a
fault.

### 15.3 Rounds on the cord

A request returned and raised again counts a round for the asker's station; after its rounds (default 2) the item
faults with cause andon and a person sees a held item, not another request. The screener's station has rounds too.

### 15.4 Answering

The operator answers in satelle tui (Approvals), with satelle answer REQ ANSWER, or online. At a remote hub a
person token is required and agent tokens are refused. Locally, answering requires an interactive terminal, an OS
user mapped to a person principal and no SATELLE_ITEM: attribution, not authentication, because an agent running
as the same OS user can imitate it (decision 12). Goals state this limit.

## 16. Monitoring: satelle tui

satelle tui, run inside the repository (or with --hub), reads the local replica (or serve) and long-polls the hub. Sessions run in attachable terminals where a terminal manager exists, and tui is where the operator monitors them (satelle open attaches). Two
views (example in A.7):

- **Stories:** one line per story: id, title, state (queued, running, gates, waiting with what, approval, held with
  the obligation, escaped, done; cancelled for a cancelled item, and queued for an unplaced one), a progress bar through its workflow (the current station's index on the normal
  route over the route's length; a return moves it back) and who is working it (agent@host and session, or a
  person). Enter shows events, gate results, evidence and the log tail.
- **Approvals:** forwarded requests oldest first: kind, story, question, options and the screening summary. Enter
  shows the evidence; a key answers through satelle answer, under 15.4.

One toggle: mine (stories I raised, requests to my roles) or all. The view writes only answers and classifications.
satelle tui --json writes the same model as NDJSON, a frame per change (A.7); status --json prints one. Any other
monitor (a Herdr mod, the satelle.dev web UI) wraps this output and the answer command, never its own read model.
The tui is the local activity and schedule view; the web UI shows the same frame on a factory's home page and adds
what the tui leaves out: the whole story list, item detail and ledger history (17.4.3).

## 17. Servers, the monorepo and releases

**Naming** (owner decision, December 2026: "the naming of the services can revert to satelle-hub and satelle-server.
Once v1 is parked, can rename v2"). Satelle 2 has two components: the hub (satelle-hub, the internal ledger writer)
and the server (satelle-server, the authenticated service with sign-in, the hub protocol, the signed-in web UI and
MCP). The public pages are a third, stateless binary, the site (satelle-site; decision 17). The server's
binary, command directory, image and settings are still called satelle-dev in this repository and in this document; a
later story renames them satelle-server. Hosted names that would collide with 1.x, which still owns satelle-server
(its Fly app, repository and image), use an interim name with a 2 until 1.x is parked, and are renamed then.

### 17.1 Two servers and the site, one repository

The CLI, both servers and the public site live in this repository (one Go module), sharing the ledger, protocol,
policy and frame packages, so a protocol change lands and is tested once (1.x replicated them in satelle-server).
cmd/satelle-server-2 is folded into the two servers below.

- **satelle serve, the local service** (successor of 1.x satelled, a subcommand of the satelle binary): the local
  hub, the driver (8.1), and the data source for satelle tui; it shows this host's members, stories and agent
  progress and takes the fold and long-poll load off the CLI. It is **not required on a single machine**: the CLI
  alone opens the local store and does everything except unattended work (dispatch, gate runs after done, timed
  sweeps of waits and leases, the candidate trigger), which runs only while serve runs. With several machines,
  serve runs on the factory host.
- **satelle-site, the public site** (its own binary, decision 17): landing, product and docs pages generated from
  the satelle help topics at build time, and a sign-in link to the server. Public and stateless: no secrets, no
  database, no sessions, no cookies. Its own Fly app (satelle-2-site) and its own lightweight workflow (build, link
  check, page render check, deploy on land), so a public-page change never restarts the hub. Final domain
  satelle.dev (17.4.2).
- **satelle-dev, the server** (its own binary; renamed satelle-server after v1 is parked; final domain
  app.satelle.dev, v2.satelle.dev until then): a minimal signed-out page pointing to the site and sign-in,
  authentication (person accounts signed in through the upstream identity provider, the CLI OAuth and device login,
  device and lease credentials; 17.3), the /account pages, factories at the server, the web UI
  (the tui frame model, 16, plus the story list, item detail and ledger history), story and ledger push and pull
  between machines (the /v1 hub of a hosted factory; serve is then only the driver), and MCP for Satelle (17.4.5:
  list_factories, list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests and
  create_story with role intake). It never dispatches, runs gates or changes process. There are no workspaces: a
  single repository is a factory of one, so there is no second model (17.4.1).

Appendix J gives the packages and binaries; a test keeps server-only packages out of satelle and the driver, gate and
hook packages out of satelle-dev, and everything but web/assets and the rendered help topics out of satelle-site.
Each binary is a separate artifact with its own release identity (satelle on the module tags v2.x.y, satelle-dev on
satelle-dev/vX.Y.Z, satelle-site on satelle-site/vX.Y.Z; version stamp, changelog, digest). /v1 carries a protocol
version; an incompatible major is refused with the reason, and CI runs each binary against the other at this commit
and at its last release.

### 17.2 Infrastructure stays a separate factory

satelle-server-infra remains its own repository and factory: its authority (cloud, DNS, TLS, deploy credentials) is
Level 0. It may join the one Satelle factory as a member only when Satelle demonstrably separates agents by
workflow (its own workflow, roles, principals and credentials; G28 passing) and: enforce is promoted, with observe
evidence, for the infra workflow's scope checks, approvals and principal checks; its credentials and principal token
exist only on the infra station's host, for its principal (not under the product agents' OS user, which needs the
Level 0/1 separation the prototype lacks, decision 11); and the forge grants product agent identities no access.

### 17.3 Sign-in, accounts and machine credentials

A person signs in to a hosted hub with `satelle login` and never handles a token file. Authentication is a hub and
CLI concern: the kernel, the ledger schema and the existing /v1 commands do not change (sign-in adds hub
administration endpoints beside them: grants, invitations, members, init); a principal and its roles stay on the
ledger (kernel.Principal), and the hub only decides which principal a bearer is.

**One public surface** (owner decision, December 2026: "the hub can move internal, if not already, and comms transport
through satelle-2-server"). satelle-dev, the server (satelle-2-server to the owner), is the only public surface of a
hosted factory: every client request (sync, status, tui, login) goes to it, it authenticates the bearer and then
serves the hub protocol, and the hub is not exposed on its own. Today the hub is embedded in the server's process (one
writer per factory); if it is ever split into its own process, it listens only on the private network and accepts
requests only from the server. satelle hub serve with token files remains for local and self-hosted use and is never
the hosted surface. The hosted image and the hosted Fly app are the server's, not a hub's.

**What 1.x does (read from orbelle/satelle and orbelle/satelle-server, December 2026).** satelle.dev is an OAuth
*protected resource*, not an authorization server: it serves no authorize, token or authorization-server metadata
endpoint (internal/web/web.go:88-129), and its /.well-known/oauth-protected-resource/api names the upstream identity
provider, WorkOS, as authorization server plus the CLI's public client id (internal/web/signin.go:132-152,
internal/config/config.go:36-43, docs/deploy.md:74). The 1.x CLI reads that document, fetches the provider's RFC 8414
metadata, runs PKCE S256 with a loopback callback on 127.0.0.1 (default port 53682), sends resource=<base>/api and
scope "openid email profile offline_access", and stores the provider's access and refresh tokens in
$XDG_CONFIG_HOME/satelle/credentials.toml (internal/hosted/discovery.go:37-85, oauth.go:109-232,
credstore.go:79-88, cmd_login.go:16-66). satelle.dev verifies those JWTs against the provider's JWKS (RS256 or
ES256) and requires the aud claim to include <base>/api, matched exactly (internal/auth/verifier.go:141-201, cmd/satelle-server/main.go:153);
it maps (namespace, subject) to a user that only a browser sign-in creates (internal/tenancy/tenancy.go:77-162,
internal/auth/auth.go:101-113). The tokens satelle.dev mints itself (PATs, session and agent tokens) are opaque and
checked by hash in its own Postgres (internal/auth/tokens.go:21-30, 146-159, 284-297); no introspection endpoint
exists. So no second service can verify a satelle.dev-minted token, and a provider token is verifiable by anyone
holding the provider's public keys but is bound to satelle.dev's audience.

**Shapes compared.**

| Shape | What it needs in the live 1.x server | Verdict |
|---|---|---|
| A. satelle-dev is public, with sign-in built in: its own OAuth authorization server for the CLI and an OIDC relying party of an upstream OpenID Connect provider (Clerk for the hosted deployment), with its own client registration there | Nothing | **Chosen** |
| B. The hub stays private; satelle.dev authenticates and routes to it | New proxy routes, a principal-forwarding contract, a trust channel between the two servers, and per-factory membership in 1.x | Rejected: changes production, couples the hub's availability to 1.x, and is discarded when 1.x is replaced |
| C. The hub is a protected resource naming satelle.dev as authorization server | satelle.dev would have to become an authorization server (authorize, token, metadata, client registration, published keys or introspection) | Rejected: the largest change to production |
| C'. The hub is a protected resource naming WorkOS directly, as satelle.dev does | Nothing in 1.x; WorkOS must mint access tokens whose aud is the hub's resource, which the code cannot show | Rejected as the base: an external unknown on the critical path, no immediate revocation, and device, lease and invitation credentials need hub-minted tokens anyway |

Because the 2.x CLI discovers the authorization server from the hub's protected-resource metadata, as 1.x does, the
choice is invisible to the client: a later hub could name another authorization server without a client change.

**Where it lives.** satelle-dev is a second binary in this repository (cmd/satelle-dev, Appendix J), not its own
repository, because it embeds the hub: the /v1 handler, protocol, replica client and ledger packages are shared, a
protocol change is one commit tested against both binaries (17.1), and a second repository would replicate them, the
1.x mistake. Its release identity is separate (satelle-dev/vX.Y.Z). Its deploy authority stays with
satelle-server-infra (17.2). Its first version does only sign-in, a landing page and the hub of one factory (the landing page later moves to the site and the server keeps a signed-out page, 17.4.2).

**Upstream identity.** satelle-dev is an OIDC relying party with a confidential client (authorization code, PKCE S256,
a fresh authentication asked for with max_age=0 and prompt=login, ID token checked for issuer, audience = client id,
signature, expiry, nonce and freshness), as satelle.dev's browser sign-in is (internal/auth/browser.go:76-183).
Freshness is auth_time not before the sign-in started; for a provider whose ID token carries no auth_time, as Clerk's
does not, story 01c sets the rule. Every upstream sign-in carries a fresh random state that is single-use on the
server (10-minute expiry) and bound to the browser by a flow cookie (HttpOnly, Secure, SameSite=Lax,
Path=/auth/callback) holding the state and PKCE verifier; the callback refuses a missing, mismatched, expired or
replayed state before it exchanges the code, as 1.x does (browser.go:126-151, internal/web/signin.go:53-82), and
refuses a callback iss other than the issuer, or a missing one when discovery advertises
authorization_response_iss_parameter_supported (RFC 9207 section 2.4; story 01c). The
browser session that sign-in starts is a cookie (HttpOnly, Secure, SameSite=Lax). Browser pages that change state
(invitation redemption, device approval and denial) act only on POST with a CSRF token tied to that session and an
Origin header equal to <base>; a GET never binds, approves, denies or spends.

**Accounts and the provider.** Accounts are keyed on (namespace, subject): the namespace names one provider instance
and the subject is that instance's stable user id. The hosted deployment signs in through **Clerk** (owner decision,
December 2026: "I will switch to Clerk for authentication"): satelle-dev is an OAuth application of the owner's Clerk
production instance, under the namespace clerk. 1.x signs in through WorkOS, so no identity is shared with
satelle.dev: a person's 1.x account is another (namespace, subject), and nothing carries over by identity. What can
match across them is a verified email, which is how the owner is bound (below) and how an optional import of 1.x
workspaces matches people (story 09, now superseded by 17.4.1 and 17.4.7). The code is provider-neutral: a self-hosted satelle-dev names any OIDC issuer
that meets the provider requirements below. Changing provider, or Clerk instance, means a new namespace on a new
volume (or a migration story): nobody carries over, and each person is bound again by owner email or invitation.
Configuration: SATELLE_DEV_BASE_URL, SATELLE_DEV_OIDC_ISSUER, SATELLE_DEV_OIDC_CLIENT_ID, SATELLE_DEV_OIDC_NAMESPACE
and SATELLE_DEV_OWNER_EMAIL with SATELLE_DEV_OWNER_PRINCIPAL are plain settings; SATELLE_DEV_OIDC_CLIENT_SECRET is the
only secret. Registering the client (redirect URI <base>/auth/callback) and placing the secret are Level 0;
docs/HOSTING.md gives the Clerk steps.

**Provider requirements.** Any OpenID Connect provider serves satelle-dev if it offers all of these; nothing else
about the provider is assumed, so the provider can change again without a redesign:

1. Discovery at <issuer>/.well-known/openid-configuration whose issuer equals SATELLE_DEV_OIDC_ISSUER character for
   character (a trailing slash counts), naming authorization_endpoint, token_endpoint and jwks_uri.
2. A confidential client for satelle-dev: a client id and secret accepted by HTTP Basic at the token endpoint
   (client_secret_basic), the authorization code flow with PKCE S256, and the exact redirect URI <base>/auth/callback.
3. The scopes openid, email and profile, with an ID token in the token response; satelle-dev calls no userinfo
   endpoint and keeps no provider access or refresh token.
4. ID tokens signed RS256 (an RSA key of 2048 bits or more) or ES256 (P-256), whose kid names a key at jwks_uri,
   carrying iss, aud (containing the client id; azp equal to it when aud has several), exp, iat, the nonce sent, a stable
   sub that is never reassigned, email and email_verified (true or "true"). Without a verified email nobody can be
   bound as owner.
5. A fresh authentication on every sign-in: the provider honours max_age=0 or prompt=login. auth_time is checked when
   the provider issues it (story 01c covers one that does not).
6. Nothing else: consent screens, logout, refresh tokens, organisations and userinfo are not used.

**Endpoints.** <base> is an origin (scheme, host, optional port; no path). A factory's resource is <base>/v1 (and,
with many factories, <base>/f/<factory>/v1); its protected-resource metadata is at the RFC 9728 well-known URI, formed
by inserting /.well-known/oauth-protected-resource between the origin and the resource's path
(<base>/.well-known/oauth-protected-resource/v1, later <base>/.well-known/oauth-protected-resource/f/<factory>/v1),
and the CLI computes it from the hub URL by that rule. GET / (landing page; the signed-out page once the site serves the public pages, 17.4.2) and /healthz; the protected-resource
metadata ({resource, authorization_servers: [<base>], satelle_client_id: "satelle-cli"}, the document shape the 1.x
client reads); GET /.well-known/oauth-authorization-server (issuer <base>, authorization, token, revocation and device
authorization endpoints, S256 only); GET /oauth/authorize (response_type=code; public client satelle-cli; a non-empty
state, returned unchanged to the loopback callback, where the CLI requires exact equality; a redirect_uri accepted
only when it parses with scheme http, host the literal IP 127.0.0.1, a numeric port, path exactly /callback and no
userinfo, query or fragment; PKCE S256 and resource = the factory's resource required), which starts the upstream
sign-in and returns at GET /auth/callback; POST /oauth/token (authorization_code, refresh_token, device_code and
token exchange grants; a code redeems only with the client_id, redirect_uri and resource of its authorization
request; every successful response also carries principal, the principal the grant acts as, or for a pending owner on a
hub awaiting its owner the configured owner principal, so the CLI can key the entry before /v1 serves); POST /oauth/revoke; the /device and /invite code-entry pages (no secret ever travels in a URL); and /v1. Every token
satelle-dev issues is opaque (a prefix and 32 random bytes), stored as its SHA-256 with its grant (account, principal,
factory, kind person, device or lease, host label, created, last used, expiry), so revocation is immediate and no
signing key exists. Access tokens last 1h; refresh tokens rotate and lapse after 30 days unused; presenting a rotated
refresh token revokes its whole grant.

**From account to principal.** satelle-dev holds bindings (account to principal, per factory) outside the ledger, so
identities and emails never replicate. A binding is made in one of three ways. *Owner:* while no owner is bound,
satelle-dev refuses to start if SATELLE_DEV_OWNER_EMAIL or SATELLE_DEV_OWNER_PRINCIPAL is empty. The first sign-in
whose verified email equals SATELLE_DEV_OWNER_EMAIL (compared case-insensitively) binds to SATELLE_DEV_OWNER_PRINCIPAL,
but on a ledger only if that principal is a person with role owner there (otherwise nothing binds and the refusal is
logged); once an owner is bound the settings never bind anyone again. On an empty volume (the emptiness check ignores
/data/auth/) the bound owner is pending: /v1 answers 503 awaiting owner on every route but seed and init, which
accept only the pending owner (401 without a valid bearer, 403 for any other account). The owner seeds (satelle hub
seed URL, with the sign-in credential; the archive carries no tokens/ directory, and the hub instead requires
SATELLE_DEV_OWNER_PRINCIPAL to be a person with role owner on the seeded ledger) or starts blank (satelle hub init
URL); either command then joins the checkout in sign-in mode. This replaces SATELLE_SEED_TOKEN. *Invitation:* a
person with role owner runs satelle hub invite PRINCIPAL (adding the principal and roles on the ledger as principal add
does) and receives a one-time code (32 random bytes, valid 7 days, stored hashed) with the page <base>/invite. The code
never travels in a URL: satelle login URL --invite CODE completes an ordinary sign-in (the code is not sent to
/oauth/authorize) and then redeems the code in the body of a POST authenticated with the new access token; in a
browser the person signs in, opens <base>/invite and enters the code in a form posted as above. Redemption binds the
signed-in account and spends the code; it is refused with 409 when the principal is already bound to an account or
the account to another principal of the factory. *Removal:*
satelle hub members ls and rm. A signed-in account bound to no principal of a factory gets 403 "not a member of this
factory" and reads nothing. A person holds at most one principal per factory; agent principals are never bound to a
browser sign-in.

**CLI.** satelle login [URL] [--invite CODE] [--device [--as PRINCIPAL]] [--no-browser] runs discovery, PKCE and the loopback callback
as 1.x does; URL defaults to this checkout's hub. Like hub join, it refuses a non-HTTPS URL other than loopback and
takes --ca for a private CA. The credential goes to $XDG_CONFIG_HOME/satelle/hubs.toml (mode 0600; not 1.x's
credentials.toml, which a 1.x binary on the same machine also writes), one entry per (resource, principal) holding the
grant kind (person or device), the tokens and their expiry; the principal is the one the token response names. A sign-in writes the entry for the principal the hub
bound; login --device --as P writes P's entry; neither touches another entry, so one host holds a person's sign-in
and a device grant per agent principal side by side. A command acting as principal P (the driver for each agent it
runs, or --actor P) uses the (resource, P) entry and refuses when there is none. A command with no acting principal
chooses only from what hubs.toml stores: the one entry of grant kind person for that resource when there is exactly
one; otherwise the resource's only entry when it has exactly one (a headless box holding one device grant, for an
agent such as worker or for a person); otherwise it refuses, naming the entries. In a control checkout not yet joined,
login also joins when the hub serves a ledger: hub.local.toml records the URL with auth = "login" and no token file;
against a hub awaiting its owner, login only stores the credential. satelle logout [URL] [--as PRINCIPAL] revokes that
entry's grant at the hub and deletes the entry; satelle whoami prints the principal and roles. For a remote hub the
CLI uses, in order: SATELLE_TOKEN_FILE (a lease credential from the driver), the sign-in credential, then
hub.local.toml's token file. On 401 it refreshes once under an exclusive lock on the sibling file hubs.toml.lock (never on hubs.toml, which
a rotation replaces by rename), first re-reading the entry and using a pair another process already rotated, persists the rotation and retries, long polls included.

**Machines and agents.** A headless machine signs in with satelle login URL --device (RFC 8628): it prints a code and
<base>/device; a person signs in in any browser, sees the host label and the principal asked for, and approves. A
person may approve a device for their own principal; only a person with role owner may approve one for an agent
principal; nobody, an owner included, approves one for another person. The device keeps a refresh grant in its
hubs.toml entry; satelle hub grants ls and rm are for persons only (an agent or lease credential gets 403): an owner
lists and revokes any grant of the factory, any other person only their own; revocation takes effect at the next
request. The driver (serve or work) holds one device grant per agent principal it
runs and, at dispatch, exchanges it for a lease credential scoped to that principal, item and epoch, expiring with the
lease and renewed with it, written to runtime/credentials/ (mode 0600) and passed as SATELLE_TOKEN_FILE. A person's
sign-in is never passed to an agent session. This narrows what a leaked token can do; it does not remove the
attribution limit of decision 12, since a session running as the person's OS user can read hubs.toml (OS isolation is
Level 0, decision 11).

**Token-file mode.** satelle hub serve (the satelle binary) keeps today's token files (hub token add, rm, ls; the seed
token) for local hubs and self-hosted hubs without an identity provider, unchanged. satelle-dev accepts token files
only when started with --token-files, for the transition of an existing volume and as an owner's break-glass; the
default is off once every machine uses sign-in.

**Self-hosting.** Either satelle hub serve with token files, or satelle-dev with any OIDC provider; nothing in either
depends on satelle.dev.

**Many factories.** One satelle-dev service serves many factories: one authorization server and one callback URL for
all, a factory addressed as <base>/f/<factory>/v1 with its own resource and protected-resource metadata (the RFC 9728
rule above), and accounts, bindings, grants and invitations in one Postgres database. Every CLI grant names
one factory's resource and is refused at any other (an MCP grant names the factories its person chose, 17.4.5): a person runs satelle login once per factory per machine (each a
fresh sign-in at the provider, which satelle-dev asks for), hubs.toml holds one entry per factory,
and revoking or leaking one factory's grant leaves the others untouched. There is no workspace (17.4.1): the server lists the factories an account is bound in, and a
factory role stays on that factory's ledger. Each factory's ledger stays
a single-writer store with its own lock; moving the ledger into Postgres is a separate design. The first version
serves one factory at <base>/v1 with its account records in files under /data/auth/ (never replicated), so the
current one-app-per-factory deploy keeps working; the path form and Postgres arrive together.

**Replacing satelle-server.** satelle-dev runs beside satelle.dev on its own host name and signs in through Clerk, not
1.x's WorkOS. It grows the web UI, factories at the server and MCP (17.4). 1.x identities do not carry over (another provider,
other subjects); an optional import (story 09, now superseded by 17.4.1 and 17.4.7) reads satelle-server's workspaces and members from a read-only export
and attaches them to a satelle-dev account only when it signs in with the same verified email, and the owner may drop
it instead. satelle.dev's DNS moves when 1.x clients are retired. At no step does the live 1.x server change; its
WorkOS client and secrets are left alone.

The stories that deliver this are in docs/stories-login/.

### 17.4 Web and MCP

This section designs the server's web pages, the factory as the server sees it, the online story and ledger UI, and
the MCP server. It is delivered by docs/stories-web/. The web and MCP read the factory's ledger from its hub, and every
write goes through the same hub commands as the CLI. The factory and ledger changes this design needs are few and
named where they arise: one new owner command, story.import, for 1.x stories (17.4.7); member origins kept in the
applied policy (17.4.1); and a cached verified snapshot at the hub (17.4.3). No web or MCP change adds a way to move
an item.

**Owner decisions** (December 2026), quoted:

- "The server should support redesigned landing pages (satelle.dev), rename workspaces to factories, online story
  ledger UI (updates/migrated from satelle v1) and mcp."
- Earlier: "a workspace is the online / mcp connection to a or multiple repos. If contains a factory that is the
  central repo for the workspace." Now renamed: a factory is the online connection to one or more repositories (its
  members), and the factory's control repository is central.
- "Recording the story ledger in the hub is also important to enable the self improving factory, both substrate and
  binary development." So the web UI and MCP read the factory's ledger from the hub, never a copy of their own.
- 2026-12-16: "Need to choose if the web service and authenticated service(s) should be different binaries. Noting,
  that the split (may) creates a efficient change channel." Decided as decision 17: the public site is its own
  stateless binary and Fly app; the server keeps everything that needs sign-in or the hub (17.4.2).
- The TUI is the local activity and schedule view; the web UI handles large story lists (1.x had 700+ stories) and
  history.
- Managed Postgres and the rename to satelle-server come after the owner has validated the service and 1.x
  features have moved over. So this design works on the current single-volume store first and names what changes
  with Postgres (17.4.8).

**Rules that hold for everything below.**

1. One read model. The web UI and MCP read the hub's folded snapshot through the frame package (Appendix J), the
   same model satelle tui, status --json, story list --json and show --json print. They keep no store of their own.
2. One write path. A web or MCP write is a hub command (POST /v1/command's handler, called in-process) applied in
   one transaction at the hub. The hub checks the acting principal's roles exactly as it does for the CLI. Each write
   is a ledger event naming its principal.
3. Nothing bypasses gates. No web page or MCP tool moves an item between stations, passes, waives or reruns a gate,
   approves a revision, changes acceptance, applies policy, escapes, or edits members, principals or grants. Those
   stay with the driver, the CLI and process items (sections 6, 10, 13). The owner's rule (16 December 2026), quoted:
   "The transition from eg. state/step 1 -> 2 via a gate, is controlled by the satelle kernel. The agent does NOT,
   CANNOT change/move a story's status/stage." The same holds for every web page and MCP tool: each only calls an
   existing hub command that the acting principal's grant and roles authorise, and never records a station change
   itself. Where a command places or releases an item (story.new placing at the start, unpark), the kernel does it
   inside that command, exactly as for the CLI.
4. Read access is membership. A signed-in account bound to a principal of a factory reads all of that factory's
   ledger and the blobs its events cite (as every principal can through /v1 today, docs/HOSTING.md). An account bound
   to none gets 403 "not a member of this factory" and reads nothing.

#### 17.4.1 The factory at the server (workspace is retired)

**What 1.x has** (orbelle/satelle-server): a user has a personal workspace and may join team workspaces, with roles
admin, contributor and viewer (internal/tenancy/tenancy.go). A workspace holds projects; a project is one
repository's item store, binds repositories, and holds item summaries and hash-chained ledgers per item
(internal/items, internal/ledger). A workspace nominates one intake project, where a story raised through MCP goes;
without one it refuses stories. Agents are workspace tokens granted projects.

**What a factory is at the server.** A factory is one hub ledger and the process in one control repository,
governing one or more members (3.3). At the server it has:

| Part | Where it lives | Notes |
|---|---|---|
| Slug | Server configuration | Names the factory in URLs and MCP. Today the one factory's slug is the plain setting SATELLE_DEV_FACTORY (default: the applied policy's name). With many factories it is set when the factory is created and never changes. Lower case letters, digits and hyphens, at most 63. |
| Ledger | The hub (embedded today) | One writer, hash-chained events, blobs. The only source of stories, events, gate results and evidence. |
| Members | The applied policy ([members] in satelle.toml) | Each a repository with its origin. The control repository is the member that holds .satelle/. Members change only by a process item (section 13), never from the web or MCP. Origins are kept in the ledger's applied policy (below), since satelle-dev has no checkout. |
| Principals and roles | The ledger (kernel.Principal) | owner, operator, intake and the roles the policy names. Set by a person with satelle principal add or hub invite. |
| Bindings | Server, outside the ledger | Account to principal, per factory (17.3). |
| Grants | Server, outside the ledger | CLI sign-in, device and lease grants (17.3) and MCP grants (17.4.5). |
| Intake | The ledger | A story raised online is a story.new on this factory's ledger, for a member the applied policy declares (17.4.6). There is no separate intake project. |

**Member origins in the applied policy.** Today factory.AppliedPolicy (factory/types.go) keeps Members as member
name to default workflow and drops kernel.Member.Origin, and satelle-dev has no Git checkout to read it from. The
policy.apply fold therefore also records Origins (member name to origin), with any userinfo (user:token@) stripped
before it is stored. The field is omitted when empty (omitempty on a nil map), so a snapshot sealed before it existed
encodes to the same bytes and its integrity digest still holds; no trialSeal-style exception is needed, and a test
proves an old sealed state.json opens unchanged. A factory whose applied policy predates the field shows each origin
as "not recorded (applied before origins were kept)", with no host and no forge link, until the next policy.apply
fills it. Story 02 makes this change.

**No grouping above the factory.** The server lists the factories an account is bound in. It has no workspace,
team or account-level container: a single repository is a factory of one, and a person who works in several
factories is bound in each. Creating a factory stays Level 0 today (one volume, claimed by the owner's sign-in,
story 04 of docs/stories-login/); with many factories the server operator creates one and names its owner email
(story 08 of docs/stories-login/, read with this section).

**1.x roles map to ledger roles.** viewer is any bound principal (binding is read access); contributor is a person
with role intake (and operator where the factory wants them to answer requests); admin is owner. No server role
grants a factory role.

**Effects of the rename.**

| Surface | Before | After |
|---|---|---|
| Vocabulary | "workspace-hosted factory", "a workspace holds factories" (3.3, 7, 17.1, 17.3) | "hosted factory"; the word workspace is used only for 1.x |
| CLI | satelle 2 has no workspace command; hubs.toml is keyed by resource | Unchanged. No command is renamed |
| Server routes | /f/<factory>/v1 planned with many factories (17.3) | Every factory page and API lives under /f/<factory>/ now (17.4.3); /v1 stays for the one factory until the path form arrives |
| MCP | 1.x: list_workspaces, list_projects, a project or workspace argument | list_factories, list_members, a factory argument on every tool (17.4.5) |
| 1.x migration | Story 09 of docs/stories-login/ imports workspaces and memberships | 1.x workspaces become factories by hand (one per 1.x workspace that the owner keeps); people are invited to them (story 03); 1.x stories are imported into a factory's ledger (17.4.7) |

#### 17.4.2 Public pages: the site, a separate binary

The public site is its own binary, cmd/satelle-site, not part of the server (decision 17). It is public and
stateless: no secrets, no database, no sessions and no cookies. It serves server-rendered HTML with no build step in
the browser, no third-party scripts, a strict Content-Security-Policy, and every page works without JavaScript (a
little script only copies commands). It reuses the 1.x design tokens (satelle-server docs/satelle-design-system.md:
fonts, colours, light and dark) so satelle.dev looks the same when its DNS moves to the site. Its final domain is
satelle.dev; until v1 is parked it is served on its own Fly app's host (01b), and satelle.dev's DNS moves to it at
cutover.

| Path | Page | Content |
|---|---|---|
| / | Landing | What Satelle does in two sentences (gates and the ledger; Jidoka and Kaikaku in one line each); the install command with a copy button; the MCP URL (<server>/mcp) for an AI client; a Sign in link to the server; links to Product, Docs and GitHub |
| /product | Product | How a factory works: members, workflows, stations and gates, the ledger, the Andon cord, satelle tui for local activity and the web for lists and history; what changed from 1.x |
| /docs, /docs/<topic> | Docs | The satelle help topics (help/), generated at build time from the same text satelle help prints, so there is one source; links to the repository's docs/ (RUN.md, HOSTING.md, SPEC.md) |

The site knows the server's base URL only as start configuration (SATELLE_SITE_SERVER_URL), checked at start by the
rule server.Base applies to SATELLE_DEV_BASE_URL (server/server.go): an origin only (scheme, host, optional port; no
userinfo, path, query or fragment), https unless the host is a loopback IP (http://127.0.0.1 for tests), a trailing
/ stripped. A missing or malformed value stops the site, naming the setting, so <server>/sign-in and <server>/mcp
are always well formed. Its Sign in link is <server>/sign-in. It never reads a cookie, so it cannot show who is
signed in; the server does that. The site runs its own standard-library listener (net/http), not the hub's, and
answers GET /healthz with 200 for Fly's health check; it imports nothing under hub/ or server/ (Appendix J).

**Shared assets.** The CSS, the design tokens, fonts and the layout template partials (header, footer) live in one
package (web/assets, Appendix J) that both binaries embed, so the site and the server's signed-in pages look the
same and change in one commit. The package holds no handler, no session and no secret.

**The site's own workflow.** The site is delivered through its own lightweight factory workflow, separate from
delivery (build, link check, page render check, deploy on land), so a public-page change ships without restarting
the hub or waiting behind the server's review. The workflow is substrate, added by a process item (section 13).

**The server's signed-out pages.** The server (cmd/satelle-dev, renamed satelle-server after v1 is parked; final
domain app.satelle.dev, v2.satelle.dev until then) keeps only what needs its state.
It links the site through SATELLE_DEV_SITE_URL, which is optional: unset (a
self-hosted satelle-dev with no separate site) the server shows no site link, never an empty href; set, it is checked
at start by the same origin rule as SATELLE_DEV_BASE_URL, and a malformed value stops the server, naming the setting.

| Path | Page | Content |
|---|---|---|
| / | Signed out | One line on what this server is, a link to the site, and Sign in; a signed-in browser is sent to /f |
| /sign-in | Sign in | Redirects to /auth/login with a return path (next), checked as below; the callback returns there |
| /sign-out | Sign out | POST only, with the session's CSRF token and Origin = <base>: revokes the browser session (the session record, not only the cookie), clears satelle_session and redirects to /. A GET shows a one-button confirmation form and changes nothing |
| /f | Your factories | Each factory the account is bound in: slug, your principal and roles, counts from its frame. An account bound in none sees how to be invited (owner: satelle hub invite) |
| /account/connections | Your connections | The account's grants that a person manages: MCP grants (client name and id, factories, scope, created, last used) and CLI and device grants (host label, created, last used); each has Revoke, a POST with CSRF and Origin checks after a confirmation page. Revoking takes effect at the next call (17.4.5) |

Header: the factory switcher, Connections and Sign out. Footer: server version, source link. The /device and /invite
pages (17.3) use the same layout. Every page sends the security headers server/web already sets.

**The sign-in return path.** One validator in server/auth/signin.go checks next, and it runs on every route that
takes one: /sign-in, /auth/login (so calling /auth/login?next=... directly cannot skip /sign-in's check) and again
on the flow record's next before Callback redirects. A next is kept only when it is a path on this origin (it starts
with exactly one /, is not //, /\ or a scheme or host, and has no backslash or control character) and its path is
one of the app's return pages: /, /f and /f/..., /device, /invite, and /account/...; a query is kept, a fragment is
not. Every other path, including /sign-in, /sign-out, /auth/..., /oauth/..., /mcp, /v1/... and /.well-known/..., is
replaced by the default, /f (/ until story 02 adds /f), so a return path cannot loop back into sign-in or chain into
an OAuth authorization.

**Cookies and the same-site boundary.** satelle_session and satelle_flow stay host-only: Set-Cookie carries no
Domain attribute (as server/auth/signin.go sets them today), never .satelle.dev, with Secure, HttpOnly and
SameSite=Lax. satelle.dev and app.satelle.dev are different origins but the same site (one registrable domain,
satelle.dev), so SameSite=Lax does not stop a form on satelle.dev from posting to app.satelle.dev with the server's
cookie attached. Origin = <base> and the session's CSRF token are therefore what refuse such a post, and every
state-changing route of the server requires both. The __Host- cookie prefix, which would also stop a sibling host
from setting a cookie for app.satelle.dev, is a later hardening: it renames satelle_session (signing everyone out
once) and cannot apply to satelle_flow, whose Path is /auth/callback.

**Cutover.** When v1 is parked the server moves from v2.satelle.dev to app.satelle.dev and the site takes
satelle.dev (story 01b). Every setting that names a host moves in the same step: the server's SATELLE_DEV_BASE_URL
becomes https://app.satelle.dev (every Origin check, the Clerk redirect_uri, and the OAuth and MCP issuer and
resource derive from it), its SATELLE_DEV_SITE_URL becomes https://satelle.dev, the upstream (Clerk) redirect URI
becomes https://app.satelle.dev/auth/callback, and the site's SATELLE_SITE_SERVER_URL becomes
https://app.satelle.dev. The issuer and resource change with the base (server/auth/oauth.go: Resource is
<base>/v1), so the plan says whether CLI credentials and MCP grants issued under v2.satelle.dev keep working and,
where not, how people are told to sign in again (satelle login) and reconnect their AI clients.

#### 17.4.3 The story and ledger UI

All pages below need a browser session bound to a principal of the factory (rule 4).

| Path | Page |
|---|---|
| /f/<factory> | Factory home: the activity frame, as satelle tui shows it (A.7): in progress, held with reasons, approvals waiting, the next five queued, counts. Refreshes by long poll (25 s) with JavaScript, by a reload link without |
| /f/<factory>/stories | Story list |
| /f/<factory>/stories/<id> | Item detail |
| /f/<factory>/stories/<id>/events | The item's ledger events |
| /f/<factory>/ledger | The factory's ledger, every event, by sequence |
| /f/<factory>/ledger.jsonl?after=N | The canonical events (the /v1/events envelope, Appendix D), for independent verification |
| /f/<factory>/blobs/<sha256> | A blob cited by one of the factory's events (17.4.4) |
| /f/<factory>/approvals | Forwarded requests, oldest first, with screening (as tui Approvals) |
| /f/<factory>/members | Members from the applied policy (name, origin, which is the control repository), and principals with roles; owners also see which principals are bound (never an email) |

**Story list, for thousands of items.** The list is a page of item summaries from frame.List, a new model in the
frame package that story list --json also prints:

- Filters, all in the query string so a filtered list is a shareable link: state, station, member, kind, tag,
  category, raised by, mine (raised by me, or held by my principal), text in the title, and an id prefix.
- States are one vocabulary, defined once in frame (frame.States) and used by frame.List, satelle story list --state,
  satelle show --json and the web: queued (placed, not started), unplaced (no station yet), running, gates, waiting,
  held, parked, done, cancelled. Each story has exactly one. parked is a hold whose obligation is parked, and held is
  every other hold, as frame.Count already splits them. Today three lists disagree: cmd/satelle/stories.go
  storyStates accepts approval and escaped, which no fold produces; cmd/satelle/show.go showState has unplaced and
  parked; frame.Story folds unplaced into queued and parked into held. Story 03 replaces all three with frame.States.
  Approvals are requests, not a story state: they have their own page and a count on the home page.
- Counts per state for the current filter, shown as chips that apply the state filter.
- Sort by last activity (default, newest first), by id, or by raised time.
- Paging by an opaque cursor (sort key and id), 50 rows by default and at most 200. A cursor stays valid while items
  are added, so no row is shown twice or skipped across pages.
- Each row: id, title, member, state, station, progress through the route, round and rejections, who holds it,
  last activity.
- ?format=json returns the same page as JSON (the MCP list_items result).

The hub already folds the whole ledger into its snapshot, but today hub.Server calls Factory.Snapshot on every
request (hub/server.go), which re-reads and decodes state.json, recomputes the integrity digest and re-verifies every
event hash (factory/store.go). At 10,000 stories and 100,000 events that alone exceeds the page target. So the server
keeps one **cached verified snapshot** in memory: built and fully verified at start, replaced after each write the
server's own hub applies (it is the one writer), and compared with disk by state.json's file identity and modification
time (the check the /v1/events long poll already makes). After each of its own writes the server records the
identity and time it just wrote, so a steady-state read never re-reads the file; for its own writes only the newly
appended events are verified against the cached head. An external change (identity or time differing from the
server's own last write: a restore, a hand edit, another process) is never trusted incrementally: the server
re-reads state.json and runs the full check a store open runs (ledger.Verify over every event and checkIntegrity)
before it replaces the cache. If that check fails the cache is not replaced: pages show the last verified snapshot
marked stale with the fault, and writes fail at the store's own verification, as they do today. The reason is
that the integrity digest (integrityOf, factory/store.go) hashes the head and the folded state with Events cleared,
so an historical event whose evidence was edited on disk, its stored hash left as it was, is caught only by
ledger.Verify recomputing every hash; verifying only the events after the cached head would load it as verified. Web pages, MCP tools and /v1 reads use the cache; writes still go through the store
lock, which reads and verifies as today. Beside it the server keeps a sorted index of summaries, updated from each
event it appends, so a page reads only the rows it shows.
Target: with 10,000 stories in a fixture ledger, the first page and any filtered page render in under 200 ms of
server time on the CI runner.

**Item detail** (frame.Item, the model satelle show --json prints):

- Header: id, title, kind, member, workflow and its version, state, station, the route with the current station
  marked, who holds the lease (agent or person, host, session) and until when.
- The whole story body (the item's body field, which holds its sections as the story shape names them: intent or
  description, acceptance criteria and the rest), rendered from Markdown with raw HTML removed.
- Acceptance criteria AC1, AC2, ... as numbered at placement.
- Stations visited, in order: for each presentation the revision and base, the round, and each gate result (kind,
  mode, result, cause, findings with their ids and scope, queue and run time, the judge's verdict and the prompt and
  context digests), each with a link to its evidence blob.
- A hold: station, obligation, reason, recovery role. Waits with their cause and reset time. Would-refuse events.
- Requests raised on the item, with screening verdict, answer and who answered.
- The story branch and revision, linked to the member's forge only when its origin parses to a host on a fixed
  allowlist (github.com, gitlab.com, dev.azure.com, bitbucket.org) and an owner/repository path; the link is built
  as an https:// URL from those parts, never by linking the origin string. Otherwise the branch and revision are
  plain text.
- Actions the viewer may take (17.4.6), and none they may not.

**Ledger and its verification.** Event pages show, per event: sequence, time, actor and actor kind, host, session,
op, item, station, epoch, evidence digest, the previous hash and the event's hash. They page by sequence (100 per
page) and filter by op, actor and item. Verification has three parts:

1. The server checks the whole chain when it opens the store (story 04 adds this where the store does not already)
   and links each append to the head. The ledger page shows "chain verified from 1 to N, head H" with the time of the last full check.
2. Verify now (a GET that changes nothing, at most once a minute per session) recomputes every hash from the first
   event to the head and reports the first sequence whose hash or previous hash does not match, or that all match.
3. Independent check: anyone bound can download ledger.jsonl and recompute it, and the head on the page equals
   ledger.head in satelle status --json on any replica pulled to the same sequence, since the CLI verifies the chain
   on every pull (section 7). The page says so and shows the command.

#### 17.4.4 Attachments and evidence

Today a factory's ledger cites content-addressed blobs: gate evidence (command output, judge prompt, context and
verdict), hold evidence, and uploaded policy trees. Named attachments (satelle attach NAME FILE, station outputs,
8.3) are listed by name with every version when that verb is built; until then the detail page lists the evidence
blobs its events cite.

- A blob is served only when an event of that factory cites it, so a digest cannot be used to probe for blobs.
  "Cites" is defined by structure, never by scanning text. frame.Cited extracts digests only from named fields of
  known operations, each a whole field whose value is exactly sha256:<64 hex>: gate.result (its output when the
  output is a blob digest, and each judge review's prompt, context and verdict digests), train.step evidence and
  output, and each of its results' output and judge review digests (factory/train.go TrainStep, factory/checks.go
  CheckResult, as for gate.result), policy.apply tree, story.import history and attachments (17.4.7), and attachment.added once named attachments
  exist. A new blob-bearing operation is added to that list by the story that adds it, with a test. Free text (park
  and unpark reasons, story.cancel and story.close why, request questions and answers, receipts, classify, hold
  evidence written by a person) never cites: a sha256:... string typed there grants nothing. Today's only extractor,
  the regular expression over the whole evidence string in cmd/satelle/show.go (blobRef), must not be reused for
  access; story 05 moves show --json to frame.Cited too.
- An item's blobs (the item page's list and MCP get_attachment) are those cited by that item's own events, by the
  same rule.
- It is served as text/plain (UTF-8) or as a download (Content-Disposition: attachment) with nosniff and a sandbox
  CSP. It is never served as HTML. Markdown is rendered inside the item page, with raw HTML removed, links kept only
  for http, https and mailto (javascript:, data: and vbscript: are dropped), and images allowed only from the server
  itself: the item page's CSP has img-src 'self', so a story body cannot load a third-party tracking image.
- Bodies over 256 KiB are not shown inline; the page links the download.

#### 17.4.5 The MCP server

**Transport.** MCP over streamable HTTP at <base>/mcp: JSON-RPC requests by POST, answered as JSON or as an SSE
stream; GET answers 405 (no server-initiated stream yet). The server is stateless between calls (no session
needed). It checks the Origin header when one is sent and the MCP-Protocol-Version header. Tool results are JSON
text; a refusal is a tool result with isError and the reason, as in 1.x.

**Authorization**, per the MCP authorization specification (revision 2025-11-25), using the server's own OAuth
authorization server (17.3):

- /mcp is a protected resource. A request without a valid bearer gets 401 with WWW-Authenticate: Bearer
  resource_metadata="<base>/.well-known/oauth-protected-resource/mcp" and the scope it needs. The Origin header,
  when sent, must equal <base> (SATELLE_DEV_MCP_ORIGINS may add others); any other is refused with 403.
- Protected-resource metadata (RFC 9728) at that address: resource <base>/mcp, authorization_servers [<base>],
  scopes_supported ["satelle.read", "satelle.write"].
- The authorization-server metadata adds client_id_metadata_document_supported (a client id that is an HTTPS URL
  naming its metadata document) and a registration_endpoint (RFC 7591 dynamic registration, for clients that use
  it). Both make public clients only (token_endpoint_auth_method none, no secret), with grant types
  authorization_code and refresh_token only, and redirect URIs that are exact HTTPS URLs or loopback
  (http://127.0.0.1, http://[::1] or http://localhost, any port, RFC 8252 section 7.3). Registrations are
  rate-limited per source address, capped in number and expire after 30 days unused. satelle-cli and its rules
  (17.3) are unchanged.
- **Client ID Metadata Documents are fetched defensively**, since the server makes an outbound request to a URL a
  stranger chose, from a host on Fly's private network (fdaa::/16):
  1. The client_id must be an https URL with a non-empty path other than /, no userinfo, no fragment, no query, no
     dot segments, and a host name, not an IP literal. Anything else is refused before any fetch.
  2. The fetch resolves the host itself and dials only global unicast addresses: loopback, RFC 1918, carrier-grade
     NAT (100.64.0.0/10), link-local (169.254.0.0/16, fe80::/10), unique local (fc00::/7, which covers fdaa::/16),
     multicast, unspecified and documentation ranges are refused at dial time (a dialer Control check, so DNS
     rebinding between check and connect is closed). The check unmaps an IPv4-mapped IPv6 address first
     (netip.Addr.Unmap), so ::ffff:127.0.0.1 and ::ffff:169.254.169.254 are refused as their IPv4 forms are. No redirects are followed. The whole fetch has a 5 s timeout
     and the body a 64 KiB cap; a larger, slower or non-JSON answer is refused.
  3. The document must be a JSON object whose client_id equals the fetched URL character for character,
     token_endpoint_auth_method none, grant_types a subset of authorization_code and refresh_token, and every
     redirect_uri meeting the rule above; client_name, when given, is shown as text only, marked unverified.
     Documents are cached for at most one hour, honouring a shorter Cache-Control.
- /oauth/authorize requires PKCE S256 and resource = <base>/mcp (RFC 8707). A client_id that is unknown, fails the
  rules above, or a redirect_uri that is not exactly one the client declares, is answered 400 with an error page and
  never redirected (RFC 6749 section 4.1.2.1). After the upstream sign-in a consent page names the client (its name
  and redirect host, marked unverified), lists the factories the account is bound in with a checkbox each, and the
  scope (read, or read and write). The pending consent is bound to the browser session that started it, single use
  and expires after 10 minutes. It acts only on POST with the session's CSRF token and Origin = <base>; a POST that
  ticks no factory, or a factory the account is not bound in, is refused and issues nothing.
- The grant is of kind mcp. It belongs to the account and names the factories it reaches and the scope. Access
  tokens last 1 h; refresh tokens rotate and lapse after 30 days unused, as for the CLI. Tokens are opaque and stored
  as digests. /oauth/token checks resource = <base>/mcp on both the authorization_code and the refresh_token grant,
  and a refresh never widens the scope or the factories. A token whose resource is <base>/mcp is refused at /v1,
  and a /v1 token is refused at /mcp. /mcp accepts only an Authorization: Bearer token of kind mcp; a browser
  session cookie is ignored there, so a page cannot ride a signed-in browser into /mcp.
- A tool that needs satelle.write called with a satelle.read token is answered HTTP 403 with WWW-Authenticate:
  Bearer error="insufficient_scope", scope="satelle.read satelle.write",
  resource_metadata="<base>/.well-known/oauth-protected-resource/mcp", so a compliant client can ask the person to
  consent again (step-up). A refusal by role (no intake, not bound) stays a tool result with isError, since new
  consent cannot fix it.
- An MCP grant is listed by satelle hub grants ls (the owner sees all of a factory's, a person their own) and on
  /account/connections (17.4.2), and is revoked there or with hub grants rm; revocation takes effect at the next
  call. A grant can name several factories. A person revoking their own grant ends it whole. An owner of factory F
  running hub grants rm on a grant that also names G removes only F from it: the grant keeps G, and its tokens stop
  reaching F at the next call. A revoked or expired grant's record (account, client id and name, factories, scope,
  created, revoked) is kept with the server's account records, so a ledger session that names it stays traceable.
- Only persons get MCP grants. Agent principals use the CLI with device and lease grants.

**Acting as whom.** Every tool names a factory. The server refuses a factory the grant does not name, then acts as
the principal the account is bound to there, with that principal's roles. A write is recorded with that principal as
actor, actor kind person, host "mcp" and session the grant id (factory.Origin carries host and session today). The
client's name is not written into the ledger: it is untrusted text a client chooses, and it is found from the grant
record by the session id. Before the command applies, the in-process entry re-checks, inside the store's guard and
under its lock as hub/server.go already does for bearer tokens, that the grant is live, unrevoked, still names the
factory and satelle.write, and that the account is still bound to the actor; the browser session is re-checked the
same way for a web write.

**Tools.** Mapped from 1.x (the tools an AI client sees at satelle.dev today):

| 1.x tool | Satelle 2 tool | Reads or writes | Rule |
|---|---|---|---|
| get_guide | get_guide | Reads | What the tools do, in factory terms |
| list_workspaces | list_factories | Reads | The factories the grant reaches: slug, hub ID, applied policy and mode, your principal and roles, counts |
| list_projects | list_members | Reads | A factory's members from the applied policy: name, origin, host, default workflow; which is the control repository |
| list_items | list_items | Reads | frame.List with the web list's filters, cursor and limit (at most 200); returns next_cursor |
| get_item | get_item | Reads | frame.Item; events paged by sequence; attachment and evidence list |
| get_attachment | get_attachment | Reads | A blob cited by that item's events, by sha256 (or attachment name once named attachments exist); text up to 1 MiB, else refused naming the size |
| (none) | get_ledger | Reads | Events after a sequence, with hashes, and the head |
| (none) | status | Reads | The factory's activity frame (A.7) |
| (none) | story_template | Reads | The factory's story shape: each section's heading, whether it is required, its template, and which holds the criteria (17.4.6); intent and acceptance when no shape applies |
| create_item | create_story | Writes: story.new | create_story(factory, title, sections, member?, workflow?, tags?, category?), sections keyed by heading; needs scope satelle.write and role intake (17.4.6) |
| list_requests, get_request, list_inbox | list_requests | Reads | Forwarded requests with screening; answering is not an MCP tool (open question 2 of docs/stories-web/README.md) |
| answer_request | (not offered) | | A request's answer is a person's word (15.4); the web UI, tui and CLI answer |
| update_item | (not offered) | | Acceptance is frozen once placed (section 11). A change is a new story: create_story, then the owner cancels the old one with satelle story cancel OLD --superseded-by NEW, which records the link on the cancel event (factory/close.go) |
| attach | (not offered yet) | | No CLI verb lets a person attach a note to an item (open question 3 of docs/stories-web/README.md) |
| migrate_items | (not offered) | | Items never move between factory ledgers (one chain each). 1.x items are imported (17.4.7) |
| bind_repository, unbind_repository, move_project, delete_project, archive_project, set_intake_project | (not offered) | | Members change only by a process item (section 13) |
| create_workspace, rename_workspace, archive_workspace | (not offered) | | No workspaces; factories are created at Level 0 (17.4.1) |
| create_agent, list_agents, revoke_agent, trust_agent, list_agent_trusts, revoke_agent_trust | (not offered) | | Principals by satelle principal add and hub invite; machines by device grants (17.3) |
| list_documents, get_document, get_setup_document, publish_setup_document | (not offered) | | Documents live in the repositories |
| marketplace_list, marketplace_get | (not offered) | | Packs ship in the binary (4.3) |

#### 17.4.6 Writes from the web and MCP

Only actions that are already hub commands are offered, and each only through that command: the web and MCP never
write state themselves and never record a station change (the owner's rule, 17.4). Each is authorised by the same
check the hub makes for the CLI. The web acts only on POST with the session's CSRF token and Origin = <base> after
a confirmation page; a GET never writes.

| Action | CLI verb | Hub command (hub/protocol.go) | Who (as factory/ checks it) | Web | MCP |
|---|---|---|---|---|---|
| Raise a story | satelle story new | story.new | role intake (requireIntake) | Yes (story 06) | create_story (story 09) |
| Answer a request | satelle answer | request.answer | a person with the request's role (requirePerson) | Yes (story 06) | No |
| Park and unpark | satelle park, unpark | park, unpark | any person principal (State.person, factory/park.go); no role | Later (a web-only story; the commands exist) | No |
| Cancel a story | satelle story cancel | story.cancel | a person with role owner (closable, factory/close.go) | Later (a web-only story; the command exists) | No |
| Close a story landed outside the factory | satelle story close | story.close | a person with role owner | No: the caller must resolve the commit and check it is an ancestor of the member's main, which needs a checkout | No |

park, unpark, story.cancel and story.close are hub commands today (hub/protocol.go, replica/store.go). The web does
not offer park, unpark or cancel in these stories only to keep them small; the later story adds item-page forms that
call those commands and changes nothing at the hub. Unpark of a train item resets its station inside the unpark
command (factory/park.go): that is the kernel's placement, not the web's.

**Answering a request.** A forwarded request is answered by its mode (kernel/declarations.go): decision, by choosing
one of its options; approval, by a free-text answer; person, by an answer and a non-empty receipt of the action the
person took (factory.Answer refuses a person-mode answer without one). Delegated requests are settled by policy and
are never shown as waiting.

**How a story raised online reaches the factory's intake.** create_story (and the web form) takes a title, the
story's sections, and optionally member, workflow, tags and category. There is no supersedes: A.2 and
factory.StoryFile have no such key (ParseStory refuses unknown keys), and a superseding story is linked by the owner's
story.cancel --superseded-by instead. The server fills a factory.StoryFile's fields directly (Title,
Member, Workflow, Tags, Category from the inputs, Source "-"), leaving ID, Origin, State and Revision empty, so no
input can set them, and never composes or parses +++ front matter.

The story's text goes into StoryFile.Body, never into Sections alone, because everything downstream reads Body: the
hub's command handler calls DeriveSections (hub/server.go), which replaces Sections with parseSections(Body)
(factory/intake.go), so Sections sent with an empty Body arrive empty and intake.Run holds every such story;
StoryFile.Digest hashes Body and not Sections, so two stories differing only in their sections would share one digest
and the second would be refused as already raised; and Fields() takes the item's body field from Body, which the
item page renders (17.4.3). So:

- **Which sections.** The sections are the applied policy's story shape (kernel.Shape, .satelle/kinds/story.toml):
  one text per declared section, in declared order, by its heading; the section the shape's criteria key names holds
  the acceptance criteria (factory.Criteria reads it through kernel.SectionField). With the jidoka-delivery pack
  that is Description (required), Acceptance criteria (required, the criteria) and Out of scope. With no applied
  policy, or a story shape that declares no sections, the inputs are intent and acceptance, under the headings Intent
  and Acceptance. The web form shows one text area per section (required ones marked, the shape's template as the
  placeholder); MCP's story_template tool returns the same list (17.4.5), the counterpart of satelle story template.
  A heading the shape does not declare is refused, naming the declared headings.
- **Composing the body.** The server writes Body as "## Heading", a blank line and the trimmed text, for each section
  given, in declared order. It then calls DeriveSections itself and checks the round trip: the derived sections must
  be exactly the ones given, each equal to its trimmed input. A text that would add, split or hide a section (a line
  "## Something" outside a fence, or an unclosed ``` or ~~~ fence that swallows the next heading) fails the check and
  is refused naming the section, before anything is sent. A required section left empty is not refused by the
  server: the story is sent and its fields-only start gate holds it with the finding, exactly as for a CLI story
  missing it (the gate is the one judge of shape).

It sends story.new as the acting principal, through the hub's command handler, so DeriveSections runs there as for
the CLI and the A.2 rules hold: a story whose content digest (which covers Body) is already raised is refused.

Member: with an applied policy, the member must be one it declares; it may be left out only when the policy declares
exactly one member, which is then used, and otherwise the call is refused listing the members (as 1.x refused an
ambiguous workspace). Before any policy is applied, an omitted member is "self", exactly as factory.NewStory defaults
it for the CLI, and a named member is recorded as given; policy.apply later places it or lists it as unplaced
because its member is not declared.

Then exactly what satelle story new does happens: with an applied policy the kernel places the story at its
workflow's start inside story.new and its fields-only start gate runs at the hub (intake.Run), so a malformed story
is held (in observe, flagged); with none it is recorded unplaced and the kernel places it at the next apply. The
driver on the factory host picks it up as usual. The answer names the id, state, station and any shape findings.

#### 17.4.7 Importing 1.x stories

1.x stories move into a factory's ledger once, by the owner, with a new CLI verb run in the control checkout:
satelle story import-1x FILE --member M [--dry-run]. FILE is a JSON Lines export of one 1.x project: per item, its
summary, its ledger events and its attachments (open question 4 of docs/stories-web/README.md says how the export is made; the
live 1.x server is not changed). The import:

- Verifies each item's 1.x chain with the 1.x canonical hash (satelle-server internal/ledger/canonical.go). An item
  whose chain fails is refused and listed, unless --allow-unverified, which records it as unverified.
- Needs an applied policy that declares M; without one, or with M undeclared, it refuses before recording anything.
- Records each item with one new hub command, story.import (owner only): kind story, member M, origin v1, title,
  body and criteria, and the 1.x state mapped: done to done, cancelled to cancelled, anything else to open (open
  question 5 of docs/stories-web/README.md). A.2's rule that only origin bootstrap may be recorded done extends to
  origin v1.
- The id: the 1.x id is kept only when it already has this ledger's story id shape (ledger.CheckPrefix with the
  factory's story prefix, sto_ and 8 hex) and the ledger lacks it; otherwise, which is the usual case for 1.x ids, a
  new id is minted, and in every case the 1.x id is kept in the item's fields as v1-id. A second run finds an item by
  its v1-id and records nothing for it.
- An open 1.x item is placed and parked by the kernel inside story.import, in the one transaction: placed at its
  workflow's start exactly as story.new places (State.place, recorded as story.new placement is), then parked there
  (Hold.Station = that start, obligation parked, recovery satelle unpark ID), before any station work or start gate.
  So the item is never unplaced-and-held: policy.apply's placement loop (factory/policy.go), which places every
  unplaced active item and does not look at holds, skips it because it has a station, and Unpark
  (factory/park.go), which clears the hold but does not place, releases it at a station. After unpark the kernel
  and the driver treat it as any story at its start. The driver starts none of the 700 at the next apply.
- Stores the 1.x events as one blob per item and each 1.x attachment as a blob, cited by the story.import event. The
  item page shows them as read-only 1.x history.
- Runs in batches with a dry run that lists what would be recorded; running it twice records nothing new. The
  snapshot after a 700-item import stays well under the 32 MiB that hub seed accepts for state.json (maxState, hub/seed.go), since
  1.x history lives in blobs, not in state.json.

#### 17.4.8 Single volume now, Postgres later

The site (17.4.2) has no store at all. Everything else above works on today's store: one factory per volume, the ledger and blobs under /data/authority, and
accounts, bindings, grants and MCP client registrations as files under /data/auth/ (never replicated, never in a
seed). Limits to watch on the single volume: the snapshot is folded in memory at start, so start time and memory grow
with the ledger (the 1.x import adds about one event per story, with history in blobs, not in state.json); the
list index is rebuilt at start. Story 03 measures both at 10,000 stories.

With Postgres (story 08 of docs/stories-login/), accounts, bindings, grants and MCP registrations move to the
database, one server serves many factories, and /v1 gains its /f/<factory>/v1 form. The web and MCP routes do not
change, because they already name the factory. The list index may then live in Postgres so one query can span a
person's factories. Each ledger stays a single-writer store with its own lock until a separate design moves it.

#### 17.4.9 1.x to Satelle 2

Status: designed (story n of docs/stories-web/), kept (already in Satelle 2), later, or dropped.

| Feature | 1.x behaviour | Satelle 2 design | Status |
|---|---|---|---|
| Landing page | satelle.dev home with install command, MCP URL, recorded session replay | The site (satelle-site, decision 17): / with install, MCP URL, a sign-in link to the server; /product | Designed (01, 01b) |
| Install page | /install | Folded into the site's /docs (start topic) and the landing install command | Designed (01) |
| Docs | /docs page | The site's /docs, generated at build time from satelle help topics, links repository docs | Designed (01) |
| Blog | /blog with six posts | Not carried in the first version | Later |
| Sign-in | WorkOS, /login, browser session | Clerk through the server's own authorization server; /sign-in with a checked return path | Kept (17.3); return path designed (01c) |
| Sign-out | /logout | POST /sign-out with CSRF and Origin checks, revoking the browser session | Designed (01c) |
| Settings: tokens and connections | /app/settings lists and revokes tokens and connections | /account/connections lists and revokes MCP, CLI and device grants | Designed (01c for the page, 07 for MCP grants) |
| Invitations | /invites/{ref} | /invite (17.3) | Kept (17.3) |
| Workspaces | Personal and team workspaces with admin, contributor, viewer | Factories, with roles on the ledger; no grouping above | Designed (02) |
| Projects | One repository's item store in a workspace | Members of a factory, from the applied policy | Designed (02) |
| Intake project | A workspace nominates where MCP stories go | Stories go to the factory's ledger for a declared member | Designed (06, 09) |
| Story list | In satelled (local web UI on 127.0.0.1:8787): filters, tags, epics, progress | /f/<factory>/stories with filters and cursor paging for thousands | Designed (03) |
| Story detail | satelled: route, presentations, gate verdicts with judge members, attachments, timeline | /f/<factory>/stories/<id> from frame.Item | Designed (04) |
| Ledger events | Per-item hash chain, shown in get_item | Factory ledger pages, verification, ledger.jsonl | Designed (04) |
| Attachments | Named, versioned by sha256 | Cited blobs now; named attachments when satelle attach exists | Designed (05) |
| Dashboard | Counts by kind and status, recent activity, pushers | Factory home with the activity frame | Designed (02) |
| Approvals and inbox | Web pages and MCP answer_request | /f/<factory>/approvals; answering in the web | Designed (06) |
| MCP connection | OAuth through WorkOS, workspace tokens | The server's own OAuth: client metadata documents, registration, consent, grant kind mcp; streamable HTTP | Designed (07, 07b) |
| MCP read tools | list_projects, list_workspaces, list_items, get_item, get_attachment | list_factories, list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests | Designed (08) |
| MCP create | create_item, story only through a workspace's intake project | create_story, intake role, start gate runs | Designed (09) |
| MCP update and attach | update_item, attach | A new story, then the owner's story.cancel --superseded-by; notes are an open question | Dropped (update); later (attach) |
| migrate_items | Move items between projects | story import-1x into a factory, once | Designed (10) |
| Agents and tokens | Workspace agents, PATs, workload identity trust | Device and lease grants (17.3) | Kept |
| GitHub app | Installations, repository binding, review and status publishing | Members in policy; the reviewer posts with its own forge identity (section 11) | Dropped |
| Documents, setup document | Imported documents, share links | Documents live in repositories | Dropped |
| Marketplace | Packs published to the server | Packs embedded in the binary (4.3) | Dropped |
| Intake rules | Queue rules raising items from GitHub events | None | Later |
| Server admin | Users, accounts, workspace limits | Level 0 configuration | Dropped |
| Remotes and relay | Remote nodes and runs | satelle work on other machines (8.1) | Dropped |
| Live updates | satelled server-sent events | Long poll of the frame | Designed (02) |

## 18. CLI surface

Appendix L lists every command. Groups: setup (init, install, member, pack, validate, doctor, help, policy apply, principal add),
driver (serve, work), intake (story new, goal new: any principal with role intake, person or agent; story done: the owner), operator
(open, answer, resume, cancel, escape, classify), read (tui, status, log, pull), agent (8.3), message (8.4) and harness (hook). Plain satelle prints the overview and exits 0.
satelle login [URL], logout and whoami sign in to a hosted hub; hub invite, members and grants administer sign-in
(17.3). satelle story import-1x (the owner) imports 1.x stories into the factory once (17.4.7). --hub URL and --token-file PATH select a remote hub; exit 0 is success, 2 a refusal or hold, 1 another failure. The
v2 commands not listed are removed (appendix B). satelle-dev has no CLI beyond serving (17.1). Appendix H compares
Satelle with Warp Factories and OpenRig.

## 19. Release contract additions

Scenarios in appendix C. docs/GOALS.md changes by a process item approved by an independent reviewer (decision 1),
recording decision, reason, old and new expectation as docs/BRIEF.md requires. The agent is an external boundary:
tests use a fixture harness speaking a real harness's hook protocol. G09 to G12 are re-specified on Git with the same
outcomes (stations of 11 and 14); G13, adoption of v2.1 state, a schema that never shipped, is proposed for removal
(decision 4).

| Goal | Observable outcome |
|---|---|
| G14 Dispatch without a person | With satelle serve running and no chat session, a story reaches approved, approved by a reviewer agent; no event is a person's |
| G15 Scope holds in enforce | With scope checks in enforce, out-of-scope file-tool writes are refused; shell writes in declared checkouts are caught by tripwire and scope gate |
| G16 Gates execute their own checks | Agent-recorded results are ignored; evidence binds revision, policy and gate |
| G17 Independent judgement and recorded word | Same-family rosters refused; quota moves to the next judge with no round; agent tokens cannot answer at a hub |
| G18 Parallel stories in two members | Failures and faults stop only their story; members hold no process |
| G19 Process change is an item | Old policy and old hooks judge; two parallel process items both apply; migration is atomic |
| G20 Faults, not rejections, correct the process | Rejections within rounds raise nothing; one correction per repeated signature with finding IDs |
| G21 Harness wiring per repository | install writes only repo files; wiring from the applied revision; a crashed hook allows and is recorded |
| G22 Shared delivery on Git | Trigger and lock; a culprit is extracted and the rest rebuilt below min; a held candidate is replaced; a release PR lands the tested sha once |
| G23 Observe never blocks; escape is a person's | Observe completes and reports; escape needs a person principal (locally attribution, 15.4); it is recorded and raises a correction |
| G24 The Andon cord is screened and bounded | Settleable, waiver and duplicate requests never reach the operator; re-asking is round-limited |
| G25 One monitor model | satelle tui and tui --json show the same frame; answering from the view equals satelle answer |
| G26 Many machines, one hub | Two machines claim concurrently and one wins; a fenced holder's push is refused; divergence quarantines, never merges |
| G27 A blank kernel that leads to Jidoka | A blank install refuses nothing and records only; diagnostics name what a workflow lacks; pack add and apply run a story |
| G28 Authority separated by workflow | An agent leased on a product station cannot claim, push, approve, answer or run commands for an infra member, and holds none of its credentials |
| G29 Auto mode follows policy | A declared station command is not blocked in a Satelle-launched session; an undeclared one gets no grant; no rule is visible across repositories |

## 20. Bootstrap and build order

From stage 1, Satelle 2 development is recorded as stories in satelle-2-factory (member satelle-2), all in observe:
nothing refuses until a process item promotes it, and hooks never fail closed (9.3). Earlier work is recorded as
stories with origin bootstrap (unplaced until the first apply places them, 11; work that already landed is recorded done with its landed revision, by the owner with satelle story done); until the driver exists (stage 7) the orchestrator starts workers in
worktrees. satelle policy apply is the policy writer from stage 2 until stage 10 applies the kaikaku workflow, each use after a reviewer
agent's approval of the policy story; in the bootstrap the orchestrator runs it under the owner's principal, the
attribution limit of 15.4. From stage 10 the kaikaku workflow is the only writer.

**Platforms and tests.** Linux first: CI runs ubuntu only until the Linux version is settled; macOS and Windows are a
later platform story. Tests run locally first (builder, then reviewer), then on the forge.

[go] = verifiable by go test -race ./... with fixtures, unattended. [local] = needs real harnesses, machines or hosts.

1. [go] Ledger schema 3: prefixed IDs, actor kind, session and host, event hash chain; satelle story new, status
   --json; blank init. [local] init satelle-2-factory; record current work as stories.
2. [go] Policy at a revision: TOML via git show, validate on kernel.Diagnose with the new errors and advisories,
   first apply (placing unplaced stories, including origin bootstrap), help topics; pack commands wait for stage 16. [local] apply the factory's
   first policy (observe).
3. [go] Claude hook protocol, observe only: context, session.seen, would_refuse decisions, fail-open, install
   shims, --settings from the applied revision (G21 for Claude); auto-mode generation (9.6, A.9). [local] real Claude Code and Code Mode sessions.
4. [go] Worktrees and leases: worktree creation, satelle open, commit, hub-checked push, done (records only),
   tripwire, store integrity (G15 in observe). [local] stories worked in worktrees.
5. [go] Check gates: detached checkout, scope and fields builtins, gate queue, evidence blobs, waits, status
   --observe, classify (G16); doctor auto-mode check (G29).
6. [go] Hub and sync in satelle serve: /v1/events and /v1/blobs, replica, outbox, quarantine, two-process claim
   race (G26); cmd/satelle-server-2 removed. [local] a second machine pulls and works.
6a. [go] Messaging (8.4): msg.sent and msg.delivered, hub allowlist, send and list, delivery by hooks and context,
   driver-sent rework.findings, request.answered and recovery.hint. [local] two sessions exchange a handoff note.
7. [go] Driver: serve sweep, agent selection, launchers (headless and a terminal manager), dispatch with a fixture harness, binding, context, re-dispatch, pr-station rebase, work
   loop (G14). [local] serve on the factory host launches real claude -p.
8. [go] Judge and approval gates with fixture judges and reviewer agents, rosters and fallback, cold launch with the prompt recorded, reviewer scope by round (G17). [local] a
   real judge and approver of another family.
9. [go] tui model and --json frames (G25 without answering). [local] the screen, tested by the owner.
10. [go] Kaikaku: the kaikaku pack, apply transaction, migration, parallel process items (G19); demotion as a
    process item and the person's escape (window, revert; the correction it opens arrives at stage 12). No
    promotion happens before both exist.
11. [local] **Exit test:** one real story from backlog to approved in satelle-2-factory with no person typing a
    transition, no chat session driving, and approval by a reviewer agent of another family (decision 8). Then
    promote Claude hook checks and gates one process item each.
12. [go] Faults, signatures with finding IDs, corrections, recovery (G20); the observe/escape scenario (G23).
13. [go] Andon requests and screening with a fixture screener (G24); answering from Approvals (rest of G25).
    [local] a real screener.
14. [go] Shared delivery: trigger, lock, merge, extract and rebuild below min, replacement, land by release pull
    request against a disposable forge, goals (G18, G22).
15. [go] Grok, pi and Cursor protocols (G21). [local] each in observe on real clients; promotion per harness only
    after its own observe evidence.
16. [local] Reference packs migrated (appendix F); pack add and apply in a blank repo (G27); exit test on
    satelle-content-test and satelle-content-factory.
17. [go] satelle-dev: hosted hub, auth, web UI, factories, MCP, once /v1 is stable; its own release identity.
    Sign-in comes first, as docs/stories-login/ orders it (17.3), starting with sign-in, a landing page and one
    factory's hub. The public site (satelle-site, its own Fly app) and then the web UI and MCP follow, as
    docs/stories-web/ orders them (17.4).
18. [go] G28 with a fixture infra member. [local] satelle-server-infra joins only under 17.2.

## 21. Decisions taken

Owner decisions and the orchestrator's answers to revision 2's open questions. Each is revisable by a process item.

1. **Governance.** This is a prototype; the owner is not an approval step in building it. Repo agents are the
   feedback loop: an independent reviewer of another model family approves, the owner tests the result.
2. **Format.** Process files are TOML.
3. **Principals** are held at the hub, set by a person, never tracked.
4. **Goals.** G09 to G12 are re-specified on Git; G13 is proposed for removal in section 19.
5. **Landing** is by pull request, merged by the landing step; approvals are posted by the reviewer agent's forge
   identity, never by a person (11, 14).
6. **Servers.** satelle-server-2 folds into satelle serve and the satelle-dev server, both in this repository (17).
7. **Defaults** are the proposed values, held as substrate and changed by process items: promotion after 10 runs
   over 3 items with no false positive in the last 10, by a reviewer agent's approval; escape window 24h; repeat 2
   in 14 days, holding only affected items; 3 refusals per lease; 3 open requests and 2 request rounds per item;
   6h judge wait; 300s leases; rounds as in A.3; rosters as in A.1; offline file-tool refusal as in 7.
8. **Exit test** approval is by an agent of another model family, not the operator's word.
9. **Gates** run on the serve host only.
10. **Packs** are embedded in the binary; Git URL packs come later.
11. **Known limit:** agents run headless with edits accepted and without OS isolation during the prototype; writes
    outside declared checkouts are unseen (9.4).
12. **Known limit:** local person authentication is attribution only (15.4).
13. Reviewer scope by round (12.1); launchers are substrate, reviews cold (8.2); agents are a pool, Satelle selects (8.2);
    gates and the ledger are the fundamentals (1); messaging after sync (8.4); Linux first, tests local then forge (20);
    monitoring is satelle tui over attachable terminals (16).
14. **Hosted sign-in** (d02, the owner: "users need to be able to authenticate to the hub without a token"):
    satelle-dev is public with sign-in built in, its own authorization server for the CLI and a relying party of an
    upstream OpenID Connect provider, with its own client there; the live 1.x server does not change (17.3).
15. **Clerk, one public surface, naming** (d03, the owner: "I will switch to Clerk for authentication"; "the hub can
    move internal, if not already, and comms transport through satelle-2-server"; "the naming of the services can
    revert to satelle-hub and satelle-server"): the hosted provider is Clerk, so 1.x identities do not carry over and
    the provider requirements of 17.3 are the contract; the server is the only public surface and the hub is never
    exposed on its own; the components are the hub and the server, with interim names where 1.x collides (17).
16. **Web, factories and MCP** (d04, the owner: "The server should support redesigned landing pages (satelle.dev),
    rename workspaces to factories, online story ledger UI (updates/migrated from satelle v1) and mcp"; "Recording
    the story ledger in the hub is also important to enable the self improving factory, both substrate and binary
    development"): the server's factory replaces the workspace; the web UI and MCP read the hub's ledger through the
    frame model and write only through hub commands under the same roles; MCP authorises through the server's own
    authorization server; 1.x stories are imported once into a factory's ledger; the single volume comes first and
    Postgres after the owner validates (17.4).
17. **The site and the server are two binaries** (2026-12-16, the owner: "Need to choose if the web service and
    authenticated service(s) should be different binaries. Noting, that the split (may) creates a efficient change
    channel"). Decided: two binaries from this one repository, deployed as two Fly apps. cmd/satelle-site is public
    and stateless (landing, product, docs generated from satelle help topics at build time, a sign-in link to the
    server; no secrets, no database, no sessions, no cookies; final domain satelle.dev). The server (cmd/satelle-dev,
    renamed satelle-server after v1 is parked) holds Clerk sign-in, the CLI OAuth and device login, the hub, the
    signed-in story and ledger web UI, the /account pages and MCP (final domain app.satelle.dev, v2.satelle.dev until
    v1 is parked). Rejected: one binary, because a public-page change would restart the hub and wait behind the
    server's review; and splitting the signed-in UI or MCP from the hub, because it needs an internal API and token
    passing between services. Consequences: shared assets (CSS, design tokens, template partials) in one package
    (web/assets) used by both; the site has its own lightweight factory workflow (build, link check, page render
    check, deploy on land), separate from delivery; the server's public pages move to the site and the server keeps
    only a minimal signed-out page pointing to the site and sign-in (17.4.2); at cutover the Clerk redirect becomes
    https://app.satelle.dev/auth/callback and every host setting moves with it (SATELLE_DEV_BASE_URL,
    SATELLE_DEV_SITE_URL, SATELLE_SITE_SERVER_URL; 17.4.2); the two hosts are same-site, so the server's cookies stay
    host-only and every server POST checks Origin and CSRF. This revises decision 15's "the server is the only public
    surface" for pages only: the site serves static pages and holds nothing to protect, and the server stays the only
    authenticated surface, with the hub never exposed on its own.

**What needs a person:** spend (paid services, model plans, quota); credentials (issuing, rotating and placing
tokens and secrets, including the reviewer and landing forge identities); security settings (branch protection, OS
users, isolation, grants); external accounts (forge, hosting, DNS, model providers). The rest is settled without one.
