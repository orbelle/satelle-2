# Satelle 2 specification

Status: revision 6 (revision 3 was approved by an independent reviewer of another model family, decision 1; revision 4 added sign-in (17.3), revision 5 the web UI, factories at the server and MCP (17.4), with the public site as its own binary (decision 17), and revision 6 adds section 22 (self-hosting); each needs the same approval). Where it disagrees
with other files in docs/, this is the direction and they describe the current code. docs/GOALS.md changes by a
process item approved the same way (section 19). Formats, protocol, hook detail, packs, the gap table, the module layout, the CLI listing, apply and messaging detail (M) and the full goal scenarios are in [SPEC-APPENDIX.md](SPEC-APPENDIX.md).

## Contents

1. [Purpose and non-goals](#1-purpose-and-non-goals)
2. [Why we are here](#2-why-we-are-here)
3. [Kernel and substrate](#3-kernel-and-substrate)
4. [Out of the box](#4-out-of-the-box)
5. [Repository layout](#5-repository-layout)
6. [Workflows, stations and gates](#6-workflows-stations-and-gates)
7. [Machines, the hub and sync](#7-machines-the-hub-and-sync)
8. [The driver](#8-the-driver)
9. [Hooks and what they can enforce](#9-hooks-and-what-they-can-enforce)
10. [Modes, promotion and escape](#10-modes-promotion-and-escape)
11. [Item lifecycle on Git](#11-item-lifecycle-on-git)
12. [Gates, evidence and Jidoka](#12-gates-evidence-and-jidoka)
13. [Kaikaku](#13-kaikaku)
14. [Shared delivery and goals on Git](#14-shared-delivery-and-goals-on-git)
15. [The Andon cord: operator requests](#15-the-andon-cord-operator-requests)
16. [Monitoring: satelle tui](#16-monitoring-satelle-tui)
17. [Servers, the monorepo and releases](#17-servers-the-monorepo-and-releases)
18. [CLI surface](#18-cli-surface)
19. [Release contract additions](#19-release-contract-additions)
20. [Bootstrap and build order](#20-bootstrap-and-build-order)
21. [Decisions taken](#21-decisions-taken)
22. [Self-hosting: the factory's ledger on the hub, the constitution, agent selection and fallback](#22-self-hosting-the-factorys-ledger-on-the-hub-the-constitution-agent-selection-and-fallback)
23. [Cut-over from Satelle 1.x](#23-cut-over-from-satelle-1x)
24. [Workspaces and integrations](#24-workspaces-and-integrations)
25. [Landing through the forge's pull request](#25-landing-through-the-forges-pull-request)
26. [After a landing: proof before done](#26-after-a-landing-proof-before-done)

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
hash-chained ledger, and state is the snapshot the kernel writes with each append, sealed and bound to its head (22.4),
so what happened is verified, not trusted. Everything else is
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
| Leases | Exclusive, fenced claims with epochs and heartbeats; a fenced holder cannot push (hub-checked) or present; one driver lease per factory names the primary driver (22.1) |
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
| Factory | One hub plus the process in one control repo, governing one or more members. A single repo is a factory whose only member is itself. There is no other model. |
| Workspace | The hosted, online face of one factory at the server: its slug, ledger, members, principals with their bindings and grants, and its integrations. One workspace holds exactly one factory; it is not a grouping (24.2). The hosted product says workspace, the kernel and the CLI say factory (24.3). |
| Control repo / member | The repository whose .satelle/ holds the process / a repository the factory governs. |
| Hub | The one process that writes a factory's ledger: satelle serve on the factory host, or satelle-server (satelle.dev) for a hosted factory, where people sign in (17.3, 17.4). |
| Driver | The loop that claims, launches, runs gates, sweeps waits and triggers candidates: satelle serve (and satelle work on extra machines). |
| Item | A ledger unit. request (req_) is the kernel's own kind; packs declare others, e.g. story (sto_), goal (gol_), candidate (cnd_). |
| Workflow / station | A versioned state graph for one item kind / one step in it. |
| Gate | An obligation checked when a station presents: check, judge, approval or word. |
| Mode | observe (record what would be refused, refuse nothing) or enforce; per workflow, station, gate and harness. |
| Hold / fault | A stop on one item with station, obligation, evidence, role and recovery / the abnormality causing it. |
| Escape | A person's recorded act switching a scope to observe because Satelle is wrong. Raises a correction. |
| Request | A decision, approval or person action for the operator: the Andon cord, screened before a person sees it. |
| Post-land station | A station after a landing: a command the driver runs, or a request for a person's act followed by a verify command. A story is done only when the last passes; a failure moves the candidate to a recovery station (26). |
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

**init creates a factory; factory setup adds a host to one.** satelle init is only for a new factory: it starts a new
ledger owned by the person running it. A clone of an existing factory's control repository (satelle.toml tracked,
runtime/ ignored and so absent) is a new host for that factory, never a second ledger: there init refuses, changes
nothing and names both paths: satelle login URL (or hub join) and satelle factory setup to join the existing hub, or
satelle init --first-ledger on the factory's first host. A factory whose substrate was tracked before any ledger existed
(moved from Satelle 1.x, or authored on a branch) gets its first ledger from satelle init --first-ledger: the factory
satelle.toml names, the caller as owner, from the valid substrate at HEAD, writing only runtime/ and no tracked file,
then printing the principal grants the policy's stations and approval gates need, satelle policy apply and satelle
factory setup. It refuses where the factory already has a ledger or hub (runtime/ in this checkout or the main worktree,
hub.local.toml, hub = in satelle.toml). A Satelle 1.x .satelle/ (satelle.toml with [workflows], [hook], [board] or
[repo] and no name) is recognised, not mistaken for a new host: init and factory setup refuse it (exit 2), factory
doctor fails (exit 1), each changes nothing and lists the 1.x .satelle/ and 1.x hook files to archive or remove.
satelle factory setup takes a host from a clone to a running factory in one command, from what the repository
declares, so an agent can run it: it joins the hub satelle.toml names with the host's sign-in (never a second
ledger), or on the first host creates the first ledger from the substrate at the control branch, owned by the person
the host's git identity names, its init event recording which principal ran it; it grants the principals
satelle.toml's [principals] table declares (each with its kind and roles; validate refuses unknown roles and owner,
and a change to the table is a reviewed process change), makes the first apply of the control branch, maps or clones
each member at ROOT/NAME without ever prompting, installs the harness rules, names regenerated harness files with the
branch-and-pull-request command that commits them (it never pushes to the control branch), and runs the doctor, one
line per step; a finished step is reported as already done. What only a person can do (sign-in, the driver's device
grant, Git credentials, the service, lingering) is printed as exact commands. Every session start and satelle serve
start checks the host and names a failure setup can repair; serve refuses to drive while one would make it dispatch
into a broken host (no ledger, a member checkout unmapped or gone). satelle factory doctor checks the host
read-only (control checkout, substrate at the applied revision, members, agent CLIs, the programs gates.toml [needs]
declares for its gates, hub), each warn or fail with the
command that fixes it, and --json gives the same report to a program. Neither runs on a timer.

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
   satelle story new (at a hub, under the sign-in of the person whose session it runs in; 22.5). Everything runs in observe until a process story promotes a gate (10.2).

## 5. Repository layout

The control repo's .satelle/ holds satelle.toml (name, hub, mode, members, commands, jidoka, packs, flow), agents.toml
(harnesses, families, rosters, backups, selection rules), gates.toml, requests.toml, constitution.md (and members/<member>/constitution.md, 22.2), principles/, workflows/ and skills/, all
tracked TOML or Markdown; members.local.toml and hub.local.toml are machine-local and runtime/ holds the replica,
leases, outbox, blobs, context and logs (on the hub host, the ledger). A member carries only .satelle/factory.toml
(factory and hub) and the harness shims: no workflows, skills or ledger. Hooks find the factory from SATELLE_HUB
(set by the driver), else factory.toml via git rev-parse --git-common-dir; else the session is unleased and only
recorded. Stories are Markdown with TOML front matter. Appendix A gives every file.

**The limit on open work** is the factory's own recorded policy, not a habit of whichever agent orchestrates:
satelle.toml's `[flow] open_limit = N` (a positive integer; validate errors at flow.open_limit on zero, a negative
or a non-integer value, and a policy with no `[flow]` table, or no key, has no limit: the kernel holds no default).
**Open** is every story neither done nor cancelled, parked and held stories included. The limit applies only to
**agent principals** raising a story with `satelle story new` while the open count of the applied policy's ledger
is at or above N: the story is not raised, the command exits 2 naming the limit and the count, and the kernel
records `flow.deferred` (the file's repository path, the digest of its content, the count and the limit) and
writes no story file. A person, an agent raising with `--superseding ID` (an open story it replaces) and an agent
raising a story that an open story names in its dependencies (its `## Depends on` section or a `Depends on:`
line, by the file's path or name, with or without .md) are raised as with no limit, and so are the kernel's own
follow-ups. `satelle status` and `status --json` (`flow`) show the open count against the limit and the deferred
files still waiting (no story raised from that path or with that content since), oldest first; once stories are
done or cancelled below the limit, `satelle story new FILE` raises one. Only the applied policy counts: editing
satelle.toml changes nothing until it is applied.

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
weakening, coverage, forge (25.3)), a skill and roster for judges, a role for approvals and words, a timeout and a mode.

satelle validate refuses, with file, location, consequence and repair: undeclared routes, unreachable required
stations, an agent role no agent principal holds, a judge roster with no entry outside the performer's family, an
approval role only performers hold, a gate naming an undeclared command, a tree-writing station not followed by a scope gate, a kind prefix that is not three lowercase letters or is shared (req stays on kind request, and sto is story's prefix until that kind is redeclared), and **a station with gates and a return route but no rounds** (every gated return, approval and word gates
included; 12.3). satelle validate --plan
prints, per station, scope, commands, harness permission mode and gates.

## 7. Machines, the hub and sync

Many machines work for one factory, each with fresh state and a fast local CLI; only the hub host runs serve.
With a hub over /v1, several hosts may run serve for one factory: each registers with the hub, proves its setup, and
drives the stories it takes to their terminal station; the hub is also the factory's one inbox, where a submitted
story can be revised until it is placed (22.6).

**One hub writes.** Every factory has exactly one hub: satelle serve on the factory host (pool.NewHandler over
factory.Factory; the runtime's ledger is runtime/ledger.db, SQLite, and each command is a compare-and-append on its
head row under the store's flock, 22.4 decision 6), or satelle.dev for a hosted factory
(the same /v1 protocol; there the ledger is in Postgres and each command is a compare-and-append on the factory
head, 22.4). satelle.toml names it (hub = URL); on a single machine with no hub named, the CLI
opens the local store directly and is its own hub. Every write is a command applied in one transaction at the hub:
story new, claim, renew, push, present, attach, fault, ask, answer, cancel, resume, escape, apply. Identity comes from
per-principal credentials (a sign-in, device or lease credential at satelle-server, 17.3; a token file per machine in
token-file mode), never from the command body.

**Each machine holds, locally:** a replica at the hub's head N: the active set in full, every other item as a stub,
the verified chain index of every event and the hub's seal at that head (runtime/replica/; 7.1); the control repo at the applied policy revision (an ordinary git fetch); a lease
file per live worktree (item, epoch, expiry, session); an outbox of observations; evidence blobs not yet uploaded.
Reads (status, tui, context, help, hooks) use only these, so they are fast and work without the network.

**Hook observations live in an observation log at the hub, outside the hash chain** (amended 2026-12-17,
sto_dc54c163). would_refuse and hook.run from hooks, tripwire hits, session.seen, hook.gap, and an enforce refusal
from a session no lease binds are appended as one JSON line each to runtime/observations/log.jsonl on the hub host
(appendix D), under the log's own lock: an observation never reads, verifies or rewrites the ledger. Each line
carries the hash of the line before it, and the chain binds the log by **observe.anchor** events: the hub's next
command, when the last anchor is older than 15 minutes or 500 or more lines behind, appends one in its own
transaction naming the log's last line, that line's hash and the count per operation since the anchor before; no
anchor is written while nothing is unanchored. **What moves or would hold an item stays in the chain:** an enforce
refusal (refused) on a bound item (the input to 9.5's hold), would_refuse from gates and from satelle commit, and
every classification (a classify event names a chain sequence, or an observation ID with its line hash).
Observations recorded in the chain before the log stay there (the chain is immutable), and every reader folds both.
**Replicas and agent sessions do not pull the log**: it is not on /v1/events, a replica's reads see the chain's
observations only, and satelle status --observe, validate's promotion check and classify off the hub host ask the hub
(GET /v1/observations, 7.1 decision 6). The SQLite store keeps the same log as an append-only table and Postgres as
hub_observations (22.4).

**Pull** is GET /v1/events?after=N, returning the following events and the head; the client verifies the chain
(each event carries the hash of its predecessor) and takes the hub's sealed fold of the active set at the new head,
checking its seal and head (story and policy events carry digests, not bodies, so a client verifies the hub's state
rather than folding its own; 22.4, 7.1). The CLI pulls before any command that reads state
when the replica is older than 2s; satelle tui long-polls (wait=25s), and so does a joined satelle serve, which pulls
on no timer: it holds one long poll on its hub, applies the reply (events and fold) without a second request, and sweeps
its trains when the reply holds new events or a deadline it holds falls due; an unreachable hub is retried with backoff
from 1s to 30s (ledger-03, help/topics/sync.md COST). Hooks never pull, except SessionStart, which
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
apply policy or renew. A story written offline is a draft file, submitted with satelle story new at reconnection; no
story.new is queued for replay (22.6 decision 4). Hook observations (would-refuse, tripwire hits, session.seen) go to the outbox with the lease
epoch and are pushed by the next command that reaches the hub; the hub records them as late, and as stale if the epoch
has been fenced, in its observation log (a late enforce refusal under a lease in the chain on that item; 7.1 decision 6). When a lease lapses offline, enforce mode refuses further file-tool writes in that worktree; on
reconnection unpushed commits are kept as the branch orphan/<id>-<epoch> and recorded, never merged.

**Divergence is detected, not merged.** The hub has an ID, hub_<16 hex>, minted at init. A replica whose hub ID differs, or whose
hash at its own sequence differs from the hub's (a restored backup, a second hub), is quarantined: that machine
refuses commands and does not flush its outbox until a person runs satelle pull --reset, which archives the old
replica with its outbox and records replica.diverged at the hub with both heads; archived observations are evidence
on that event, never merged as events. A story branch whose origin tip is not a descendant of the recorded
revision is a fault with cause diverged. A machine whose fetched policy revision differs from the hub's does not
claim until it has fetched.

Appendix D gives the protocol; appendix B what is reused from pool/ and store.go.

### 7.1 The active set: what machines hold, and what stays at the hub

Owner's rule (2026-12-16): "All agents need active and backlog (prove out) but completed/cancelled stories are online
unless required." Machines and agent sessions hold the work in flight and the backlog; done and cancelled items stay at
the hub and are fetched when a command needs one. This section decides how, and proves the rule against every reader.
It supersedes sto_0b926efd (ledger-04) and was written by sto_e5082044.

**Today a replica is a full copy.** A join takes GET /v1/snapshot, the whole State with every event; every pull that
moves the head takes the whole fold, appends the new events to replica/events.jsonl and replaces snapshot.json, hub.json
and head, in that order, so a crash between any two loads at the old head or the new one (replica/disk.go advance,
inspect; ledger-03); every read loads and verifies every event (replica/disk.go load, factory.VerifyReplica, which refuses a state whose event
count differs from its sequence). The hub loads and verifies its whole ledger on every /v1 request (hub/server.go
ServeHTTP). A replica holds no blobs: nothing calls hub.Client.Blob, and readers that need blob text read the local
runtime/blobs, so on a joined machine they find none.

**This factory, measured** on a copy of .satelle/runtime/state.json at head 7,568 (2026-12-16T13:41Z; the story's
facts were taken earlier that day at 6,714 events and 5.75 MB). Sizes are compact JSON as stored.

| What | Count | Bytes |
|---|---|---|
| state.json (a full replica holds about the same in events.jsonl and snapshot.json) | | 6,692,576 |
| Items | 127: 43 active (backlog 16, code 13, approval 8, unit 2, update 2, approved 1, integration-tests 1), 84 finished (79 done, 5 cancelled) | 1,045,173: active 481,180, finished 563,993 |
| State beside items and events (config, authority, policy, accepted advisories) | | 8,593 |
| Events | 7,568 | 5,627,009 |
| of which: subject an active item, not a hook observation | 1,489 | 1,039,875 |
| subject a finished item, not a hook observation | 3,699 | 2,447,442 |
| ledger-level (init, principal.add, policy.apply, store.seal, advisory.accept) | 30 | 20,418 |
| hook observations (decision 6): would_refuse from hooks 1,731, tripwire 270, hook.run 176, session.seen 169, hook.gap 4, refused 0 | 2,350 | 2,119,274 (38%) |
| Blobs at the hub (none on a replica) | 931 | 63,605,218: cited by active items' events 268 (14,060,509), only by finished items' 657 (39,993,066), by no event 27 (9,551,643) |

**Decisions.**

1. **The active set.** An item is *active* when it is neither done nor cancelled (Item.Done, Item.Cancelled), whether
   placed on a station, in backlog or not yet placed (wider than factory/policy.go active, which also requires a
   station). The *active set* is every active item; for each member, the candidate that landed last (status and tui
   report the driver's build against it, cmd/satelle/driverbuild.go lastLanded); every landed candidate until its refs
   and worktrees are cleaned (decision 2, Train.cleanup); and every item one of those names through a structured
   field: Train.Stories and the keys of Train.Revisions of a candidate, Andon.Item of a request, and in a v2 compiled
   ledger Candidate.Items, Goal.Items and Goal.Coverage and Request.Subject. Text that mentions an ID (a description,
   superseded_by in evidence) names nothing. Here the active set is the 43 active items, the two members' last landed
   candidates and the two stories they carried; no active item names a finished one. A candidate that landed before
   train.cleaned existed is cleaned once more by the first driver sweep after the upgrade, as every driver start does
   today, and leaves the active set when that is recorded.

   **A replica, the driver and every agent session hold the active set in full**: each item's fields, every event
   whose subject it is, and its blobs. Blobs come from the hub on first read and are kept while the item is in the
   active set; a replica that runs a driver (satelle serve or satelle work, joined) fetches them at pull, so gates,
   judges and prompts work offline (decision 5). Every other item is held **only as a stub: its ID, station, title and
   item digest** (decision 4), with its kind (story, candidate, request: State.Stories and the frame select by it) and
   whether it is done or cancelled (a bootstrap story is done at station backlog), and the chain index rows of its
   events (decision 3). The stub's station is the one the item finished at as the frame shows it: a done item's
   route's final station (empty without a route), a cancelled item's station. Nothing else of a finished item is held:
   its member, labels, criteria, rejections and route are fields, fetched with the rest (decision 5). Beside items, a
   replica holds the ledger's header (schema, hub ID, sequence, config, authority, applied policy, accepted advisories, and a v2 ledger's requests, candidates and goals)
   and, in full, the *pinned* events: every event whose subject is not an item (init, principal.add, policy.apply,
   store.seal, advisory.accept, ledger.upgrade, replica.diverged) except observe.anchor, of which only the latest
   (decision 6), escape
   events whose window is open, and the events the driver's rules read across items: the latest agent.selected per
   agent (driver/select.go lastSelected) and every agent.unavailable or judge.unavailable record still cooling
   (factory/unavailable.go Cooling). The hub computes the pinned set with one function, Pinned(s), and names it in the
   fold, so the replica never decides on its own what a rule needs. An agent session reads through its machine's
   replica (hooks open replica.Store), or through its own when sessions run as a separate OS user (22.5), and holds
   no more than it.

   **Done and cancelled items stay at the hub**: their fields, event bodies and blobs, fetched only when a command
   needs one (decision 5). When an item leaves the active set, the next pull compacts it to its stub; when one
   re-enters it (a cancelled story resumed, a finished story named by a new train), the fold carries its fields and
   the replica fetches its events before publishing. The hub itself keeps everything, as today: every event,
   observation and blob, never expired.

2. **The rule proved, reader by reader.** Kernel transactions (self-17 AC 2) run only at the hub, which holds the full
   chain; they are unchanged. Every reader that runs on a replica (or on the driver or in a session) and reads
   State.Events or a finished item reads instead through a History view (ledger story 03) that a full State implements
   at the hub and the replica store implements on a replica: an item's events, an item's index rows, the pinned
   events, and the index by operation.

   | Reader | Reads today | Under the active set |
   |---|---|---|
   | frame.Build (frame/frame.go; satelle status, tui, story list) | every story and legacy item, finished included, with its Member, Tags, Category, Criteria count, Rejections (Round and the total), Route (for a done item, Station is the route's final station or empty, frame/frame.go:519-534); session.seen on a blank install; would_refuse count per subject; the last claim's Host, Session and ActorKind for a leased row's Who; story.new and submit by actor for --mine; up to five recent events per row not done | an active row exactly as today. A finished row from its stub: ID, kind, title, done or cancelled, and the station it finished at, which the hub puts in the stub as frame shows it today (a done item's route's final station or empty, a cancelled item's station), so the STATE and STATION columns are unchanged; Progress 1 for done. A finished row has no Member, Tags, Category, Criteria count, Round, Rejections or Route (zero or empty) and no events (a cancelled row loses the recent events it shows today); these are the stated differences, and satelle story list --all (cmd/satelle/stories.go; ledger story 03) builds the rows from the hub's full fold (GET /v1/snapshot, kept for such reads) for a listing or a --tag or --category filter over finished stories; on the hub host the store holds everything and the rows are as today. would_refuse counts per subject from the chain index rows (op, item), in the chain only: after ledger-07 that is gate and commit would-refuses, all item-bound, plus the hook would-refuses chained before it (decision 6); this count never reads the observation log, on the hub host or a replica. The last claim's Host, Session and ActorKind are read only for a row whose lease is live, which is an active item, so from that item's held claim event bodies; --mine from index rows (op, item, actor). Recent events from active items' bodies, now kernel events only since hook.run and tripwire leave the chain. A blank install is its own hub and lists its sessions from the log |
   | frame.candidates, frame.approvals | train.open and request.new of unfinished items | active set suffices |
   | State.Stories (factory/intake.go) | every story, ordered by story.new | stubs plus active items, ordered by the story.new index row |
   | tui/render.go | the frame's Story.Events only | active set suffices |
   | hook context (hook/claude.go; SessionStart, prompt) | count of session.seen; len(Stories) | session count: the session.seen index rows chained before ledger-07 plus the latest observe.anchor's running total of session.seen (decision 6), so it is the count as of the latest anchor; stories from items and stubs (kind) |
   | State.Escaped via hook mode (PreToolUse) | escape events by a person | pinned while the window is open |
   | hook bind, attribute, lease checks (hook/lease.go) | the leased item | active set suffices |
   | State.Evidence, CheckHookPromotion via satelle validate (cmd/satelle/validate.go) | classify, hook.run, would_refuse, refused per harness, distinct items including finished | the hub computes the evidence from the chain and the log; validate on a replica asks the hub (GET /v1/observations); offline it says the evidence is unavailable and leaves the check to apply at the hub, which runs it in the transaction as today |
   | observe.Report via satelle status --observe [ID] | classify, gate.result, hook.run, would_refuse, refused over the whole history | computed at the hub over chain and log and returned by GET /v1/observations; on the hub host read directly |
   | satelle status --raw | the whole State | prints what the replica holds and says so; --hub prints the hub's full State |
   | satelle report (cmd/satelle/views.go) | every item's fields, cancelled included | stubs for finished items; the report marks them held at the hub |
   | satelle show ID (cmd/satelle/show.go buildShow, showTrain, showState) | the item's fields, gate.result events and blob citations; a landed candidate's train.step | active set suffices for an active item; a finished item is fetched (decision 5) |
   | lastLanded (driverbuild.go), cachedDriverBuild | train.step landed events; len(Events) as a cache key | each member's last landed candidate is in the active set; the cache key is the head sequence |
   | storyDoneWriteBack (cmd/satelle/advisory.go) | the just-closed item's Source and SourceDigest | the item in the story.done command's result; a fetch otherwise |
   | satelle land (ReviewPresentation) | present events of the active item | active set suffices |
   | driver sweep, items, takesSlot (driver/driver.go) | every item, acting on active ones | stubs for listing; active set for acting |
   | Driver.fate, lastReturn (driver/prompt.go), Interrupted, launchedAgent (driver/adopt.go), driver/review.go | events of the item being launched or adopted, which is leased and active | active set suffices |
   | lastSelected (driver/select.go), State.Cooling | agent.selected and unavailable records across items | pinned events (decision 1) |
   | Train.Sweep, Train.cleanup, Train.work, landEnded (driver/train.go) | a landed candidate's Train fields and its stories' branches, once per driver process | a landed candidate stays in the active set until a driver records train.cleaned after cleanup (a new driver command), so cleanup reads it in full; pick, Arrived, step.build and step.failure read active items only |
   | judge (judge/run.go, panel.go) | ReviewPresentation, claims and gate results of the item under review; unavailable records | active set and pinned events suffice |
   | hub.At, Position.Check on a replica (replica/sync.go pull) | the hash at the replica's head and at a position a reply names | the chain index (decision 3) |
   | replica preserve (replica/orphan.go), intake.Run, server/ | leased or active items; authority | active set suffices (intake runs at the hub) |

   With the active set, the stubs, the chain index and the pinned events, a replica of this factory is a 2,310,144-byte
   SQLite database (decision 7; measured by building that schema from the copy, with hook observations moved to the
   log): items 540,672 (active bodies and 84 stubs), held event bodies 1,204,224, chain index 544,768 (5,218 rows with
   its item index; the pinned events and the two last landed candidates with the stories they carried, about 140 KB,
   are not in the model; nor are decision 4's stub digests, about 9 KB more in the manifest). Today's full copy is about 6.69 MB, and 63.6 MB of blobs would be on top if it held them. Without decision
   6 it would be 2,732,032 (7,568 index rows). Join, compaction and the fetch keep it there as the factory
   ages: it grows with the work in flight and by about 104 bytes per chain event.

3. **The chain stays verifiable without every body: a verified chain index, no schema 4.** Today's hash covers the
   evidence (ledger.HashOf is sha256(prev || canonical JSON with evidence)), so a link can be checked only with the
   whole event. The options, with what a replica of this factory keeps of the chain (hook observations in the log):

   | Option | Kept for events | Bytes |
   |---|---|---|
   | A. Schema 4: the hash covers a digest of the evidence; replicas keep every envelope with its evidence digest and drop finished items' evidence | every envelope, evidence bodies for the active set | 2,371,641 of envelopes plus 371,778 of held evidence: 2.74 MB |
   | B. Keep every envelope as today, drop only blobs | every event in full | 3,507,735; no saving over today's replica, which holds no blobs |
   | C. **Chosen.** A chain index verified at pull: every event's sequence, hash, operation, subject, actor and time; full bodies only for the active set and pinned events | index rows for all, bodies for some | 544,768 of index plus 1,204,224 of held bodies (SQLite pages) |

   A replica verifies each event's link with its full body when the event first arrives, at join or at pull, exactly as
   today, and then keeps its index row. A first join streams every event once through GET /v1/events pages (5.6 MB here
   today; 3.5 MB with hook observations in the log), verifying the chain from sequence 1 and keeping only index rows and
   held bodies; the snapshot endpoint is no longer used for a join. An event fetched later (decision 5) is accepted only
   if ledger.HashOf of its body equals the hash the index holds at its sequence: since the replica verified that hash
   as a link of the chain, the body is exactly the event it verified. Divergence is checked as today, against the
   index row at the replica's own sequence.

   Why C: the event, its hash and appendix D's canonical form stay schema 3, so no hash already cited anywhere
   (classify by sequence, orphan records, evidence, 1.x imports) changes and nothing needs a second hash rule. A cannot
   rehash the 7,568 events already chained, so a schema 4 replica would still need every pre-migration body or would
   trust a checkpoint for them, and it saves little: replacing each evidence with its digest shrinks the chain's events only from 3.51 MB to
   2.37 MB, because the envelope's fields, not the evidence, are most of an event. B saves nothing. C is as strong as today for every event
   the replica verified itself and costs about 104 bytes per event. The index grows with history (satelle 1.x's
   satelle-factory, 95,681 events, would hold about 10 MB of it); cutting it below a checkpoint the hub attests is a
   later design, taken when measured to matter. What the chain proves is unchanged: it detects a restored backup, a
   second hub and corruption; it does not protect against a hub that rewrites its own history, which no replica can
   detect today either.

4. **The seal binds a manifest of item digests (seal 2).** Today's seal is sha256(head hash || JSON of the state
   without events) (factory/store.go integrityOf, snapshotDigest), so it can be checked only with every item. Seal 2:
   - item digest = "sha256:" + hex(sha256(JSON of the Item as stored));
   - stub digest = "sha256:" + hex(sha256(JSON of the item's stub {id, kind, station, title, finished})), where
     finished is done, cancelled or empty and station is an active item's station or, for a finished one, the station
     decision 1 defines; every item has one, so a stub is bound by the seal as a held item is;
   - manifest = every item's ID, item digest and stub digest, sorted by ID, held as State.Manifest;
   - header = the state without Items, Events, Integrity and Manifest;
   - Integrity = "sha256:" + hex(sha256("seal 2\n" || head hash || "\n" || JSON of the header || "\n" || one line
     "<id> <item digest> <stub digest>\n" per manifest entry)).

   A replica checks the seal over the header and manifest it holds, each held item against its item digest and each
   stub against its stub digest when it reads it, and any item it fetches later against the manifest at its head. The
   first write of a binary that knows seal 2 records store.seal with {"seal":2} and seals every later state with it; checkIntegrity reads the version from
   State.Seal (absent: seal 1) and checks either, so ledgers written before stay readable. Cost per write: a transaction
   already marshals the whole state to detect a no-op (factory/ledgerstore.go attempt, sealedBytes), so the bytes
   hashed are the same as today's (about 1.05 MB of items here), hashed per item; the stored state grows by the
   manifest (127 entries of about 157 bytes, about 20 KB here). Hashing only the items a transaction changed is an
   optimisation behind the parity suite, not part of the design. A replica's check on load falls from parsing 6.7 MB and hashing 7,568 events
   (41 to 49 ms measured at the hub for 5.4 MB) to the seal over about 29 KB of header and manifest, plus each held item
   or stub as it is read.

5. **The fetch.** GET /v1/items/<id>?at=<seq>, under the same credentials as a pull, returns {protocol, hub, head,
   item, digest, events, blobs}: the item's fields as stored, its manifest digest, every event whose subject it is
   (envelope and hash, oldest first) and the blob digests its fields and events cite, with sizes. The hub answers at
   its own head; when that is past at, the client pulls to it first and verifies against the new head. Before any
   use, the client checks: the hub ID; sha256 of the item equals the manifest entry at its head; every event's subject
   is the item and ledger.HashOf of its body equals the index hash at its sequence; the event sequences are exactly the
   index rows naming the item (none missing, none extra); every blob digest cited is listed. A failed check is a
   divergence and quarantines the replica, as a failed pull does. Blob bodies follow on demand from GET
   /v1/blobs/<digest>, checked against the digest. An item named by an active item and not yet held, or one re-entering
   the active set, is fetched the same way.

   **satelle show of a finished item fetches it, with no local cache**: the verified reply lives for the command only.
   A finished item is read rarely, a fetch is one request (about 36 KB here on average: 6.7 KB of fields and 29 KB of
   events), and a cache would bring finished bodies back onto the machine and need eviction. satelle story export
   (ledger-05) and storyDoneWriteBack use the same fetch. **Offline**, satelle show of a finished item prints what the
   replica holds: ID, kind, title, station, done or cancelled, its item digest, the number of its events with the first
   and last sequence and time and the count per operation from the index, the replica's head and age, and "finished:
   held at the hub; run online for fields, gates and evidence"; it exits 0, and --json carries "held": "stub". An
   active item's blobs not yet fetched print as "at the hub" offline, as "not on this machine" today.

6. **Hook observations leave the chain for a hub-side observation log** (ledger-07, adopted with three revisions). Per
   operation, with counts at head 7,568 (the story's at 6,714 in brackets) and what reads it:

   | Operation | Count, bytes | Binding | Readers | Decision |
   |---|---|---|---|---|
   | would_refuse from hooks | 1,731, 1.53 MB (1,649, 1.45 MB) | a harness session: 1,647 of the story's 1,649 name no item, from 47 sessions none bound to a lease; 1,519 are the outside-checkout rule on operator sessions | promotion, observe report, classify; the frame's count today (2 of the 1,649 name an item), which reads the chain only after (revision c) | log |
   | would_refuse from gates and satelle commit | 23 (21) | the item | the same; it would hold or return the item | chain, unchanged |
   | refused (enforce) bound to a lease | 0 | the lease's item | 9.5's hold after jidoka.refusals refusals | chain, on the item |
   | refused from an unbound session | 0 | a session | promotion, observe report | log |
   | hook.run | 176, 101 KB (152, 87 KB) | an item, all of them (86 active) | promotion's runs and items per harness | log |
   | tripwire | 270, 268 KB (238, 235 KB) | 80 an item (52 active), 190 the host; every one the control rule | 9.5's control hold, not built | log; the hold, when built, is a chain event on the item citing the observation ID and line hash |
   | session.seen | 169, 215 KB (143, 180 KB) | a session, never an item | SessionStart count, a blank install's frame | log |
   | hook.gap | 4, 3 KB | none | doctor | log |
   | any of these late through a replica's outbox (none yet) | 0 | as its operation, with late, stale, observed_at and observation_id | as its operation | as its operation: a late refused under a lease goes to the chain on that item, stale if fenced; the rest to the log |

   **Neither sampled nor dropped.** Promotion needs every would-refuse classified and no false positive in the last 10
   (10.2), which no sample can show; the 1,519 outside-checkout would-refuses are exactly the false positives enforce
   would cause for the orchestrator, so dropping them would remove the evidence that keeps that check in observe.
   No agent needs them to progress a story: in observe mode a session never sees a would-refuse, and in enforce it
   sees the refusal from the harness at the moment of the write, not from the ledger. Satelle 1.x recorded none in
   its ledger at all (its edit gate answered the harness and appended nothing).

   **The log.** Each observation is one line appended to the hub's observation log (observation ID, time, host,
   session, operation, subject, epoch, evidence, hash of the previous line) under the log's own lock, so a hook no
   longer rewrites the ledger under the store's exclusive lock. When the hub next commits a command and the last
   anchor is older than 15 minutes or 500 or more observations behind, the same transaction appends one ledger-level
   observe.anchor event naming the log's last line, that line's hash, the count per operation since the previous
   anchor and (revision a) the running total per operation since the log began. A line changed, removed or reordered
   under an anchor is tampering that doctor reports. The file store keeps the log as runtime/observations/*.jsonl, the
   SQLite store as an append-only table, Postgres as hub_observations (22.4).

   **Every would-refuse stays countable.** Promotion (State.Evidence and CheckHookPromotion, in policy apply's
   transaction at the hub) and satelle status --observe (observe.Report) read the chain events recorded before the
   change and the log after, as one sequence (ledger-07 AC 6). The frame's per-story would-refuse count does not: it
   counts would_refuse in the chain only, on the hub host and on a replica alike (decision 2), so it shows the gate and
   commit would-refuses that hold or return an item and the hook ones chained before the change; of the story's 1,649
   hook would-refuses only 2 named an item, so a story row loses almost nothing, and the full count per item is in
   satelle status --observe ID. satelle classify takes an observation ID for a logged would-refuse (a classify event
   in the chain naming the ID and line hash) and a chain sequence for one in the chain, as today; classification stays
   one by one. Off the hub host, status --observe,
   validate's promotion check and classify go to the hub: GET /v1/observations returns the observe report and each
   harness's promotion evidence, computed at the hub, and classify is the existing hub command. **Replicas and agent
   sessions never hold the log**: the outbox only carries observations to it, and a replica keeps only the latest
   anchor (a pinned event), whose running total of session.seen, added to the session.seen rows chained before the
   change, gives the SessionStart "sessions recorded" count. Nothing else on a replica reads the anchor's totals.

   **ledger-07 (sto_dc54c163) is adopted, with three revisions** to make before it is picked, or, if it lands as
   written, to carry in ledger story 03 (revision c, its AC 5) and story 08 (a and b): (a) observe.anchor also carries the running total per operation (its AC 4 has only
   the count since the previous anchor); (b) a late refused from the outbox under a lease goes to the chain on that
   item (its AC 3 sends every outbox observation to the log); (c) the frame's per-story would-refuse count reads the
   chain only, so it is the same on a replica as at the hub (its AC 6 has the frame read the chain and the log). The parts it leaves out of scope, the log in the SQLite and
   Postgres stores and reading it from a machine other than the hub host, are ledger story 08.

7. **A replica's store becomes SQLite, verified from its checkpoint.** runtime/replica/replica.db, through ledger-01's
   driver (modernc.org/sqlite, CGO_ENABLED=0), pragmas and migration code: meta (hub ID, URL, principal, schema,
   protocol, last checked), head (one row: sequence, hash, header, manifest, pinned sequences, seal), chain (the index:
   sequence primary key, hash, operation, item, actor, time; indexed by item; a trigger refuses UPDATE and DELETE),
   events (sequence, canonical bytes, hash: held bodies only) and items (ID, digest, kind, station, title, finished,
   fields; fields empty for a stub). Unlike the hub's store, events and item fields are deleted by compaction; the index
   only grows. Blobs stay files under runtime/blobs. A pull of k events is one transaction: k index rows, the held
   bodies, the changed items and the head row, with compaction of items that left the active set; a crash leaves the
   old head or the new one. Readers read through History (decision 2) and never assemble a State.Events: a replica's
   State has the header, held items and stubs and no events, and validateState's full-chain checks run only where a
   full chain is held. **On load** the replica checks its checkpoint, the head row it wrote after verifying a pull:
   the seal over header and manifest, that the last index row is the head, and each held item against the manifest
   when read; it does not re-verify events. satelle doctor --replica re-hashes every held body against the index and
   compares the index tail with the hub. Files were rejected because dropping finished bodies would rewrite
   events.jsonl, which is what ledger-03 removes.

8. **Stores, parity, migration and the seed.**
   - *File store* (state.json, the local hub until ledger-01): keeps everything; the state gains Seal and Manifest;
     the observation log is runtime/observations/; it serves the active fold and the fetch from its loaded state.
   - *SQLite hub store* (ledger-01): the head row's state carries Seal and Manifest; an observations table, append-only
     by trigger, holds the log; the seed renders from both.
   - *Postgres* (self-18): hub_heads' state carries Seal and Manifest; hub_observations (factory, line, observation ID,
     hash, prev, at, host, session, operation, subject, epoch, evidence; UNIQUE (factory, observation ID); append-only
     by trigger) holds the log. Appending an observation sends no notice: replicas do not hold the log.
   - *Parity suite* (self-17): also checks that seal 2 and the manifest are byte-identical across stores; that the
     active fold each store serves verifies against its seal; that a finished item fetched from each verifies against
     the manifest and an index built by a replica; that log lines and anchors are identical; and, by building a
     replica from each store, that it holds the same active set, stubs, pinned events and index.
   - *An existing full replica* migrates on the first open by the new binary: it verifies events.jsonl and
     snapshot.json as today (the last full verification), writes replica.db with an index row for every event and
     bodies for the active set and pinned events, then pulls the active fold; on success it removes the old files, and
     a crash before that starts over. A hub at protocol 2 still answers protocol 1 clients for one release with the
     full fold sealed with seal 1, computed per reply, so hub and replicas need not upgrade at once; the release after
     refuses protocol 1, naming the upgrade.
   - *The 32 MiB seed limit* (hub/seed.go maxState) limits state.json in the seed archive, and state.json holds every
     event, so this factory, at about 4 MB a day with hook observations or 2.5 MB without, reaches it within days.
     The seed becomes format 2: state.json holds the sealed state without events (maxState stays, now bounded by items:
     1.05 MB here), events.jsonl and observations.jsonl follow as streams verified line by line on import (the chain
     onto its head and state's seal; the log's line hashes onto its last anchor), limited only by maxSeed (1 GiB), with
     blobs and tokens as today. The import still accepts format 1 for archives written before.

**Ledger stories, in build order** (docs/stories-ledger/README.md; each is one coding session in satelle-2). Raised
before them and read by them: self-17 (landed), ledger-01, ledger-02, ledger-03 and ledger-07.

1. [01-seed-in-parts.md](stories-ledger/01-seed-in-parts.md): seed format 2, so the factory's history never meets maxState.
2. [02-manifest-seal.md](stories-ledger/02-manifest-seal.md): seal 2 over the header and a per-item digest manifest, in every store that exists.
3. [03-history-readers.md](stories-ledger/03-history-readers.md): the History view, every replica reader moved onto it, Pinned(s), and train.cleaned.
4. [04-hub-serves-the-active-set.md](stories-ledger/04-hub-serves-the-active-set.md): protocol 2, the active fold, the item fetch and protocol 1 for one release.
5. [05-sqlite-replica.md](stories-ledger/05-sqlite-replica.md): replica.db holding the active set, the verified index and the checkpoint load, and migration of full replicas.
6. [06-fetch-finished-items.md](stories-ledger/06-fetch-finished-items.md): satelle show, story export and write-back fetch a finished item; offline show prints the stub.
7. [07-active-set-blobs.md](stories-ledger/07-active-set-blobs.md): replicas fetch the active set's blobs, drivers at pull, and drop them at compaction.
8. [08-observation-log-in-every-store.md](stories-ledger/08-observation-log-in-every-store.md): the log in SQLite and Postgres, GET /v1/observations, classify by observation ID off the hub, and ledger-07's revisions if needed.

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
re-dispatched. Gates and candidates run only on the serve host, so evidence has one environment (decision 9). With
a remote hub, every serve drives stories and the driver lease names the one primary (22.1). Each serve is a
registered host (22.6): the first host to claim a placed story is bound to it and runs every station of it, its gates,
judges and release included, to the terminal station; the primary keeps only the factory-wide acts (host expiry and
the lapses of an expired host's leases), and a host wakes on the hub's head, not on a timer (22.6 decisions 2 and 10).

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
and records agent.selected with the candidates, the choice and why; a station may pin an agent (A.1). A story and agents.toml rules raise the effective risk, an unavailable agent cools, and declared backups stand in for it (22.3).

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

Agents have no escape command (10.3). No agent command records a transition: present, ask and fault end the lease, and
the driver records what follows; at a hub an agent holds only a lease credential and every other command is refused
(22.5).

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
outside scope, into .satelle/ or the runtime, into another checkout, from an unbound session, or outside the factory boundary (9.7, in every mode). Shell writes and a Code Mode script's own direct filesystem writes are caught after the fact, as below, or not at all.

### 9.2 Wiring comes from the applied policy

The tracked wiring files are shims that run satelle hook <harness> <event>; every decision is made by the binary
from the applied policy revision (git show <policy>:.satelle/...), never from files in the worktree. Where the
harness takes a settings path at launch (Claude Code --settings), the driver passes runtime/harness/<policy>/
generated from the applied revision. Elsewhere the driver writes the applied wiring into the worktree when it
creates it, scope denies those paths, and the tripwire reports any difference. A process item's own edits to wiring are therefore inert until apply: the sto_572e7f33 hole closed for hooks. The ledger keeps a copy of the applied workflows for placement and the frame only; live decisions read git show at the revision. A leased session that produces no
hook events within its first minute is a fault with cause hook-silent.

### 9.3 One fail-open rule

**A hook never blocks by failing.** Only an explicit refusal blocks: in enforce mode, or at the factory boundary (9.7) in every mode. A missing binary, a crash,
a timeout or an unreadable policy gives no refusal and is recorded: by the next satelle hook run, which drains the gap log into the hub's observation log as hook.gap (7.1 decision 6), and by doctor. A checkout with no runtime/ ledger cannot record a gap.
What a hook records (would_refuse, hook.run, tripwire, session.seen, hook.gap) is appended to the hub's observation
log (7), not to the chain, so a hook call costs one appended line, not a ledger rewrite; an enforce refusal on a bound
item is still appended to the chain on that item. A record the log cannot take is a gap like any other: the hook
allows. Per harness (appendix E): Claude Code refuses only by permissionDecision deny with exit 0 and never exit 2;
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
  worktree changes and any control-checkout change are recorded against the lease, as tripwire lines in the hub's
  observation log, outside the chain (7.1 decision 6). A change in a checkout no lease covers is attributed to the one
  lease live on the host if there is exactly one, else recorded as a host fault.
- **Store integrity.** The hub keeps the digest of what it last wrote; a ledger file changed by anything else is
  recorded as tampering and the store refuses writes until a person runs satelle doctor --fix. satelle doctor also
  checks the observation log (7): a line changed, removed or reordered after an observe.anchor covered it no longer
  hashes to the anchored chain, and doctor reports the log as tampered, naming the first such line, and exits
  non-zero. Lines not yet anchored are covered only by the hash of the line after them.
- **Diff verification.** The scope gate checks git diff --name-only base..revision against the station scope.
- **Clean-checkout gates.** Checks run on the committed revision in a fresh detached worktree.
- **Main moves only by landing.** An origin/main move without a recorded land is recorded as untracked work and
  raises a correction. Forge branch protection (Level 0) is the preventive control.

Writes by shell, or directly by a Code Mode script, **outside every declared checkout** (home, other repositories) are not
seen by git status. Only OS isolation would stop them, and Satelle configures none (9.7): the tripwire there catches the
commonest case it can see, a new entry beside the factory's checkouts.

### 9.5 Refusal

An enforce refusal says what was refused, why and what to do instead. After jidoka.refusals refusals in one lease,
or a control-checkout tripwire hit, the item is held (cause scope or control) and the worktree kept as evidence. A
refusal bound to a lease is a refused event in the chain on the lease's item, so the count is the item's own history;
a tripwire hit is a line in the observation log, and the hold it causes is a chain event on the item citing the
observation ID and line hash (7.1 decision 6).

### 9.6 Auto mode and harness permissions

Claude Code auto mode blocks actions a workflow legitimately needs; 1.x answered with a user-level union of prose
scanned from skills and scripts (unbounded, cross-repository, stale). Satelle 2 generates permissions **only from
the applied policy revision's stations and their named commands**, never from prose or scripts. For Claude: narrow
permissions.allow and permissions.deny in the repository's .claude/settings.json, a Satelle-owned marked key set
with a manifest (A.9); and the autoMode block (environment, allow, soft_deny, hard_deny, each led by "$defaults"),
which Claude's classifier reads only from user, managed or --settings configuration and ignores in project settings, passed inline with --settings on every session Satelle launches.
Satelle never edits user-level settings, except satelle migrate host (23.7), which removes only Satelle 1.x's entries from them after writing a backup. Rules are regenerated on policy apply (a pending revision generates
nothing), removed on uninstall by manifest match only, and bounded (40 allow entries, 8 KB of prose; apply fails
naming the station). Nothing is merged across repositories. The fixed never-list is not derived from policy: force push (also +refspec); pushing main (permissions.deny and hard_deny, unconditional: landing merges a pull request, never pushes main); merging into main at a station that names the command (soft_deny prose, since a permission rule cannot name a station); bypassing branch protection; production targets and
unnamed deploys; deleting remotes or cloud resources; secrets; approving as a person. A station command matching the never-list fails generation, naming the station. Project permissions.allow takes effect only once the user has trusted the workspace (deny applies at once), so allow entries are inert in an untrusted checkout; doctor says so. Other harnesses (A.9): agy
permissions, Cursor if verified; Grok and pi **none**, so the pre-action hook alone refuses the never-list there.
For the orchestrator only, agy and Grok get rules in their own mechanism (amended 2026-12-18, sto_f9208b0f): an agy
settings file of permissions allow and deny, and Grok --deny, --allow and --rules flags, each holding the never-list
as rules where the CLI's syntax can express it; the entries it cannot are named as unenforced on that CLI until its
pre-action hook exists.
doctor reports, per declared station command, would-allow, would-prompt or blocked with the deciding rule, and
whether a session started outside Satelle sees the rules (it does not; doctor prints the snippet, edits nothing).

**Only the required harnesses** (amended 2026-12-17, sto_f73d337c). Satelle generates configuration only for the
harnesses the applied policy requires: the harness of every agent in agents.toml (roster entries are agents) and
[orchestrator] harness when satelle.toml sets it. Orchestrator settings are among that configuration. satelle install
with no --harness configures each required harness this build supports, lists each it cannot configure yet with the
story that adds it, writes nothing for a harness outside the set, and refuses --harness outside it. Configuration
written for a harness a later revision no longer requires is removed by manifest, as uninstall does, by install and by
policy apply. Satelle checks that each required harness's CLI runs on this host (doctor --agents' check) and names the
vendor's install route; it never installs a CLI. For Claude the orchestrator settings are
runtime/harness/<policy>/claude-orchestrator.json: the worker's hooks, an autoMode block whose environment says the
session is the factory's orchestrator (it raises and routes work, launches and supervises agent sessions and the
driver, and never performs a station's work), allow prose naming the exact commands an orchestrator runs outside a
lease, soft_deny keeping satelle serve out of terminals, then [orchestrator] allow and soft_deny in order; its
hard_deny and permissions.deny are the worker's, one kernel never-list. satelle orchestrate starts it with
claude --settings FILE --permission-mode auto in the control checkout, with SATELLE_ROLE=orchestrator; it gives the
orchestrator no approval, answer or escape power.

### 9.7 The factory boundary

Containment is the factory boundary: a session works only inside its factory's repositories, and everything inside its
own factory, pushing to the factory's own remotes included, works as it would without Satelle. It is a property Satelle
enforces and reports, never an agent's promise. A factory's **boundary** is the control checkout, each member's checkout
and worktree root (members.local.toml), the factory's runtime and its declared scratch directory (members.local.toml
scratch); a session's own checkout is always inside it. Nothing else is writable to a factory session. satelle factory
doctor --json prints it.

- **File tools.** A write outside the boundary is refused before it happens, rule outside-factory, naming the path and
  the boundary, and recorded as refused, for every session started in a factory checkout or worktree (bound, unbound
  or orchestrating). **The boundary is enforced in every mode, observe included, and is not subject to observe
  promotion or escape**: observe measures a check's false positives on work the factory governs before the check may
  stop it (10.2); a write outside the factory is never governed work, and it lands in another factory or on the host,
  where no hold or rollback of this factory undoes it. Inside the boundary scope stays as it is: the rules of 9.1 keep
  the mode of 10.1.
- **Shell.** Watched by the tripwire, never by parsing command text (9.1). The tripwire lists the entries beside
  the boundary's checkouts before and after each shell call, never the scratch directory's parent or the host's
  temporary directories: a new one outside the boundary holds the bound item (obligation containment) in every mode.
  Only the lease's owner or its dispatcher may send that hold to a hub. Reads outside the boundary are not refused.
- **No OS sandbox.** Satelle configures no OS sandbox for any harness: install and the launch settings carry no
  sandbox key, and doctor and the session-start context state the boundary's roots and that shell writes are watched by
  the tripwire, never a missing sandbox as a fault. A sandbox key a person sets is theirs; install removes only what an
  earlier Satelle wrote, by its manifest. The generated settings deny the Read tool the runtime's credentials.
- **What a later sandbox story must solve first.** A sandbox that leaves a session unable to finish its story is not
  containment. Before Satelle configures one, a story must show under the real sandbox, with no stub, that a session
  can still (1) push: satelle push reaches the factory's own remotes with the network and the Git key it needs; (2)
  present: the placeholder entries the sandbox puts in the tree (.bashrc, .gitconfig, .mcp.json and others) do not
  make satelle done refuse it; and (3) test: the member's test command can write its build caches (the Go build cache
  and the like).
- **Outside every factory** a session is not governed: Satelle refuses and records nothing. Host setup and work across
  factories are done from such a session.

Network egress, which remotes a session may push to, any OS sandbox, macOS and Windows and separating sessions from the
driver's OS user are outside 9.7.

## 10. Modes, promotion and escape

### 10.1 Observe and enforce

    mode = "observe"                                   # satelle.toml, a workflow, a station, or [hooks.<harness>]
    unit = { kind = "check", command = "test", mode = "enforce" }   # in gates.toml; the most specific wins

Observe does everything enforce does (items, worktrees, leases, dispatch, gates, tripwire) and records, where
enforce would refuse, hold or return, a would_refuse with obligation and evidence; work continues. A gate's or
satelle commit's would_refuse is a chain event on its item; a hook's is a line in the hub's observation log, outside
the chain, as are hook.run, tripwire, session.seen and hook.gap (7.1 decision 6). Hook refusals have a mode per
harness. satelle status --observe lists runs and would-refuse events per gate and hook check from the chain and the
log, computed at the hub (on the hub host today; GET /v1/observations off it is ledger story 08), each classified
true positive, false positive or unclassified (classified in satelle tui or with satelle classify EVENT|OBSERVATION
tp|fp, by a person or the screener, naming a chain sequence or an observation ID). Promotion's evidence (10.2) folds
the chain and the log alike; the frame's per-story would-refuse count folds both too until ledger story 03 makes it
read the chain only (7.1 decision 6, revision c).

### 10.2 Promotion

A gate or hook check moves to enforce by a process item whose evidence is its observe report. Proposed default: at
least 10 runs over 3 items, every would-refuse classified, no false positive in the last 10, counted over the chain
and the observation log at the hub and never sampled (7.1 decision 6). **A hook check is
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
workflow for the item's kind) a story is recorded **unplaced**, with no station, and the next policy apply places it at its workflow's start: the named workflow, else the member's default_workflow, else the only workflow of the kind, and only one whose commands the member declares; no gate runs at placement; this includes stories recorded with origin bootstrap (20). **Acceptance is frozen once placed** (22.6 decisions 5 and 6): once the inbox is built, a submitted story waits in the inbox, where satelle story revise records a new revision, and the kernel places it (item.place, which mints the criteria IDs and digests) when its revision passes the start gates and no person has parked it; after placement changing it needs a superseding story. Until then a story is placed when it is raised, as above. The
planner attaches a plan; the developer commits in the story worktree at code and presents; unit runs the named
checks on the clean revision. **The pr station rebases** the branch onto the member's current main (kernel action
rebase), records that as the base, reruns the checks on the new revision and opens or updates the story's pull
request with the pack's pr command; a conflict returns the item to code with the conflict output and counts no
round. At approval a judge and a reviewer agent of another family than the author's see base..revision on a current
base. **The approval is the approve gate's ledger record, and the pull request is a record of it, never the deciding
vote.** An approving verdict is APPROVED followed by one line per frozen criterion in order, each naming its evidence (a
gate result of the presented revision, a test, or a FILE:LINE within base..revision), after the RISK line a skill with
levels asks for; a verdict missing a criterion or citing evidence that does not exist is invalid and asked again. The
kernel records approval.recorded binding the exact revision: each criterion's evidence, the level and its action, the
approver's agent and family, and workflow_followed, every gate the workflow declares on the stations since the item's
last worktree station with its result for the presented revision (before a rebase station, for the revision it merged
from). A process failure (a gate on that path missing, stale for another revision, policy or gate digest, or failed in
enforce mode; a station skipped by a command; a missing or garbled RISK line; on the train, commits on main that no
recorded landing produced) sets the highest declared level, whose approval action applies (an Andon request, 15, scoped
to the item and the exact revision); a policy with no [risk.levels] refuses the approval and holds the item naming the
cause. Otherwise the agent's approval advances the item with no person asked. A new commit invalidates the approval
and any answer given for it. When the member declares a pr command the driver opens or updates the story's pull
request with the approval record as its body and posts a satelle/approval commit status on the exact revision,
requesting no forge review; once the release train lands the candidate holding that revision it closes the pull
request as landed through that candidate. No gate result, level or landing reads a review or comment a person posted
on it. Any rejection returns the item to code (rework) with findings, within rounds. Approval is not landing: story
pull requests land only through a release candidate (14), merged by the landing step, never by a person. For a member
whose landing is forge-pr (25) the land station completes the candidate with the forge's merge.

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

**A follow-up names its parent and waits for a confirm.** Every follow-up story records follow_up_of = the story it
came from on its story.new, carries the tag follow-up-of:<id> and waits in the inbox unconfirmed, whoever opened it:
the driver for a review finding (above), an agent in a story session raising a gap it found (story new follows up the
story its lease holds), a principal who may raise stories naming the parent with story new --follow-up-of ID, or a
post-land recovery (26.3). No driver claims it until story confirm, so a worker captures a gap without scheduling
itself and the orchestrator judges the follow-up against its parent. satelle show, story list, the TUI and the web
story page name the parent and the parent's state. A follow-up links to one parent.

**Findings have stable IDs.** A judge returns {"verdict":"reject","findings":[{"id":"scope-creep","text":...}]},
where each id is a rubric item declared in the skill's front matter; an undeclared id is recorded as unclassified.
A check may print lines SATELLE-FINDING <id> <text>; otherwise its finding id is the gate name and exit class.

### 12.2 Infrastructure is not a verdict

A judge quota error, a launch failure, a service reporting busy or a wait for resources gives result wait, never
reject, and counts no round. **Judges come from an ordered roster** (agents.toml [rosters]): the driver asks the first
legal entry (family different from every performer's, installed, not waiting on a reset); when it reports quota or
cannot launch, the driver records judge.unavailable (agent.unavailable from 22.3, shared with performer stations) with the reset time and asks the next legal entry, or that entry's declared backup, at once. A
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
finding IDs of the faulting presentation), or for other sources (workflow, station, source, cause). Counted: faults the
driver and the kernel record (an agent's own fault report is evidence and holds its item, but counts only once a
person classifies it true positive, 22.5), and observe would-refuse events only once classified true positive; unclassified events and unclassified findings
never count. When a signature reaches jidoka.repeat within jidoka.window, the kernel opens one item on the workflow
named by jidoka.correction (idempotent per open signature), linking every faulted item and its evidence. Its
acceptance requires a change at the responsible station and a regression check that replays the original input
and stops it at the source. With jidoka.correction unset, the count is reported and validate advises no-process-route.

### 12.5 Kaizen: one improvement review per done story, and flow measured and limited

Owner (2026-12-17): "As per Toyota processes, there is a review for improvements post every story done. The output
needs to be critically reviewed and ensure that story create rate is not higher than the story complete rate", and
the balance is a limit on open work, not a brake; velocity and complexity are the factory's new measures, and a
bottleneck must be report data the orchestrator reads live, changes and sees improve. Jidoka stops abnormal work and
Kaikaku changes the process as governed work; Kaizen is the small improvement after every story. The review, its
filter and the limits are substrate (satelle.toml `[kaizen]` and `[flow]`); the kernel only measures and records,
and holds no default for any of them.

**The review.** When a story reaches done under a policy whose `[kaizen]` names a skill, the kernel records
`improvement.due` in the same transaction. satelle serve then gives one agent of `[kaizen] roster`, cold and in an
empty directory, only that story's own ledger record: its events, its time per station, its rework rounds and the
costs its events show (a gate's findings, a gate or driver wait, a hold, an observed refusal), each with its
signature. The agent prints one JSON finding, recorded on the story as `improvement.finding`: nothing to change, or
one proposal naming the recurring cost it removes as a signature and citing the story's events as evidence. The
signature reuses 12.4's: sha256(workflow, station, gate, sorted finding IDs) for gate findings, and
sha256(workflow, station, source, gate, cause) for a wait, hold or refusal. A proposal whose evidence is not the
story's own, or a reply outside the contract, is recorded as `improvement.failed`. **The review never holds the
story**: the story is done when it reaches done; a failed run is `improvement.failed`, an unavailable agent
`improvement.wait` (once per cause, retried), and no item or station waits on a review: one starts only while a
`[driver] max_reviewers` slot is free, and judge and approval reviews never queue behind it.

**The filter.** A proposal whose signature matches an open story with origin improvement is merged into it
(`improvement.merged` on that story, with the finding and its evidence) and not raised. Otherwise it is raised only
when the signature appears in at least `[kaizen] repeat` done stories' records (`improvement.raised`, the story with
origin improvement, category process and tag kaizen, its signature and evidence, on `[kaizen] workflow` for `member`
or the reviewed story's member, through the inbox like any story); below that it is `improvement.dropped` with the
count; at the open limit it is `improvement.deferred`. An agent's `satelle story new` with origin improvement at the
limit is raised parked in the inbox, its hold naming the limit; a person's is raised as with no limit (5).

**Flow.** From ledger events alone the kernel computes, over `[flow] window`: stories raised and done per day and
the median time from raise to done; per station the median dwell and visits and the returns to rework by the gate
that caused them; per done story its complexity (rework rounds, stations visited more than once, and the files and
lines its last presentation changed, read from the member's Git); and at any time the open count (active plus
backlog, backlog being the inbox and a workflow's start station) against `[flow] open_limit`, the age of the oldest
item in progress and in backlog, the items waiting at each station with the oldest wait, and each host slot's
holder with every waiter and how long it has waited. An item in backlog or in progress longer than `[flow]
stale_age` is listed stale with its recovery (cancel or park in backlog; resume or recover in progress); nothing is
closed or cancelled automatically. satelle status, status --json and satelle tui show them with the size in bytes
of the substrate every session receives (the composed constitution per member, 22.2); `satelle flow [--json]
[--since REV_OR_TIME]` gives the orchestrator the per-station report live, and with --since each measure before and
after a time or an applied policy revision, so a change's effect is read. The rates never refuse anything.

## 13. Kaikaku

Process files (control repo .satelle/** and harness wiring in every member) change only through items on a
substrate workflow (the kaikaku pack: change → review → apply → done; a substrate workflow is any workflow with a station whose action is apply). Its change station is a worktree in the
control repo or a member, scope limited to process files, with gates scope, policy-validate (satelle validate --rev
<revision>), migration-preview and weakening (compares gate sets and modes per station); review adds the
constitution judge and an approval by a reviewer agent of another family than the author's; when weakening finds a
gate removed, weakened or demoted, or a constitution file changed (22.2), a second reviewer of another family must also approve. No operator by default.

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
  candidate is rebuilt. Items move to done; when the train declares post-land stations they move to landed instead,
  and to done only when the last post-land station passes (26). The lock passes at the landing (26.5). A member
  whose landing is forge-pr (25) runs no land command: its candidates carry one story each, and the land action
  completes that story's pull request once the forge's policies pass, recording the forge's merge commit as the landed
  revision (25.5).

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
Both views carry the flow of 12.5 (open work, velocity, complexity, stale items and substrate bytes); satelle flow
is its per-station report.
The tui is the local activity and schedule view; the web UI shows the same frame on a factory's home page and adds
what the tui leaves out: the whole story list, item detail and ledger history (17.4.3).

## 17. Servers, the monorepo and releases

**Naming** (owner decision, December 2026: "the naming of the services can revert to satelle-hub and satelle-server.
Once v1 is parked, can rename v2"). Satelle 2 has two components: the hub (satelle-hub, the internal ledger writer)
and the server (satelle-server, the authenticated service with sign-in, the hub protocol, the signed-in web UI and
MCP). The public pages are a third, stateless binary, the site (satelle-site; decision 17). The server's
binary, command directory, Dockerfile, version key, release tag and SATELLE_SERVER_* settings carry the name
satelle-server; they were renamed from satelle-dev, a retired name whose SATELLE_DEV_* settings the server refuses at
start. Hosted names that would collide with 1.x, which still owns satelle-server (its Fly app, repository and image),
use an interim name with a 2 (the Fly app satelle-2-server) until 1.x is parked. Section 23
orders the cut-over and decides which names actually drop the 2 (23.12): the satelle binary on PATH and the repository
satelle-2 do, after 1.x is parked and Satelle 2 is validated; the hosted Fly apps (satelle-2-server, satelle-2-site),
satelle-2-factory and satelle-2-infra keep it.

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
- **satelle-site, the public site** (its own binary, decision 17): landing, product and docs pages, the docs
  rendered from the satelle help topics' embedded text, and a sign-in link to the server. Public and stateless: no secrets, no
  database, no sessions, no cookies. Its own Fly app (satelle-2-site) and its own lightweight workflow (build, link
  check, page render check, deploy on land), so a public-page change never restarts the hub. Final domain
  satelle.dev (17.4.2).
- **satelle-server, the server** (its own binary, hosted as the Fly app satelle-2-server; final domain
  app.satelle.dev, v2.satelle.dev until then): a minimal signed-out page pointing to the site and sign-in,
  authentication (person accounts signed in through the upstream identity provider, the CLI OAuth and device login,
  device and lease credentials; 17.3), the /account pages, factories at the server, the web UI
  (the tui frame model, 16, plus the story list, item detail and ledger history), story and ledger push and pull
  between machines (the /v1 hub of a hosted factory; serve is then only the driver), and MCP for Satelle (17.4.5:
  list_factories, list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests and
  create_story with role intake). It never dispatches, runs gates or changes process. There are no workspaces: a
  single repository is a factory of one, so there is no second model (17.4.1).

Appendix J gives the packages and binaries; a test keeps server-only packages out of satelle and the driver, gate and
hook packages out of satelle-server, and everything but web/assets and the help topics (help/, standard library only) out of satelle-site.
Each binary is a separate artifact with its own release identity (satelle on the module tags v2.x.y, satelle-server on
satelle-server/vX.Y.Z, satelle-site on satelle-site/vX.Y.Z; version stamp, changelog, digest). /v1 carries a protocol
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
through satelle-2-server"). satelle-server, the server (satelle-2-server to the owner), is the only public surface of a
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
| A. satelle-server is public, with sign-in built in: its own OAuth authorization server for the CLI and an OIDC relying party of an upstream OpenID Connect provider (Clerk for the hosted deployment), with its own client registration there | Nothing | **Chosen** |
| B. The hub stays private; satelle.dev authenticates and routes to it | New proxy routes, a principal-forwarding contract, a trust channel between the two servers, and per-factory membership in 1.x | Rejected: changes production, couples the hub's availability to 1.x, and is discarded when 1.x is replaced |
| C. The hub is a protected resource naming satelle.dev as authorization server | satelle.dev would have to become an authorization server (authorize, token, metadata, client registration, published keys or introspection) | Rejected: the largest change to production |
| C'. The hub is a protected resource naming WorkOS directly, as satelle.dev does | Nothing in 1.x; WorkOS must mint access tokens whose aud is the hub's resource, which the code cannot show | Rejected as the base: an external unknown on the critical path, no immediate revocation, and device, lease and invitation credentials need hub-minted tokens anyway |

Because the 2.x CLI discovers the authorization server from the hub's protected-resource metadata, as 1.x does, the
choice is invisible to the client: a later hub could name another authorization server without a client change.

**Where it lives.** satelle-server is a second binary in this repository (cmd/satelle-server, Appendix J), not its own
repository, because it embeds the hub: the /v1 handler, protocol, replica client and ledger packages are shared, a
protocol change is one commit tested against both binaries (17.1), and a second repository would replicate them, the
1.x mistake. Its release identity is separate (satelle-server/vX.Y.Z). Its deploy authority stays with
satelle-server-infra (17.2). Its first version does only sign-in, a landing page and the hub of one factory (the landing page later moves to the site and the server keeps a signed-out page, 17.4.2).

**Upstream identity.** satelle-server is an OIDC relying party with a confidential client (authorization code, PKCE S256,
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
December 2026: "I will switch to Clerk for authentication"): satelle-server is an OAuth application of the owner's Clerk
production instance, under the namespace clerk. 1.x signs in through WorkOS, so no identity is shared with
satelle.dev: a person's 1.x account is another (namespace, subject), and nothing carries over by identity. What can
match across them is a verified email, which is how the owner is bound (below) and how an optional import of 1.x
workspaces matches people (story 09, now superseded by 17.4.1 and 17.4.7). The code is provider-neutral: a self-hosted satelle-server names any OIDC issuer
that meets the provider requirements below. Changing provider, or Clerk instance, means a new namespace on a new
volume (or a migration story): nobody carries over, and each person is bound again by owner email or invitation.
Configuration: SATELLE_SERVER_BASE_URL, SATELLE_SERVER_OIDC_ISSUER, SATELLE_SERVER_OIDC_CLIENT_ID, SATELLE_SERVER_OIDC_NAMESPACE
and SATELLE_SERVER_OWNER_EMAIL with SATELLE_SERVER_OWNER_PRINCIPAL are plain settings; SATELLE_SERVER_OIDC_CLIENT_SECRET is the
only secret. Registering the client (redirect URI <base>/auth/callback) and placing the secret are Level 0;
docs/HOSTING.md gives the Clerk steps.

**Provider requirements.** Any OpenID Connect provider serves satelle-server if it offers all of these; nothing else
about the provider is assumed, so the provider can change again without a redesign:

1. Discovery at <issuer>/.well-known/openid-configuration whose issuer equals SATELLE_SERVER_OIDC_ISSUER character for
   character (a trailing slash counts), naming authorization_endpoint, token_endpoint and jwks_uri.
2. A confidential client for satelle-server: a client id and secret accepted by HTTP Basic at the token endpoint
   (client_secret_basic), the authorization code flow with PKCE S256, and the exact redirect URI <base>/auth/callback.
3. The scopes openid, email and profile, with an ID token in the token response; satelle-server calls no userinfo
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
satelle-server issues is opaque (a prefix and 32 random bytes), stored as its SHA-256 with its grant (account, principal,
factory, kind person, device or lease, host label, created, last used, expiry), so revocation is immediate and no
signing key exists. Access tokens last 1h; refresh tokens rotate and lapse after 30 days unused; presenting a rotated
refresh token revokes its whole grant.

**From account to principal.** satelle-server holds bindings (account to principal, per factory) outside the ledger, so
identities and emails never replicate. A binding is made in one of three ways. *Owner:* while no owner is bound,
satelle-server refuses to start if SATELLE_SERVER_OWNER_EMAIL or SATELLE_SERVER_OWNER_PRINCIPAL is empty. The first sign-in
whose verified email equals SATELLE_SERVER_OWNER_EMAIL (compared case-insensitively) binds to SATELLE_SERVER_OWNER_PRINCIPAL,
but on a ledger only if that principal is a person with role owner there (otherwise nothing binds and the refusal is
logged); once an owner is bound the settings never bind anyone again. On an empty volume (the emptiness check ignores
/data/auth/) the bound owner is pending: /v1 answers 503 awaiting owner on every route but seed and init, which
accept only the pending owner (401 without a valid bearer, 403 for any other account). The owner seeds (satelle hub
seed URL, with the sign-in credential; the archive carries no tokens/ directory, and the hub instead requires
SATELLE_SERVER_OWNER_PRINCIPAL to be a person with role owner on the seeded ledger) or starts blank (satelle hub init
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
and the driver principal's device grant side by side. A command acting as principal P (serve and work act as the
driver principal, 22.5; or --actor P) uses the (resource, P) entry and refuses when there is none. A command with no acting principal
chooses only from what hubs.toml stores: the one entry of grant kind person for that resource when there is exactly
one; otherwise the resource's only entry when it has exactly one (a headless box holding one device grant, for its
driver principal or for a person); otherwise it refuses, naming the entries. In a control checkout not yet joined,
login also joins when the hub serves a ledger: hub.local.toml records the URL with auth = "login" and no token file;
against a hub awaiting its owner, login only stores the credential. satelle logout [URL] [--as PRINCIPAL] revokes that
entry's grant at the hub and deletes the entry; satelle whoami prints the principal and roles. For a remote hub the
CLI uses, in order: SATELLE_TOKEN_FILE (a lease credential from the driver), the sign-in credential, then
hub.local.toml's token file. On 401 it refreshes once under an exclusive lock on the sibling file hubs.toml.lock (never on hubs.toml, which
a rotation replaces by rename), first re-reading the entry and using a pair another process already rotated, persists the rotation and retries, long polls included.

**Machines and agents.** A headless machine signs in with satelle login URL --device (RFC 8628): it prints a code and
<base>/device; a person signs in in any browser, sees the host label and the principal asked for, and approves. A
person may approve a device for their own principal; only a person with role owner may approve one for a
principal of kind agent, and only for one holding role driver (an agent that performs stations acts only through lease
credentials, 22.5); nobody, an owner included, approves one for another person. The device keeps a refresh grant in its
hubs.toml entry; satelle hub grants ls and rm are for persons only (an agent or lease credential gets 403): an owner
lists and revokes any grant of the factory, any other person only their own; revocation takes effect at the next
request. The driver (serve or work) holds one device grant, for the driver principal. At dispatch it claims the item for
the agent principal it selected (the hub checks that principal's station role, records it as the lease's owner and the
driver principal as the lease's dispatcher; 22.5 decision 3) and exchanges its own grant at /oauth/token for a lease
credential scoped to that agent principal, item and epoch, which the hub mints only for a live lease that driver
principal dispatched. The credential expires with the lease and is renewed with it, written to runtime/credentials/
(mode 0600), or to the session's own directory when sessions run as a separate OS user (22.5 decision 7), and passed
as SATELLE_TOKEN_FILE. A person's
sign-in is never passed to an agent session. This narrows what a leaked token can do; it does not remove the
attribution limit of decision 12, since a session running as the person's OS user can read hubs.toml (OS isolation is
Level 0, decision 11).

**Token-file mode.** satelle hub serve (the satelle binary) keeps today's token files (hub token add, rm, ls; the seed
token) for local hubs and self-hosted hubs without an identity provider, unchanged. satelle-server accepts token files
only when started with --token-files, for the transition of an existing volume and as an owner's break-glass; the
default is off once every machine uses sign-in.

**Self-hosting.** Either satelle hub serve with token files, or satelle-server with any OIDC provider; nothing in either
depends on satelle.dev.

**Many factories.** One satelle-server service serves many factories: one authorization server and one callback URL for
all, a factory addressed as <base>/f/<factory>/v1 with its own resource and protected-resource metadata (the RFC 9728
rule above), and accounts, bindings, grants and invitations in one Postgres database. Every CLI grant names
one factory's resource and is refused at any other (an MCP grant names the factories its person chose, 17.4.5): a person runs satelle login once per factory per machine (each a
fresh sign-in at the provider, which satelle-server asks for), hubs.toml holds one entry per factory,
and revoking or leaking one factory's grant leaves the others untouched. There is no workspace (17.4.1): the server lists the factories an account is bound in, and a
factory role stays on that factory's ledger. Each factory's ledger stays
one chain with one head; at satelle-server it moves into Postgres and its blobs into Tigris (22.4). The first version
serves one factory at <base>/v1 with its account records in files under /data/auth/ (never replicated), so the
current one-app-per-factory deploy keeps working; the path form and Postgres arrive together.

**Replacing 1.x's satelle-server.** Satelle 2's satelle-server runs beside satelle.dev on its own host name and signs in through Clerk, not
1.x's WorkOS. It grows the web UI, factories at the server and MCP (17.4). 1.x identities do not carry over (another provider,
other subjects); an optional import (story 09, now superseded by 17.4.1 and 17.4.7) reads satelle-server's workspaces and members from a read-only export
and attaches them to a satelle-server account only when it signs in with the same verified email, and the owner may drop
it instead. satelle.dev's DNS moves when 1.x clients are retired and 1.x is parked (23.2, C14 to C17). At no step does the live 1.x server change; its
WorkOS client and secrets are left alone.

The stories that deliver this are in docs/stories-login/.

### 17.4 Web and MCP

This section designs the server's web pages, the factory as the server sees it, the online story and ledger UI, and
the MCP server. It is delivered by docs/stories-web/. The web and MCP read the factory's ledger from its hub, and every
write goes through the same hub commands as the CLI. The factory and ledger changes this design needs are few and
named where they arise: one new owner command, story.import, for 1.x stories (17.4.7); member origins kept in the
applied policy (17.4.1); and a cached verified snapshot at the hub (17.4.3). No web or MCP change adds a way to move
an item.

Section 24.3 renames the hosted product's words (decision 25): read /f and /f/<factory>/ below as /w and
/w/<workspace>/, "Your factories" as "Your workspaces", list_factories as list_workspaces, the factory argument of
every MCP tool as workspace, and SATELLE_SERVER_FACTORY as SATELLE_SERVER_WORKSPACE. The model is unchanged: a workspace is
one factory at the server.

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
- Hosted names that collide with 1.x (23.12) change only after the owner has validated the service and 1.x features
  have moved over.
  The routes and features of 17.4 work on either ledger store; the hosted satelle-server moves to Managed Postgres and
  Tigris under 22.4 (decision 21), sign-in records first (sto_55ac0cc2), and 17.4.8 names what changes.

**Rules that hold for everything below.**

1. One read model. The web UI and MCP read the hub's snapshot (the state at its head, stored beside the chain, 22.4) through the frame package (Appendix J), the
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
   to none gets 403 "not a member of this workspace" (the hosted word, 24.3) and reads nothing.

#### 17.4.1 The factory at the server (the workspace, 24)

Section 24 amends this section (decision 25): the hosted product calls a factory at the server a **workspace**, one
workspace per factory, and its pages, URLs and MCP tools say workspace (24.3). 1.x's workspace, a grouping above the
repository's process, stays retired, as below.

**What 1.x has** (orbelle/satelle-server): a user has a personal workspace and may join team workspaces, with roles
admin, contributor and viewer (internal/tenancy/tenancy.go). A workspace holds projects; a project is one
repository's item store, binds repositories, and holds item summaries and hash-chained ledgers per item
(internal/items, internal/ledger). A workspace nominates one intake project, where a story raised through MCP goes;
without one it refuses stories. Agents are workspace tokens granted projects.

**What a factory is at the server.** A factory is one hub ledger and the process in one control repository,
governing one or more members (3.3). At the server it has:

| Part | Where it lives | Notes |
|---|---|---|
| Slug | Server configuration | Names the factory in URLs and MCP. Today the one factory's slug is the plain setting SATELLE_SERVER_FACTORY (default: the applied policy's name). With many factories it is set when the factory is created and never changes. Lower case letters, digits and hyphens, at most 63. |
| Ledger | The hub (embedded today) | One writer, hash-chained events, blobs. The only source of stories, events, gate results and evidence. |
| Members | The applied policy ([members] in satelle.toml) | Each a repository with its origin. The control repository is the member that holds .satelle/. Members change only by a process item (section 13), never from the web or MCP. Origins are kept in the ledger's applied policy (below), since satelle-server has no checkout. |
| Principals and roles | The ledger (kernel.Principal) | owner, operator, intake and the roles the policy names. Set by a person with satelle principal add or hub invite. |
| Bindings | Server, outside the ledger | Account to principal, per factory (17.3). |
| Grants | Server, outside the ledger | CLI sign-in, device and lease grants (17.3) and MCP grants (17.4.5). |
| Intake | The ledger | A story raised online is a story.new on this factory's ledger, for a member the applied policy declares (17.4.6). There is no separate intake project. |

**Member origins in the applied policy.** Today factory.AppliedPolicy (factory/types.go) keeps Members as member
name to default workflow and drops kernel.Member.Origin, and satelle-server has no Git checkout to read it from. The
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
| /docs, /docs/<topic> | Docs | The satelle help topics (help/), rendered from the same embedded text satelle help prints (the site imports help/, a standard-library-only package, so there is one source and no generated copy); links to the repository's docs/ (RUN.md, HOSTING.md, SPEC.md) |

The site knows the server's base URL only as start configuration (SATELLE_SITE_SERVER_URL), checked at start by the
rule server.Base applies to SATELLE_SERVER_BASE_URL (server/server.go): an origin only (scheme, host, optional port; no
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

**The server's signed-out pages.** The server (cmd/satelle-server, hosted as satelle-2-server; final
domain app.satelle.dev, v2.satelle.dev until then) keeps only what needs its state.
It links the site through SATELLE_SERVER_SITE_URL, which is optional: unset (a
self-hosted satelle-server with no separate site) the server shows no site link, never an empty href; set, it is checked
at start by the same origin rule as SATELLE_SERVER_BASE_URL, and a malformed value stops the server, naming the setting.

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
satelle.dev (story 01b). Every setting that names a host moves in the same step: the server's SATELLE_SERVER_BASE_URL
becomes https://app.satelle.dev (every Origin check, the Clerk redirect_uri, and the OAuth and MCP issuer and
resource derive from it), its SATELLE_SERVER_SITE_URL becomes https://satelle.dev, the upstream (Clerk) redirect URI
becomes https://app.satelle.dev/auth/callback, and the site's SATELLE_SITE_SERVER_URL becomes
https://app.satelle.dev. The issuer and resource change with the base (server/auth/oauth.go: Resource is
<base>/v1), so the plan says whether CLI credentials and MCP grants issued under v2.satelle.dev keep working and,
where not, how people are told to sign in again (satelle login) and reconnect their AI clients. Section 23 answers
(23.9): CLI sign-in and device grants carry over, the CLI following the hub moved notice that v2.satelle.dev, kept as
the former base for 90 days, gives (docs/stories-cutover/07); browser sessions and MCP connections are made again. The
cutover runs at step C17 of 23.2, only after 1.x is parked (23.11), and satelle.dev's 1.x paths are answered as 23.10
lists.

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

The hub already stores the state at its head beside the chain (stored, not folded, 22.4 decision 1), but today
hub.Server calls Factory.Snapshot on every request (hub/server.go), which re-reads and decodes state.json, recomputes
the integrity digest and re-verifies every event hash (factory/store.go). At 10,000 stories and 100,000 events that
alone exceeds the page target. So the server keeps one **cached verified snapshot** in memory. On the volume store
(22.4 decision 6) it is built and fully verified at start, replaced after each write the server's own hub applies (it
is the one writer of that file), and compared with disk by state.json's file identity and modification
time (the check the /v1/events long poll already makes). After each of its own writes the server records the
identity and time it just wrote, so a steady-state read never re-reads the file; for its own writes only the newly
appended events are verified against the cached head. An external change (identity or time differing from the
server's own last write: a restore, a hand edit, another process) is never trusted incrementally: the server
re-reads state.json and runs the full check a store open runs (ledger.Verify over every event and checkIntegrity)
before it replaces the cache. If that check fails the cache is not replaced: pages show the last verified snapshot
marked stale with the fault, and writes fail at the store's own verification, as they do today. The reason is
that the integrity digest (integrityOf, factory/store.go) hashes the head and the stored state with Events cleared,
so an historical event whose evidence was edited on disk, its stored hash left as it was, is caught only by
ledger.Verify recomputing every hash; verifying only the events after the cached head would load it as verified. Web pages, MCP tools and /v1 reads use the cache; writes still go through the store
lock, which reads and verifies as today. On Postgres (22.4) there is no state.json and no one writer: the cache is the
full State each machine already keeps per factory (22.4 decision 2), verified at first load and brought up to date
from the hub_heads row and the hub_events after its cached head, before each command and on each LISTEN/NOTIFY wake
for that factory (decision 3), so writes by another machine reach its pages. Beside the cache the server keeps a
sorted index of summaries, updated from each event it appends or reads, so a page reads only the rows it shows.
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
  when sent, must equal <base> (SATELLE_SERVER_MCP_ORIGINS may add others); any other is refused with 403.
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
| update_item | revise_story (inbox stories only; docs/stories-inbox/09) | Writes: story.revise | revise_story(factory, id, title, sections, member?, workflow?, tags?, category?, why) for a story still in the inbox (22.6 decision 5); needs scope satelle.write and role intake or operator. Acceptance is frozen once placed (section 11): for a placed story it is refused, and a change is a new story: create_story, then the owner cancels the old one with satelle story cancel OLD --superseded-by NEW, which records the link on the cancel event (factory/close.go) |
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
| Revise a story in the inbox (22.6) | satelle story revise | story.revise | role intake or operator, a person's sign-in; refused once placed | Yes (docs/stories-inbox/09) | revise_story (docs/stories-inbox/09) |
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
is held (in observe, flagged); with none it is recorded unplaced and the kernel places it at the next apply. Once
the inbox is built (22.6 decisions 5 and 7) the story enters the inbox instead: it is placed in the same transaction
when its start gates pass and it was not submitted parked, and otherwise waits there, returned with its findings in
enforce, for a revision from the web, MCP or the CLI. The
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

#### 17.4.8 The single volume and Postgres

The site (17.4.2) has no store at all. Everything else above works on either ledger store. On the volume store, kept
for a self-hosted server with no database or bucket configured (22.4 decision 6): one factory per volume, the ledger
and blobs under /data/authority, and accounts, bindings, grants and MCP client registrations as files under /data/auth/
(never replicated, never in a seed). Limits to watch on the single volume: the whole ledger is read and verified into
memory at start, so start time and memory grow
with the ledger (the 1.x import adds about one event per story, with history in blobs, not in state.json); the
list index is rebuilt at start. Story 03 measures both at 10,000 stories.

With Postgres (story 08 of docs/stories-login/), accounts, bindings, grants and MCP registrations move to the
database, one server serves many factories, and /v1 gains its /f/<factory>/v1 form. The web and MCP routes do not
change, because they already name the factory. The list index may then live in Postgres so one query can span a
person's factories. The hosted satelle-server keeps each factory's ledger in Postgres and its blob bodies in Tigris
(22.4, decision 21); the volume layout remains for a self-hosted server with no database or bucket configured.

#### 17.4.9 1.x to Satelle 2

Status: designed (story n of docs/stories-web/), kept (already in Satelle 2), later, or dropped.

| Feature | 1.x behaviour | Satelle 2 design | Status |
|---|---|---|---|
| Landing page | satelle.dev home with install command, MCP URL, recorded session replay | The site (satelle-site, decision 17): / with install, MCP URL, a sign-in link to the server; /product | Designed (01, 01b) |
| Install page | /install | Folded into the site's /docs (start topic) and the landing install command | Designed (01) |
| Docs | /docs page | The site's /docs, rendered from the satelle help topics (help/), links repository docs | Designed (01) |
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
| GitHub app | Installations, repository binding, review and status publishing | A new App satelle-2 at the workspace: issues into the inbox, check runs and issue status out; members linked by origin; the reviewer still posts approvals with its own forge identity (section 11) (24) | Designed (integrations 03, 07, 08) |
| Documents, setup document | Imported documents, share links | Documents live in repositories | Dropped |
| Marketplace | Packs published to the server | Packs embedded in the binary (4.3) | Dropped |
| Intake rules | Queue rules raising items from GitHub events | One routing label per linked repository; stories into the inbox, parked by default (24.6) | Designed (integrations 05, 06) |
| Server admin | Users, accounts, workspace limits | Level 0 configuration | Dropped |
| Remotes and relay | Remote nodes and runs | satelle work on other machines (8.1) | Dropped |
| Live updates | satelled server-sent events | Long poll of the frame | Designed (02) |
| 1.x public paths | /install, /blog, /app/*, /d/<token>, /mcp, /github/webhook and the rest on satelle.dev | Answered by the site after the apex moves: served, redirected to the server, or gone with a notice (23.10) | Designed (cutover 08) |
| Moving a repository off 1.x | None (1.x upgrade --archive moves pre-1.0 trees only) | satelle migrate-1x with its record and restore; the v1.* doctor checks (23.7) | Designed (cutover 01, 03) |

## 18. CLI surface

Appendix L lists every command. Groups: setup (init, install, member, pack, validate, doctor, factory doctor and setup, help, policy apply, principal add;
init creates a new factory, factory setup prepares an existing one on a new host, 4.1),
driver (serve, work), intake (story new, goal new: any principal with role intake, person or agent, an agent's story new subject to the
limit on open work, 5; at a hub a person's sign-in, the driver's follow-ups (12.1), or an agent under the sign-in of the person whose session it runs in, never a lease credential (22.5); story done: the owner), operator
(open, answer, resume, cancel, escape, classify), read (tui, status, flow, log, pull), agent (8.3), message (8.4) and harness (hook). Plain satelle prints the overview and exits 0.
satelle login [URL], logout and whoami sign in to a hosted hub; hub invite, members and grants administer sign-in
(17.3). satelle story import-1x (the owner) imports 1.x stories into the factory once (17.4.7); satelle story export-1x writes
the file from 1.x's MCP read tools, and satelle migrate-1x member|self|control|restore|list|parked moves a repository off 1.x
and back, and marks a host parked (23.7, 23.8, 23.11). --hub URL and --token-file PATH select a remote hub; exit 0 is success, 2 a refusal or hold, 1 another failure. The
v2 commands not listed are removed (appendix B). satelle-server has no CLI beyond serving (17.1). Appendix H compares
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
17. [go] satelle-server: hosted hub, auth, web UI, factories, MCP, once /v1 is stable; its own release identity.
    Sign-in comes first, as docs/stories-login/ orders it (17.3), starting with sign-in, a landing page and one
    factory's hub. The public site (satelle-site, its own Fly app) and then the web UI and MCP follow, as
    docs/stories-web/ orders them (17.4).
18. [go] G28 with a fixture infra member. [local] satelle-server-infra joins only under 17.2.
19. [go] Self-hosting (22), as docs/stories-self-hosting/ orders it: agent unavailability, backups and risk rules;
    the constitution in every session; driver commands at the hub, the driver lease, offline behaviour and upgrade
    safety; the hosted ledger in Postgres and blobs in Tigris; the command authority table (22.5). [local] satelle-2-factory's ledger seeded to the hosted hub and its driver upgrading itself.
20. [go] Cut-over from 1.x (23), as docs/stories-cutover/ orders it: the v1 doctor checks, satelle migrate-1x, the
    1.x exporter, the hub moved notice and the site's 1.x paths. [local] a second factory beside 1.x, each repository
    moved, the final import, 1.x parked, the apex moved, the names swapped.

## 21. Decisions taken

Owner decisions and the orchestrator's answers to revision 2's open questions. Each is revisable by a process item.

1. **Governance.** This is a prototype; the owner is not an approval step in building it. Repo agents are the
   feedback loop: an independent reviewer of another model family approves, the owner tests the result.
2. **Format.** Process files are TOML.
3. **Principals** are held at the hub, set by a person, never tracked.
4. **Goals.** G09 to G12 are re-specified on Git; G13 is proposed for removal in section 19.
5. **Landing** is by pull request, merged by the landing step; approvals are posted by the reviewer agent's forge
   identity, never by a person (11, 14).
6. **Servers.** satelle-server-2 folds into satelle serve and the satelle-server server, both in this repository (17).
7. **Defaults** are the proposed values, held as substrate and changed by process items: promotion after 10 runs
   over 3 items with no false positive in the last 10, by a reviewer agent's approval; escape window 24h; repeat 2
   in 14 days, holding only affected items; 3 refusals per lease; 3 open requests and 2 request rounds per item;
   6h judge wait; 300s leases; rounds as in A.3; rosters as in A.1; offline file-tool refusal as in 7.
8. **Exit test** approval is by an agent of another model family, not the operator's word.
9. **Gates** run on the serve host only. Amended by 22.6 decision 2 (the owner, 2026-12-16: "a machine drives a story
   to terminal"): with several hosts, a story's gates, judges and release run on the host the story is bound to, and
   every result records where it ran.
10. **Packs** are embedded in the binary; Git URL packs come later.
11. **Known limit:** agents run headless with edits accepted and without OS isolation during the prototype; writes
    outside declared checkouts are unseen (9.4).
12. **Known limit:** local person authentication is attribution only (15.4).
13. Reviewer scope by round (12.1); launchers are substrate, reviews cold (8.2); agents are a pool, Satelle selects (8.2);
    gates and the ledger are the fundamentals (1); messaging after sync (8.4); Linux first, tests local then forge (20);
    monitoring is satelle tui over attachable terminals (16).
14. **Hosted sign-in** (d02, the owner: "users need to be able to authenticate to the hub without a token"):
    satelle-server is public with sign-in built in, its own authorization server for the CLI and a relying party of an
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
    authorization server; 1.x stories are imported once into a factory's ledger; the routes and features work on either
    ledger store, and the hosted satelle-server moves to Postgres and Tigris under decision 21, sign-in records first
    (sto_55ac0cc2) (17.4, 22.4).
17. **The site and the server are two binaries** (2026-12-16, the owner: "Need to choose if the web service and
    authenticated service(s) should be different binaries. Noting, that the split (may) creates a efficient change
    channel"). Decided: two binaries from this one repository, deployed as two Fly apps. cmd/satelle-site is public
    and stateless (landing, product, docs generated from satelle help topics at build time, a sign-in link to the
    server; no secrets, no database, no sessions, no cookies; final domain satelle.dev). The server (cmd/satelle-server,
    hosted as satelle-2-server) holds Clerk sign-in, the CLI OAuth and device login, the hub, the
    signed-in story and ledger web UI, the /account pages and MCP (final domain app.satelle.dev, v2.satelle.dev until
    v1 is parked). Rejected: one binary, because a public-page change would restart the hub and wait behind the
    server's review; and splitting the signed-in UI or MCP from the hub, because it needs an internal API and token
    passing between services. Consequences: shared assets (CSS, design tokens, template partials) in one package
    (web/assets) used by both; the site has its own lightweight factory workflow (build, link check, page render
    check, deploy on land), separate from delivery; the server's public pages move to the site and the server keeps
    only a minimal signed-out page pointing to the site and sign-in (17.4.2); at cutover the Clerk redirect becomes
    https://app.satelle.dev/auth/callback and every host setting moves with it (SATELLE_SERVER_BASE_URL,
    SATELLE_SERVER_SITE_URL, SATELLE_SITE_SERVER_URL; 17.4.2); the two hosts are same-site, so the server's cookies stay
    host-only and every server POST checks Origin and CSRF. This revises decision 15's "the server is the only public
    surface" for pages only: the site serves static pages and holds nothing to protect, and the server stays the only
    authenticated surface, with the hub never exposed on its own.
18. **Factory ledger on the hub** (d05, the owner: "Recording the story ledger in the hub is also important to enable the
    self improving factory, both substrate and binary development"): every driver act is a hub command, one driver
    lease names the primary, an unreachable hub stops new work only, and the binary upgrades itself through install,
    self-test, reload and a health window with rollback; substrate never runs ahead of the binary (22.1).
19. **Constitution** (d05, the owner: "the constitution for each repo, which provides the agent an understanding of
    the repo, eg. satelle as the kernel not as the process"): the factory's and each member's live in the control
    repository, reach every session from the applied revision, and change only by a process item reviewed as
    weakening (22.2).
20. **Agent selection and backups** (d05, the owner: "Agent/model selecting as well, with backup agents to support
    agents when the service expires, like agy will overnight"): effective risk by station, story and rules;
    unavailability is infrastructure for performers too; declared backups keep cross-family review (22.3).
21. **Hosted hub storage** (d05, owner fact: v1 kept its ledger in Postgres with compare-and-append and LISTEN/NOTIFY
    and bodies in Tigris; satelle-2-db exists): satelle-server keeps each factory's chain in Postgres, compare-and-append
    on the factory head, fans out by LISTEN/NOTIFY, and keeps blob bodies in Tigris; the volume keeps nothing the
    server needs (22.4).
22. **Only the kernel moves a story** (d05, the owner: "The transition from eg. state/step 1 -> 2 via a gate, is
    controlled by the satelle kernel. The agent does NOT, CANNOT change/move a story's status/stage"): at a hub an
    agent holds a lease credential on one item and no command that records a transition; only the driver principal
    records gate results, from which the kernel computes the transition; person acts need a person's sign-in; every
    command is authorised by a default-deny table; OS separation of sessions from serve's credentials closes the last
    hole (22.5).

23. **Replicas hold the active set** (sto_e5082044, the owner: "All agents need active and backlog (prove out) but
    completed/cancelled stories are online unless required"): a replica, the driver and every agent session hold
    active and backlog items in full and finished items as stubs, fetched from the hub when a command needs one; the
    chain stays verifiable through an index verified at pull, the seal binds a per-item digest manifest, and hook
    observations live in a hub-side log outside the chain (7.1).

24. **Cut-over from 1.x** (2026-12-17, the owner: "need to plan a cut over (for the above), remove satelle v1, replace
    with satelle v2, not only binary swap, but web site etc."): one ordered plan, C1 to C19 (23.2), each step proven,
    recorded and reversible; a second factory beside 1.x on a local hub first, its repositories moved one at a time
    by satelle migrate-1x, never driven by both versions; 1.x history imported once after 1.x is frozen; 1.x parked,
    not deleted, recorded by the owner's done of a process item; the apex moves after parking; only the binary on
    PATH and the repository satelle-2 drop the 2 (23).

25. **Workspaces and integrations** (2026-12-17, the owner: "the online workspace (rename factory) is important to
    enabling external integrations, like github (first)"): the hosted face of one factory is called a workspace in
    the server's pages, URLs and MCP tools, while the kernel, CLI and ledger keep factory; this amends decision 16's
    retirement of the word and keeps its rejection of any grouping above the factory. Integrations are one mechanism
    at the workspace, configured by its owner, with credentials only as server secrets and per-call tokens, inbound
    events submitted as inbox stories (parked by default) by a non-person integration principal, outbound status
    posted from ledger events through an outbox woken by LISTEN/NOTIFY and per-row deadlines, and no integration
    moving a story; GitHub first, as a new App (24).

26. **Landing through the forge's pull request** (sto_49fcbf34, 2026-12-18: the first business factory to move from
    1.x keeps its controls in Azure DevOps pull request policies): a member may declare landing = "forge-pr". The
    driver then opens one pull request per story at its first present and updates it on rework, a forge gate reads
    the forge's state for the presented revision through one interface (GitHub and Azure DevOps), a reviewer's
    verdict is cast as a vote by a named review identity, a person's approval is only read from the forge, and the land
    station completes the pull request with the forge's merge, one story per candidate. Satelle never pushes to a
    protected branch in this mode and never uses a bypass permission; a refused land holds the item with the forge's
    reason (25).
27. **Proof before done** (2026-12-18, story sto_4fff65d5: "an owner whose stories are only finished when a deploy
    proves them"): the stations after a landing are commands or requests for a person's act with a verify command; a
    story waits at landed and is done only when the last passes; a failure routes the candidate to a recovery station
    the workflow names (a person's decision, a follow-up story or a revert candidate), never to a silent done; the
    train lock passes at the landing, at most unproven landed candidates are unfinished, and one candidate is in an
    environment at a time (26).

**What needs a person:** spend (paid services, model plans, quota); credentials (issuing, rotating and placing
tokens and secrets, including the reviewer and landing forge identities); security settings (branch protection, OS
users, isolation, grants); external accounts (forge, hosting, DNS, model providers); and the cut-over's acts listed in 23.13 (migrating a
repository off 1.x, the freeze and final import, the parked and validated records, archiving and renaming
repositories). The rest is settled without one.

## 22. Self-hosting: the factory's ledger on the hub, the constitution, agent selection and fallback

Three owner requirements (December 2026) extend sections 7, 8, 12.2 and 13; 22.4 places the hosted hub's ledger
and blobs (an owner fact of the same day), and 22.5 makes the owner's rule that only the kernel moves a story an
enforced, tested requirement. 22.6 makes the hub every story's inbox and decides the hosts that register with it and
pull and execute its stories (owner answers of the same month; its stories are in docs/stories-inbox/). Each
subsection states what exists, the
decisions and the alternatives rejected; the stories that deliver them are in docs/stories-self-hosting/, and open
questions with recommendations are in its README.

### 22.1 The factory's ledger on the hub, and a driver that upgrades itself

Owner: "Recording the story ledger in the hub is also important to enable the self improving factory, both substrate and binary development."

**Today.** satelle-2-factory's ledger is local (.satelle/runtime/ on the factory host), and satelle serve there is its
hub and its driver. A serve on a machine joined to another host's hub drives only trains (cmd/satelle/serve.go
serveJoined; satelle help commands), because the driver writes its own acts straight to factory.Factory
(agent.selected, lease.lapse, driver.wait, driver and launch holds, verdicts, gate results, rebase records, run
adoption), while /v1 carries only claim, renew, release, worktree, bind, push, present, session.launch, session.state,
park and the train commands (hub/protocol.go). The hosted hub https://v2.satelle.dev (satelle-server) serves one factory,
claimed on 2026-12-16. Self-reload (driver/reload.go: between sweeps, when the executable's content changes, verify
the new file with satelle version, settle, hand the live sessions over and re-execute in place) and post-land command
stations exist on satelle-2 main, but satelle-2-factory's release workflow ends at land, so a landed fix still waits
for a person to rebuild serve's executable (factory story driver-post-land-and-self-reload, sto_b1e83108). On
2026-12-16 a serve whose satelle.toml left [driver] reload unset (then: never re-execute) kept running an older build
than the CLI after satelle-2/bin/satelle was rebuilt, could not read the state the new CLI wrote (sweep: state.json:
unknown field "Hooks") and stalled for about 10 minutes, until reload = ["binary", "policy"] was declared by hand.

**Decisions.**

1. **Every driver act is a hub command.** The driver works through one interface, the driver ledger, with two
   implementations: the local store (this host is the hub, as today) and the joined replica (the hub is elsewhere:
   another host's satelle serve, or satelle-server). /v1 gains a command for each act the driver records:
   agent.selected, agent.unavailable and agent.recovered (22.3), launch holds, lease.lapse, driver.wait,
   driver.hold, gate results, judge verdicts, rebase records and run adoption. The hub applies each through the
   same factory transaction a local store applies, so every rule has one implementation. Each is the driver
   principal's act (role driver) and names the item epoch it concerns. A serve joined to a remote hub then drives
   stories as a local serve does; "joined, it drives only trains" is withdrawn. Two existing commands need driver forms:
   session.launch and session.state serve only satelle open today (factory.LaunchInteractive and SetOwnRunState refuse a
   dispatched session), and claim carries neither the selection nor the agent principal it is for; both gain them
   (22.5 decision 3). The factory methods that take a before *State (RecordChecks, AdvanceUngated, RecordRebase,
   RecordRebaseConflict) cannot cross /v1: each command carries its preconditions as values instead (item epoch,
   presented revision, policy revision, driver epoch), and the hub refuses one that no longer holds.
2. **Item leases stay at the hub.** claim picks an item, increments its epoch and records the lease under the hub's
   lock (7), so two machines never work the same story, whether they run serve or work. Sessions act with lease
   credentials scoped to principal, item and epoch (17.3, docs/stories-login/06), so a session on one machine cannot
   act on another's item, and a machine's grant never reaches a session. A recorded session not yet confirmed stopped
   blocks a claim only on the host that launched it (Run.Driver names the host; the claiming host is the one the
   claim's credential names): that host confirms it stopped before reusing its worktree, as today, while another host,
   with its own worktree, may claim once the lease has lapsed at the hub. The claim records the earlier run as
   superseded; when its host returns it finds the lease fenced, stops the session through its launcher and keeps
   unpushed commits as orphan/<id>-<epoch>. Today any unresolved run blocks every claim (factory/lease.go claimable)
   and a session on another host is never probed (driver/driver.go probeRun, foreign), so a crashed or disconnected
   machine would wedge its story until it came back.
3. **One primary driver per factory, held as a lease at the hub.** Gates, judges and candidates run in one
   environment (decision 9), and lapses and waits are settled by one authority. The hub keeps a driver lease on the
   factory (driver.claim, driver.renew, driver.release): exclusive, with an epoch, 300s, renewed at a third, needing
   role driver. Its holder is the **primary**: it dispatches agent stations and also runs the gate queue, judge and
   approval stations, the lapse and wait sweeps and the trains. Every other serve is a **standby**: it dispatches
   agent stations only (claiming items at the hub within its host's max_parallel) and claims the driver lease when it
   is free. Every primary-only command (gate result, verdict, lease.lapse, driver.wait, driver.hold, train step)
   carries the driver epoch and the hub refuses a stale one. A fenced primary records nothing more, becomes a standby
   and keeps supervising the sessions it launched: their item leases are theirs, not the driver lease's. A gate or
   judge run whose result is refused as fenced is discarded, and the new primary runs it again on the same revision.
   With one machine nothing changes: its serve is the primary.
   **Amended by 22.6 decision 2** (the owner, 2026-12-16: "a machine drives a story to terminal"): the first host to
   claim a placed story is bound to it and runs its agent stations, gates, judges, approvals and its release to the
   terminal station; standbys no longer dispatch only, and the primary no longer runs every story's gates, judges and
   trains. The driver lease stays for the factory-wide acts (host.expired and the lapses of an expired host's leases)
   and as the reference build a host must not be behind; one environment per story replaces one environment per
   factory.
4. **An unreachable hub stops new work, not running work.** The driver tells unreachable (a connection error, a
   timeout, 502 to 504, 503) from refusal (401: refresh once, 17.3; 403: role or grant revoked, so the driver stops
   and says why; 409 fenced: demote, or give up that item's work). While the hub is unreachable the driver claims
   nothing and starts no gate run; status and tui show the hub unreachable since T; it retries with backoff (5s
   doubling to 60s). Running sessions work on: renewals are retried at each tick and the cached lease expiry is the
   limit, so an outage shorter than two thirds of a lease costs nothing. At the cached expiry the driver stops the
   session through its launcher and keeps the worktree; at reconnection the hub has recorded the lapse, unpushed
   commits are kept as orphan/<id>-<epoch> (7) and the next dispatch names the orphan in its context. A gate run in
   flight completes; its result is submitted at reconnection and accepted only if the driver epoch and the item's
   presentation are still current, otherwise discarded and run again. The driver queues no state-changing command
   for replay: what needs the hub is not done offline, and only observations go to the outbox (7). The driver lease
   lapses after 300s unrenewed, so another reachable machine takes over, and a returning primary finds itself fenced
   and becomes a standby.
5. **The binary upgrades itself in guarded steps.** The kernel names no build command: the steps are substrate
   around kernel mechanisms, two of which exist (post-land command stations, self-reload) and three of which are new
   (self-test, the health window with a rollback guard outside the binary, and a station step that settles on the
   upgrade).
   - *Reload is on by default.* An unset [driver] reload reads as ["binary", "policy"] (kernel.Driver.EffectiveReload),
     so a rebuilt or updated executable, or a changed [driver] restart, takes effect with no one restarting serve, and
     the driver never runs an older build than the CLI and hooks that share its file. reload = [] opts out (serve never
     re-executes); an explicit list is taken as written. Unset and [] stay distinct wherever the declaration is decoded
     or copied (an empty TOML array decodes to an empty, non-nil list). Every reader asks the effective value
     (kernel.Driver.ReloadsOn), never the declared field: the settle = "upgrade" check below, validate's "restart is
     set but reload does not list policy" warning (not raised for an unset reload) and the reloader itself. satelle
     doctor and satelle status print the effective reload and whether it is the default or declared (reload: binary,
     policy (default)); doctor warns when "binary" is not in it, since serve then keeps running its old build after the
     executable is rebuilt or updated.
   - *Install, after land, settled by the health window.* The release workflow of the member that builds Satelle
     declares a post-land station, install = { action = "run", command = "install", settle = "upgrade", rounds = 2,
     next = "done" }, and the member declares its install command (for satelle-2, sh {scripts}/install.sh {sha}: build
     the landed revision in a clean detached checkout into a staging path, self-test it, then swap). settle = "upgrade"
     (new) means the command passing does not move the candidate: the step records the installed executable's digest
     on the candidate, which stays at install, in flight, until the driver records driver.upgraded for that digest
     (it then moves to next) or driver.rolled-back for it (a fault with cause upgrade on the candidate, which holds it
     at install with the evidence; a repeat raises a correction, 12.4). Without it the candidate would be done before
     the new image ran, and a fault on it would be refused (factory.RecordFault takes only an item in flight). A failed
     install command holds the candidate at install with its output; the landing stands and nothing is un-landed. The
     install command refuses to run while an earlier attempt is unsettled (runtime/driver-upgrade.json present), so
     satelle.prev is never replaced by a build that has not passed its window. Two rules keep the step from wedging or
     repeating itself. (1) An install that changes nothing settles at once: when the command passes and the installed
     executable's digest equals the one the driver runs (driver/reload.go Reloader.Running), as for satelle-2-infra's
     install, which installs nothing, the step moves the candidate to next in the same transaction, since no reload
     will ever record driver.upgraded for it (the reloader re-executes only when the digest changes, Reloader.due). (2)
     A step that installed a new digest marks the candidate awaiting that upgrade: the train sweep does not claim it or
     run its install again, and factory.RecordTrain refuses another install step for it, until driver.upgraded or
     driver.rolled-back for that digest settles it. Without this the new image's first sweeps, inside the health
     window, would find the candidate active and unleased at install (driver/train.go Sweep, trainActive), rerun the
     install command against their own unsettled attempt, fail and hold a healthy upgrade. A settle = "upgrade" station
     is a validate error unless the effective [driver] reload includes "binary" (an unset reload does), and an upgrade still awaited after the
     infrastructure bound (6h, 12.2) holds the candidate as infrastructure naming the digest, so a reload that never
     comes is bounded and visible.
   - *Self-test before the swap.* satelle serve --self-test, run by the staged binary, loads the applied policy (git
     show at the hub's applied revision), opens the replica read-only, verifies its chain and the sealed snapshot, makes
     one dry sweep that selects and plans but sends no command and launches nothing, checks that the hub speaks a
     /v1 protocol version it speaks, and exits 0. Only then does the install command rename it into the driver's
     executable path, keeping the previous binary beside it (satelle.prev).
   - *Reload, then a health window, with a rollback that runs none of the new build's code.* With "binary" in the
     effective [driver] reload (the default), serve sees its executable's content change and re-executes between sweeps (driver/reload.go). The
     reloader knows which candidate installed the new digest from the install step's record. Before exec it writes
     runtime/driver-upgrade.json: from and to digests, the previous binary's path, that candidate, and a deadline (now
     plus [driver] health, default 2m). Three guards bound a bad build. (1) The new image arms a timer at start and
     exits with status 75 if it has not completed three sweeps that reach the hub by the deadline; ticks at which the
     hub is unreachable do not count, and the deadline moves by the outage (decision 4), so an outage never rolls back a
     good build; the reloader also defers a re-execution while the hub is unreachable. (2) The user service runs serve
     with a systemd watchdog (WatchdogSec, pinged once per completed sweep), so an image that hangs is killed. (3) The
     service's ExecStartPre runs a guard script the install command places beside the binary (POSIX sh, no satelle
     code): a service start that finds an unsettled attempt in driver-upgrade.json means the new image died (the
     re-execution itself is no service start), so the guard restores satelle.prev to the executable path and marks the
     attempt rolled back before serve starts. A build that panics in init, rejects its flags, cannot read the file or
     hangs is therefore replaced without running any of its own code; the restored binary records driver.rolled-back
     (the to digest, the exit status the service reports) and the fault on the candidate, and removes the file. A
     healthy image records driver.upgraded (host, from, to, build commit, candidate) and removes the file. The failing
     digest is not tried again until the executable changes. A reboot inside the window also rolls back: conservative,
     and the owner reruns the install. The unit (Restart=always, WatchdogSec, ExecStartPre) is the host's Level 1
     setup (docs/RUN.md, Linux first, 20); without it serve warns at reload that rollback is best effort and doctor
     reports it. satelle service install generates the unit (amendment below); the upgrade lines (ExecStartPre,
     Type=notify, WatchdogSec) come with service-04.
   - Hooks run the file their shims name, the same executable, so sessions pick up the new build at their next hook
     call; a broken hook gives no decision and is recorded (9.3).
   - *Standby hosts follow.* A standby that sees driver.upgraded for a build its own is behind runs its member's
     install command itself between sweeps, with the same self-test and window.
6. **Substrate reaches the driver by apply, never by pull, and never ahead of the binary.** .satelle/ changes land
   through the substrate workflow (13) and take effect when apply records the new revision at the hub; the driver
   reads live decisions at that revision with git show (9.2) once it has fetched the control repository (a machine
   whose fetched revision differs does not claim, 7). Three guards keep a process change from breaking the driver:
   (a) satelle.toml may declare [driver] requires = "<version>". It is read before the strict load, by a lenient parse
   of that one key (policy.Load refuses unknown keys, policy/load.go decode, so a revision with keys the running build
   lacks would otherwise fail before requires is seen), and checked against the build the primary runs, which the
   driver lease carries (driver.claim and driver.renew record the build's version and commit; driver.upgraded is not
   the source, since a binary replaced by hand records none). A revision that requires a newer build is not a
   rejection: the gate that runs policy-validate records a driver wait naming both versions, with no round counted, and
   the item waits at that station until the primary runs a build that satisfies it; apply checks again. It is a driver
   wait (factory.DriverWait, no gate named), not a gate's infrastructure wait, so the 6h bound on gate waits
   (factory/checks.go WaitBound) does not hold it: a release can take longer, and status shows the wait with both
   versions. (b) Apply
   refuses a revision the primary's build cannot load. (c) Validate is given the applied policy (today policy.Validate
   takes only the authority), so it errors no-process-route when a revision removes the last substrate workflow of an
   applied policy that has one: the process cannot remove the route by which it is repaired (an error, where
   no-process-route was an advisory). A feature that spans both lands as a
   binary story first and a process item second.
7. **Server before client.** satelle-server is released and deployed separately (17.1). A landed client change that
   needs a newer /v1 protocol fails its self-test against the hosted hub and holds at install until satelle-server is
   deployed with it; satelle-server accepts the previous protocol version, so a deployment never strands running
   drivers.

**Amendment (2026-12-16): each factory's serve runs as its own user service.** Decision 5 assumed a user unit the owner
wrote by hand; on 2026-12-16 the factory's serve pane exited 0 at a hand-over and nothing started it again. satelle
service install, run in a factory's control checkout, writes the systemd user unit satelle-serve-<name>.service
(<name>: satelle.toml's name) and enables and starts it; satelle service restart, status and uninstall stand beside it
(docs/RUN.md, satelle help commands). The division of work: the service manager restarts serve whenever it stops
(Restart=always) and starts it at boot (with lingering, which only the owner enables); serve reloads itself (decision
5); the install station or an update installs the build. The unit runs serve with KillMode=process: serve hands its
live sessions over on SIGTERM, and the sessions it launched stay in its cgroup, so the default control-group kill would
end them at every restart. The environment serve needs (PATH, and the variables the owner names) goes to a 0600 env
file the unit names, never into the unit. Each factory is supervised on its own: a unit per factory, no host-wide
supervisor, and no timer or sync pass (the replica syncs on each command; factories on one host already share the
per-host gate slot). Linux first; macOS (service-05) and Windows later. One serve runs per factory per host
(service-03, the runtime serve.lock): a serve started by hand beside the unit is refused before its first sweep, and
while a hand-started serve holds the factory the unit's serve is refused and retried every RestartSec until it stops,
then takes over and adopts its sessions. Serve's self-reload (decision 5, reload by default) re-executes in place, so
the unit's main PID and the claim it holds survive a reload.

**Migrating satelle-2-factory's ledger to the hub.** satelle hub seed URL uploads a local ledger (events, blobs,
applied policy, principals; no tokens) to a hub awaiting its owner, retires the local writer and joins the checkout in
sign-in mode (17.3, login-04). satelle hub seed --check reports these preconditions and changes nothing:

1. The hosted hub runs a satelle-server build with the driver commands (decision 1) and the driver lease (decision 3),
   device login (login-05, pinned by infra-11) and lease credentials (login-06), and keeps ledgers in Postgres and
   blobs in Tigris (22.4), so the seed is written there and the ledger moves once.
2. The hub awaits its owner (an empty volume). A hub claimed blank with satelle hub init, whose ledger holds only its
   init events (the owner principal; no item, session, blob or applied policy), accepts satelle hub seed
   --replace-blank from its bound owner; any other non-empty hub refuses the seed, since divergent ledgers are never
   merged (1).
3. The local ledger is quiet: serve drained (satelle serve --drain) and stopped; no live lease; no candidate between
   merge and land; no queued gate run; an empty outbox; store integrity and the hash chain verified (satelle doctor).
4. SATELLE_SERVER_OWNER_PRINCIPAL (bobmcallan) is a person with role owner on the local ledger, and principals exist for
   the driver (role driver) and for every agent agents.toml declares, with their station roles (the hub checks them
   when the driver claims for an agent, 22.5).
5. The applied policy revision is on the control repository's origin main, and the blobs fit the seed limit (1 GiB).
6. A copy of .satelle/runtime/ is kept (runtime.local.bak) before the upload.

Advisory before a second machine drives: substrate names no host path (satelle-2's land names
/home/bobmcallan/...; {scripts} is the portable form satelle-2-infra already uses). After the seed the owner approves
satelle login --device --as driver on the factory host (its only device grant: agents act through lease credentials the
driver mints, 22.5), starts satelle serve (it claims
the driver lease and drives stories) and satelle status shows the seeded head at the hub. Going back is possible only
while the hub has recorded nothing after the seeded head, and only by retiring the hosted factory first: satelle hub
unseed --restore asks the hub to record hub.retired for the factory (it then refuses every later command for it, as a
retired local writer does, factory/retire.go) and only after that answer restores runtime.local.bak and removes
hub.local.toml, so the factory never has two live writers with one hub ID (1). After any later event the hub's ledger
is the factory's and the backup is evidence.

**Rejected.**

- *A ledger per machine, synchronised.* Merging divergent ledgers is a non-goal (1); one writer per factory is the
  fundamental.
- *Dispatch by the hub.* satelle-server never dispatches or runs gates (17.1); agents run on the owner's machines with
  their credentials.
- *A primary per member.* Gates' one environment (decision 9) and one sweep of lapses; a driver lease per member is
  the same mechanism if it is needed later.
- *Queuing driver commands offline for replay.* Replayed claims and verdicts against a moved ledger are the divergence
  the hub prevents.
- *A person rebuilds and restarts serve after each landing* (today). The requirement is a factory that improves itself.
- *Blue/green drivers* (a second serve on the new build takes the driver lease while the old one drains). The driver
  lease makes it possible later; the in-place re-execution keeps sessions as children and is built.
- *A build step in the kernel.* The kernel names no process; install is a member command.
- *One host-wide service for every factory, with a sync timer* (satelle 1.x: one satelled unit and satelle-sync.timer
  running ledger autosync over every registered project every 30 s). The timed pass strained hosts once several
  factories ran, and one supervisor stops or restarts every factory together; a unit per factory needs neither.

### 22.2 The constitution

Owner: "A noted item in V1 was the constitution for each repo, which provides the agent an understanding of the repo, eg. satelle as the kernel not as the process."

**What 1.x does** (orbelle/satelle and the repositories it governs). Each repository has .satelle/constitution.md, a
short Markdown file (front matter type constitution, title, description), "the local/repo definition the agent reads
as order-zero context, injected every session" (satelle-server's). It says what the repository is and is not, its
boundaries with its neighbours and its ground rules, and links principles by name; satelle's opens "satelle runs any
repo's process as configuration: the binary is mechanism, and process, gates and opinions are substrate under
.satelle/". Hooks inject it at session start ([hook] inject); a registered repository's part may carry its own, which
replaces the shared one for sessions seated only on it (internal/kernel/parts_rules.go); a constitution judge
(satelle-constitution-review) reviews each story's change against it, a drift review runs at release, and budgets cap
its bytes.

**What 2 has.** The kaikaku pack ships a constitution.md template and the constitution judge on process items; the
driver's prompt carries the control repository's .satelle/constitution.md at the applied revision (driver/prompt.go);
the screener reads it (15.2). Hooks do not inject it, judges' prompts do not carry it, a member has none of its own,
and satelle-2-factory has none.

**Decisions.**

1. **What it is.** The repository's order-zero context for agents: what the repository is and is not, its domain,
   its boundaries with its neighbours (what belongs here and what elsewhere) and the standing rules an agent there
   keeps, each in a line or two, naming principles for the detail. It names no station, gate, command or role: what
   must happen and what is checked is the workflow's (6). It is substrate: the kernel ships none, never interprets
   it, delivers it and lets judges cite it.
2. **Kernel and process.** The distinction it exists to carry is the one this spec rests on: **Satelle is the
   kernel; workflows, gates, skills, principles and the constitution are substrate** (3). An agent changing satelle-2
   builds mechanism that runs any process and never compiles this factory's process into the binary (rubric ids
   kernel-in-substrate, substrate-in-kernel); an agent changing .satelle/ changes the process as governed work (13).
3. **Where it lives.** In the control repository, read at the applied revision, never in a member (members carry no
   process, 5): .satelle/constitution.md is the factory's, .satelle/members/<member>/constitution.md a member's. A
   session receives the factory's, then its member's (the item's member for a driven session, the checkout's for an
   interactive one). Both apply: a member's adds to the factory's and cannot drop it. A single-repository factory has
   only the first. Format: Markdown with TOML front matter (title, summary). validate errors on a file that is not
   regular, on members/<name>/ naming an undeclared member and on a file above 8 KB, and advises no-constitution (a
   policy with workflows and no factory constitution), long-constitution (above 4 KB: it is in every prompt) and
   constitution-overlap (a member's bullet or sentence, normalised and at least 40 characters, that repeats the
   factory's or another member's: a session would receive it twice, or the copies drift).
4. **How it reaches every session.** From the applied revision only (git show, 9.2), never the working tree, so an
   unapplied edit is inert.
   - Driver-launched sessions: the prompt carries it first, then the member's (8.2).
   - Judges, reviewer-approvers and the screener: their cold prompt carries it, and it is part of the prompt recorded
     with the verdict (12.1).
   - Interactive sessions in the control checkout, a member checkout or a story worktree: the SessionStart hook, and
     again after compaction, adds it after Satelle's own lines. If it cannot be read within the hook's budget the hook
     says so in one line and records the gap (9.3). satelle context prints it.
   - satelle constitution [--member M] prints the composed text.
5. **How it changes.** Only through a process item on the substrate workflow (13), like every file under .satelle/.
   Because it frames every agent, a change to a constitution file counts as weakening: the weakening builtin reports
   it, so a second reviewer of another family than the author's approves too (13). An owner ruling that sets a
   standing rule is recorded by a process item citing it: in the constitution when it bounds the repository, in a
   principle when it explains one topic. The screener's findings name a forwarded request the constitution should
   have settled, which is a cue for such an item.
6. **Principles and skills.** The constitution is short and always present; a principle is one rule explained,
   loaded when a station or skill names it (8.2) and named from the constitution without being loaded by it; a skill
   is how to do one station's task; a workflow and its gates say what must happen and check it. Judges cite the
   constitution with the rubric id contradicts-constitution.

**Rejected.**

- *A constitution in the member's own .satelle/* (1.x's shape). A member holds no process, and a story branch in the
  member could change it outside Kaikaku.
- *A member's constitution replacing the factory's* (1.x parts). A member could drop factory-wide rules by omission.
- *A principle with applies_to = "*".* Principles load on demand; the constitution's point is that it is always there.
- *The owner's word on each change.* The owner is not an approval step (decision 1); weakening review adds the scrutiny.
- *Parsing it into enforced rules.* Enforcement is what gates are for; the constitution is read by agents and judges.

### 22.3 Agent and model selection, and backup agents

Owner: "Agent/model selecting as well, with backup agents to support agents when the service expires, like agy will overnight." Earlier: "move towards dynamic agents based upon task/risk".

**Today.** agents.toml declares a pool (harness, model, family, cost, suited_to, max_risk, max_parallel, launch,
read_only); a station pins an agent or declares task and risk; the driver selects suited, risk allowed, installed,
with a principal holding the station's role, under max_parallel, then the cheapest, then the least recently used, and
records agent.selected (driver/select.go). Judges come from ordered rosters: a quota (exit 75, or a first line
SATELLE-WAIT quota|busy [reset]) records judge.unavailable and the next legal entry is asked; a launch failure is a
wait (12.2). A performer has no such path: a session that cannot start, or stops on a quota, ends without satelle
done, which is a lapse, dispatched once more and then held as abandoned (factory.Lapse). satelle-2-factory pins
claude (Opus through Claude Code) at code and has one reviewer, gemini through Antigravity (agy), the only entry of
every roster (the owner excludes gpt and grok models). When agy's session expires overnight every review waits until
the morning, and a performer's quota would hold stories as abandoned; Antigravity's quota and session expiry are a
present risk (owner, 2026-12-16), so Gemini reviews must keep running through another service.

**Decisions.**

1. **Effective risk, by station and by story.** A station declares task and risk, or pins. A story may declare risk,
   and agents.toml [[selection.risk]] rules raise it by the item's member, category, kind or tags (for example every
   story of satelle-2-infra, or one tagged surface:kernel, is high). The effective risk is the highest of the
   station's, the story's and every matching rule's: nothing lowers it below the station's, so no item talks itself
   into a weaker agent. With [selection] escalate_on_rework = true, each rejected round at a station raises the
   effective risk there one level for the next dispatch (up to high). Selection then runs as today, so the model
   follows the risk: one harness with several models is several pool entries (claude-opus, max_risk high, cost high;
   claude-sonnet, max_risk medium, cost medium), and the cheapest agent allowed at the effective risk wins.
   agent.selected records the effective risk and where each part came from.
2. **Unavailable is infrastructure, for performers as for judges.** A launch is unavailable when its session exits
   75, or prints a first line SATELLE-WAIT quota|busy|expired [reset] (the judges' convention, now every launch's), or
   exits before its session binds (8.2) with output matching one of the agent's [agents.X.unavailable] output
   patterns, or cannot be executed. The driver records agent.unavailable (agent, cause quota, rate-limit, expired,
   auth or launch, the reset when known, the output as evidence), and the agent cools until the reset, else for its
   cooldown (default 30m, doubling at each consecutive unavailable launch up to 4h). For a performer the lapse that
   follows has cause unavailable: it counts toward no abandonment and no round, and the item is dispatched again at
   once to a backup, or waits. A session that bound and worked and then hit a quota is the same: the worktree is
   kept and the next session starts in situation resume. For a judge it is the existing roster fallback;
   judge.unavailable becomes agent.unavailable, since one agent has one quota whether it performs or judges.
   Unavailable lapses are bounded per item (default 6 in 24h); then the item waits for the earliest reset and, after
   the infrastructure bound (6h, 12.2), holds as infrastructure naming the agents.
3. **Backups are declared, ordered, cascade, and are legal by the same rules.** An agent may name backup = [...], other
   pool agents in order, and the list may hold several, chained: as Satelle 1.x designed its fallback agents (the
   owner's account), when one fails the next is tried. When the selected agent (the pool's choice or a station's pin)
   is cooling, the driver walks its backup list in order and takes the first entry eligible by every selection rule
   (suited, max_risk at the effective risk, installed, a principal with the station's role, under its own
   max_parallel, not cooling). An entry whose launch then proves unavailable is recorded (agent.unavailable, decision
   2) and cools, and the item is dispatched again at once, so the next selection passes over it to the next entry;
   the chain is walked one launch at a time until an entry starts or the list is spent, and then the item waits.
   **Only the primary's declared list is followed**: a backup's own backup list is not consulted when it stands in
   (it applies only when that agent is itself the selected or pinned agent), so everything a selection can fall back
   to is the one line in agents.toml, bounded and visible, and two agents may name each other without a loop. (Chose
   this over following backups of backups, which would make the reachable set a graph read across entries and need
   a cycle rule.) agent.selected records fallback, instead_of, the entry's position in the list and why each earlier
   entry was passed over. A roster entry is followed by its backups in place. Declaring a backup is the
   owner's authorisation of what it costs (spend is a person's decision, 21); spend = "paid" marks it in status and
   tui. An empty set is still a wait, never a silent fallback (A.1).
4. **Cross-family review survives every switch.** A judge or approver backup must be of a family other than every
   performer's on the item (12.2, unchanged). A performer backup of a family new to the item is eligible only if each
   review roster still ahead in its workflow keeps at least one declared entry of a family outside the item's
   performer families with the backup's added; otherwise it is dropped as "would leave no reviewer of another
   family". The natural backup is the same family through another service (Claude Code's subscription to an
   Anthropic API key; Antigravity to the grok CLI, which also serves Gemini models), which keeps the pairing. A
   family is the model's, never the harness's: gemini-4-neon is family google whether Antigravity or the grok CLI runs
   it, and cross-family review counts model families. The owner's rule "no gpt or grok models" is about models, so
   the grok CLI as a harness for a Gemini model is allowed, while an xAI model through any harness is not.
5. **Back to the primary.** A cooling agent is offered no work until its reset or cooldown passes; then, if it
   declares probe (a cheap command; exit 0 is available), the driver runs it once and records agent.recovered or
   cools it again, and without a probe its next real launch is the test. Every selection tries the primary first. A
   session running on a backup is never interrupted: it finishes its station and the next station or round selects
   again. satelle status and tui show each agent as available, cooling until T (cause) or in use as a backup for X.

6. **Assessed risk, after raise and at approval.** Owner (2026-12-17): "The risk (not just riskelle) is based upon
   the workflow (followed or not) and the actual change, if the change is high risk, however the process shows deep
   testing and validation then the risk is 'normal' and the pr is assessed by the reviewer/approver and passed." and
   "if the story is rated high, then redo, break down and complete." A workflow may declare, at its start station
   beside its shape gate, a gate of kind assess (skill, roster, panel 1). Once the shape gate passes, the story is not
   placed: it waits in the inbox (state assessing) until the driver runs a cold, read-only judge from the gate's roster,
   of a family other than every performer family the workflow can dispatch and other than the raising agent's (a
   roster with no such entry is a validate error naming the gate and the roster). The judge gets the skill, the story
   and its criteria, the member's composed constitution and the likely-touched paths from the section the skill's
   front matter names (paths), and reads a clean checkout of the member's main at a recorded base; prompt and context
   are recorded by digest as for every judge. The skill's front matter declares levels (ascending) and factors; the
   judge returns RISK LEVEL, one line FACTOR LEVEL REASON per factor and any FINDING lines, and the kernel records
   risk.assessed (moment raise, level, factors, findings, judge, family, policy, base). A verdict with no RISK line,
   an undeclared level or factor, a missing factor or text that does not parse is the highest declared level, and the
   event names the defect as a workflow failure; a judge unavailable on quota or launch is a wait on the roster, never
   a level. The workflow's [risk.levels.LEVEL] table says what each level does: at_raise = "return" keeps the story
   unplaced, returned to the inbox with the assessment's findings (what makes it that level and how to split it),
   within the start station's rounds; satelle story revise records a revision that is assessed again; no Andon request
   is opened. at_raise = "proceed" places it, the level becomes the item's risk, and selection = RISK raises the
   effective risk (decision 1) with source assessment, never lowering it. At approval, an approval gate whose skill
   declares the same levels takes a first line RISK LEVEL REASON from its reviewer; the kernel records risk.assessed
   (moment approval, revision, approver), and that level decides over the one at raise (a missing or garbled line is
   the highest level). at_approval = "proceed" advances on the agent's approval; at_approval = "andon" with request
   naming a requests policy of mode approval opens an Andon approval request scoped to the item and the exact
   revision, and the item waits until a person answers approved (it advances) or otherwise (it returns along the
   station's return with the answer as its finding). The kernel ships no level, rubric or action: a policy without an
   assess gate or [risk.levels] runs as before, and one with its own levels takes only the actions it declares. Only the
   driver records risk.assessed; no command a performer or a story's author can run records or changes it.

**What the owner configures** in agents.toml (satelle-2-factory, illustrative; doctor --agents --live checks every
launch and probe):

    [selection]
    escalate_on_rework = true
    [[selection.risk]]
    when = { member = "satelle-2-infra" }
    risk = "high"
    [[selection.risk]]
    when = { tags_any = ["surface:kernel", "surface:hub", "surface:auth"] }
    risk = "high"

    [agents.claude]                      # Claude Code, the owner's subscription
    harness = "claude"
    family = "anthropic"
    model = "opus"
    cost = "medium"
    suited_to = ["plan", "code", "recover"]
    max_risk = "high"
    max_parallel = 3
    launch = ["claude", "-p", "{prompt}", "--model", "opus", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]
    backup = ["claude-api"]
    [agents.claude.unavailable]
    output = ["(?i)usage limit reached", "(?i)rate.?limit", "(?i)oauth token has expired|please run /login"]
    cooldown = "30m"

    [agents.claude-api]                  # the same family through an API key: paid
    harness = "claude"
    family = "anthropic"
    model = "opus"
    cost = "high"
    spend = "paid"
    suited_to = ["plan", "code", "recover"]
    max_risk = "high"
    max_parallel = 1
    launch = ["claude-api", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]   # a wrapper on PATH holding the key

    [agents.gemini]                      # Antigravity: its quota and session expire
    harness = "agy"
    family = "google"
    model = "gemini-4-neon-high"
    read_only = true
    launch = ["agy", "--model", "gemini-4-neon-high", "-p", "{prompt}"]
    backup = ["gemini-grok"]             # more entries chain: tried in order, each by every rule
    probe = ["agy", "--model", "gemini-4-neon-high", "-p", "Answer ok."]
    [agents.gemini.unavailable]
    output = ["(?i)session (has )?expired|sign in again", "(?i)resource.?exhausted|quota|429"]

    [agents.gemini-grok]                 # the same model and family through the grok CLI
    harness = "grok"
    family = "google"                    # the model's family, not the harness's
    model = "gemini-4-neon"
    read_only = true
    launch = ["grok", "-m", "gemini-4-neon", "--reasoning-effort", "high", "-p", "{prompt}"]
    probe = ["grok", "-m", "gemini-4-neon", "-p", "Answer ok."]
    [agents.gemini-grok.unavailable]
    output = ["(?i)quota|rate.?limit|429", "(?i)unauthori[sz]ed|log ?in again"]   # illustrative; doctor --agents --live checks

    [rosters]
    code-review = ["gemini"]             # gemini-grok follows gemini as its backup
    objective-review = ["gemini"]
    screener = ["gemini"]

A launcher wrapper that turns a harness's own quota message into a first line SATELLE-WAIT quota <reset> and exit 75
is the most precise detector; output patterns are for harnesses run unwrapped.

**Rejected.**

- *A silent fallback to any installed agent.* Fallback is declared; an empty set waits (A.1).
- *A performer backup of another family without the roster check.* It could leave a story with no legal reviewer; this
  factory has two families.
- *A story lowering its risk.* Risk only rises; a cheaper path is a station of lower risk, a process change.
- *Switching a running session back to the primary mid-station.* Its context and partial work are in that session.
- *A paid backup by default.* Spend is the owner's decision; no pack declares a backup.
- *Following a backup's own backups.* The reachable set would be a graph across entries, harder to read and needing
  a cycle rule; one ordered list per primary already chains as many backups as the owner wants.
- *Assessing again after placement.* Acceptance is frozen once placed; a story that turns out riskier is returned at
  approval or raises a new story, never reassessed mid-work.
- *Learning the rule from outcomes now.* Recorded selections, rounds and outcomes make a proposal possible later, as a
  process item; the rule stays declared and visible.

### 22.4 Where the hosted hub keeps the ledger and its blobs

Owner fact (2026-12-16): "satelle v1 server stored the ledger (events, items, item_heads tables) in Postgres with
compare-and-append on the head and fan-out via LISTEN/NOTIFY, and attachment/document bodies in Tigris through a
content-addressed blob store (internal/blob, SATELLE_SERVER_BLOB_BUCKET). A Fly Managed Postgres cluster now exists for
v2: satelle-2-db (sin, Postgres 17), database satelle, user satelle_server, URL in Infisical as
SATELLE_SERVER_DATABASE_URL; story sto_55ac0cc2 moves sign-in records there first."

**What 1.x does** (orbelle/satelle-server). The ledger is a table events (project, item, seq, kind, actor, payload,
prev_hash, hash), one hash chain per (project, item), with UNIQUE (project, item, prev_hash): an append names the head
it follows, and of two concurrent appends one wins and the other gets a stale-head reply with the events it missed
(internal/ledger/ledger.go, append.go). items holds a summary per item. After commit an append is announced with
pg_notify on one channel, and a listener per instance fans it out to that instance's subscribers, so appends on any
machine reach every machine's subscribers (internal/ledger/subscribe.go). Bodies never live in Postgres: the attachments
table indexes (project, item, name, sha256, size), and the bytes are in a content-addressed store, a filesystem for
development or S3-compatible Tigris when SATELLE_SERVER_BLOB_BUCKET is set, keyed <sha[:2]>/<sha> (internal/blob).

**What 2 has.** satelle-server keeps each factory's ledger on its Fly volume as satelle serve did until 2026-12-16:
/data/authority/state.json (the factory-wide hash chain and the state at its head, rewritten by atomic rename under the
flock on /data/authority/lock), blobs/<sha256> and tokens/ beside it, and sign-in records under /data/auth/
(docs/HOSTING.md). satelle serve's runtime now keeps its ledger in SQLite (decision 6). That pins the server to
one machine and one volume, and the volume is the only copy between snapshots. sto_55ac0cc2 moves the sign-in records to
Postgres when SATELLE_SERVER_DATABASE_URL is set and leaves the ledger on the volume.

**Decisions.**

1. **The ledger lives in Postgres, one chain per factory.** Satelle 2's chain stays factory-wide (7: replicas pull
   GET /v1/events?after=N and verify one head), because invariants span items: one candidate per member main, the
   driver lease (22.1), max_parallel, idempotent corrections. Tables, in the satelle database beside the sign-in
   records:
   - hub_factories: factory id (hub_<16 hex>, the hub ID of 7), name, schema, created.
   - hub_heads: one row per factory: its head sequence and hash, and the factory's state at that head (the
     materialized factory.State without its events, sealed with its integrity digest, as state.json holds it today).
   - hub_events: (factory, seq) primary key, hash, prev_hash, at, actor, actor kind, session, host, operation, item,
     the canonical event bytes; UNIQUE (factory, prev_hash) and UNIQUE (factory, hash).
   - hub_blobs: (factory, sha256, size, stored): which blobs a factory holds.
   - hub_observations (7.1 decision 6): the factory's hook observation log, outside the chain, one row per line
     (factory, line, observation ID, hash, prev, at, host, session, operation, subject, epoch, evidence), UNIQUE
     (factory, observation ID), append-only by trigger, bound to the chain by observe.anchor events.

   The head row's state is sealed with seal 2 and carries its per-item digest manifest (7.1 decision 4), so the hub
   serves a replica the active set and any finished item verifiably without the rest of the state.

   **Why the state is stored, not folded.** The events cannot rebuild the state today: story.new records a digest of
   the story's fields (factory/intake.go), policy.apply a digest of the process (factory/policy.go), and factory/ has
   no fold; a replica already takes the hub's sealed snapshot at head (hub/server.go, GET /v1/events?fold=1;
   factory/sync.go VerifyReplica). So Postgres keeps what the single-writer file store keeps: the chain as the audit
   record, and the state the kernel computed, written in the same transaction as the events it follows and bound to
   their head. The events say what happened and are verified by their hashes; the state is verified by its seal and its
   head. Making events self-contained (story and policy bodies in blobs the events name) with a deterministic, tested
   fold would touch every factory method; one writer per factory does not need it, and it is a later design if a state
   ever has to be rebuilt without its row (Managed Postgres backups and point-in-time recovery cover losing it).
2. **Every command is compare-and-append on the factory head, as 1.x appends are.** The server applies a command with
   the same factory transaction code a local store runs (22.1 decision 1), on a full factory.State, events included:
   the kernel reads history inside its transactions, not only state. hub.Position.Check indexes s.Events for every
   /v1 command carrying a base (hub/protocol.go), State.append chains onto s.Events and sealed and validateState read
   it (factory/store.go), and ReviewPresentation and verdictEvent (factory/review.go), lapses (factory/driver.go),
   countSignature and citeFaults (factory/jidoka.go), RecordLate and RecordOrphan (factory/sync.go), landedRevision
   (factory/policy.go) and Arrived (factory/train.go) scan it. So the store interface has three operations: load the
   head (its sequence, hash and sealed state), read events (after a sequence, up to a limit, which GET /v1/events and
   a replica's catch-up use too) and commit. A server machine keeps each factory it serves in memory as a full State:
   on first load it reads every event, verifies the chain (decision 4) and checks the head row's state against its seal
   and head; before each command it reads the head row and only the events after its cached head, verifying them onto
   its chain. It runs the command on that State, and in one Postgres transaction inserts the new events after the
   loaded head and replaces the head row's sequence, hash and state (without events) only where it still holds that
   head. The kernel code is unchanged and sees exactly what it sees on the file store; its scans cost what they cost
   there, and replacing a scan with an indexed query is a later optimisation, one function at a time behind the
   parity suite. A transaction that finds the head moved commits nothing; the server reads the new head row and
   runs the command again (bounded, as 1.x's appendRetries), so
   the command's checks always see the state it commits on. A transaction-scoped advisory lock per factory, taken first,
   stops two machines spending retries on one factory; the head compare is the guarantee. Leases (item and driver) are
   state like everything else, so their exclusivity is this compare.
3. **Fan-out by LISTEN/NOTIFY.** After commit the server announces (factory, first, last sequence) with pg_notify on one
   channel; each server machine listens on one connection and wakes the long polls (wait=25s, 7) and web views waiting
   on that factory. A notice is a wake-up, never data: a woken poll reads hub_events. A dropped listener connection
   wakes every waiter so each reads what it missed.
4. **The record is append-only.** A trigger refuses UPDATE and DELETE on hub_events, and any update of hub_heads but a head
   move (a higher sequence whose event exists, with its state). When a machine first loads a factory it verifies the
   chain from the last sequence verified (kept in hub_factories) to head, and the state's seal and head binding. This replaces the volume's store-integrity
   digest (9.4): an event changed in the database breaks the chain, the factory refuses writes, and a person runs satelle
   doctor --fix against it, as for a changed ledger file.
5. **Blob bodies live in Tigris, never in Postgres.** A blob store interface with two implementations, as 1.x's
   internal/blob: a filesystem for satelle serve and self-hosting, S3-compatible for the hosted server, selected by
   SATELLE_SERVER_BLOB_BUCKET (endpoint SATELLE_SERVER_BLOB_ENDPOINT, default https://fly.storage.tigris.dev; credentials from
   the standard AWS variables, Fly secrets). Keys are sha256/<sha[:2]>/<sha>, so identical bytes are stored once.
   PUT /v1/blobs/<sha256> reads the body, at most the blob size limit, hashing it as it spools (to a temporary object
   or a server-side file); only when its SHA-256 equals the named digest is it written to sha256/<sha[:2]>/<sha> with
   a conditional put (If-None-Match: *; an object already at that key holds the same bytes, since only verified bytes
   ever reach a final key), and only then is (factory, sha256, size) recorded in hub_blobs. A mismatch is refused with
   400, and nothing reaches the key or the index. A factory records a digest only by uploading the whole body itself,
   even when the object exists, so knowing another factory's digest gains nothing. The store's Has answers presence or
   an error: not found is absent, while a transport error is 503 (unreachable, 22.1 decision 4), never absent. A
   command naming a blob its factory has not recorded is refused (blobs go first, 7). GET /v1/blobs/<sha256>
   is served by satelle-server streaming from the store, and only for a blob its factory has recorded, so knowing a digest
   never reads another factory's evidence. No presigned bucket URL is ever handed to a client: satelle-server stays the one
   public surface (17.3). Blobs are evidence and are never deleted; retention is a later design.
6. **What stays on the volume: nothing the server needs.** With SATELLE_SERVER_DATABASE_URL and SATELLE_SERVER_BLOB_BUCKET set,
   the ledger, blobs, sign-in records and break-glass token grants (sto_55ac0cc2 keeps token grants in Postgres) are off
   the volume, and the server is stateless: it can run more than one machine and be replaced without a volume. The
   volume keeps only what an import read (/data/authority/ and /data/auth/), read-only, as evidence until the owner
   removes it (a Level 0 act, after 30 days), and may hold a disposable read cache of blobs (/data/cache/). Without those
   settings satelle-server keeps today's volume layout, unchanged, for self-hosting (/data/authority/state.json; no
   import runs there, stories self-18 and self-20 own that move).

   **Amended 2026-12-16: satelle serve's local hub keeps its ledger in SQLite.** Every write to state.json read,
   verified and rewrote the whole history (this factory's ledger was 5.4 MB and 6,402 events after a day and a half,
   growing about 4 MB a day, against hub seed's 32 MiB limit), so the cost of a command grew with the factory's age. A
   factory runtime (.satelle/runtime, satelle.toml beside it) keeps runtime/ledger.db, opened through modernc.org/sqlite
   (pure Go, so satelle still builds with CGO_ENABLED=0 for every platform it ships) in WAL mode with synchronous FULL
   and a busy timeout, behind the store interface of decision 2 (factory/sqlitestore.go). It holds the same three
   things as hub_events, hub_heads and hub_factories, for one factory:
   - events: seq primary key, hash UNIQUE, prev UNIQUE, at, actor, actor kind, session, host, op, item, station, epoch
     and the canonical event bytes (the record the hash covers; the other columns are an index checked against them).
   - head: one row, the head's sequence and hash and the sealed state without its events.
   - meta: the hub ID, the ledger schema and the last sequence verified.

   A command is a compare-and-append in one transaction: BEGIN IMMEDIATE, the new events inserted after the loaded
   head, and the head row moved by an UPDATE that names the expected sequence and hash and must touch one row;
   otherwise the transaction rolls back with the stale-head error and the command runs again on the new head (decision
   2). The flock on runtime/lock is still taken for a whole transaction, as before; the head compare is the guarantee.
   Triggers keep the record append-only as decision 4 asks: no UPDATE or DELETE of an event, no event that does not
   continue the chain, no change of the head but a move to a higher sequence whose event exists. An open verifies the
   events from meta's last verified sequence to the head and the head row's seal and head binding, and refuses the
   ledger naming the first bad sequence; every transaction still loads and verifies the whole chain, as on the file
   store, until ledger-04 narrows what a reader decodes. satelle init creates ledger.db. A runtime holding only
   state.json stays on the file store, unchanged, under every command and the driver: none creates ledger.db or renames
   anything, and each prints one notice naming the command that moves it. A change of store is a person's deliberate
   act, never a side effect of a read (on 2026-12-18 a build that moved it on first open was run once by a release
   check against a live factory, under a driver that did not know ledger.db, and that driver lost its ledger). Only
   satelle ledger migrate --to sqlite moves it, refused while a satelle serve holds the factory's serve.lock (which it
   holds itself for the move) and under an item's lease: under the store lock it imports every event and the sealed
   state in one transaction into a database that becomes ledger.db only once committed, checks that the imported head
   equals the file's, renames state.json to state.json.migrated and prints one line naming the head it moved; a crash
   before the commit leaves state.json in place and the command starts over. A runtime holding both refuses to
   start, naming both heads, unless state.json's chain is a prefix of ledger.db's (same hub ID, same hash at
   state.json's head sequence); then ledger.db is used and state.json is reported stale. satelle hub seed renders
   state.json from ledger.db for the seed archive, which the seed import accepts unchanged, and satelle doctor reports
   the store kind, the database size, the head and the last verified sequence. Rejected: mattn/go-sqlite3 (needs cgo);
   an append-only events file beside state.json (appendix D's first plan: no transaction across the events and the
   state, and no SQL to check them).
7. **One move per store, each verified.** Started with the database and bucket settings and a volume holding a ledger,
   satelle-server refuses to start unless given --import-ledger. The import first uploads every blob to the bucket
   (verified as in decision 5), then in one Postgres transaction inserts the factory row, the events in order, the blob
   index and the head row holding state.json's sealed state, after checking that the imported head's sequence and hash
   equal the file's. A crash before the commit leaves Postgres without that factory and the import is run again
   (objects are content-addressed, so nothing is stored twice). A later start finds the factory row and checks that the
   volume's chain is a prefix of the factory's: the same hub ID, a Postgres head at or past the volume's, and the event
   at the volume's head sequence carrying the volume's head hash. Then it imports nothing and starts, as it must on
   every deploy in the 30 days the volume is kept (decision 6) while the factory moves on; a different hub ID, a
   shorter chain or a different hash at that sequence refuses to start, naming both heads. satelle hub seed
   against a Postgres-backed hub writes the seed straight into Postgres and Tigris, so satelle-2-factory's ledger moves
   once, from its factory host to Postgres (22.1, migration). seed --replace-blank marks the blank factory's
   hub_factories row archived and inserts a row for the seeded hub ID; no event or head is changed, so the append-only
   triggers stand, the factory's name and path resolve to the new row, and the blank chain stays as evidence.
8. **Many factories.** A factory is a hub_factories row and its rows elsewhere; the path form <base>/f/<factory>/v1 and
   Postgres arrive together (17.3), and each factory's chain is serialised on its own head, so factories never wait on
   one another.

**Rejected.**

- *1.x's chain per item.* It would change the replica protocol and the snapshot, and the factory's invariants need one order
  of events across items.
- *state.json as one row* (history and state in one document). Every write would rewrite the whole history, notices
  could not say what changed, and the record could not be read with SQL. The head row holds only the state, which is
  bounded by the factory's items, not its history.
- *Periodic checkpoints and a fold from the last one* (this section's first draft). It assumed a fold the events cannot
  support today (decision 1).
- *Blob bodies in Postgres.* 1.x's rule, for size and backup cost: bytes never live in the database.
- *Ledger on the volume, sign-in in Postgres* (sto_55ac0cc2's interim). One machine and the volume stay the single point
  of failure; Managed Postgres brings backups and point-in-time recovery the volume lacks.
- *An advisory lock alone.* It serialises well but guarantees nothing if a code path skips it; the head compare does.
- *Presigned Tigris URLs for blobs.* They expose a second public surface and bucket credentials' reach.

### 22.5 Only the kernel moves a story

Owner rule (2026-12-16): "The transition from eg. state/step 1 -> 2 via a gate, is controlled by the satelle kernel. The agent does NOT, CANNOT change/move a story's status/stage."

**Today the rule is honoured, not enforced.** No agent command names a station (8.3), and satelle done records the
presented revision and ends the lease without moving the station (factory.Present); the driver advances or returns an
item only after recording gate results. But the local ledger .satelle/runtime/state.json is writable by the OS user
the agents run as, and its integrity digest has no key, so a rewrite that recomputes the hashes passes checkIntegrity;
person-only verbs check only that SATELLE_ITEM is unset (attribution, 15.4); and hooks observe. The hub ledger is where
the rule becomes enforced.

**Decisions.**

1. **What a transition is.** Any change to an item's station, its state (queued, running, gates, waiting, held, done,
   cancelled, parked) or its route. The kernel computes every transition from recorded facts by the workflow at the
   applied revision; no command anywhere takes a target station or state as input, and there is no generic event
   append (hub/protocol.go).
2. **An agent credential is a lease on one item.** A driven session holds only a lease credential bound to (agent
   principal, item, epoch) (17.3, login-06). With it a session may check and renew its lease, bind, push (push, pushed,
   push.diverged), present (satelle done), record observations, ask (request.ask) and report a fault (fault.record),
   each naming its lease's item and live epoch; attach and messages (8.3, 8.4) join this list when they become /v1
   commands. Commits are local Git acts. None of these names a target, and none is a transition the agent chooses:
   present records the revision and ends the lease, and the item waits for its gates; ask records the request and, in
   the same transaction, the item waits on it (CheckWait andon, as factory.Ask records today) and the lease ends; a
   fault in enforce holds the item at its station and ends the lease in the same transaction, and in observe is
   recorded and changes nothing (8.3). These are the kernel's rules applied to the recorded fact in the transaction
   that records it, so an item is never left unleased and unsettled for another machine to claim. The andon wait must
   also stop claims, which today it does not: factory claimable does not look at CheckWait, Claim clears any CheckWait
   (factory/lease.go), and the driver's sweep dispatches an unleased item at a performed station whatever it waits on
   (driver/driver.go Sweep). So claimable refuses an item whose CheckWait is andon, Claim clears only a driver wait
   (no gate named), and the sweep skips the item until request.answer ends the wait (factory/andon.go). An agent's
   fault is evidence. It may name a gate only one its station declares (another is refused with 400); at a station
   with no gates (plan, propose) or for a cause no gate reports (satelle fault --cause satelle, 8.3, 10.3) it names
   none and its signature is (workflow, station, source, cause) (12.4). Today factory.RecordFault and satelle fault
   require a gate (factory/jidoka.go, cmd/satelle/cord.go), so a gateless fault, which 8.3 shows, could not be
   reported at all. It is not counted toward a repeat-fault signature (12.4) unless a person classifies it true
   positive; the count is of faults the driver and the kernel record, so an agent cannot raise correction stories by reporting
   faults (today factory.RecordFault takes no epoch and counts every fault, factory/jidoka.go). Everything else is
   refused to a lease credential with 403, whatever the principal's roles. Agent principals hold no device grant: the
   driver claims for them and mints their lease credentials with its own (decision 3, 17.3).
3. **Only the driver principal records transitions, and only after gate results.** The primary driver (role driver,
   22.1) records gate results, verdicts, lapses, waits, holds, train steps and landings, each naming the presentation it
   concerns (item, epoch, revision, policy, gate digest). The hub applies the kernel's rule in the same transaction: an
   item advances to its station's next when every gate of the station has a passing result for that presentation,
   returns by the declared return on a rejection within rounds, and holds when rounds are spent; a result for a stale
   presentation, a station the item is not at, or a gate the station does not declare is refused. The results of a station go in one submission naming every gate the
   station declares (factory.RecordChecks refuses an incomplete set today), and the item moves only when all pass. The
   driver cannot name where an item goes. The driver also dispatches: claim names the agent principal it selected (for),
   the hub checks that principal holds the station's role (factory.Claim checks the actor's roles today) and records it
   as the lease's owner, with the driver principal and its host as the lease's dispatcher; the driver may then record
   the worktree, the launch, the run state, renewals, an orphan and the release of that lease, and of the train leases
   it holds, and exchanges its own grant for the session's lease credential. Kaikaku's land and apply stations are not
   driver work yet: at an apply station the driver waits, saying a person with role owner runs satelle land
   (driver/driver.go Sweep), and the owner lands (satelle land ITEM, item.land) and applies from the station (satelle
   policy apply with SATELLE_ITEM, policy.apply naming the item, cmd/satelle/kernel.go ApplyFromStation); the hub
   already requires a person with role owner for policy.apply (hub/server.go). These stay the owner's acts, which the
   owner rule allows: no agent records them, and the kernel still computes where the item goes (land moves it to
   apply, apply to next). When a later story makes the driver perform them, it does so under a lease it holds on that
   item (factory.RecordLanding and applyPolicy already accept a live lease holder) and on that item's own landed revision; the
   hub then tells the station form (policy.apply naming an item) from the first apply (naming none), which stays a
   person's.
4. **Person acts need a person's sign-in.** story done, close and cancel, answer, resume, escape, park and unpark,
   classify, advisory accept, policy apply (the first apply, 4.4, and the apply station's step until the driver
   performs it), landing (item.land, likewise), principal add, replica reset (replica.diverged: satelle pull --reset
   is a person's act, 7, factory.RecordDivergence), hub retire (satelle hub unseed --restore), invitations and grants
   are refused at the hub unless the credential is a person's sign-in (or that person's own device grant), with the
   role the act needs. Locally, with no
   hub, they stay attribution (15.4).
5. **Default deny.** The hub authorises every /v1 command by a table of (command, credential kind, role, scope) before
   applying it; a command missing from the table is refused. The table is in the help and a test walks every operation
   of the protocol against every credential kind.

| Commands (/v1 today, plus those 09 and 11 add) | Lease credential (agent session, one item) | Driver credential (role driver) | Person sign-in |
|---|---|---|---|
| lease.check, renew, bind, push, pushed, push.diverged, present, request.ask, fault.record | own item and live epoch only | lease.check and renew only, for leases it dispatched and train leases it holds | own interactive lease only (satelle open) |
| renew.bound | refused (factory.RenewBound refuses a dispatched lease: the driver renews those with renew) | refused | own interactive lease only, from the session bound to it |
| claim (naming the agent principal it is for), worktree, release, session.launch, session.state, lease.orphan | refused | for leases it dispatched (claim checks the agent's station role) | the same for their own interactive lease (satelle open) |
| agent.selected, agent.unavailable, agent.recovered (01, 03), lease.lapse, driver.wait, driver.hold, gate results, verdicts, rebase records, run adoption, driver.claim/renew/release (11), train.open/claim/step | refused | yes; the primary-only ones carry the driver epoch (22.1) | refused |
| item.land, policy.apply naming an item (the land and apply stations' steps, 13) | refused | refused until a story makes the driver perform them; then only under a live lease it holds on that item | role owner (satelle land; policy apply with SATELLE_ITEM) |
| observe | own item only | yes | yes |
| story.new | refused | follow-up stories the driver opens (12.1) | role intake |
| story.new with a source, source.note, integration.unlinked, .suspended, .resumed, .removed and .failed from the provider's side, and integration.routed back to parked when a linked repository becomes public (24.4, 24.6, 24.7, 24.12) | refused | refused | refused: recorded only by the server in-process as the workspace's integration principal, which holds no credential |
| integration.add, link, unlink, route, remove (24.4) | refused | refused | role owner (integration.routed back to parked is also the server's, in the provider-side row above) |
| integration.retry (24.9) | refused | refused | role owner or operator |
| story.revise (22.6 decision 5: inbox stories only, refused once placed) | refused | refused | role intake or operator |
| host.register, host.renew, host.leave (22.6 decision 8) | refused | for its own host ID only | refused |
| item.take (22.6 decision 2), host.expired and the lapse of an expired host's lease (22.6 decision 2c) | refused | item.take from an available host for a placed story that is unbound or whose host expired past [driver] rehost; host.expired and those lapses by the primary only, with the driver epoch | refused |
| story.done, story.close, story.cancel, request.answer, park, unpark, classify, advisory.accept, policy.apply naming no item (the first apply, 4.4), principal.add, token.add/rm/ls, replica.diverged, hub.retire, invitations, grants, story.import (17.4.7) | refused | refused (classify only for the screener's verdict, once the screener exists, 15.2) | role as each requires (token.*, hub.retire, policy.apply and story.import owner only; replica.diverged any person) |

   With several hosts (22.6) the driver-credential rows above are further limited by the host binding: a claim, gate
   result, verdict, rebase record, wait, hold or train step for a story bound to another host is refused with 409,
   and a host whose registration is missing, expired or failing a required doctor check can claim nothing (22.6
   decisions 2 and 3).

   attach, msg.send, resume and escape are not /v1 operations today (hub/protocol.go); each gets its row in the story
   that adds it, and until then the default deny refuses it. story.import (17.4.7) is not one today either; docs/stories-web/10
   adds it with the row above.

6. **No direct ledger writes.** At satelle-server the ledger is in Postgres (22.4), reachable only from satelle-server on Fly's
   private network; no factory machine holds a database credential, so the only write path is /v1 with the table
   above. A machine's replica is a verified copy: rewriting it changes nothing at the hub, and the next pull finds the
   chain differs and quarantines that machine (7). A local file hub (satelle serve with no hub named, as
   satelle-2-factory runs today) stays honoured, not enforced: its state.json is as writable as the OS user's other
   files, and satelle doctor says so ("transitions attributable, not enforced: the ledger is writable by the agents'
   OS user").
7. **The remaining hole is the driver host's credentials, closed by OS separation.** A session running as the same OS
   user as serve can read serve's hubs.toml (the driver's device grant, and any person's sign-in on that host) and
   runtime/ (other sessions' lease credentials), and so act as the driver (17.3, decision 11). Enforcement therefore
   needs the sessions to run as an OS user that cannot read them. That user is a Level 1 setting of the host, in
   machine-local configuration (.satelle/serve.local.toml: the user, its group, the sessions directory and the run-as
   command), never in tracked substrate, so a process item cannot change who sessions run as (3.4). File modes alone
   are not enough: every agent command and hook opens the shared replica in .satelle/runtime/ today (hook/claude.go,
   cmd/satelle/kernel.go, replica.Open), and the harness reads its prompt and settings there (driver/driver.go).
   So each session gets its own directory, <sessions dir>/<item>-<epoch>/, created by serve with the agent user's group
   (setgid, 2770): serve writes the session's lease file, prompt, generated harness settings and lease credential into
   it (0640), and the session's satelle commands and hooks keep their own replica, outbox and hook state there
   (SATELLE_RUNTIME names it) and talk to the hub with SATELLE_HUB and SATELLE_TOKEN_FILE. Serve's runtime/ and
   hubs.toml are 0700 and 0600 under serve's user. Story checkouts change shape too. Today each is a linked worktree
   of the member checkout (gitx.EnsureWorktree runs git worktree add), so a commit in it writes objects, index and refs
   into the member checkout's .git, and serve runs git against that .git (gate runs in detached checkouts,
   gate/command.go; rebase, driver/rebase.go; trains, driver/train.go). The agent user could not commit there unless
   that .git were writable by it, and if it were, the agent could set core.fsmonitor, core.sshCommand or a hook that
   serve's next git command runs as serve. So with separation each session's checkout is a standalone clone with its
   own .git, made through run_as as the agent user from the member's origin and brought to the hub's recorded pushed
   revision at each dispatch (as EnsureWorktree does for a worktree today). The member and control checkouts stay
   read-only to the agent user. Serve never runs git in an agent-owned clone (Git's safe.directory check refuses
   another user's repository, and serve does not widen it): what it does with a story's revision (gates, rebase,
   trains) it does in its own worktrees after fetching the pushed branch from origin, never from the clone, and its
   checks of the session's tree (reconcile, treeSafe, cleanAt in driver/) run through run_as as the agent user. A
   member with no origin cannot be separated, and doctor says so. The agent user reads the control checkout (git show
   at the applied revision) and pushes story branches with its own forge credential, scoped to story branches
   (Level 1). Separation needs a hub over /v1: on a local file hub the sessions would have to write serve's state.json,
   so serve refuses the setting there and doctor reports attributable only. Sessions share the one agent user, so a
   session can read another live session's lease credential; that acts only as an agent on another item's live lease
   and records no transition. satelle doctor reports which holds on a host: enforced (a hub elsewhere and separated
   users), or attributable only, naming what is missing. Until separation is in place, a misused grant is still
   recorded with its grant id and host label, so it is visible, not prevented.

**Rejected.**

- *A keyed integrity digest on the local ledger.* The key would sit beside the ledger under the same OS user.
- *Hook refusal of writes to .satelle/runtime/.* Hooks see file-tool writes only (9.1) and fail open (9.3); shell writes
  pass. Useful as a tripwire, not as the guarantee.
- *An agent command that moves its own item* (a "satelle advance" after a passing local check). Agent-recorded results
  are ignored (G16); the gates run on the driver's host.
- *Trusting the driver to name the next station.* The kernel computes it, so a defective or misused driver still cannot
  skip a gate.
- *Leaving ask and fault unsettled until the driver's next sweep* (this section's first draft). With more than one
  machine a standby could claim the unleased item in between; the transaction that records the report settles it.
- *A device grant per agent principal, refused at /v1 except for the exchange* (the first draft). The driver claims
  for the agent and mints its lease credentials with its own grant, so an agent grant has no use and is not issued.
- *One OS user per session.* It would stop live sessions reading each other's lease credentials, which record no
  transition, at the cost of user management per dispatch.
- *The agent user in agents.toml.* Tracked substrate is Level 2 and shared by every machine; who runs sessions on a
  host is that host's setting.
- *Linked worktrees for separated sessions* (round 1). A linked worktree shares the member checkout's .git, so the
  agent user either cannot commit or can plant configuration and hooks that serve runs.
- *Refusing land and the station's apply to a person* (round 1's table). The driver performs neither yet, so Kaikaku
  would stop; they stay the owner's acts until a story moves them to the driver under a lease.
- *Requiring every agent fault to name a gate* (round 1). Stations with no gates could report nothing.

### 22.6 Hosts of a factory: the hub as inbox, registration and pulling work

Owner (2026-12-16): "the hub or (online) factory/workspace, is effectively an inbox for all stories (see v1). They can
be created locally however the stories need to be pulled by the factory-serve binaries running." "All available and
correctly set up factories are registered with the hub, and can pull and execute stories."

This section decides the hub as the one inbox of a factory's stories (drafted anywhere, submitted, revised in the
inbox, frozen at placement) and the hosts that register with the hub, prove their setup, and pull and execute stories
when the hub's head moves. It supersedes the design story sto_0e79cc49 (inbox-01) and keeps everything of it that this
section does not change. The stories that deliver it are in docs/stories-inbox/, listed in build order at the end.
A **host** here is one machine running one factory's satelle serve under one OS user; a machine with three factories
is three hosts of three factories that share one host ID (decision 1).

**Today.** Satelle 2 already has one inbox per factory: the hub is the only writer and story new is a hub command
(7); the web and MCP raise stories as story.new on the factory's ledger (17.4.1, 17.4.6); an offline machine raises
nothing (7). With an applied policy factory.NewStory places the story at its workflow's start inside story.new and the
hub runs its fields-only start gate at once (intake.Run), so there is no state between submitted and placed; "unplaced"
exists only while no applied workflow takes the story (11). Acceptance is frozen from story new; item.place gives each
criterion an ID and digest that plans, findings and verdicts cite; MCP has no update_item; a change is a new story
linked by the owner's story cancel --superseded-by. Satelle 2 keeps no record of hosts: a host shows only as
Event.Host, Run.Driver (host:pid:token) and a device grant's host label. Selection drops an agent whose launch program
is not on PATH (driver/select.go Installed), but the member's checkout is looked up only after the claim
(driver/driver.go memberPlace), so a host without that member claims the item and abandons it. Gate and review slots
are files in os.UserCacheDir()/satelle/ (gate/queue.go LockPath, ReviewLockPaths), shared by every serve the same OS
user runs on the host; performer slots ([driver] max_parallel and each agent's max_parallel) come from each factory's
policy. Satelle 1.x had no draft or inbox state (an item started at its workflow's start, internal/kernel/ops.go
Create), let title, body and criteria change in any state (ops.go Update), recorded claims as seats on the local
machine and pushed them later, and picked work up with satelle-sync.timer every 30 s over every project, which the
owner reports strained once several factories ran.

#### Owner's answers

The owner answered sto_0e79cc49's questions on 2026-12-16:

1. "the hub or (online) factory/workspace, is effectively an inbox for all stories (see v1). They can be created
   locally however the stories need to be pulled by the factory-serve binaries running." "All available and correctly
   set up factories are registered with the hub, and can pull and execute stories."
2. "'Who runs gates: SPEC 22.1' do you mean if a single factory-serve is present? the issue is if a machine has
   multiple factories, with multiple repos, the substrate/configuration is all different. Who runs the gates, each
   factory-serve does? This is an architectural choice?"
3. "'Offline stories' stories are a draft yes, and then submitted to the inbox as committed, however can be changed in
   the inbox, and re-submitted by the agent or operator."
4. "Services: just linux first, prove the install/operation and then move to Mac and windows. Note: satelle v1
   accommodated mac/windows, however the structure of the sync is different in v2."

And decided, the same day: "a single machine completes the workflow. The issue is the release workflow is a task,
outside the workflow, but that is the distributed CI/CD model, and hence should also be executed on that machine. So,
a machine drives a story to terminal."

The orchestrator's starting position, point by point:

1. *Every factory has its own substrate and serve; a host with several factories runs one serve per factory, each
   runs only its own gates under its own policy and max_parallel, and the factories share only the host's check
   slots.* **Confirmed, with one precision:** what they share is the host's gate slots (the default slot and any named
   resource slot) and its review slots (gate/queue.go, since gate-slot-scope), not check slots alone. Decision 1
   divides them.
2. *The architectural choice is only for one factory driven from several hosts: gates on one primary host (22.1
   decision 3) or on any registered capable host.* **Corrected.** The owner's decision settles it per story, not per
   gate run: the host that first claims a story runs every station of it, and its release, to the terminal station
   (decision 2). Neither alternative stands: one primary running every story's gates is withdrawn, and "any capable
   host" per gate run is rejected because one story's evidence would come from several environments. The driver lease
   stays, with narrower duties.
3. *Draft, submitted (an id), revised in the inbox by intake or an operator, frozen when the kernel places it and work
   starts; reconcile with "acceptance is frozen at story new"; decide what a story failing story-shape does.*
   **Confirmed, with a correction to the freeze:** the inbox is a state before placement, and the freeze is placement
   itself, which moves out of story.new: a story is placed when its submitted revision passes its start gates and no
   person has parked it (decision 5). Work starts only after placement, so a story never changes under work. A
   failing story stays in the inbox for revision in enforce (decision 7).
4. *Linux first.* **Confirmed.** Decision 11 says what proven means and what a macOS or Windows host does meanwhile.

#### Decisions

1. **Each factory on a host stands alone; the host's slots are one pool.** Settled, not a choice: each factory on a
   host has its own control checkout, applied policy, runtime, satelle serve (one per factory per host,
   service-03) and gates. No serve reads another factory's substrate, ledger or replica, or runs its gates. The host's
   gate slots and review slots (gate/queue.go) are the only thing factories on one host share; performer slots come
   from each factory's own policy. **The slots are one host pool served in arrival order**, as fair-gate-queue orders
   waiters (tickets in arrival order, the train class ahead of stories, a keyed waiter keeping its place for
   QueueKeep), with no share per factory. A share would idle a slot while another factory waits, and the arrival
   order already stops one factory starving another. A factory whose command must not queue behind other factories
   names its own resource (gate-slot-scope) or a machine-local SATELLE_GATE_LOCK scope, as this factory's integration
   command does. **A host's registration reports its slots split by owner:** gate and review slots once per host, the
   same values in every factory's record under the same host ID and marked host-wide, with the number of factories
   registered from that host; performer slots per factory. The host ID is minted once per OS user per machine
   (decision 8), so a server holding several factories can see that two records share a pool.

2. **A machine drives a story to terminal.** The owner's decision (above), recorded as decided. The first claim of a
   placed story by a host **binds** the story to that host (the claim records host = the claiming host's ID; for a
   story whose first station after the fields-only start gates is a driver station, the host binds it with item.take
   before running that station). From then on only that host claims the story's agent stations and runs its check
   gates, judges and agent approvals, and the release of that story runs there too: the candidate that carries it,
   merge, integration tests, land and any post-land command station (install, 22.1 decision 5). The hub refuses with
   409 (bound to another host) a claim, item.take, gate result, verdict, rebase record, driver.wait, driver.hold or
   train step for the story from any other host. Builtin fields gates stay the kernel's at the hub (intake.Run); a
   person's approval or answer is a person's act from anywhere. This **amends 22.1 decision 3**: the primary no longer
   runs the gates, judges and trains of every story, and standbys no longer dispatch only; every host drives the
   stories bound to it. The driver lease stays: its holder, the primary, records the factory-wide acts that need one
   authority (host.expired, decision 8, and the lapses of leases whose dispatching host has expired) and its build is
   the reference a host must not be behind (decision 3). With one host nothing changes: its serve holds the driver
   lease and binds every story. It also **amends 21 decision 9** ("Gates run on the serve host only"): gates run on
   the host the story is bound to. What this needs:
   - (a) **Provenance.** Every gate result, verdict, rebase record and train step carries a host stamp: host ID and
     label, OS and architecture, the satelle build version and commit, and the digest of the registration record the
     host last sent (decision 8), which lists the agent CLIs with their versions and each program the member's commands
     run with its resolved name, digest and version line. So any result says where and with what it ran. Test:
     docs/stories-inbox/05 AC "stamp".
   - (b) **One candidate per member main across hosts, and extraction back to its host.** The train lock (one
     candidate per member main, 14) is held at the hub as today, now with a queue: a host that wants the lock while
     another holds it is recorded as waiting, and the lock goes to the longest-waiting host when released. A host
     builds a candidate only from approved stories bound to it, and the candidate is bound to that host; a host with
     more approved stories when it releases the lock goes behind the hosts already waiting. A story extracted from a
     candidate returns to code on its own host (its binding does not change), and a replacement candidate is built by
     the same host. The cost is smaller batches when hosts interleave; open question 8. Test: docs/stories-inbox/06 AC
     "train lock".
   - (c) **A host that goes away.** A host whose registration is not renewed for 300 s is recorded host.expired by the
     primary; it claims nothing and its item leases lapse as any lease does (the primary records the lapse). Its bound
     stories wait for it for [driver] rehost (default 15m, a duration in satelle.toml) after host.expired, so a reboot
     or a service restart costs nothing. After that any capable host may take a story over: its claim (or item.take)
     records the new binding with from, to, station and reason host-expired, and the story resumes at its last recorded
     station. A presented story's gates run again on the new host on the same presented revision (the old host's
     results for an unfinished station are discarded; results of finished stations stand with their stamps); an agent
     station is redispatched with orphan rules (22.1 decision 2). A candidate bound to the expired host, before land, is
     held as infrastructure (cause host-gone), which releases the train lock; its stories stay approved and are taken
     over with the rest, and the new host builds its own candidate. A candidate past land is taken over at its
     post-land station. A host that returns after a takeover finds its leases fenced and its bindings moved: it stops
     its sessions through its launchers and keeps unpushed commits as orphan/<id>-<epoch>. Test: docs/stories-inbox/07
     AC "takeover".
   - (d) **Fair shares, no host starving.** The hub assigns nothing (rejected below). Every host woken by a placement
     may claim; the hub's lock gives the story to the first claim. So that a fast host does not win every race, a host
     delays its first claim of an unbound story by its load: 0 when it has no bound story in flight, otherwise 2 s
     times its bound stories in flight divided by its performer slots, plus 1 s if it bound the previous story; a host
     with no free performer slot does not claim. Stories are claimed oldest placement first among those the host can
     do, so no story starves while a capable host has room; a story only one host can do waits for that host. The train
     lock queue of (b) gives each host its turn at release. Test: docs/stories-inbox/04 AC "fair share".

3. **What a host proves before it takes work.** A host may take the driver lease, bind a story or claim one only
   when its last `satelle factory doctor` result (factory-01, sent in its registration) passes each of these checks,
   named as in doctor's --json output:
   - control.origin: the control checkout's origin is the declared one;
   - control.applied: the applied revision is present in the control checkout;
   - member.<name>, for each member: checked out at its declared origin, with a usable worktree root;
   - validate: satelle validate passes at the applied revision;
   - programs: every program the member gate commands run resolves on this host (no missing absolute path, every bare
     name found by exec.LookPath);
   - hub.signin: a device grant for the driver principal in hubs.toml;
   - build: the build is not behind the primary's (the driver lease's build; self-16);
   - service: on Linux, the factory's user unit is active (service-01);
   - v1.origin and v1.hooks: no repository of the factory is still listed by a Satelle 1.x project on this host, and
     no checkout of it carries 1.x hook commands (23.5, 23.7).
   **The hub refuses, not only shows.** driver.claim, item.take and a claim from a host whose registration is missing,
   expired, or whose last doctor result lacks one of these checks are refused with 409 naming the failing checks, and
   status and tui show the host unavailable with them. A claim the host cannot serve costs a redispatch, and a gate run
   in an unproven environment is evidence of the wrong thing. A gate result from a host whose registration is live and
   to which the story is bound is accepted even if a doctor run since has failed: the host was proven when it took the
   work and the stamp (decision 2a) names the record. On a local file hub (one host by construction, no /v1) the
   checks are shown, not refused. Doctor runs at serve start, after each apply the host fetches, after an upgrade and
   on `satelle factory doctor --register`; never on a timer.

4. **The inbox.** A draft is not in the ledger and has no id: a story file anywhere (the control checkout's
   .satelle/stories/, a laptop, a branch) or a web or MCP form not yet sent. A story exists only once submitted as
   story.new at the factory's hub, from the CLI on any joined machine (a person's sign-in with role intake, or their
   agent under it, 4.4), the web, MCP, a story file in a control checkout, or the driver for a follow-up story (12.1).
   SPEC 7's rule stands: an offline machine raises nothing. A draft waits as a file and a person or an intake agent
   submits it at reconnection with satelle story new. A story.new outbox replayed later is rejected (below). A draft
   submitted twice is refused at the hub as today: an id in the file is minted by Satelle only (improve-09), so a
   file carrying an id names a story the ledger has, and is told to use satelle story revise while that story is in
   the inbox; a file whose repository path or content digest is already raised is refused naming the story.

5. **States before work, and the freeze.** A story is **submitted** (in the inbox: it has an id and every revision is
   recorded) and then **placed**, which freezes it.
   - (a) **The inbox is a state before placement**, not the start station while no agent station has claimed the
     story. An inbox story has no station, no workflow version and no criteria IDs; "unplaced" (11) becomes the inbox
     case of a story no applied workflow takes. The start station cannot be the inbox: its gates count rounds and
     return within the workflow, its version is pinned at placement, it may be an agent station (claimed at once), and
     a revision would change an item whose start gate results are recorded.
   - (b) **The freeze is placement (item.place)**, performed by the kernel inside the hub transaction of the act that
     submits or releases the story: story.new, story.revise, unpark, or the policy.apply that first gives its kind a
     workflow. The kernel places the story when (1) an applied workflow takes it, (2) its revision passes the
     workflow's fields-only start gates (in enforce; in observe a failure is recorded would_refuse and does not stop
     placement, decision 7), and (3) it is not parked. A person or their intake agent who wants a story to stay in the
     inbox for revision raises it parked (satelle story new --park FILE, a checkbox on the web form, park on MCP's
     create_story) or parks it before it is placed; unpark submits it again. No host places a story and the hub
     assigns nothing; placement wakes the hosts (decision 10), and the first host's claim binds it (decision 2).
   - (c) **The revise command is story.revise** (satelle story revise FILE --why REASON, the file carrying the story's
     id; revise_story on MCP; a revise form on the web). Who: role intake under a person's sign-in (the person's agent
     included) and role operator; the driver principal and a lease credential are refused. It records actor, reason,
     the revision number, the previous and new content digests and the new fields digest; the previous revision's body
     is kept as a blob named on the event, so every revision stays readable. It may change title, body, criteria,
     member, workflow, tags and category; the content digest rule of A.2 holds for each revision. It re-submits: the
     transaction runs the start gates on the new revision and places the story when (b) holds. It is refused for a
     placed story with the superseding route: "acceptance is frozen once placed; raise a new story and cancel this one
     with satelle story cancel ID --superseded-by NEW". **So no plan, finding or verdict can cite a criterion that
     later changes:** criteria IDs and digests exist only from placement, nothing but the kernel's start gates reads an
     inbox story, and their findings name the revision's content digest and the criterion's ordinal, not an ID.

6. **The frozen rule, amended.** Section 11's "acceptance is frozen once raised" becomes "frozen once placed",
   help/topics/stories.md says the same, criteria IDs and digests (item.place) are minted at placement, not before,
   17.4.5's update_item row becomes revise_story for inbox stories only (a placed story is refused as above), and the
   17.4.6 table and the 22.5 authority table gain a row for story.revise.

7. **A submitted story that fails story-shape.** In enforce it is **returned to the inbox** with the findings: it
   stays submitted and unplaced, and status, tui and the web show it as returned with the findings and the revision
   they concern. Each failing submission (story.new or story.revise) counts one round of the start station's rounds
   (2 for this factory's backlog); when rounds are spent the story is **held in the inbox**: story.revise is refused
   until a person with role operator or owner runs satelle resume ID, which grants one more set of rounds, or the owner
   cancels it. A failing story cannot be frozen in enforce. In observe the failure is recorded as would_refuse (and a
   spent round as would_hold), the story is placed and frozen as today, and its findings are shown on the item; the
   author's route is a superseding story. satelle story list gains --state inbox (submitted, unplaced; returned,
   parked and held shown as such), status counts the inbox (returned, parked, held), the tui shows it in the schedule,
   and the web item page shows the state, the findings and, to a principal allowed to send story.revise, the revise
   form.

8. **The registration record.** A host registers with each factory's hub it serves (one record per host per factory).
   The record holds: host ID (host_<16 hex>, minted by satelle once per OS user per machine and kept in
   $XDG_CONFIG_HOME/satelle/host.toml) and label (the device grant's host label); the principal and grant it acts with
   (taken from the credential, never the body); OS and architecture; the satelle build version and commit; the
   factory and its members it serves, by name, each with its state (checked out at origin, behind, missing), never a
   path; the agent CLIs installed with their versions (the CLI registry of agents-01, which took over harness-02's);
   performer, gate and review slots (decision 1); the service state (active, inactive, absent, or none on this OS);
   the last factory doctor result (each check's name and status, its time and digest); and the separation verdict
   (22.5 decision 7: enforced or attributable only). **The record is hub state outside the chain, with change events
   in it.** The hub keeps the current record and its renewal time beside bindings and grants (22.4's sign-in tables at
   satelle-server; a hosts file beside the store on a local hub). The chain records host.registered when a host first
   registers and whenever the record changes in a way evidence cites (build, OS, members, CLIs or their versions,
   service state, doctor passing or failing), host.left and host.expired. That is one to five events per host per day
   (an upgrade, a doctor change). Renewals as ledger events would add 864 per host per day (one every 100 s), against
   983 lease renewals in this factory's whole ledger (ledger-04's figure): two hosts would pass that in under a day.
   A host registers when serve starts, after its doctor run; it sends the record again when anything in it changes;
   it renews every 100 s (a third of a 300 s bound, like leases) with host.renew, which carries only the host ID and
   its free performer slots and writes no event. It leaves with satelle host leave or satelle service uninstall
   (host.left); a serve stopping for a restart or reload does not leave. A host that stops renewing expires after 300
   s, recorded by the primary (decision 2c). A host ID is bound at the hub to the grant that first registered it;
   another grant registering it is refused until the first is revoked.

9. **Health and capability.** A host is **available** when its last doctor run passed (decision 3), it renews within
   300 s, it reaches the hub (its renewals arrive) and its build is not behind the primary's. An unavailable host
   claims nothing, and status and tui list each host with its state and why. **The hub trusts the host's report for
   what only the host can see** (checkouts, programs, CLIs, the unit) and checks what it can: identity and grant from
   the credential, renewal times from its own clock, the build against the driver lease's build, members against the
   applied policy. **Capability is checked twice before a claim.** The host filters itself first: it claims only items
   whose member it has (memberPlace before the claim, ending the claim-then-abandon in driver/driver.go) and agents
   whose CLI is installed (Installed). The hub then refuses a claim whose host is unavailable, whose record lacks the
   item's member or the selected agent's harness, or which the story is not bound to. One of several eligible hosts
   gets a story by decision 2d, inside 22.5's claim: the claim names the agent principal it is for, the hub checks that
   principal's station role and records the driver principal and its host as dispatcher.

10. **Pulling work: the long poll, no timer.** A host learns of work from one long poll on its factory's hub head
    (GET /v1/events with wait=25, answered from one cached state per head, ledger-02) and applies its reply without a
    second request (ledger-03). It sweeps when the reply holds an event that wakes it: the placement of a story
    (item.place: the freeze), present (on a story bound to it), lease.lapse, release, driver.release, host.expired, a
    train lock released to it, a request answered on its story; or when a deadline it holds falls due: its item lease
    renewals, host.renew, the driver lease's expiry (a standby claims it then), a gate's time limit, a typed wait's
    reset, the health window. A revision in the inbox (story.new or story.revise that does not place) wakes no host.
    **Idle cost:** per serve, 2.4 long polls a minute plus 0.6 host.renew a minute, plus 0.6 driver.renew a minute for
    the primary of each factory; so N hosts each serving M factories send M(3.0N + 0.6) requests a minute in all
    (3 hosts and 4 factories: 38.4), none of which reads the ledger at the hub while the head stands still (ledger-02)
    or writes a replica file (ledger-03), against 1.x's pass every 30 s over every item of every project.

11. **Linux first.** Services and host registration are specified and proven on Linux: the systemd user unit of
    service-01, with OS and architecture in the registration record. The applied policy lists the platforms that may
    take work, [hosts] platforms in satelle.toml (default ["linux"]); adding darwin or windows is a process item.
    **Proven means**, before service-05 (macOS) or any Windows story starts: a second Linux host (nuc-agents) set up
    from a fresh clone with satelle factory setup, passing satelle factory doctor, registered, and running at least
    five stories from placement to approved through its service, including one across a reload (a binary upgrade or a
    service restart) with no person restarting anything, while this workstation drives its own; the owner records the
    run as the evidence of docs/stories-inbox/10's process item. **Meanwhile a macOS or Windows host registers and is
    never dispatched to:** its record is kept and shown ("platform darwin is not in [hosts] platforms"), and the hub
    refuses its driver.claim, item.take and claims. Refusing registration outright would hide the host and its doctor
    result, which are what the macOS work needs first.

12. **Commands.** New /v1 commands, each in the default-deny table of 22.5 and appendix D: host.register, host.renew,
    host.leave (the driver credential, for its own host ID), host.expired and the lapse of an expired host's lease
    (the primary only, with the driver epoch), item.take (the driver credential, for a placed story that is unbound or
    whose host expired past [driver] rehost), story.revise (a person's sign-in with role intake or operator; refused
    to the driver and to a lease credential). claim gains the binding (decision 2). New CLI: satelle story revise,
    satelle story new --park, satelle hosts (the registered hosts with health), satelle host leave.

#### Relation to other stories

Statuses as of 2026-12-17. A raised story's acceptance is frozen, so its change is carried by the docs/stories-inbox/
story named; an unraised story's file is edited before it is raised.

| Story | Status | Relation | Change |
|---|---|---|---|
| self-09-driver-commands-at-the-hub | not raised | Build on | None: the host commands and item.take are added by inbox 01 and 04 through its driver-ledger interface |
| self-10-joined-serve-drives-stories | not raised | Amend | AC 6: "machine B claims X at E+1 without waiting for A" becomes "the primary records the lapse; X waits for A for [driver] rehost after A's host.expired, then B takes X over (22.6 decision 2c)" |
| self-11-driver-lease | not raised | Amend | Description and AC 1: standbys dispatch only becomes every host drives its bound stories; AC 2: "only the primary runs its gates and judges" becomes "only the host the story is bound to"; AC 3: the new primary takes over host.expired and expired hosts' lapses, not the gates waiting; AC 5: the bound host (or the host that takes it over) runs the gate again |
| self-12-hub-unreachable | not raised | Amend | AC 4: a result sent at reconnection is accepted if the story is still bound to this host and its presentation unchanged (the driver epoch applies only to primary-only commands) |
| self-13-upgrade-self-test-and-rollback | not raised | Build on | None: the post-land install runs on the host the candidate is bound to (decision 2b) |
| self-14-substrate-never-ahead-of-binary | not raised | Build on | None: the primary's build in the driver lease stays the reference; a host behind it takes nothing (decision 3) |
| self-15-seed-check-and-replace-blank | not raised | Build on | None: the seeding host registers at its first serve |
| self-16-standby-follows-build | not raised | Amend | Title and AC 1: "standby" becomes "every host other than the primary"; AC 4 adds: a host behind the primary is unavailable, takes no new story and the hub refuses its claims (decision 3) |
| self-24-sessions-as-separate-os-user | not raised | Build on | None: doctor's verdict (enforced or attributable only) is carried in the record, not required |
| ledger-02-hub-wakes-waiters-once | not raised | Build on | None: one read per head keeps N x M long polls cheap |
| ledger-03-replica-pulls-on-trigger | not raised | Amend | AC 1: a joined serve sweeps (dispatch, gates, trains) on the waking events of decision 10 or a deadline it holds (item lease renewals, host.renew, the driver lease's expiry, gate time limits, typed waits), not trains alone |
| ledger-04-active-set-locally-history-at-hub | cancelled, superseded by ledger-06 (sto_e5082044) | Build on (ledger-06) | None: registration renewals stay outside the chain; host events are counted in its figures |
| service-01-user-service-linux | in progress (sto_b391e5b3) | Build on | None: its doctor report is the service check (decision 3) |
| service-03-one-serve-per-factory | approved (sto_d93bc230) | Build on | None: one serve per factory per host is one registration per host per factory |
| service-05-macos-launch-agent | not raised | Amend | Depends on adds docs/stories-inbox/10 (the Linux proof); a criterion is added: a macOS host registers with os darwin and takes work only once [hosts] platforms lists darwin (inbox 11) |
| harness-02-orchestrate-every-harness | cancelled, superseded by harness-05 (sto_f73d337c); its CLI registry moved to agents-01 (sto_48779534) | Build on (agents-01) | None: the record's CLI list and versions come from that registry |
| factory-01-factory-doctor-and-setup | in progress (sto_ca6ecd82) | Amend (follow-up: inbox 02) | AC 3: a missing program of a gate command (absolute path absent, or bare name not on PATH) fails the check programs instead of warning; AC 6 adds the check build (not behind the driver lease's build); AC 7: each check carries the stable name of decision 3; Out of scope: registration is 22.6, not inbox-01 |
| improve-09-story-id-minting | approval (sto_a87bea94) | Amend (follow-up: inbox 03) | AC 3: the message for an id the ledger has also names satelle story revise FILE while that story is in the inbox |
| web-06-web-actions | not raised | Amend | AC 5: the story enters the inbox and is placed when decision 5b holds, else shown returned with its findings; AC 10: no control edits a placed story; a revise form for inbox stories comes with inbox 09 |
| web-09-mcp-create-story | not raised | Amend | AC 4: placement as in web-06 AC 5, and create_story takes park; AC 9: revise_story (inbox stories only, inbox 09) is the one other writing tool |
| gate-slot-scope | done (sto_e7ee8fec) | Build on | None: its resource and review slots are the host-wide pool of decision 1, with fair-gate-queue's order (sto_d55206a7, done) |

#### Rejected

- *The hub dispatching or assigning work* (22.1). satelle-server never dispatches or runs gates; hosts claim, and the hub
  only serialises. A hub preference by free slots would need live slot counts at the hub and is assignment by another
  name; the host-side delay of decision 2d gives fair shares without it.
- *A ledger per host, synchronised* (1.x). Merging divergent ledgers is a non-goal (1); 1.x's local seats let two
  machines seat one item, seen only at the next pass.
- *An intake project or workspace above the factory* (17.4.1). The factory's ledger is its inbox; there is no second
  place a story waits. (Section 24 names the hosted face of one factory a workspace; that is not a grouping, and this
  rejection stands.)
- *A timer pull.* 1.x's satelle-sync.timer ran every 30 s over every item of every project, with doctor fixes and
  service restarts in the pass, and strained once several factories ran (the owner). The long poll costs nothing
  while the head stands still.
- *A story.new outbox replayed offline.* A replayed raise against a moved ledger is the divergence the hub prevents
  (22.1 decision 4); an idempotency key would still raise a story nobody could see or revise until reconnection. The
  draft file is the offline form.
- *Stories editable in every state* (1.x's Update). A story could change under the agent working it and under the
  findings that cite it; revision stops at placement.
- *One primary running every story's gates* (22.1 decision 3 as first written). The owner's decision: a machine
  drives a story to terminal.
- *Gates on any capable host per gate run.* One story's evidence would come from several environments.
- *The inbox as the start station while unclaimed, and the freeze at the first claim.* Start gate rounds would mix
  with revisions, criteria IDs would be minted and then change, and an agent start station is claimed at once.
- *An explicit accept by a person for every story.* It puts a person in every story's path; parking a story at
  submission keeps it in the inbox when someone wants to.
- *A share of the host's slots per factory.* A share idles slots while another factory waits; arrival order is fair.
- *Registration renewals as ledger events.* 864 events per host per day.
- *Refusing registration of macOS and Windows hosts.* It hides the host and its doctor result.

#### Open questions, with recommendations

1. **What does "factory" name in "all available and correctly set up factories are registered"?** Recommendation:
   SPEC 3.3's meaning stays (one hub ledger and the process in one control repository); what registers is one host's
   serve of a factory, called a host of the factory.
2. **Does a host serving several factories register once per factory or once?** Recommendation: once per factory,
   with one host ID shared by its records, because each factory's hub is its own writer; a server holding many
   factories (docs/stories-login/08) can join records by host ID later.
3. **How long do a gone host's stories wait before another host takes them over?** Recommendation: [driver] rehost =
   "15m"; lower it by a process item if records show hosts away longer without returning.
4. **Must the service unit be active on a hub over /v1 before service-01 lands?** Recommendation: the service check
   warns until service-01 has landed and then is required, so a serve in a terminal keeps working meanwhile.
5. **Should a story be pinnable to a host** (a tag such as host:nuc-agents)? Recommendation: not now; decision 2d and
   capability checks place work well enough; revisit when a host has hardware others lack.
6. **Is a person accept step wanted for some factories?** Recommendation: no; park at submission covers it. If wanted,
   a later [intake] accept = "operator" setting adds it without changing the freeze.
7. **The fair-share delays (2 s per load unit, 1 s after a bind).** Recommendation: keep them as constants and
   measure with inbox 04's test; make them settings only if a factory needs other values.
8. **Smaller release batches when hosts interleave at the train lock.** Recommendation: accept; revisit if the
   landing rate falls.
9. **Which tool versions does the stamp carry?** Recommendation: the version line of each program the member
   commands run (its --version or version output within 2 s, else its digest only); no new declaration.
10. **May a revision change member and workflow?** Recommendation: yes, in the inbox; routing happens at placement.
11. **Windows hosts.** Recommendation: a design story after s17 and the Linux proof; the driver does not build for
    Windows today (service-05's out of scope).

#### Stories, in build order

Linux first; each story is one coding session in satelle-2 (10 adds a process item in the control repository) and
leaves the factory working. docs/stories-inbox/README.md gives the reasons and the preconditions.

1. docs/stories-inbox/01-host-registration.md: host ID, host.register, host.renew, host.leave, host.expired; the
   record outside the chain with change events; satelle hosts, status and tui.
2. docs/stories-inbox/02-host-health-and-capability.md: the required doctor checks with stable names; the hub refuses
   unavailable or incapable hosts; the host filters itself before a claim.
3. docs/stories-inbox/03-inbox-and-revise.md: story.new submits to the inbox; story.revise; returned, held and
   parked inbox stories; placement when the start gates pass.
4. docs/stories-inbox/04-bind-on-first-claim.md: the first claim binds a story to its host; item.take; fair shares.
5. docs/stories-inbox/05-host-drives-to-terminal.md: only the bound host claims, gates and judges a story; the stamp;
   the primary's narrowed duties.
6. docs/stories-inbox/06-trains-per-host.md: candidates per host under the hub's queued train lock; extraction back
   to its host; post-land on that host.
7. docs/stories-inbox/07-takeover-after-host-expiry.md: a gone host's stories taken over from the last recorded
   station after [driver] rehost.
8. docs/stories-inbox/08-serve-wakes-on-head.md: serve sweeps on waking events and deadlines, no timer; idle cost
   measured for N hosts and M factories.
9. docs/stories-inbox/09-revise-from-web-and-mcp.md: revise_story on MCP and the revise form on the web, inbox
   stories only; park at submission.
10. docs/stories-inbox/10-second-linux-host-proof.md: a two-host Linux integration test, the "Add a host" runbook,
    and the owner's run with nuc-agents as the proof.
11. docs/stories-inbox/11-macos-hosts.md: [hosts] platforms admits darwin after service-05 and the Linux proof.

## 23. Cut-over from Satelle 1.x

Owner (2026-12-17): "when would be appropriate to start testing another factory, e.g. id4me.operations"; "need to plan
a cut over (for the above), remove satelle v1, replace with satelle v2, not only binary swap, but web site etc."; "the
online workspace (rename factory) is important to enabling external integrations, like github (first)". The naming
ruling, as relayed: names keep their -2 until 1.x is parked and Satelle 2 is validated (17: "Once v1 is parked, can
rename v2").

This section orders the move from 1.x to Satelle 2 as steps C1 to C19, each proven and recorded before the next that
depends on it, each with a rollback. It decides the second factory beside 1.x (23.3), the coexistence of the two
versions on one host (23.4) and in one repository (23.5), what 1.x installed and what becomes of it (23.6), the
per-repository migration and its doctor check (23.7), 1.x history (23.8), the hosted steps (23.9), the public site
(23.10), parked and validated (23.11) and the name swap (23.12). The stories that deliver it are in
docs/stories-cutover/, in build order at the end. The online unit was called a factory here, as 17.4.1 stood; section
24 names it a workspace, so the hosted paths below read /w/<slug>/v1 and /w, with no change to the order (23.14, 24.14).

### 23.1 Starting position, confirmed or corrected

1. *A second factory starts as a new v2 control repository whose members are the company repositories, on a local
   hub on the owner's workstation first, beside its 1.x factory, and moves to the hosted hub once the hosted service
   serves more than one factory.* **Confirmed, with one correction:** the company repositories become members one at
   a time, each at its own cut-over (C5), not when the factory is created. The readiness bar (23.3) is proven on the
   control repository itself, which 1.x does not drive, so no repository leaves 1.x for an unproven factory, and a
   declared member is always one that 1.x no longer drives (23.5).
2. *One repository is driven by one Satelle version at a time; a repository's cut-over is a recorded, reversible
   step.* **Confirmed** (23.5): satelle migrate-1x makes the step and writes its record, satelle migrate-1x restore
   reverses it until 1.x is parked, and the v1.origin doctor check fails while both versions claim the repository.
3. *1.x is parked, not deleted.* **Confirmed** (23.11), with the precision that 1.x has no read-only mode to switch
   on (satelle-server docs/team-membership.md archives team workspaces only, never a personal one, and the CLI has no
   freeze), so parked is reached by stopping every 1.x writer: its units on every host, its CLI, and its Fly machines.
4. *Renames that collide with 1.x wait for parking; renames that do not (satelle-dev to satelle-server) need not.*
   **Confirmed, with two corrections** (23.12): the hosted Fly apps keep their -2 names for good, because Fly app
   names are global and an app cannot be renamed, so taking satelle-server would mean destroying 1.x's app and its
   volumes, which parking keeps; and the image name follows the app (registry.fly.io/<app>; no ghcr image is pushed
   since sto_b1a7c305). The repository satelle-2 takes the name satelle after parking, because the module path is
   already github.com/orbelle/satelle/v2.

Corrections to the facts as relayed, read from 1.x origin/main (b7dd4314) and satelle-server origin/main: 1.x's
default branch_prefixes is [] (a story branch is the bare id; kernel/config.go:44, help/topics/configuration.md:82);
id4me-operations-factory sets ["feature/", "hotfix/"] in its own satelle.toml. The 1.x CLI lands nothing itself:
each repository's skills open and merge a pull request (gh pr merge --merge --match-head-commit). There is no project
rm: unregistering is satelle project remove PATH (internal/cli/cmd_project_local.go:31), registering satelle project
add PATH. satelle agents writes only autoMode.environment into ~/.claude/settings.json, replacing it wholesale with
the union of every registered project's .satelle/auto-mode.md (internal/integration/claude/hook.go:150-176), and
only adds to agy's permissions.allow and deny (internal/integration/agy/automode.go:136); nothing in 1.x removes
either. 1.x satelle upgrade --archive refuses unless pre-1.0 markers exist (upgrade/archive.go:97), so it cannot be
reused; its shape (a verified move to a stamped archive, then fresh files) is. satelle-server has no /api/* route
(/api is only an OAuth audience) and the GitHub App has no setup URL.

### 23.2 The plan

Steps run in this order; a step whose preconditions hold may start while an earlier step that it does not depend on
is still running (C6 to C12 overlap with C5). "Owner" marks a step that is the owner's act (23.13). Every proof is
recorded where named: a code story's merge on the ledger, a process item in satelle-2-factory (or the second factory)
closed with its evidence attached, or an infra item's receipt in satelle-2-infra.

| Step | What | Preconditions (story files) | Proven by, and recorded as | Rollback | Owner |
|---|---|---|---|---|---|
| C1 | Coexistence guards in the binary: the v1.* doctor checks, init recognising a 1.x .satelle/, every hook argv exits 0 | factory-01 (done), agents-01 (done) | docs/stories-cutover/01's tests; its merge | Revert the merge; the checks are read-only | No |
| C2 | Coexistence proven on a host with 1.x installed | C1; service-01 (sto_660b918e); harness-05 for the orchestrator's settings, when it lands | docs/stories-cutover/02: an integration test and the owner's recorded run (23.4) | None needed: nothing is changed | Owner (the run) |
| C3 | The migration command satelle migrate-1x with its record and restore | C1 | docs/stories-cutover/03's tests (dry run writes nothing; restore returns the trees) | Revert the merge | No |
| C4 | The second factory, id4me-operations-2-factory, on a local hub on the workstation beside 1.x | C2; service-01, service-02 (done), service-03 (done), improve-06 (done) | The readiness bar of 23.3, as docs/stories-cutover/04's process item | Stop and uninstall its unit (satelle service uninstall); archive the new repository; 1.x is untouched | Owner (repository, init, device grant, lingering, first apply) |
| C5 | Each company repository moved off 1.x into the second factory, one at a time | C3, C4; the repository has no 1.x story in flight (23.5) | Per repository: satelle migrate-1x's record, v1.origin and v1.hooks passing, and one v2 story on it landed; docs/stories-cutover/05's process item per repository | satelle migrate-1x restore RECORD and a process item removing the member, until C16 | Owner |
| C6 | The server renamed satelle-dev to satelle-server in code and settings (no collision) | rename-satelle-dev-to-satelle-server (amended), then infra-06 (amended); login-01c (done) | Their tests; the deploy of a post-rename image healthy on satelle-2-server, recorded in infra-06's receipt | Redeploy the previous pinned image and re-stage SATELLE_DEV_OIDC_CLIENT_SECRET from Infisical, which keeps it until C18 | Owner (secret staging, deploy) |
| C7 | The hosted ledger in Postgres and blobs in Tigris | pg-01 (done), infra-12 (done), self-17 (done), self-18 (approved), self-19, self-20, self-i1 | Their contract and parity suites; a deploy that imports the volume's ledger with --import-ledger and starts again with the prefix check passing, recorded in self-i1's receipt | Redeploy the previous image: the volume is kept, read-only, 30 days (22.4 decision 6) | Owner (bucket, secrets, deploy) |
| C8 | satelle-2-factory's ledger seeded to the hosted hub, its driver at the hub | C7; self-09 to self-15, self-21 to self-23, docs/stories-login/06, infra-11 (done), self-p3 | self-p4's criteria, recorded as its process item | satelle hub unseed --restore while the hub has recorded nothing after the seeded head (22.1) | Owner |
| C9 | The web UI, MCP and invitations at the server | C7; web-01c, web-02 to web-09, login-03 | Each story's tests and the owner's use for one week (23.11, validated) | Pin the previous image (17.1, server before client) | Owner (deploys) |
| C10 | Many workspaces at one server | C7; docs/stories-login/08 (to be raised as login-08) | login-08's tests; a second, empty workspace created and claimed at /w/<slug>/v1 on the hosted server, recorded in its receipt | The single path /v1 keeps working (login-08 AC 6); remove the empty factory | Owner (creating a factory is Level 0) |
| C11 | The second factory moved from its local hub to the hosted one | C5 for at least one member, C8 proven for 14 days without a rollback, C9, C10 | docs/stories-cutover/09: seed --check, seed, the driver's device grant, a story through the hosted hub | satelle hub unseed --restore while nothing is recorded after the seeded head | Owner |
| C12 | The public site on its own app, and 1.x's public paths answered by it | web-01 (sto_de0f854e), web-01b AC 1, 2, 4 and 5 (amended), docs/stories-cutover/08 | satelle-2-site.fly.dev serving every row of 23.10's table, checked by 08's test and the site's render check | Fly rolling deploy keeps the previous release (web-01b AC 5); satelle.dev is untouched | Owner (Fly app, deploy token) |
| C13 | History trial: export a 1.x project and import it into a scratch factory | docs/stories-cutover/06 (the exporter), web-10 | Counts, chain verification and a re-run recording nothing (23.8), recorded on 06's process item | Discard the scratch factory; 1.x is unchanged | Owner (the 1.x read-only token) |
| C14 | 1.x integrations moved or retired: the GitHub App's webhook and callback, 1.x MCP clients, other 1.x users told | C12; 24.10 (a new App satelle-2; 1.x's App's webhook off and callback cleared, its installations left) | The App's settings page and 1.x MCP connections list showing nothing on satelle.dev, recorded on 10's process item | Restore the App's previous URLs (kept in the record) | Owner |
| C15 | 1.x frozen and the final import: 1.x units uninstalled on every host, the final export verified against heads, the 1.x Fly machines stopped, then every kept project imported from the verified files | C5 for every kept repository, C13, C14 | docs/stories-cutover/10: export heads verified immediately before the machines stop; the machines' stopped state; import counts; a re-run records nothing | Start the 1.x machines, reinstall 1.x units (satelle service install, 1.x) and carry on in 1.x; the imported stories are cancelled with story.cancel by the owner | Owner |
| C16 | 1.x parked, and the parked record written: the machines (stopped at C15) confirmed stopped, the final backup verified, each 1.x host's parked marker written, repositories archived | C15 | docs/stories-cutover/11's checklist (23.11), closed by the owner: the parked record | Unpark: start the 1.x machines, reinstall its units and clear each host's parked marker (satelle migrate-1x parked --clear); nothing was deleted | Owner |
| C17 | The apex moves: satelle.dev to the site, the server to app.satelle.dev, v2.satelle.dev kept as the former base | C16, C12, C14; docs/stories-cutover/07 (the hub moved notice, after docs/stories-login/08), 12 (the DNS scripts) | web-01b AC 3's plan run, ending with its check (sign-in, satelle login, an MCP connection, a web POST on the new host), and every joined checkout following the move; recorded as 13's receipt | Point the server's base back to v2.satelle.dev (still certified) and the apex records to the values saved in the receipt | Owner |
| C18 | Satelle 2 validated | C17 | The evidence of 23.11, recorded as docs/stories-cutover/14's first part | None: a step that fails is fixed before the record | Owner |
| C19 | Names swapped: the satelle binary on PATH, the repository satelle-2 to satelle; the 1.x binary to satelle-1 | C18 | Every host's factory doctor passing v1.binary with satelle on PATH resolving to Satelle 2; 14's second part | Rename back; pins, units and SATELLE_BIN name absolute paths, so no session changes build (23.12) | Owner |

### 23.3 The second factory: readiness bar

**Name and shape.** id4me-operations-2-factory, a new repository in the github.com/id4me-operations organisation,
named under the -2 rule because id4me-operations-factory is 1.x's control repository there; its satelle.toml name
and its slug at the server are the same and never change (17.4.1), so the -2 stays in the factory's name after
parking, as it does in satelle-2-factory (23.12). Its substrate is written from id4me-operations-factory's content
by Appendix F (content migrated, mechanism not): GitHub landing by fast-forward of the tested revision, as
satelle-2-factory's land does. Its members are id4me.agentbox, id4me.dashboard, id4me.labs and id4me.planning
(id4me-operations-factory's .satelle/repos.toml), each added at its C5 by a process item.

**Local hub first.** The factory starts with satelle init on the workstation (the local file hub, 7) and its user
service (service-01: satelle-serve-<name>.service, which collides with no 1.x unit). Its hub moves only at C11.

**The bar.** The second factory may take its first company repository (C5) only when all of these hold on the
workstation, with 1.x still installed and running for the other projects, recorded as docs/stories-cutover/04's
evidence:

1. `satelle factory doctor --json` reports no failing check, the v1.* checks of 23.7 included. Every check passes
   except these three v1 checks, which warn, as 23.7 defines, because 1.x still serves other projects on the host:
   v1.units (1.x units active; until C15), v1.binary (1.x first on PATH and this checkout pinned; until C19) and
   v1.automode (1.x user-level lines, none permitting a never-list act; until C15). Any check failing fails the bar;
   a warning from any other check is fixed before the bar is recorded.
2. `satelle doctor --agents --live` passes for every agent agents.toml names (agents-01).
3. At least one story runs from placement to done through the user service with no person typing a transition: a
   docs story on the control repository (member self), approved by a reviewer agent of another family.
4. The driver reloads into a new build with a story in flight (service-02, reload by default): the story continues
   and its next session runs the new build.
5. `satelle policy apply` with a story in flight leaves it at its pinned workflow version, and the checkout clean
   (improve-06).
6. A driven session and an interactive session in the control checkout pass C2's checks (hooks are Satelle 2's,
   hook-gaps.log is empty, the 1.x runtime of every project is unchanged by them).

**What moves it to the hosted hub** (C11): login-08 deployed (the factory at /w/<slug>/v1 with accounts, bindings and
grants in Postgres), satelle-2-factory seeded (C8) and run from the hosted hub for 14 days with no rollback (self-13)
and no unseed, invitations (login-03) for any other person who works in it, and the inbox (docs/stories-inbox/03)
if stories are raised from the web. Until then the second factory needs none of them.

### 23.4 Coexistence on one host

What 1.x can put in front of a Satelle 2 session, where it fires and what stops it. Evidence from this workstation
(2026-12-17) and the code named.

| 1.x artefact | In a driven v2 story worktree | In an interactive v2 session | What stops it |
|---|---|---|---|
| Tracked 1.x hook files (.claude/settings.json running satelle hook gate, context, prompt and stopcheck --harness claude; .agents/hooks.json; .cursor/hooks.json; .grok/hooks/satelle.json; .pi/extensions/satelle.ts) | Only if the member tracks them. 1.x targets carry none (id4me-operations' four targets: no .satelle/, no hook files), so they fire only in a 1.x control repository, which never becomes a v2 member or control checkout unmigrated | The same | satelle migrate-1x removes them before a repository joins (23.7); v1.hooks fails while any checkout of the factory tracks them. If one fires anyway, it reaches Satelle 2 (the driver puts its build first on PATH): `satelle hook gate --harness claude` on a v2 build prints usage and exits 0 (checked 2026-12-17), so Claude Code takes no decision from it; story 01 pins exit 0 for every hook argv, since exit 2 would block |
| The 1.x binary named satelle first on PATH (~/.local/bin/satelle, 1.0.332) | No: the driver sets SATELLE_BIN and puts its directory first on PATH (driver/driver.go, the launch environment) | Yes, in a checkout with no pin: the shim falls back to satelle on PATH, 1.x fails hook-v2, and the shim records a gap and takes no decision, so the session runs with no Satelle hooks at all (fail-open, 9.3). A 1.x hook never runs | The pin .satelle/runtime/hook-binary (satelle install --harness claude --binary PATH, written by factory setup and migrate-1x); v1.binary fails without it |
| ~/.claude/settings.json autoMode.environment, written by 1.x satelle update (agents refresh): today 172 lines naming 1.x verbs (set --status, queue fire) | Yes: user-level autoMode reaches every Claude session; the session also gets the factory's generated block through --settings (9.6) | Yes, and it is the only autoMode text there (v2 gives sessions it did not launch none, 9.6, until harness-05's orchestrator settings) | Nothing in v2: Satelle never edits user-level settings (9.6), and 1.x has no removal path. The never-list holds anyway: project permissions.deny and the --settings hard_deny apply whatever user-level allow prose says. v1.automode warns while 1.x lines are present and fails when one reads as permitting a never-list act (23.7). The owner removes the 1.x lines by hand once the host's last 1.x project has moved (C15 at the latest), keeping a copy of that key only in the host archive |
| ~/.gemini/antigravity-cli/settings.json permissions.allow and deny, added by 1.x | Yes, in every agy session (the gemini reviewer) | Yes | As for autoMode: v1.automode reports 1.x entries (warn) and fails on an allow entry matching the never-list; removed by hand at C15 |
| ~/.satelle/config.toml ([projects] paths, [hosted] server) | Not read by Satelle 2. It matters through the units and the 1.x CLI, which act on the paths it lists and on every target in those projects' repos.toml | Not read | migrate-1x takes a moved repository out of its 1.x project; v1.origin fails while a member's origin is still listed by a registered 1.x project |
| 1.x units: satelle.service (satelled), satelle-sync.service with satelle-sync.timer (ledger autosync every 30 s), satelle-follow.service (ledger follow) | No session runs them. They act on registered 1.x projects and their targets' checkouts, and Git worktrees share refs with their checkout, so a 1.x pass over a target that is also a v2 member would act on v2 story branches | The same | No unit acts on a repository once migrate-1x has taken it out of its 1.x project (v1.origin passes). They are uninstalled with 1.x's own satelle service uninstall at C15; v1.units warns while they are active |

**The proof.** docs/stories-cutover/02 delivers both parts:

- *A test* (integration, in the normal suite): a fixture host with a fake 1.x binary named satelle first on PATH
  (exits nonzero on hook-v2, appends to a log when run), a fixture ~/.satelle/config.toml registering a 1.x control
  repository with 1.x hook files, a user-level settings file with 1.x autoMode lines, and a v2 factory beside it.
  A driven session (the fixture harness under the driver) and an interactive one (the shim run as Claude Code runs
  it, with and without the pin) each run a hook: the fake 1.x binary is never run, the v2 hook events are recorded,
  hook-gaps.log is written only in the unpinned case, and factory doctor --json reports v1.binary failing unpinned
  and warning pinned (until C19, 23.7), v1.automode warning, and v1.origin failing when the fixture 1.x project lists a v2 member.
- *A recorded run* on this workstation, with 1.x 1.0.332 and its units installed: one story driven to done by the
  second factory's service and one interactive Claude Code session opened by the owner in its control checkout.
  Evidence: the sessions' session.seen events at the v2 hub naming the v2 build; empty hook-gaps.log; the
  modification times and sizes of every ~/.satelle/<RepoKey>/ledger/ file unchanged across the run (no 1.x hook or
  CLI wrote); the digest of the --settings file the driver passed equal to the one apply generated; and factory
  doctor --json before and after, with v1.automode showing no fail line. "The auto-mode text their factory intends"
  is that file for the driven session and, for the interactive one, no Satelle text but 1.x lines judged not to
  widen the never-list (the v1.automode result).

**Rejected for coexistence.** Running v2 sessions with their own CLAUDE_CONFIG_DIR to hide user-level settings: it
moves the person's Claude sign-in and every other user setting, and is a Level 0 change per session. Editing
~/.claude/settings.json from Satelle 2: 9.6 forbids it, and it would race 1.x's wholesale rewrite on every satelle
update.

### 23.5 One repository, one driver

**Decision.** Both versions never drive branches of one repository. A repository is driven by 1.x until its
migrate-1x record exists, then by Satelle 2 alone; a restore reverses that. Declaring a member that 1.x still drives
is refused (v1.origin fails, and a host whose doctor fails a required check takes no work, 22.6 decision 3, amended
below).

**How it is enforced or detected.**

- *Enforced on the v2 side:* v1.origin (23.7) fails when the origin of the control repository or of any member
  (userinfo and .git stripped) is the origin of a project listed in ~/.satelle/config.toml or a target in such a
  project's .satelle/repos.toml, read from the checkout at that path. 22.6 decision 3's required checks gain
  v1.origin and v1.hooks, so a host where both versions claim a repository registers as unavailable.
- *Enforced on the 1.x side by removal:* migrate-1x removes the repository from its 1.x project in a commit on the
  1.x control repository (23.7), so no 1.x pass, unit or skill reaches it. 1.x code is not changed.
- *Detected after the fact:* 1.x branches (bare <id>, or the project's branch_prefixes, such as feature/ and hotfix/)
  pushed to the repository after its record, against Satelle 2's story/<id>: the record lists the 1.x branches at
  migration, and v1.branches (a warn, 23.7) names any new one. A 1.x landing is a merge commit of a pull request
  (gh pr merge --merge); Satelle 2 lands by a fast-forward push of the tested revision. A move of origin main without
  a recorded land is already recorded as untracked work and raises a correction (9.4), which covers a 1.x merge.

**What happens to a repository's 1.x work when it becomes a member.**

- *In flight* (any 1.x item for the repository in a state other than backlog, done or cancelled, or holding a seat):
  migrate-1x refuses, listing them. The owner finishes them in 1.x, or cancels or parks them there. A seat is
  released by its own machine (satelle story release ID --session, or doctor --resolve for a gone seat).
- *Backlog* stays in 1.x, read-only for that repository, and is imported once at C15, placed and parked at its
  start (17.4.7). New work on the repository is raised in Satelle 2.
- *Branches:* 1.x branches with commits not on main are listed in the record and left on origin as evidence; none is
  renamed, merged or deleted. Continuing one is a new v2 story whose body names it.

### 23.6 What 1.x installed, and what becomes of it

Class: **removed** (deleted after a copy where noted), **archived** (moved out of use and kept where named), **kept**
(left in place). The host archive is $XDG_DATA_HOME/satelle/1x-archive/<UTC stamp>/ (by default
~/.local/share/satelle/1x-archive/), written by migrate-1x with a manifest of SHA-256 per file, as 1.x's upgrade
--archive verified its move. A repository's archive is its Git history: migrate-1x tags the commit before the removal
satelle-1x/<repo>/<UTC stamp> and pushes nothing (the owner pushes). Retention is the owner's, set in the parked
record; the recommendation is 180 days after the parked record for the host archive, the server and its data, and
forever for repositories, tags and the export files.

**Per repository.**

| Item | Where | Class | When |
|---|---|---|---|
| A 1.x control repository's .satelle/ (satelle.toml, agents.toml, workflows/, skills/, principles/, queues/, repos.toml, repos/<target>/, harness.toml, auto-mode.md, session.md, volatile.toml, doctor.toml, init.toml, packs.toml, pack-src/, flow/, herdr/, requests/, tests/, README.md) | Tracked | Archived: removed in one commit, kept at the tag; content carried by hand into the v2 control repository by Appendix F | The control repository's migrate-1x, after all its targets moved (C5) |
| A target's entry and substrate in its 1.x control repository (repos.toml entry, .satelle/repos/<target>/) | Tracked in the control repository | Archived: removed in one commit there, kept at the tag | The target's migrate-1x (C5) |
| Machine-local 1.x files (.satelle/repos.local.toml, agents.local.toml, runs/, logs, hooks, deployed.version) | Ignored | Archived: copied to the host archive, then removed | The control repository's migrate-1x |
| 1.x hook files: .claude/settings.json entries running satelle hook gate, context, prompt and stopcheck and the repository's own 1.x hook scripts (such as .satelle/flow/*.py); .agents/hooks.json's satelle key; .cursor/hooks.json; .grok/hooks/satelle.json; .pi/extensions/satelle.ts | Tracked | Removed (1.x entries only; other keys kept), kept at the tag | The same commit |
| .gitignore lines for .satelle/logs, hooks, deployed.version, *.local.toml, .env | Tracked | Kept: Satelle 2 ignores the same machine-local parts | Never removed |
| 1.x story branches and merge commits | Origin | Kept as history; unmerged ones listed in the record | Never |
| The repository on GitHub (1.x control repositories, orbelle/satelle, satelle-server, satelle-server-infra, satelle-factory) | Forge | Archived (GitHub archive: read-only) | C16, after the final import |

**Per host.**

| Item | Class | When |
|---|---|---|
| ~/.local/bin/satelle (1.x) and satelled | Kept, renamed satelle-1 and satelled-1; removed at the end of retention | C19 |
| ~/.local/bin/satelle-serve (a symlink to satelled) | Removed | C15 |
| ~/.local/bin/satelle-v2 (a stale Satelle 2 build that cannot read today's state) | Removed (not 1.x; any time) | C4 |
| Units satelle.service, satelle-sync.service, satelle-sync.timer, satelle-follow.service | Archived: unit files copied to the host archive, then removed by 1.x's satelle service uninstall (disable --now, delete, daemon-reload) | C15 |
| ~/.satelle/config.toml | Archived: copied; left in place, unused, until retention ends | C15 |
| ~/.satelle/<RepoKey>/ of each registered project (ledger/*.jsonl, blobs/, locks) | Archived: copied to the host archive (the local 1.x ledgers, evidence beside the export) | C15 |
| ~/.satelle/<RepoKey>/ of unregistered projects (hundreds, mostly test leftovers) | Removed after the list is saved in the host archive | C15 |
| ~/.satelle/autosync.lock, autosync-run.json, builds.json, capacity-sample.json, configlock/ | Removed | C15 |
| $XDG_CONFIG_HOME/satelle/credentials.toml (1.x WorkOS tokens) | Removed, never copied (secrets) | C16 |
| ~/.claude/settings.json autoMode.environment (1.x-written) | Removed by hand by the owner; only that key is copied to the host archive (the file holds other keys, env among them, which are never copied) | When the host's last 1.x project has moved; C15 at the latest |
| ~/.gemini/antigravity-cli/settings.json permissions entries 1.x added | Removed by hand; only those entries copied | The same |
| Other user-level files 1.x refreshMachine writes (the herdr panel, internal/cli/cmd_herdr.go) | Listed in the host archive's manifest by story 10's runbook, then removed | C15 |

**At the server** (1.x, Fly organisation satelle-server, configured by satelle-server-infra).

| Item | Class | When |
|---|---|---|
| Fly app satelle-server: its machines (and satelle-vault's) | Stopped (parked) | C15, after the export is verified and before the final import; confirmed at C16 |
| Fly app satelle-server and its volumes, satelle-vault | Kept, stopped; destroyed only after retention with a verified final backup (by satelle-server-infra, the owner's act) | After retention |
| 1.x Postgres database | Kept with no writer; a final backup verified at C16 | Retention |
| 1.x Tigris bucket (SATELLE_SERVER_BLOB_BUCKET) | Kept | Retention |
| GitHub App satelle (id 5379260), its installations and deliveries | Webhook and callback moved or turned off at C14 (workspace-01 decides whether Satelle 2 reuses the App); installations and deliveries kept with the database | C14 |
| WorkOS client and secrets; Infisical project of satelle-server-infra | Kept untouched (17.3), deleted after retention | After retention |
| DNS: apex satelle.dev, www, api | Moved: apex and www to the site, api to the site answering 410 (23.10) | C17 |
| DNS: the vault host | Kept pointing at the parked vault; removed after retention | After retention |

### 23.7 Moving a repository: satelle migrate-1x and the v1 checks

**The update path (sto_dad4a668, the owner's ruling of 2026-12-17).** Moving any 1.x factory is the same two steps on
every host: satelle migrate host (stops and removes the 1.x user services, removes only the 1.x entries from the
global agent settings with a backup, deletes the 1.x caches, replaces the 1.x binaries so that satelle is Satelle 2,
stubs each checkout's 1.x hooks so they allow and print the migrate command, and moves ~/.satelle to a dated archive,
never deleting it, whatever the 1.x ledgers' sync state, and names each ledger whose unsynced changes are kept only in
the archive; the owner's ruling of 2026-12-18, sto_7137731c), then satelle
migrate repo in each repository (the Satelle 2 substrate from the reference packs, members and their commands,
constitutions carried from the 1.x principles and open 1.x stories as inbox drafts, on a branch with a pull request;
the default branch is never written). Each has a --plan form that changes nothing. satelle factory doctor reports a
checkout still carrying 1.x as awaiting migration (check v1). docs/RUN.md, Move from a Satelle 1.x install, is the
runbook. The migrate-1x design below is the earlier, per-mode form of the same move.

**satelle migrate-1x** (new; docs/stories-cutover/03). It runs on the host where the repository's 1.x project is
registered, by the owner, and changes only the repositories it names and the host archive. It reads 1.x state only
through the 1.x binary (--v1-bin PATH; by default the satelle on PATH when its version is 1.x), read-only, and opens
no network connection of its own. It never edits user-level settings: host-level 1.x changes are printed as the 1.x
commands that make them.

    satelle migrate-1x member CHECKOUT --from V1CONTROL --into V2CONTROL [--name NAME] [--v1-bin PATH] [--dry-run]
    satelle migrate-1x self CHECKOUT [--v1-bin PATH] [--dry-run]
    satelle migrate-1x control V1CONTROL [--v1-bin PATH] [--dry-run]
    satelle migrate-1x restore RECORD [--v1-bin PATH] [--dry-run]
    satelle migrate-1x list
    satelle migrate-1x parked --record ITEM | --clear [--dry-run]

- *member*: a target of a 1.x control repository becomes a member of an existing v2 factory. Writes: in V1CONTROL,
  the tag and one commit removing the target's repos.toml entry and .satelle/repos/<target>/; in CHECKOUT, one commit
  removing any 1.x file it carries (usually none); in V2CONTROL, the members.local.toml entry (as satelle factory
  setup writes it) and a process story file .satelle/stories/member-<name>.md carrying the exact [members.<name>]
  table to add, which the owner submits (members change only by a process item, 13); the record. Prints `git push`
  for each commit and `satelle story new` for the story file.
- *self*: a 1.x project that governs only itself becomes its own v2 factory in place. Writes: the tag; one commit
  archiving .satelle/ and the 1.x hook files; the copies of its machine-local 1.x files; then runs `satelle init` and
  `satelle install --harness NAME` for each harness agents.toml would use whose CLI is installed, and writes the pin.
  Prints `satelle-1 project remove CHECKOUT` (the 1.x binary under whatever name it has) and `satelle service install`.
- *control*: a 1.x control repository whose targets have all moved. Writes the tag and one commit archiving its
  .satelle/ and hook files, and copies its machine-local files; prints the 1.x project remove and the GitHub archive
  step (C16).

**Refusals** (each lists what it found; --dry-run reports them too): an item of the repository in flight in 1.x, or
a live seat (23.5); unsynced 1.x events for the project (its autosync has not drained); a dirty tree in any checkout
it would commit in; a 1.x branch with commits not on main, unless --leave-branches, which lists them in the record;
for member, V2CONTROL failing factory doctor's control or substrate checks, or the name already declared; for self,
a checkout already holding a Satelle 2 ledger.

**The record** is $XDG_DATA_HOME/satelle/1x-archive/<stamp>/record.json: the mode, repositories and their origins,
each commit made with its parent and tag, the files copied with their digests, the 1.x items left in the backlog,
the 1.x branches listed, the printed commands, and the binary that wrote it.

**Restore** (until 1.x is parked) returns the repository and the host to their 1.x state from the record: it reverts
each commit it made with git revert (new commits; history is never rewritten), removes the members.local.toml entry
it wrote, for self restores the archived machine-local files and moves the v2 .satelle/ to the host archive, and
prints the 1.x commands to re-register (satelle project add PATH) and the process item that removes the member from
the v2 policy. It refuses while the v2 factory has a story in flight on the repository, and once this host is marked
parked. Parked is not read from the binaries on PATH: the 1.x binary stays on PATH as satelle after parking until
the name swap (C19, 23.12), and is kept as satelle-1 after it, so its presence or absence says nothing about parking.

**parked** writes the host's parked marker, $XDG_DATA_HOME/satelle/1x-archive/parked.json (the parked record's item
ID, docs/stories-cutover/11, the time and the binary), which restore reads; the owner runs it on every 1.x host as
part of C16, before closing the record. --clear, the unpark step of C16's rollback, moves the marker into the archive
with the unpark time, so restore works again. Without a marker, restore also refuses when it finds no 1.x binary
(--v1-bin, else satelle-1 or satelle on PATH reporting 1.x), naming that the host cannot return to 1.x, which is a
different reason from parked.

**--dry-run** prints every refusal, commit, file and command and writes nothing (a test compares the trees, the
archive root and $XDG_CONFIG_HOME before and after).

**The v1 checks in satelle factory doctor** (docs/stories-cutover/01). Read-only, with stable names in --json, each
with its fix. On a host with no 1.x at all each passes as "no Satelle 1.x found".

| Check | Reports | Warn when | Fail when | Fix |
|---|---|---|---|---|
| v1.units | satelle.service, satelle-sync.timer, satelle-follow.service (systemctl --user is-enabled and is-active) | Any is enabled or active | Never: they act only on 1.x projects; v1.origin catches a shared repository | `satelle-1 service uninstall` once the host has no 1.x project |
| v1.binary | satelle first on PATH reporting version 1.x | It is 1.x and this checkout has the pin | It is 1.x and a checkout of this factory with installed harness files has no pin | `satelle install --harness claude --binary PATH` |
| v1.origin | The control's and each member's origin against every project in ~/.satelle/config.toml and its repos.toml | A listed project path is missing or unreadable | The origin is listed | `satelle migrate-1x member ...`, or a process item removing the member |
| v1.hooks | 1.x hook commands in the tracked harness files of the control and member checkouts | Never | Any is present | `satelle migrate-1x self|control|member ...` |
| v1.substrate | 1.x .satelle/ files (repos.toml, harness.toml, init.toml, volatile.toml, queues/, auto-mode.md, session.md, doctor.toml; a satelle.toml without name) in the control or a member checkout | Never | Any is present | The same |
| v1.automode | 1.x lines in ~/.claude/settings.json autoMode.environment and 1.x entries in agy's permissions; only the matched lines (at most 80 characters each) are shown, never any other key | Any is present | A line or entry reads as permitting a never-list act (9.6: force push, push to main, merge into main outside a landing station, branch protection bypass, production targets, deleting remotes or cloud resources, secrets, approving as a person) | Remove the 1.x lines by hand once the host's last 1.x project has moved, keeping a copy of the key |
| v1.branches | 1.x branches pushed to a member's origin after its migrate-1x record | Any is found | Never | Find the 1.x writer still configured for the repository |

satelle doctor prints the same lines in a member or control checkout. satelle init in a directory whose .satelle/ is
1.x's (a satelle.toml without name, or any v1.substrate file) refuses and names satelle migrate-1x self or control,
instead of calling it an existing factory on a new host (cmd/satelle/project.go initBlocked, which reads a tracked
1.x satelle.toml as a v2 clone today).

### 23.8 History

**Imported** (web-10: satelle story import-1x FILE --member M, story.import, once): each 1.x story's summary, body,
criteria, mapped state, its 1.x events as one blob and its attachments as blobs, with the 1.x id as v1-id. Open
items are placed and parked at their start (17.4.7).

**Archived, not imported:** documents and share links, queues and runs, tasks and executions, epics' bookkeeping
beyond what a story's body says, workspaces and memberships, identities (WorkOS subjects; 17.3), agents and tokens,
GitHub installations and deliveries, intake rules, the marketplace, server admin (17.4.9). They stay in the parked
1.x database and bucket for the retention period, and the export files (below) are kept with the repositories.

**Which 1.x project goes where.** A 1.x project is one repository's item store; an item names its target repository
where 1.x records one, so the exporter writes one file per (project, repository) and each file imports into the
member for that repository.

| 1.x project (path on this host) | v2 factory and member |
|---|---|
| id4me-operations/id4me-operations-factory | id4me-operations-2-factory: members id4me.agentbox, id4me.dashboard, id4me.labs, id4me.planning; items naming no target into self |
| id4me/id4me.factory, id4me-platform/id4me-platform-factory, vyre-trade/vyre-factory, backelle/backelle-factory, riskelle, orbelle/orbelle-tools-factory | Each a factory of its own when the owner keeps it (17.4.1, oq 6 of docs/stories-web/README.md), created by the same steps as C4 to C5; not part of this plan's first pass (oq 3) |
| orbelle/satelle-factory, orbelle/satelle-server, orbelle/satelle-server-infra (1.x itself) | Not imported: the code they describe is retired. Their export files are kept; the owner may import later |

**The exporter** (docs/stories-cutover/06; open question 4 of docs/stories-web/README.md, decided as recommended):
satelle story export-1x --server URL --token-file FILE --project P --out DIR, in this repository, calling only 1.x's
MCP read tools (list_projects, list_items, get_item, get_attachment; internal/mcp/mcp.go) with a read-only 1.x agent
token the owner creates (satelle agent create --read-only, 1.x) and passes by file. It writes one JSON Lines file per
(project, repository) and a manifest with each item's 1.x ledger head hash and the counts. The MCP server is the
source, not a host's ~/.satelle/<RepoKey>/, because it is the union of every machine's pushes and the web's writes.
list_items takes no paging arguments, so the exporter checks its count against list_projects' and refuses a short
read. It changes nothing in 1.x.

**When the final import runs** (C15), so no 1.x write is lost: (1) every kept repository has moved (C5) and the
trial import has passed (C13); (2) the owner tells 1.x's other users the freeze time (14 days ahead); (3) on every
host, 1.x autosync is drained (nothing unsynced) and the units are uninstalled, so no 1.x client writes; (4) the final
export runs; (5) the exporter's --verify mode re-reads every item's head immediately before the 1.x machines stop and
refuses on any difference, in which case (4) runs again; (6) the 1.x Fly machines of satelle-server and satelle-vault
stop, still within C15 (docs/stories-cutover/10), so no writer is live while the import runs; (7) only then the import
runs from the verified files into each factory, with --dry-run first; a second run records nothing. C16 (11) only
confirms the machines stopped and records the parking; it stops nothing new. A write that lands between (5) and (6) is
in the stopped database and is found by comparing its item heads with the manifest (the owner's read-only query
against the final backup), never by restarting 1.x. 1.x is read-only from (3) for clients and from (6) entirely, so
the import (7) always reads a 1.x that can no longer change.

### 23.9 The hosted side

| Order | Stories | Must be proven | Rollback |
|---|---|---|---|
| 1 | pg-01 (done), infra-12 (done) | Sign-in records in Postgres on satelle-2-db | Unset SATELLE_SERVER_DATABASE_URL; the file records stay |
| 2 | rename-satelle-dev-to-satelle-server, infra-06 (amended) | The renamed server starts on satelle-2-server with SATELLE_SERVER_* and refuses SATELLE_DEV_* | The previous image with SATELLE_DEV_OIDC_CLIENT_SECRET re-staged from Infisical |
| 3 | self-17 (done), self-18 (approved), self-19, self-20, self-i1 | The contract and parity suites; a deploy that imports the volume's ledger once and then starts with the prefix check passing; nothing under /data/authority/ written after | The previous image on the kept volume (30 days) |
| 4 | self-15, self-p4 | p4's criteria | unseed --restore (22.1) |
| 5 | web-01c, web-02 to web-09, login-03 | Each story's tests; the owner's week of use | The previous pinned image |
| 6 | docs/stories-login/08 (login-08) | Two factories at /w/<slug>/v1, grants refused across them, /v1 kept | /v1 single path; drop the new factory |
| 7 | docs/stories-cutover/09 | The second factory seeded and driven at the hosted hub | unseed --restore |
| 8 | After the parked record: docs/stories-cutover/07, 12 and 13 (web-01b AC 3's plan) | The base moved to app.satelle.dev; web-01b's post-move check | The base back to v2.satelle.dev |
| 9 | infra-05 (amended): not run (23.12) | — | — |

**Credentials across the move from v2.satelle.dev to app.satelle.dev.** Read from server/auth (store.go Grant,
Authenticate): a CLI, device or lease token is opaque and checked by its hash against a grant naming account, kind,
principal and (with login-08) factory, not the host it was issued on; the resource check is at authorization, device
and lease token requests only. So:

- *CLI sign-in and device grants carry over* (no new sign-in, no device re-approval for headless driver hosts). The
  client must learn the new base: hub.local.toml holds the URL and hubs.toml keys its entry by resource, which is
  <base>/v1 for the single path and <base>/w/<slug>/v1 for a factory at a many-factory server (login-08; the second
  factory is one from C11). docs/stories-cutover/07 adds the **hub moved notice**: started with
  SATELLE_SERVER_FORMER_BASE_URL, for 90 days the server answers at the former host, as at the base and with a header
  naming the new base, every hub resource path (/v1/... and /w/<slug>/v1/... for every factory it serves), their
  protected-resource metadata (/.well-known/oauth-protected-resource/v1 and /.well-known/oauth-protected-resource/w/<slug>/v1)
  and /oauth/token, and treats a resource named under the former base as the same path under the base, so a lease
  or refresh request from a client that has not followed yet still succeeds. The CLI that receives the header maps
  its resource by replacing the former base prefix with the new one and keeping the path (<former>/v1 to <base>/v1,
  <former>/w/<slug>/v1 to <base>/w/<slug>/v1), checks over HTTPS that the mapped resource serves the same hub ID at
  a head at or past its own, then rewrites hub.local.toml and re-keys that hubs.toml entry under the hubs.toml.lock,
  and says so once; entries for other resources are each moved by their own next request. A checkout that misses the
  window runs satelle login with its resource at https://app.satelle.dev. Lease credentials follow their driver.
- *Browser sessions do not carry over:* cookies are host-only (17.4.2), so people sign in once at app.satelle.dev.
  Every other path at the former host is a 308 to the same path at the new base.
- *MCP grants do not carry over:* an AI client is configured with <base>/mcp and discovered its authorization server
  from it, so it is reconnected at https://app.satelle.dev/mcp with a new consent. The former host answers /mcp with
  410 and a message naming the new URL. Old MCP grants stay listed on /account/connections, marked with the former
  base, until revoked or lapsed (30 days unused).
- *Clerk:* the owner adds https://app.satelle.dev/auth/callback to the Clerk application before the move and removes
  the v2 callback when the 90 days end. Accounts are keyed by (clerk, subject), so nobody is bound again.
- *People are told* by the owner (the factories' members) a week ahead, and by the server's signed-out page and the
  CLI's one-line notice after.

### 23.10 The public site replaces 1.x's

1.x's public paths (satelle-server internal/web/web.go:88-132) and what each becomes once the apex points at the site
(docs/stories-cutover/08 builds the rows into satelle-site; each is tested).

| 1.x path | After the apex moves |
|---|---|
| / | The site's landing (web-01) |
| /install | 301 to /docs/start (the site's install topic) |
| /docs | The site's /docs |
| /blog, /blog/{slug} | /blog: a notice page (the 1.x blog is not carried, 17.4.9 Later); /blog/{slug}: 410 with the same notice |
| /app, /app/workspaces, /app/approvals, /app/inbox, /app/w/{ref}, /app/p/{ref}, /app/settings, /app/marketplace, /app/admin | 301 to https://app.satelle.dev/w (1.x workspace and project refs do not map to workspace slugs) |
| /app/github/installed | 410 with a notice (the App's callback moved at C14) |
| /github/webhook | 410 (the webhook moved or was turned off at C14; GitHub records the failures) |
| /d/{token} | 410 with a notice: 1.x share links ended (documents are dropped, 17.4.9) |
| /mcp, /.well-known/oauth-protected-resource, …/mcp, …/api | 410 with a message naming https://app.satelle.dev/mcp; the site serves no OAuth metadata |
| /login, /logout, /auth/callback | /login: 302 to https://app.satelle.dev/sign-in; /logout: 302 to https://app.satelle.dev/; /auth/callback: 410 |
| /invites/{ref} | 410 with a notice: ask the factory's owner for a satelle hub invite |
| /<pkg>.<Service>/ (1.x connect RPC used by the 1.x CLI) | 410 with the text "Satelle 1.x is parked", so a leftover 1.x client fails with a reason |
| /static/ | The site's own assets; 1.x asset names 404 |
| /healthz | The site's |
| www.satelle.dev | 301 to the apex |
| api.satelle.dev | Served by the site: 410 "Satelle 1.x is parked" |

**Order.** The apex moves (C17) only after 1.x is parked (C16; 1.x is never left writable behind a moved apex), the
GitHub App's webhook and callback are off satelle.dev and 1.x MCP clients are reconnected or retired (C14), and the
site has served every row above on its own host (C12).

### 23.11 Parked, and validated

**1.x is parked** when all of these hold, and only then:

1. No write reaches the 1.x server or any 1.x ledger: every 1.x unit is uninstalled on every host that ran one
   (the owner lists the hosts; 1.x's own pushers list helps), every 1.x project is removed from
   ~/.satelle/config.toml (satelle project remove, which migrate-1x control and self print), so no 1.x command acts on
   one, and the 1.x Fly machines of satelle-server and satelle-vault are stopped.
2. Its Postgres, bucket, volumes, Fly apps, WorkOS client, Infisical project and repositories are kept, with a
   verified final backup of the database, and the retention the owner sets (recommended 180 days; repositories
   forever, archived on GitHub after the final import).
3. The final import has run and verified (23.8).

**The parked record** (what infra-05 criterion 1 waits for): the process item docs/stories-cutover/11 in
satelle-2-factory, closed by the owner (a person principal with role owner) with satelle story done, carrying as
evidence: the list of hosts with each one's factory doctor --json showing v1.units passing and its parked marker (23.7), the
Fly machine states (stopped at C15),
the backup's identifier and check, the retention end date, and the import manifests. Its done event in the ledger is
the record; nothing else stands in for it.

**Satelle 2 is validated** when all of these are recorded on docs/stories-cutover/14 before any -2 name is dropped:

1. Every repository in 23.6's inventory is driven by Satelle 2 or archived; factory doctor passes every v1.* check
   but v1.binary on every host.
2. satelle-2-factory and id4me-operations-2-factory have run from the hosted hub for 14 days with no rollback
   (self-13), no unseed and no unrecovered fault of cause infrastructure.
3. Every 17.4.9 row marked Designed is landed and deployed.
4. The history import is verified per project (counts and heads against the manifests).
5. web-01b's post-move check passed at app.satelle.dev, and every joined checkout has followed the move.
6. The owner's word, recorded on the item.

### 23.12 The name swap

After the validated record, in this order, so no session runs the wrong build:

1. **Absolute paths first** (checked before anything is renamed): every hook pin (.satelle/runtime/hook-binary),
   every unit's ExecStart (satelle-serve-<name>.service) and the driver's SATELLE_BIN name the absolute path of the
   Satelle 2 build (on this workstation /home/bobmcallan/Development/orbelle/satelle-2/bin/satelle, or wherever
   self-p3's install puts it), never satelle on PATH; doctor's service and v1.binary checks show it. Renaming what is
   on PATH then changes no session's build.
2. **The binary on PATH**, per host: the 1.x units are already gone (C15); ~/.local/bin/satelle and satelled are
   renamed satelle-1 and satelled-1 (kept for reading the host archive until retention ends), and
   ~/.local/bin/satelle becomes a symlink to the Satelle 2 build. v1.binary then passes with nothing pinned.
3. **The repositories:** orbelle/satelle (1.x) is renamed orbelle/satelle-1 and stays archived; orbelle/satelle-2
   is renamed orbelle/satelle, so the module path github.com/orbelle/satelle/v2 resolves and go install works
   (Appendix J). GitHub redirects the old name; a process item updates [members.satelle-2] origin in
   satelle-2-factory's policy, and each host runs git remote set-url (factory doctor's control.origin and member
   checks say where). The member's name satelle-2 stays: it names the member in the ledger. satelle-2-factory and
   satelle-2-infra keep their names, as id4me-operations-2-factory does: a factory's slug never changes (17.4.1), and
   a rename would move every origin, grant resource and hubs.toml entry for no reader's benefit.
4. **The hosted apps keep satelle-2-server and satelle-2-site.** Fly app names are global and an app cannot be
   renamed, so satelle-server would need 1.x's app destroyed, which parking keeps for the retention period, and a
   new app (infra-05's move). People see app.satelle.dev and satelle.dev, never the app name; the image is
   registry.fly.io/<app>, so it follows. infra-05 is not run (open question 2); if the owner wants it after
   retention, its amended criteria hold.
5. **hubs.toml** entries are keyed by resource and change only with the base (23.9), not with any name here.

### 23.13 Owner's acts

From 21's "What needs a person" and 22.1 and 17.3: the owner, and nobody else, performs these.

- Level 0 infrastructure: Fly apps and machines (satelle-2-site at C12; stopping 1.x's machines at C15, before the
  final import), the bucket
  and secrets (self-i1), deploys while the infra workflow has no deploy station (oq 8 of
  docs/stories-self-hosting/README.md), creating a factory at the hosted server (C10, C11).
- DNS: the apex, www, api and app records (C17) and v2.satelle.dev's removal after 90 days.
- Clerk: the app.satelle.dev redirect URI (C17).
- Secrets: SATELLE_SERVER_OIDC_CLIENT_SECRET (C6), the 1.x read-only agent token (C13, C15), GitHub App secrets if
  the App is reused (C14).
- Device grants: approving the driver principal's on each host (C4, C8, C11).
- Lingering: loginctl enable-linger on each host running the service (C4).
- The seed: satelle hub seed (C8, C11).
- Invitations: satelle hub invite for each person of the second factory (C11).
- Archiving repositories on GitHub and the repository renames (C16, C19); creating id4me-operations-2-factory (C4).
- Running satelle migrate-1x and its restore (C5), and the 1.x commands it prints.
- The final export and import (C15), the freeze notice to 1.x users (C15), the GitHub App's settings (C14).
- The parked record (C16), the validated record (C18) and the retention end.

### 23.14 Relation to other stories

Statuses as of 2026-12-17. A raised story's acceptance is frozen, so its change is carried by the
docs/stories-cutover/ story named; an unraised story's file is edited before it is raised.

| Story | Status | Relation | Change |
|---|---|---|---|
| infra-01-cut-over-to-satelle-2-server | not raised; the server answers at v2.satelle.dev since 2026-12-16 | Build on | None |
| infra-04-dns-and-certificate | done (sto_cc6968ff) | Build on (carried by cutover 12) | None to it: its allow-list refuses the apex, www and api, as it must until the parked record; cutover 12 lifts that for those hosts only after the record |
| infra-05-rename-to-satelle-server | not raised | Amend | Description: optional, not run by this plan (23.12 item 4). AC 1: "the owner's written confirmation that 1.x is parked and its app is retired" becomes "the parked record (docs/stories-cutover/11 done in satelle-2-factory's ledger) and satelle-server-infra's receipt that 1.x's Fly app satelle-server was destroyed after the retention end with a verified final backup, since Fly app names are global". AC 2: "provision, seed or restore with a single writer" becomes "deploy the pinned image to the new app with the same settings and secrets against the same Postgres database and Tigris bucket (22.4: nothing on the volume), move app.satelle.dev's record and certificate to it, verify with web-01b's check, then stop satelle-2-server and destroy it only after 30 days" |
| infra-06-server-setting-names | not raised | Amend | AC 4 adds: Infisical keeps SATELLE_DEV_OIDC_CLIENT_SECRET until the validated record (docs/stories-cutover/14), and README.md's rollback re-stages it before redeploying a pre-rename image |
| rename-satelle-dev-to-satelle-server | not raised | Amend | AC 3: drop .github/workflows/image.yml and the ghcr image (removed by sto_b1a7c305; satelle-2-infra pins registry.fly.io/<app>); AC 4: TestHostingContractHasNoFlyCLI's ghcr clauses become "names no ghcr image for the server"; Out of scope: "Removing the interim 2 from ... the Fly app" becomes "the Fly app keeps satelle-2-server (SPEC 23.12)" |
| web-01-public-site (web-01-public-site-2) | approval (sto_de0f854e) | Build on | None: cutover 08 adds the 1.x path rows |
| web-01b-site-app-and-dns | not raised | Amend | AC 3: the plan runs only after the parked record (docs/stories-cutover/11) and C14, its credential answer is SPEC 23.9 (CLI and device grants follow the hub moved notice, browser sessions and MCP connections are made again), v2.satelle.dev stays 90 days as the former base, and api.satelle.dev and www move with the apex (23.10) |
| web-10-import-1x-stories | not raised | Build on | None: the exporter (cutover 06) writes one file per member, so one --member per file holds |
| self-p4-seed-to-hub | not raised | Build on | None (C8) |
| self-15-seed-check-and-replace-blank | not raised | Build on | None; cutover 09 seeds a factory at /w/<slug>/v1 with it |
| self-17-ledger-store-interface | done (sto_d6e84f5d) | Build on | None |
| self-18-postgres-ledger | approved (sto_2aec3496) | Build on | None |
| self-19-blobs-in-tigris, self-20-import-volume-ledger, self-i1-tigris-bucket-and-secrets | not raised | Build on | None (C7) |
| pg-01-server-postgres-store | done (sto_55ac0cc2) | Build on | None |
| infra-12-postgres-cluster | done (sto_a83ed30c) | Build on | None |
| login-03-invitations | not raised | Build on | None (C9, C11) |
| docs/stories-login/08 | no factory story | Build on; raise as login-08 | None to its criteria (C10) |
| factory-01-factory-doctor-and-setup | done (sto_ca6ecd82) | Build on (carried by cutover 01) | None: cutover 01 adds the v1.* checks and init's 1.x message |
| service-01-user-service-linux | approval (sto_660b918e; sto_b391e5b3 cancelled) | Build on | None: its unit name collides with no 1.x unit |
| service-03-one-serve-per-factory | done (sto_d93bc230) | Build on | None |
| agents-01-doctor-agents-live | done (sto_48779534) | Build on | None |
| harness-05-orchestrate-required-harnesses-only | held at code (sto_f73d337c) | Build on | None: its orchestrator settings are the interactive session's intended text once it lands (23.4) |
| hub-10-second-linux-host-proof | not raised | Amend | AC 6 adds: nuc-agents' factory doctor --json shows every v1.* check passing, or "no Satelle 1.x found" |
| workspace-01-design-online-workspace-and-github | merged as section 24 | Amend (answered) | AC 9: "what happens to the 1.x App and its installations at the cut-over" is answered at C14 (before the apex moves, C17); AC 12: the second factory uses outbound status from its host until C11; and the online unit's words in 23.2 and 23.3 follow its rename |
| SPEC 22.6 decision 3 | — | Amend | The required checks gain v1.origin and v1.hooks (23.5) |

### 23.15 Rejected

- *A cut-over of every factory at once.* Every repository would move onto an unproven factory in one step with one
  rollback for all; one factory, one repository at a time, each proven, keeps a failure to its repository.
- *Both versions driving one repository* (for a trial period). Their branches (bare id or feature/ against
  story/<id>) and landings (a pull request merge against a fast-forward) race on main, 1.x's 30-second pass acts on
  shared worktree refs, and neither ledger would describe the repository.
- *A sync or merge of 1.x and v2 ledgers.* Merging divergent ledgers is a non-goal (1); 1.x history enters once by
  story.import and its source is then read-only.
- *1.x left writable after the apex moves.* Its clients would write to a server nobody reads, and those writes would
  be lost to the import.
- *Converting each 1.x control repository in place by default.* It would carry 1.x's process files and hook wiring
  into a v2 control repository and give the second factory no clean start; self (in place) is kept for a 1.x
  project that governs only itself.
- *Deleting 1.x at parking.* Parking must be reversible; deletion waits for the retention end.
- *Adding a read-only mode to satelle-server.* It changes the live 1.x; stopping its writers reaches the same state.
- *Reusing 1.x's satelle upgrade --archive.* It refuses a 1.x tree (it moves pre-1.0 trees only).
- *Taking the Fly app name satelle-server at parking.* It destroys 1.x's app and volumes, which parking keeps.
- *Exporting from a host's ~/.satelle/ runtime.* One host's copy lacks other machines' and the web's writes.

### 23.16 Open questions, with recommendations

1. **The second factory's name.** Recommendation: id4me-operations-2-factory (the -2 rule; its slug never changes).
2. **Run infra-05 after retention?** Recommendation: no; the app name is internal, and app.satelle.dev is the name
   people use.
3. **Which other 1.x projects become factories, and when?** Recommendation: after C11, one factory at a time by C4 to
   C5, each a process item; projects the owner does not keep are archived with their export files only.
4. **Retention.** Recommendation: 180 days after the parked record for the host archive and 1.x's server, data and
   secrets; repositories, tags and export files forever.
5. **The former base's window.** Recommendation: 90 days, three times the refresh lapse (30 days unused), so every
   active checkout follows the move without a new sign-in.
6. **The 1.x blog.** Recommendation: a notice now; the posts' Markdown copied into the site later if the owner wants
   them (17.4.9 Later).
7. **The 1.x GitHub App.** Decided by 24.10: a new App satelle-2; the 1.x App's webhook and callback leave
   satelle.dev at C14.
8. **1.x autoMode text while 1.x projects remain on a host.** Recommendation: accept it with v1.automode's warning
   and its fail on never-list wording, and remove it by hand once the host's last 1.x project has moved.
9. **Freeze notice.** Recommendation: 14 days, by the owner's email to 1.x workspace members; 1.x itself is not
   changed to show a banner.
10. **1.x hosts other than this workstation.** Recommendation: the owner lists them from 1.x's pushers before C15,
    and each runs factory doctor (or, without Satelle 2, 1.x's satelle service uninstall) before the parked record.

### 23.17 Stories, in build order

docs/stories-cutover/README.md gives the reasons and the preconditions. Code stories are one coding session in
satelle-2 (12 in satelle-2-infra); process items are the owner's runs recorded in satelle-2-factory or the second
factory.

1. docs/stories-cutover/01-v1-leftovers-check.md: the v1.* checks in factory doctor and doctor, init's 1.x message,
   every hook argv exits 0 (code; C1).
2. docs/stories-cutover/02-coexistence-proof.md: the fixture-host test and the owner's recorded run (code and
   process; C2).
3. docs/stories-cutover/03-migrate-1x.md: satelle migrate-1x member, self, control, restore, list and parked (code; C3).
4. docs/stories-cutover/04-second-factory-local-hub.md: id4me-operations-2-factory on a local hub, the readiness bar
   (process; C4).
5. docs/stories-cutover/05-move-repository-off-1x.md: one company repository moved; raised once per repository
   (process; C5).
6. docs/stories-cutover/06-export-1x.md: satelle story export-1x through 1.x's MCP read tools, and the trial import
   (code, with C13's process run).
7. docs/stories-cutover/07-hub-moved-notice.md: the former base and the CLI following a moved hub (code; before C17).
8. docs/stories-cutover/08-site-1x-paths.md: 1.x's public paths answered by satelle-site (code; C12).
9. docs/stories-cutover/09-second-factory-to-hosted-hub.md: the second factory seeded at /w/<slug>/v1 (process; C11).
10. docs/stories-cutover/10-freeze-and-final-import.md: C14 and C15, the 1.x machines stopped before the import (process).
11. docs/stories-cutover/11-park-1x.md: the backup, the hosts' parked markers and the parked record (process; C16).
12. docs/stories-cutover/12-apex-dns-scripts.md: satelle-2-infra's DNS and certificate scripts admit the apex, www,
    api and app hosts only after the parked record (infra code; before C17).
13. docs/stories-cutover/13-apex-move.md: web-01b AC 3's plan run, with the former base (process; C17).
14. docs/stories-cutover/14-validate-and-swap-names.md: the validated record and the name swap (process; C18, C19).

## 24. Workspaces and integrations

Owner (2026-12-17): "the online workspace (rename factory) is important to enabling external integrations, like github
(first)". Earlier (17.4, December 2026): "rename workspaces to factories", and "a workspace is the online / mcp
connection to a or multiple repos. If contains a factory that is the central repo for the workspace." On 2026-12-16
(22.6): "the hub or (online) factory/workspace, is effectively an inbox for all stories (see v1)."

This section decides what a workspace is (24.2), what is renamed (24.3), integrations as one mechanism at the hub
(24.4), where their credentials live (24.5), how an inbound event becomes an inbox story (24.6) and is never raised
twice (24.7), what is posted back (24.8), how failures are retried without a timer (24.9), the GitHub App (24.10),
GitHub first (24.11), security (24.12) and what needs the hosted hub (24.13). The stories that deliver it are in
docs/stories-integrations/, in build order at the end. It is written after the cut-over (23) merged, so it takes 23's
step order and gives 23 its words for the online unit (24.14).

**Today.** Satelle 2 has no integration. Pull requests are opened on the bound host by the member's pr command with
the host's gh credential (satelle-2-factory's satelle.toml, members.satelle-2.commands.pr), and landing is a
fast-forward push (21 decision 5). Member origins are kept in the applied policy with userinfo stripped (17.4.1), so
the server knows each member's repository without a checkout. 17.4.9 marks the GitHub app "Dropped" and intake rules
from GitHub events "Later". The server's built surfaces are /v1, /invite, /device, /auth/login and /oauth/*; the
pages that say factory are the signed-out page ("This is the hub of a Satelle factory") and /invite ("Join a
factory"). /f, the factory home, MCP and SATELLE_SERVER_FACTORY are designed (web-02 to web-09, login-08) and not built.

### 24.1 Starting position, confirmed or corrected

1. *A workspace is the hosted, online face of exactly one factory: one hub ledger and the process in one control
   repository (3.3), with its members, principals, bindings, grants and now its integrations. It is not a grouping of
   factories and it is not a host.* **Confirmed, with one precision:** a workspace exists from its creation at the
   server, before its first policy.apply; until then it has a ledger and no control repository, governs nothing and
   can link no repository (24.2).
2. *The rename is of the hosted product's words; the kernel, the CLI, the SPEC's model and the ledger keep
   "factory".* **Confirmed, with one correction:** the server's own tables that hold the ledger (hub_factories,
   hub_heads, hub_events) keep their names, because they store the kernel's unit; the server tables this section adds
   use the hosted word (integration tables keyed by workspace). The table in 24.3 names every surface.
3. *An integration is configured on a workspace by its owner, keeps its credentials at the server and never in the
   ledger, turns inbound events into story.new on the workspace's inbox under 22.6's rules, posts outbound status from
   recorded ledger facts, and moves no story.* **Confirmed, with two precisions:** an inbound story is submitted
   parked by default, because its text is a stranger's (24.12); and a change to the source after submission never
   revises the story, it records a note a person may act on (24.7).
4. *GitHub first, as a GitHub App.* **Confirmed** (24.10), as a new App, not 1.x's.

### 24.2 The workspace

**A workspace is the online face of one factory at the server.** It is the factory's slug, its ledger (one hub, one
chain, 3.3), the applied policy's members with their origins, the factory's principals with their bindings and
grants (17.3, 17.4.5), and its integrations (24.4). One workspace holds exactly one factory; one factory has at most
one workspace (a factory on a local hub has none, 24.13). The slug names both, is set when the workspace is created
and never changes (17.4.1).

- **Without a control repository.** A workspace exists from its creation (story 04 of docs/stories-login/ for the one
  volume; login-08 when the server operator creates one with its slug and owner email). Until the first policy.apply
  it has a ledger and no applied policy: web-02's "no policy applied yet" state. It is a waiting state, not a kind of
  workspace: it lists no members, an integration can be configured on it but links no repository (24.4), and stories
  raised in it are recorded unplaced for member "self" as 17.4.6 says. There is no workspace of loose repositories:
  a set of repositories governed together is a factory, and a single repository is a factory of one (3.3), which is
  how the owner's "connection to a or multiple repos" is met.
- **Outside the workspace.** Hosts (22.6): a host is a machine's serve of the factory, registers with its hub and is
  listed in the workspace, but belongs to the machine; one machine may serve several workspaces' factories (22.6
  decision 1). Accounts (17.3): an account is the server's and is bound to one principal in each workspace it joins.
  Provider apps and their keys (24.5): one App serves every workspace. Provider installations: an installation is a
  provider's record of the App on an organisation or account, held by the server and linked to the workspaces whose
  owners proved they reach it (24.11).
- **Reconciling the earlier words.** 17.4.1 and decision 16 retired "workspace" because 1.x's workspace was a grouping
  of projects above the repository's process, with its own roles and an intake project. That grouping stays retired:
  there is no grouping of factories, no team or account container, no intake project, and 22.6's Rejected *an intake
  project or workspace above the factory* stands. What the owner's 2026-12-17 words bring back is the word, as the
  name of the hosted face of one factory, because the factory is what a person opens online and what an integration is
  installed against. 17.4.1's heading and decision 16 are amended accordingly (decision 25).

### 24.3 The rename

The hosted product says workspace; the kernel, the CLI, the ledger and this SPEC's model say factory. Nothing that
shipped under the old name needs to keep answering: /f, /f/<slug>/v1, list_factories, the factory argument and
SATELLE_SERVER_FACTORY are designed and not built (web-02 to web-09 and login-08 are not raised). If any of them ships
before docs/stories-integrations/01, it answers 308 to its new name for 90 days (the former base's window, 23.16
question 5), and its MCP tool answers with a tool error naming the new tool for the same 90 days.

| Surface | Today | After | Reason |
|---|---|---|---|
| Web home | /f "Your factories" (web-02, not built) | /w "Your workspaces" | The hosted product's word |
| Web pages | /f/<slug>/ and every page below it (web-02 to web-06) | /w/<slug>/ | As above |
| Hosted /v1 | /v1 for the one factory; /f/<slug>/v1 planned (17.3, login-08) | /v1 unchanged for the one workspace (login-08 AC 6); /w/<slug>/v1 for many | The API path is the hosted product's; the commands in it are the kernel's |
| Protected-resource metadata | /.well-known/oauth-protected-resource/f/<slug>/v1 (login-08) | /.well-known/oauth-protected-resource/w/<slug>/v1 | Follows the path |
| MCP tools | list_factories; a factory argument on every tool (web-08, web-09, hub-09) | list_workspaces; a workspace argument | What an AI client sees is the hosted product. A client connected to both 1.x and Satelle 2 sees two list_workspaces, one per server, which MCP clients keep apart by server |
| MCP consent page | Lists the factories the account is bound in (web-07) | Lists the workspaces | As above |
| MCP read tools | list_members, list_items, get_item, get_attachment, get_ledger, status, list_requests, story_template | Unchanged, plus list_integrations (24.4) | They name the factory's parts, not the unit |
| CLI commands and flags | satelle factory doctor and setup, satelle hub invite, hub members, hub grants, hubs.toml keyed by resource | Unchanged | The CLI runs in a control checkout, which is the factory; hubs.toml is keyed by resource URL, which carries /w/<slug>/v1 once login-08 lands |
| Server API commands | /v1 command names (hub/protocol.go) | Unchanged; the integration endpoints are /v1/integrations (24.4) | Kernel protocol |
| Setting | SATELLE_SERVER_FACTORY (web-02, not built) | SATELLE_SERVER_WORKSPACE | Names the workspace's slug |
| Postgres | hub_factories, hub_heads, hub_events (22.4) | Unchanged | They store the kernel's ledger; renaming them is a migration for no reader |
| New server tables | none | integrations, integration_installations, integration_installation_links, integration_repositories, integration_deliveries, integration_outbox (24.4) | New, so named in the hosted word, each keyed by the workspace's hub_factories row |
| Built pages and handler text | Signed-out page "the hub of a Satelle factory"; /invite "Join a factory" (server/web/invite.go) and its handler-rendered results "You joined this factory as" (server/auth/invitepage.go) and "this account is already bound to another principal of the factory" (server/auth/invite.go ErrAccountBound, rendered by invitepage.go); /device's 403 "not a member of this factory" (server/auth/device.go, and 17.4 rule 4) and its errors "the factory's ledger is not available" and "principal … is not on the factory's ledger" | "the hub of a Satelle workspace"; "Join a workspace"; "You joined this workspace as"; "already bound to another principal of the workspace"; "not a member of this workspace"; "the workspace's ledger is not available"; "principal … is not on the workspace's ledger" | Built today; docs/stories-integrations/01 changes every user-visible string, in a template or rendered by a handler; operator log lines keep factory, as they name the kernel's ledger |
| Help topics | sync.md and start.md speak of a hosted factory | "workspace" where the hosted service is meant, "factory" for the kernel's unit | One vocabulary per side |
| docs/HOSTING.md | "a hosted factory" | "a workspace" where the server is meant | As above |
| SPEC vocabulary | 3.3 Factory row: "At the server a factory is the online connection to its members; it replaces 1.x's workspace" | A Workspace row (3.3, amended) | The model keeps factory; the workspace is its hosted face |
| 1.x paths at the site (23.10) | /app/* redirected to https://app.satelle.dev/f | Redirected to https://app.satelle.dev/w | Follows the path |
| Ledger events | Event.Host "web" and "mcp" | Unchanged | Hosts of an act, not the unit |

**Story files to edit before each is raised:** web-01c (its /f links), web-02 (title and every criterion: workspace,
/w, SATELLE_SERVER_WORKSPACE; AC 9's grep becomes "the server's pages and docs/HOSTING.md call the hosted unit a
workspace, and say factory only for the kernel's unit"), web-03, web-04 and web-05 (/w paths), web-06 (the words of
its pages), web-07 (the consent page lists workspaces), web-08 (list_workspaces and the workspace argument), web-09
and hub-09 (create_story, story_template and revise_story take workspace), login-08 (title "Serve many workspaces",
AC 2's /w/<workspace>/v1 and its metadata path, AC 5's "creates a workspace with its slug and owner email; it holds
one factory"), and docs/stories-cutover/07, 08, 09 and 13 (their /f paths). Raised stories are not changed:
docs/stories-integrations/01 carries the change of what they built (the two pages above).

### 24.4 Integrations: one mechanism at the hub

An **integration** is one provider's connection to one workspace. The mechanism is provider-neutral; GitHub is its
first provider (24.11), and Azure DevOps is a later design on the same mechanism.

**What it holds.**

| Part | Content | Where |
|---|---|---|
| Provider | github | integrations row |
| State | active, suspended (the provider suspended the installation), removed | integrations row |
| Installations | Provider installation id, the account or organisation it is on, its target type, suspended or not; one installation may serve several workspaces | integration_installations (server-wide) and integration_installation_links (installation to workspace, by whom and when) |
| Links | Member name to provider repository (its stable id and its current owner/name), the installation it is reached through, who linked it and when. A repository links to at most one workspace on the server, and to one member in it | integration_repositories, unique on (provider, repository id) |
| Routing | Per link: the routing label (default satelle), submit parked (default) or placed when its start gates pass (private repositories only, 24.12), the workflow (default the member's), and whether issue status is posted back (default yes) | integration_repositories |
| Deliveries | Each inbound delivery as received, its processing state and outcome | integration_deliveries |
| Outbox | Each outbound post, its attempts and outcome | integration_outbox |

**Where it is stored.** Server state outside the chain, in the server's Postgres database beside accounts, bindings and
grants (17.3, 22.4), because installations, deliveries and outbox rows change often and carry provider data no
evidence cites. An integration needs that database: on the volume store (a self-hosted server with no database,
17.4.8) the integration pages and endpoints answer that integrations need the database, and nothing else changes.

**Change events in the chain.** Each change to what an integration may do to the workspace is a ledger event, so the
chain says when a repository could raise stories into it:

| Event | Recorded when | Payload |
|---|---|---|
| integration.added | The owner adds a provider to the workspace | provider; the integration principal added (below) |
| integration.linked | The owner links a member to a repository | provider, installation id, member, repository id and owner/name, routing |
| integration.routed | The owner changes a link's routing, or the server turns a link's submit back to parked because its repository became public (repository publicized, 24.12) | provider, member, repository id, the new routing, reason (owner, publicized) |
| integration.unlinked | The owner unlinks, or the provider removes the repository from the installation, or the member leaves the applied policy | provider, member, repository id, reason (owner, provider, policy) |
| integration.suspended, integration.resumed | The provider suspends or unsuspends the installation | provider, installation id |
| integration.removed | The owner removes the integration, or the provider deletes the installation | provider, installation id, reason |
| integration.failed | An outbound post or an inbound delivery exhausts its attempts (24.9) | provider, the row's kind, item, the event it reported, attempts, the last error's class (never its body) |

A renamed or transferred repository updates the link's owner/name from the provider's repository event without a
ledger event: the repository id, which the chain cites, does not change.

**The integration principal.** Adding a provider adds a non-person principal named for it (github), with role intake
and no other, in the same transaction (principal.add as the owner). It holds no grant of any kind: no token, device
grant or lease credential exists for it, so no machine and no person can act as it. The server alone acts as it,
in-process, through the same command entry the web and MCP use (17.4, rules 2 and 3), for exactly the commands in
22.5's row below. It holds no station role, so no claim can name it.

**Who configures.** Every configuration change is a person's act with role owner (22.5 decision 4), refused to every
other credential. The provider's side only ever narrows what an integration may do: it unlinks, suspends, resumes,
removes, and turns a link's submit back to parked when its repository becomes public (integration.routed, reason
publicized, 24.12); the server records those in-process as the integration principal (22.5's provider-side row), and
never widens a link beyond what the owner set:

| Act | Command | Credential | Where |
|---|---|---|---|
| Add a provider | integration.add | Person sign-in (browser session, or the person's CLI grant), role owner | Web; satelle hub integrations add github |
| Link an installation | (server state; then integration.linked per member) | The owner's browser session, with the installer verified at the provider (24.11) | Web only: it needs the provider's browser flow |
| Link or unlink a member | integration.link, integration.unlink | Person sign-in, role owner | Web; satelle hub integrations link MEMBER REPOSITORY, unlink MEMBER |
| Change routing | integration.route | Person sign-in, role owner | Web; satelle hub integrations route MEMBER --label L --submit parked or placed |
| Remove a provider | integration.remove | Person sign-in, role owner | Web; satelle hub integrations rm github |
| Retry a failed row | integration.retry | Person sign-in, role owner or operator | Web; satelle hub integrations retry ROW |

**How it is listed.** On the web, /w/<slug>/integrations: each provider with its state, installations, links with
routing, the last 50 deliveries with their outcome, and pending and failed outbox rows. Through MCP, list_integrations
(scope satelle.read): the same without deliveries' bodies. On the CLI, satelle hub integrations ls (--json). Every
bound principal reads them (17.4 rule 4); none of them shows a key, a token, a webhook secret or a delivery's raw body.

### 24.5 Credentials

| Credential | What it is | Where it lives | Lifetime |
|---|---|---|---|
| App private key | Signs the App's JWTs | Server secret SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY, held in Infisical by satelle-2-infra and staged to the server's Fly app as a secret (docs/HOSTING.md) | Until the owner rotates it |
| Webhook secret | HMAC key of every delivery | Server secret SATELLE_SERVER_GITHUB_WEBHOOK_SECRET, the same way | Until rotated |
| OAuth client secret | Exchanges the install flow's code for a user token | Server secret SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET, the same way | Until rotated |
| App id, client id, slug | Identify the App; not secret | Settings SATELLE_SERVER_GITHUB_APP_ID, _APP_CLIENT_ID, _APP_SLUG in the server's configuration | Fixed |
| Installation ids, links | Which installation reaches which repository for which workspace | Server tables (24.4) | Until unlinked |
| App JWT | Proves the App to the provider | Minted per call from the key, 9 minutes, in memory | One call |
| Installation token | Acts on one repository | Minted per post or lookup, scoped to one repository id and the one permission the call needs, revoked after the call (DELETE /installation/token) | One call |
| User token (installer check) | Proves the installer reaches the installation | Exchanged from the install flow's code, used for one request, dropped | One request |

The names take the SATELLE_SERVER_ prefix when infra-06 renames the settings (C6). **The rule, tested:** no App key,
webhook secret, client secret, JWT, installation token or user token appears in a ledger event, a blob, a story, a
delivery row, an outbox row, a web page, an MCP or /v1 response, an error message or a log line. The test
(docs/stories-integrations/03 and 08) runs install, link, a delivery, a story raised and every outbound post against
a fake provider that issues marker values for each credential, then searches the whole chain, every blob, both
databases' rows, every response body and the captured log for each marker and fails on any match. Provider error
bodies are not logged or stored: only the status, the error class and the request id.

### 24.6 Inbound: an event becomes an inbox story

1. **Received and recorded first.** The webhook checks the delivery (24.12), inserts it into integration_deliveries
   keyed by the provider's delivery id, and answers 202. Nothing else happens in the request.
2. **Routed.** The processor (24.9) reads the delivery: the installation must be linked to a workspace, the repository
   must be a linked member of it, the integration and the installation must be active, and the event must route
   (24.11). Anything else ends the delivery as dropped with its reason; nothing is written to any ledger.
3. **Submitted.** The server sends story.new as the workspace's integration principal (role intake, 24.4), through the
   in-process command entry, in the transaction that marks the delivery processed. The story:
   - **member:** the linked member of the repository; never taken from the event's text;
   - **title, body, tags, category:** from the issue (24.11), with the body composed and round-trip checked as 17.4.6
     composes a web story;
   - **origin:** github (A.2's origin field; like bootstrap and v1, it says where the story came from);
   - **source:** the source key github:<repository id>#<issue number> in StoryFile.Source, which factory.NewStory's
     duplicate check reads (24.7);
   - **source record**, on the story.new event and shown on the item: provider, repository id and owner/name, issue
     number, issue URL, delivery id, the event and action that raised it, and the issue's author and the labeller as
     provider logins. They are text about the source, never principals: no binding, role or grant follows from them;
   - **actor:** the integration principal, actor kind agent, host "github", session the delivery id. actor_kind keeps
     its three values (A.2): the integration principal is a non-person principal, so factory.State.actorKind already
     classifies it agent, and ledger.ValidKind, ledger.Verify and factory.CheckCommit accept it unchanged; no new kind
     is added, so a replica of an older version (17.1) verifies these events as it verifies any agent's. What says the
     event came from a provider is the host "github" and the source record, not the kind.
4. **Parked or placed.** By default the story is submitted parked (22.6 decision 5b): it waits in the inbox, with no
   station and no criteria IDs, until a person reads it and unparks it, which runs its start gates and places it. A
   link whose routing says placed submits it unparked, so the kernel places it when its start gates pass, as for any
   story.new (24.12 says when that is allowed). In enforce a story failing its start gates is returned with findings
   (22.6 decision 7), and its rounds count as any submission's.

### 24.7 Duplicates and later changes to the source

**One source, one story, ever.** Two keys stop a second story:

- the delivery id, unique in integration_deliveries: a redelivery (the provider's retry or a person's "redeliver")
  inserts nothing and is answered 202;
- the source key, in the ledger: factory.NewStory refuses a story whose Source is already raised (as it refuses a
  repeated source path today), whatever that story's state, so a replayed delivery, two events for one issue (opened
  with the label, then labelled again), or a relabel after cancellation raises nothing. The refusal ends the delivery
  as duplicate, naming the story.

**Later changes**, by what the source does and where the story is:

| Source event | Story in the inbox | Story placed (frozen) |
|---|---|---|
| Issue edited (title or body) | A source note: the new title and body stored as a blob, the item marked "source changed since submission"; the story's text does not change. A person with intake or operator may revise it from the source (the web's revise form, prefilled from the latest source, hub-09): that is a person's story.revise | A source note; acceptance never changes; the route to a different story stays the superseding one (22.6 decision 5c) |
| Routing label removed | A source note, the item marked "no longer routed" | A source note |
| Routing label added again, or other labels changed | Nothing | Nothing |
| Issue closed | A source note, the item marked "source closed"; the owner may cancel it | A source note; nothing stops and no request is raised (open question 3) |
| Issue reopened | A source note clearing "source closed" | A source note |
| Issue deleted or transferred | A source note, the item marked "source gone" | A source note |

A **source note** is one hub command, source.note, sent by the integration principal for an item whose source is
that integration's. It records the event, action, delivery id and, for an edit, the blob of the new text; it is shown
on the item page and counted by status (inbox: source changed, closed or gone). It is never read by a gate, a judge or
an agent prompt, changes no station, state, criterion or field, and is refused for an item without that source.

Tests (docs/stories-integrations/05 and 06): the same delivery twice records one story; a second delivery id for the
same issue records none and names the first; a cancelled story's issue relabelled records none; each row of the
table above for an inbox story and a placed story records exactly the note shown and leaves the item's content digest,
criteria and station unchanged.

### 24.8 Outbound status

**What is posted.**

| Ledger fact | Posted to the provider | Where |
|---|---|---|
| A gate result for a presentation (22.5 decision 3) | One check run per gate result, created completed on the presented revision's commit: name satelle/<station>/<gate>, conclusion success (pass), failure (fail), neutral (observe's would_refuse, or infrastructure wait), a summary of the verdict's recorded one-line reason, and the item page as its details URL | The member's linked repository; GitHub shows it on the pull request for story/<id> whoever opened it |
| Submission, placement, approval, done (with the landed commit), cancellation (with its superseding story) of a story with a GitHub source | One status comment on the source issue, created at submission and edited at each later fact, naming the story id, its state, the workspace item link and, at done, the landed commit | The source issue, when the link's routing posts issue status |

Nothing else is posted. The hub does not open, merge, review or label pull requests: opening stays with the member's
pr command on the bound host, landing with the fast-forward (21 decision 5), and approvals with the reviewer's forge
identity (section 11); for a member whose landing is forge-pr, the driver on the bound host opens, votes on and
completes the story's pull request with the member's own forge identities (25), never through the App. The item page links the provider's pull requests for story/<id> by URL, with no event needed.

**Who posts, and with which credential.** With an integration, the hub (the server) posts, with an installation
token minted for that one repository and that one permission (checks: write for a check run, issues: write for a
comment) and revoked after the call. Without one, nothing is posted by the kernel; a host may post through the
member's own commands with its own forge credential, as the pr command does today (24.13).

**Derived from recorded events only.** Each outbox row is written in the transaction of the ledger event it reports
and carries the event's sequence; the post is composed from the event and the item as folded at that sequence, never
from a session's output, a host's report or the provider's own state. Posting never moves a story, never counts as a
gate (no gate reads the hub's posts: the forge gate of 25.3 reads the forge's own policy state on the bound host and
never a satelle/ check run), and is never read back: the App subscribes to no check_run, check_suite,
status or pull_request events, a "Re-run" pressed on the provider does nothing, and the item's evidence is the
ledger's, so a post that fails or is edited on the provider changes nothing in the workspace.

### 24.9 Failures and retries, without a timer storm

- **Inbound.** A delivery is recorded and answered 202 before any processing (24.6), well inside the provider's
  10 s delivery timeout. After commit the server announces it with pg_notify on the channel integration_work; every
  server instance listens, and one processes it (rows are claimed with SELECT ... FOR UPDATE SKIP LOCKED). A refusal
  by the hub (member not declared, a duplicate, a policy refusal) is a final outcome, recorded on the row and shown,
  never retried. A database or hub fault is retried on the row's deadline below.
- **Outbound.** Each post is an integration_outbox row written in the transaction of the event it reports (24.8), so
  an event committed is a post owed and a rolled-back event owes nothing. The commit announces it on the same
  channel.
- **One deadline per row, backoff and a bound.** Each row holds next_at and attempts. A failed attempt sets next_at by
  doubling from 10 s, capped at 1 h, with 20 per cent jitter; after 12 attempts or 24 h, whichever comes first, the
  row is failed. A coalescing rule keeps the work small: a newer status comment for the same issue replaces a pending
  older one, and a check run whose presentation is superseded before it is posted is dropped.
- **Waking without a ticker.** A server instance sleeps until the earliest next_at among rows it could claim or a
  notification, whichever comes first: one timer per instance, reset to the next deadline after each attempt and each
  notification. With no row pending it has no timer at all, only its LISTEN connection.
- **Rate limits.** A 429, or a 403 carrying Retry-After or x-ratelimit-remaining 0, sets next_at to the later of the
  backoff and the provider's Retry-After or x-ratelimit-reset, without counting an attempt; while one installation is
  limited, its other rows wait behind the same instant and other installations' rows go on. At most one call per
  installation is in flight per instance.
- **Exhausted attempts** record integration.failed on the ledger (24.4) and show on /w/<slug>/integrations, in
  satelle status ("integrations: N failed") and in list_integrations. integration.retry (owner or operator) resets
  the row's attempts.
- **Missed deliveries.** The provider does not retry a delivery the server never answered. At start, and on the
  owner's request from the integrations page, the server lists the App's failed deliveries since its last recorded
  delivery (GET /app/hook/deliveries) and asks the provider to redeliver each; the delivery id makes this safe to
  repeat. This is never run on a timer.
- **Idle cost.** With N workspaces and no event: no request to the provider, no query beyond one LISTEN connection
  per server instance, and no timer, whatever N is. Each event costs one insert and one notification, then one
  claim and one ledger command.
- **Rejected:** 1.x's intake outbox retried by RunPending on a 30 s ticker (PendingEvery), and any fixed-interval pass.

### 24.10 A GitHub App, and which App

**An App, not webhooks plus a token.**

| Question | GitHub App | Repository webhooks plus a token |
|---|---|---|
| Who owns the credential | The App's key, held by the server (24.5); no person's token is involved | A person's token or a machine user's: it acts as that person, leaves with them and reaches everything they reach |
| Token lifetime and scope | Installation tokens last an hour at most, are minted per call for one repository and one permission and revoked after | Long-lived, scoped by person, not by call |
| One webhook | One URL and one secret for every installation, set on the App | One webhook per repository, each set by hand with its own secret |
| Check runs | The checks API is an App's: only an App creates check runs | Commit statuses only |
| Installer verification | The install flow returns the installation to a user who proved they reach it (24.11) | None: whoever pastes a token links whatever it reaches |
| Revocation | The organisation uninstalls the App, or removes a repository from it; the server is told by an installation event | Revoke the person's token, unknown to the server |

**A new App, registered for Satelle 2.** The owner registers satelle-2 (the -2 rule) on the orbelle organisation, with
24.11's permissions and events, webhook https://v2.satelle.dev/github/webhook and callback
https://v2.satelle.dev/integrations/github/installed (each moves to app.satelle.dev when the apex moves, C17). 1.x's
App (id 5379260) is not reused, because:

- an App has one webhook URL: while 1.x runs (until C15) its deliveries must reach satelle.dev, so Satelle 2 could not
  take a single delivery before C14;
- its permissions are 1.x's (pull requests and commit statuses write, contents read) and Satelle 2 needs issues and
  checks; changing them asks every installation to accept new permissions while 1.x still depends on them;
- its installations are linked to 1.x workspaces in 1.x's tables, which Satelle 2 does not read (1.x is reference,
  never a dependency).

**At the cut-over.** C14 (23.2) turns the 1.x App's webhook off and clears its callback, recording the previous URLs
for rollback; its installations are left installed, since uninstalling is each organisation's act, and the freeze
notice (C15) tells 1.x users to install satelle-2. After the validated record (C18), and optionally at the name swap
(C19), the owner may rename the 1.x App and give satelle-2 the name satelle (open question 5). The 1.x App is never
deleted before the retention end (23.16 question 4).

### 24.11 GitHub first

**Permissions, each with its reason.**

| Permission | Access | Why |
|---|---|---|
| Issues | Read and write | Read the issue an event names (title, body, labels) when the delivery lacks them; write the status comment (24.8) |
| Checks | Read and write | Create check runs (24.8); read is implied by write |
| Metadata | Read | Mandatory for every App; lists an installation's repositories when linking |

Nothing else: no contents (the hub reads no code), no pull requests (the hub opens, reviews and merges none), no
commit statuses (check runs replace them), no administration, no members.

**Events.** issues (actions opened, edited, labeled, unlabeled, closed, reopened, deleted, transferred) and repository
(renamed, transferred, publicized, privatized), plus installation and installation_repositories, which GitHub always
sends to an App. renamed and transferred update a link's owner/name (24.4); publicized turns a link's submit back to
parked with integration.routed (24.12); privatized changes nothing, since placed is only ever the owner's choice. No push,
pull_request, check_run, check_suite or workflow events.

**Routing an issue into the inbox.** An issues event raises a story when the issue carries the link's routing label
(default satelle): on opened with the label, on labeled when the label added is the routing label, and on reopened
with the label when no story has its source key. The story:

- **title:** the issue's title, trimmed to 200 characters;
- **body:** when the issue's body uses exactly headings the workspace's story shape declares (as an issue form built
  from it does) and passes 17.4.6's round trip, those sections; otherwise the whole body, quoted line by line, under
  the shape's first section, so no heading or fence in it can add a section. Either way a last line links the issue.
  A body with no acceptance criteria section makes the start gate return the story with that finding; a person
  revises it in the inbox;
- **tags:** the issue's other labels, lower-cased, characters outside a-z, 0-9, - and : replaced by -, at most 16 of
  at most 40 characters; a label category:<name> sets the category instead; labels that do not fit are listed on the
  source record, not dropped silently;
- **member:** the linked member of the repository; **workflow:** the link's, else the member's default.

**Linking with the installer verified** (1.x docs/github-app.md D4, kept): the workspace's integrations page offers
"Install on GitHub" (https://github.com/apps/<slug>/installations/new?state=<workspace slug>) with "Request user
authorization during installation" on. The callback:

1. requires a browser session whose account is bound to a principal with role owner in the workspace (state only
   preselects the workspace, it never authorises; a return without state lists the workspaces the person owns);
2. reads GET /app/installations/{id} with an App JWT (the installation is this App's);
3. exchanges the code for a user token and reads GET /user/installations/{id}/repositories; a 404 refuses the link
   (installation ids are sequential, so this stops one organisation claiming another's); the user token is dropped.

An installation already on the account is linked through the OAuth authorize URL with the same three steps (1.x
sto_f6aa2a07), and one installation may be linked to several workspaces (an organisation whose repositories are
members of different factories). Then **members are linked by origin:** for each member of the applied policy whose
origin names a repository the installation lists (compared as host, owner and name, case-insensitive, after removing
userinfo, a trailing .git and the scheme or the ssh form), the page offers the link; the owner confirms each, which
records integration.linked. A repository that is no member's origin cannot be linked. A repository linked to another
workspace is refused as "linked to another workspace", naming neither that workspace nor its factory.

**What 1.x did, kept, changed or dropped.**

| 1.x | Satelle 2 | Why |
|---|---|---|
| One shared public App, installed by each team | Kept, as a new App satelle-2 | One webhook, one key; 24.10 |
| Installer verified by the install flow's user token (D4) | Kept | Installation ids are sequential |
| Install without state, existing installations, one installation for several workspaces | Kept, designed in from the first story | Each was a follow-up story in 1.x (below) |
| Signature over the raw body in constant time, 25 MiB cap, once per delivery id, 720 h retention | Kept (24.12) | |
| A repository bound to one project across workspaces (ErrHeld) | Kept: one workspace per repository | One source, one inbox |
| repository renamed and transferred update the binding | Kept | The link follows the repository id |
| Bindings made by hand per project (bind_repository, unbind_repository, MCP) | Changed: links proposed from the applied policy's origins, confirmed by the owner on the web or CLI; no MCP write | Members change only by process items (13); the origin is already declared |
| Intake rules per project (actions, queue, kind, title template, tags), into hand-fired queues | Changed: one routing label per link; stories into the inbox, parked by default | Satelle 2 has no queues; the inbox is the one place a story waits (22.6) |
| Intake outbox retried on a 30 s ticker | Changed: deadline per row, LISTEN/NOTIFY (24.9) | The ticker strained |
| pull_request events into a project's inbox for the client | Dropped | The hub needs nothing from pull requests (24.8) |
| The client asked the server to publish reviews and statuses (PublishReview, PublishStatus) under a PAT | Changed: the hub posts check runs and issue status from ledger events | No client credential; the ledger is the one source |
| PR reviews posted as satelle[bot] | Dropped | Approvals are the reviewer agent's forge identity (section 11) |
| Commit statuses | Dropped for check runs | Richer, App-only |
| Deliveries for archived workspaces dropped and never replayed | Changed: a removed or suspended integration drops deliveries with the reason shown; missed deliveries are recovered at start (24.9) | The gap is visible and recoverable |

**What strained in 1.x, with its evidence.**

- *Linking.* The first design linked one installation to one workspace. Three follow-up stories (sto_aab0f850 install
  without state, sto_f6aa2a07 existing installations and one installation for several workspaces, sto_dab0a9ea links
  through moves and deletes) and a data migration (store.MigrateInstallationLinks) followed. Satelle 2 starts with the
  link table and the three return paths.
- *Gaps.* A delivery for an archived workspace was answered 202 and dropped; after a restore it was never replayed,
  so the inbox had a gap and the installation's rows could be stale (docs/github-app.md, Surfaces). Satelle 2 shows
  every dropped delivery with its reason and recovers failed deliveries from the provider.
- *Timers.* The intake outbox (RunPending, PendingEvery 30 s) and satelle-sync.timer (30 s over every project) both ran
  whether or not anything had happened, which the owner reports strained once several factories ran (22.6).
- *Publishing through the client.* Every publish needed a client with a PAT or a project session token to ask the
  server (satelle internal/cli/cmd_github.go: satelle github review, status, bind, unbind), so status depended on a
  client being run.

Open question 1 asks the owner what else strained.

### 24.12 Security

- **Signature first.** X-Hub-Signature-256 is checked as HMAC-SHA256 of the raw body with the webhook secret, compared
  in constant time (hmac.Equal), before any byte is parsed; a missing or wrong signature is 401 and nothing is stored.
  During a secret rotation the server accepts either of two configured secrets.
- **Size.** The body is read through a 25 MiB limit (GitHub's own cap); a larger body is 413 and nothing is stored.
  Only POST with Content-Type application/json is accepted.
- **Idempotency.** X-GitHub-Delivery is required and unique (24.7); a repeat is 202 and stores nothing.
- **Least privilege.** The three permissions of 24.11, each with its reason; each installation token is narrowed to
  one repository and one permission.
- **No action outside the workspace.** The hub posts only to a repository linked to the workspace whose ledger event
  it reports, through the installation that link names; a post for any other repository is refused before a token is
  minted. An event from a repository that is not a linked member of a workspace raises no story; an event from an
  installation linked to no workspace is dropped.
- **Issue text is untrusted data.** It is stored as the story's body and the source record's text, rendered escaped
  on the web (as every story body, web-05), never put in a log line, a check run or a comment (the hub's posts carry
  ledger facts only, 24.8), and never read by an agent before the story is placed. **Default: submitted parked.**
  The threat it answers: anyone who can open an issue can write its body, and an issue form can apply the routing
  label automatically, so a stranger's text, with instructions aimed at a coding agent that holds a forge credential
  and a checkout, would otherwise reach an agent as soon as its start gates passed. Parked, a person reads the exact
  revision before it is placed; unpark runs the start gates on what they read. **Placed is allowed** only for a link
  to a private repository, chosen by the owner per link, because there only the organisation's members can open an
  issue; the server refuses it for a public repository and turns it back to parked (integration.routed, reason
  publicized, recorded by the server in-process as the integration principal, 22.5) on the repository publicized
  event, which 24.11 reads for this.
- **The external author is never a principal.** The issue's author and labeller are text on the source record. No
  account, binding or role follows from a provider login, and the integration principal holds role intake only.

### 24.13 What needs the hosted hub

- **Needs the hosted hub:** inbound events (a webhook needs a public URL, and the server is the one public surface,
  decision 15), and anything that uses the App (its key lives only at the server, 24.5). So issues into the inbox,
  check runs and issue status are a workspace's, never a local hub's.
- **Works on a local hub:** outbound status through the bound host's own forge credential, by the member's declared
  commands, as the pr command opens a pull request today; the kernel posts nothing itself. A story raised from an
  issue is raised by a person with satelle story new.
- **A factory on its first local hub** (the second factory, C4 to C11) uses its members' pr commands and gh on the
  host for pull requests, and raises stories from issues by hand. When it moves to the hosted hub (C11) and has a
  workspace, its owner installs satelle-2 on its organisation and links its members; from then the workspace posts
  check runs and reads issues, and the members' pr commands keep opening pull requests.

### 24.14 Relation to other stories

Statuses as of 2026-12-17. A raised story's acceptance is frozen, so its change is carried by the
docs/stories-integrations/ story named; an unraised story's file is edited before it is raised.

| Story or row | Status | Relation | Change |
|---|---|---|---|
| hub-03a-inbox-and-revise (docs/stories-inbox/03) | not raised | Build on | None: an integration story is a story.new, parked by default; integrations 05 adds the source key to NewStory's duplicate check |
| hub-03b-inbox-returned-held-and-shown (docs/stories-inbox/03) | not raised | Amend | AC 5 adds: status and story list --state inbox also show a story's source marks (source changed, no longer routed, source closed, source gone; 24.7) once integrations 06 has landed |
| hub-09-revise-from-web-and-mcp (docs/stories-inbox/09) | not raised | Amend | AC 1 adds: a story with a recorded source shows its provider, issue link, author and labeller as text, never as a principal, and its source notes; AC 3: revise_story takes workspace (24.3). Integrations 06 adds the "revise from source" prefill |
| web-02-factory-at-the-server | not raised | Amend | Title "Workspaces at the server"; every criterion: /w, workspace, SATELLE_SERVER_WORKSPACE; AC 9 as 24.3 says |
| web-06-web-actions | not raised | Amend | Its pages' words (workspace); AC 10 adds: nor any control that configures an integration (those are on /w/<slug>/integrations, owner only, integrations 02) |
| web-09-mcp-create-story | not raised | Amend | AC 1: story_template(workspace) and create_story(workspace, ...); AC 9: list_integrations is read-only and no integration tool writes |
| login-03-invitations | done (sto_170b9291) | Build on (carried by integrations 01) | None to it; integrations 01 changes its page's words ("Join a workspace") |
| docs/stories-login/08 | no factory story | Amend; raise as login-08 | Title "Serve many workspaces"; AC 2: /w/<workspace>/v1 and /.well-known/oauth-protected-resource/w/<workspace>/v1; AC 5: "creates a workspace with its slug and owner email; it holds one factory, and there is no grouping above it" |
| cutover-01-design-v1-to-v2-cut-over (SPEC 23) | merged | Build on; amended here | 23's words for the online unit follow 24.3 (/w/<slug>/v1 in C10 and C11, /w in 23.10); C14 turns the 1.x App's webhook off (24.10); integrations 02 to 08 land after C7 and C9, a factory links its members after it reaches the hosted hub (C8, C11), and the satelle-2 App's URLs move at C17 (13's runbook); 23.14's row for workspace-01 is answered here |
| SPEC 17.4.9, GitHub app (Dropped) | — | Supersede | "Designed (integrations 03, 07, 08)": a new App satelle-2; issues in, check runs and issue status out; no pull request or review publishing |
| SPEC 17.4.9, Intake rules (Later) | — | Supersede | "Designed (integrations 05, 06)": one routing label per link into the inbox, parked by default |

### 24.15 Rejected

- *A grouping of factories above the factory* (a 1.x workspace holding projects). 22.6's Rejected stands: the
  factory's ledger is its inbox, and a workspace is one factory's face.
- *An App per workspace.* Each organisation would register and hold its own key, one webhook each; the owner's 1.x
  ruling ("No per-team apps") holds.
- *A person's token as the integration credential.* It acts as that person, outlives their role and reaches
  everything they reach; installation tokens are per call, per repository, per permission.
- *A fixed-interval outbox* (1.x's PendingEvery 30 s). It costs work while nothing happens and strained with several
  factories; a deadline per row and LISTEN/NOTIFY cost nothing idle.
- *An integration that changes a placed story* (or revises an inbox story from the source on its own). Acceptance is
  frozen once placed (22.6 decision 6), and a stranger's later edit would change a story a person accepted; a source
  note and a person's revise cover it.
- *Dispatch or gate runs started by an event.* The hub dispatches nothing (22.6) and gates run on the bound host from
  recorded presentations; a provider event can submit a story, nothing more.
- *Secrets in the ledger* (or in a story, blob or the database). The chain is replicated to every host and served to
  every bound principal; credentials stay server secrets (24.5).
- *Reusing 1.x's App.* One webhook URL would keep Satelle 2 from any delivery until C14, and changing its permissions
  disturbs 1.x while it runs (24.10).
- *Posting pull request reviews or commit statuses from the hub.* Approvals are the reviewer's forge identity
  (section 11); check runs replace statuses.
- *Reading posts back as evidence* (a check run's conclusion, a comment). Evidence is the ledger's; a provider's state
  can be edited by anyone with write access there.
- *Placing integration stories by default.* A stranger's text would reach an agent unread (24.12).
- *Renaming the kernel, CLI or ledger tables to workspace.* The kernel's unit is the factory everywhere a checkout or
  a ledger is meant; only the hosted product's words change.

### 24.16 Open questions, with recommendations

1. **What else strained in 1.x's GitHub App and intake?** Recommendation: the owner lists anything beyond 24.11's
   evidence before integrations 03 is raised; until then the design answers what the code and stories show.
2. **The routing label's default name.** Recommendation: satelle, settable per link.
3. **A closed source issue for a placed story: a request to the owner?** Recommendation: no, a source note shown on
   the item and in status; a request is for a decision with a price, and the owner cancels from the item page when
   they see it. Revisit if closed sources are missed.
4. **Labels on the source issue** (satelle:placed, satelle:done). Recommendation: not now; the one status comment
   says the same with less noise.
5. **The App's name after validation.** Recommendation: at the name swap (C19), rename the 1.x App and give satelle-2
   the name satelle, if GitHub allows it then; otherwise keep satelle-2, which users see only on the install page.
6. **Placed by default for private repositories?** Recommendation: no; parked everywhere by default, placed per link
   by the owner's choice.
7. **Azure DevOps** (the id4me repositories on dev.azure.com). Recommendation: a later design story on this mechanism
   (service hooks into the same deliveries table, a service connection per organisation instead of an App).
8. **Pull request events, to show a story's pull request state on the item.** Recommendation: not now; the item
   links the provider's pull requests for story/<id> by URL.

### 24.17 Stories, in build order

docs/stories-integrations/README.md gives the reasons and the preconditions. Each is one coding session in satelle-2;
the rename comes first.

1. docs/stories-integrations/01-workspace-words.md: the hosted product says workspace (built pages, help, HOSTING), a
   test that holds the vocabulary.
2. docs/stories-integrations/02-integration-mechanism.md: integration tables, the integration principal, the
   configuration commands and their ledger events, 22.5's rows, listing on the web, MCP and CLI.
3. docs/stories-integrations/03-github-app-install-and-link.md: the App's settings, JWT and installation tokens,
   install and link with the installer verified, members linked by origin, the credentials test.
4. docs/stories-integrations/04-webhook-and-deliveries.md: the webhook (signature, size, delivery id), deliveries
   recorded before processing, the processor on LISTEN/NOTIFY and deadlines, missed deliveries recovered at start.
5. docs/stories-integrations/05-issues-into-the-inbox.md: routing an issue to story.new as the integration
   principal, the source key and record, parked by default.
6. docs/stories-integrations/06-source-changes.md: source.note for edits, labels, close, reopen, delete and transfer;
   the marks in status and the inbox; revise from source.
7. docs/stories-integrations/07-outbox.md: outbound rows in the event's transaction, backoff, rate limits, exhausted
   rows recorded and shown, idle cost.
8. docs/stories-integrations/08-check-runs-and-issue-status.md: check runs per gate result and the issue status
   comment, from ledger events only.

## 25. Landing through the forge's pull request

Story sto_49fcbf34 (2026-12-18): "As an owner of a factory whose repositories are protected by their forge, I want a
written design for landing a story by completing a pull request the forge has approved, so that the forge's own
policies (required reviewers, a two-person rule, build validation) stay the authority and Satelle never pushes past
them." The first business factory to move from 1.x (the 2026-12-18 gap map) keeps its controls in Azure DevOps pull
request policies: a risk score posted as a build validation status, an agent's review cast as a vote, and one or two
people required by risk and by environment.

This section decides the landing mode a member declares (25.1), the story's pull request (25.2), the forge gate and
the one interface behind it (25.3), how a reviewer's verdict becomes a forge vote and how a person's approval is read
(25.4), landing by completing the pull request (25.5), the invariant (25.6) and the credentials (25.7). The stories
that build it are in docs/stories-forge/, in build order at the end. It is written after the workspace design (24)
landed and does not change it: forge-pr landing runs on the host the story is bound to, uses none of the hub's App and
needs no workspace (25.8).

**Today.** A member lands by push: the release train's land station runs the member's land command, and
scripts/land.sh pushes the tested candidate to main as a plain fast-forward (satelle help release, LAND CONTRACT). A
member's pr command may open a pull request, but it is a record only: no forge check is waited for and Satelle merges
nothing through the forge. The hub posts check runs and issue status from ledger events and reads nothing back (24.8).
Decision 5 and sections 11 and 14 already say a story lands through a pull request merged by the landing step; this
section designs that for a member that asks for it, and keeps push the default. On a protected main the land push is
refused (GitHub declines a push to a protected branch; Azure DevOps answers TF402455, pushes to the branch are not
permitted), or, when the pushing identity may bypass, the forge's policies are passed over without a trace in Satelle.

### 25.1 The landing mode

A member declares how it lands in satelle.toml:

```toml
[members.payments]
origin = "https://dev.azure.com/contoso/payments/_git/payments"
main = "main"
landing = "forge-pr"

[members.payments.forge]
provider = "azure-devops"
land_identity = "land"
checks = ["risk-score"]
land_wait = "15m"
```

| | landing = "push" (default, today) | landing = "forge-pr" |
|---|---|---|
| Pull request | Optional, opened by the member's pr command, a record only | One per story, opened and updated by the driver (25.2) |
| Forge state | Never read | Read by the forge gate (25.3) |
| Reviewer verdict | Recorded in the ledger | Recorded, then cast as a forge vote by a review identity (25.4) |
| Land | The member's land command pushes the candidate to main | The driver completes the story's pull request with the forge's merge (25.5) |
| Push to main | By the land command | Never (25.6) |

provider is github or azure-devops and must agree with the origin's host (github.com; dev.azure.com or
*.visualstudio.com). land_identity names a host identity (25.7), never a credential. checks lists status checks by
name that must succeed in addition to whatever the forge's own policies require. land_wait bounds a pending forge gate
at the land station (25.5).

**satelle validate refuses**, with file, location, consequence and repair: landing other than push or forge-pr; a
forge-pr member without [members.X.forge] provider and land_identity, or whose provider disagrees with its origin; a
forge-pr member that declares a land command, or a train placing it whose land station names a command (nothing that
pushes main may be declared for it); a train for a forge-pr member whose select max is not 1 (25.5); a forge-pr
member's land station without a forge gate; a forge gate on a workflow a push member is placed on; a name in checks
beginning satelle/ (the hub's own check runs, 24.8, are never read back); and a review_identity (25.4) equal to any
member's land_identity. It advises when no station before the train carries a forge gate, since then a person's
pending vote is first waited for at the land station.

### 25.2 The story's pull request

**Who opens it.** The driver, satelle serve on the host the story is bound to, as the member's land identity. Never
the agent session (it holds a lease and a story-branch push credential only, 22.5), never the hub, never a person's
credential.

**When.** At the story's first present: when the first presentation is recorded and its revision is the head of
story/<id> on the member's origin, the driver opens the pull request story/<id> into main as a draft. It is published
(ready for review) when the story first enters a station that carries an approval, judge or forge gate, before any
vote is cast; in the factory's delivery workflow that is after the update station has merged main into the branch and
its unit gate passed. A return to code turns it back into a draft, and it is published again at the same point. A
draft keeps the forge's people from being asked to review a revision Satelle's own gates may still return, and
opening at the first present makes the one pull request the forge's record of every presentation.

**The same pull request, never a second.** The driver records pr.opened once per story (provider, repository id and
name, the pull request's number on GitHub or id on Azure DevOps, its URL, base and head) and from then on finds the
pull request only by that record. Rework is a push to story/<id>, which moves the pull request's head: it is updated,
never replaced. The ledger refuses a second pr.opened for an item. Before opening, and whenever an open call's outcome
is unknown (a timeout, a server error after the request was sent), the driver lists open pull requests whose head is
story/<id> and adopts the one it finds, recording pr.opened for it, instead of opening another; a pull request a
person opened by hand for the branch is adopted the same way. A pull request closed or abandoned on the forge while
its story is open holds the story (forge-closed): a person reopens it on the forge and resumes, or cancels the story.
Satelle never opens a second, because the closed one carries the discussion and the votes. A cancelled story's pull
request is closed (GitHub) or abandoned (Azure DevOps) by the driver, with a comment naming the superseding story.

**Title.** "<story id>: <story title>", trimmed to 200 characters.

**Description.** Composed only from ledger facts, never from an agent's output or the forge's own text, and owned
wholly by Satelle: it is rewritten at each presentation and gate result, and people discuss in the pull request's
threads, which Satelle never edits. It is at most 4,000 characters (Azure DevOps' limit), in this order so that a cut
drops only the tail:

1. Trailer lines a forge pipeline may read: `Satelle-Story: <id>`, `Satelle-Risk: low|medium|high`,
   `Satelle-Revision: <presented revision>`.
2. **Risk section.** The story's effective risk (22.3 decision 1, computed with no station: the story's declared risk
   raised by every matching [[selection.risk]] rule), each part with where it came from; the member, category and
   tags; the change's size against its base (files and lines, as 12.5 reads complexity); and the gates the presented
   revision has passed or failed, by name.
3. **Story.** The acceptance criteria, each with its ID and text, and a link to the item (the workspace's item page
   when the factory has one, 24).
4. **History.** Each presentation's number, revision and outcome.

The business factory's risk score build may read the trailer lines; Satelle posts no risk score itself.

### 25.3 The forge gate and the one interface

**A check gate.** The forge gate is a check gate (12.1) with builtin forge, declared like any gate:

```toml
[gates.forge]
kind = "check"
builtin = "forge"
timeout = "72h"
```

The driver runs it in-process on the host the story is bound to (decision 9 as amended by 22.6), as the member's land
identity, read-only. It reads the forge's state for the story's pull request and the presented revision (at the land
station, the approved revision):

- **head:** the pull request's head commit, which must equal the revision;
- **status checks by name:** every check the forge marks required, and each name in [members.X.forge] checks, with
  its result; a check named satelle/... (the hub's own posts, 24.8) is never read;
- **votes:** each reviewer's vote, whether it is required and whether it applies to the head, with the voter as text
  (display name and forge id, never an email address, although Azure DevOps' uniqueName often is one);
- **policy evaluation:** each blocking policy's state;
- **mergeability;** and at the land station also whether main is protected and whether the land identity may bypass.

**The interface.** One Go interface in a new package forge, with two implementations, forge/github (REST and GraphQL)
and forge/azuredevops (REST, api-version 7.1). The driver alone imports it; satelle-server imports no forge package,
and the binary-boundary test (integration/satelle_server_contract_test.go) adds it to the packages satelle-server may
not import.

```go
type Forge interface {
	Find(ctx context.Context, r Repo, head string) (PullRequest, bool, error)
	Open(ctx context.Context, r Repo, o Opening) (PullRequest, error)
	Describe(ctx context.Context, pr PullRequest, d Description) error
	SetDraft(ctx context.Context, pr PullRequest, draft bool) error
	State(ctx context.Context, pr PullRequest, revision string) (State, error)
	Vote(ctx context.Context, pr PullRequest, revision string, v Vote) error
	Complete(ctx context.Context, pr PullRequest, c Completion) (Merge, error)
	Close(ctx context.Context, pr PullRequest, reason string) error
}
```

State carries Head, Draft, Status (open, closed, merged), Checks (name, required, result pending, success, failure,
neutral or missing), Votes (voter, person or service, required, value approve, approve-with-suggestions, none, wait or
reject, stale), Policies (name, blocking, result pending, approved, rejected or not-applicable), Mergeable (clean,
conflicts, behind, blocked or unknown), Protected and CanBypass. Every error is either a forge.Refused (the forge
answered and said no, with its status, error code and message) or a forge.Unavailable (cause network, server,
rate-limit, credential or not-found, and a retry time when the forge gave one).

| Read | GitHub | Azure DevOps |
|---|---|---|
| Head | pullRequest.headRefOid (GraphQL) | lastMergeSourceCommit.commitId |
| Checks | statusCheckRollup on the head commit: check runs and commit statuses, with isRequired | pullRequests/{id}/statuses (genre/name), and build policies' evaluations by display name |
| Votes | reviews, the latest per reviewer with its commit; reviewDecision | pullRequests/{id}/reviewers: vote 10, 5, 0, -5 or -10, isRequired, isContainer |
| Policy evaluation | required checks, reviewDecision and mergeStateStatus, under branch protection and rulesets | policy/evaluations for the pull request's artifact id: status and configuration.isBlocking |
| Mergeability | mergeable and mergeStateStatus | mergeStatus |
| Protected | a branch protection or ruleset on main that requires a pull request | at least one blocking policy on main |
| CanBypass | viewerCanMergeAsAdmin | the land identity's PolicyExempt and PullRequestBypassPolicy bits on main (Git Repositories security namespace) |

**Its result.**

| Result | When | Effect |
|---|---|---|
| pass | The pull request is open and published, its head is the revision, every blocking policy is approved or not applicable, every required and named check succeeded (or is neutral), mergeability is clean, and at the land station main is protected and the identity cannot bypass | The station's next |
| fail | A required or named check failed (finding forge-check, naming it), a vote rejects (forge-vote-rejected, naming the voter: GitHub changes requested, Azure DevOps -10 or -5), a blocking policy rejected (forge-policy), or conflicts (forge-conflict) | Returned along the station's return with the findings, counting a round (12.3) |
| behind | Main moved and the forge requires the branch to be up to date (GitHub BEHIND) | Returned as a conflict is (11): no round; the update station merges main again |
| hold | The head is not the revision (forge-head: a push outside Satelle), the pull request was closed, abandoned or merged outside Satelle (forge-closed), main is not protected (forge-unprotected), or the land identity may bypass (forge-bypass) | The item holds as a fault (12.3), naming the cause |
| wait | Something is pending: a check queued or running, a required vote not yet cast, a policy queued or running, mergeability being computed; or the forge is unreachable (below) | No round; read again at the item's next deadline |

**Unreachable is a wait, never a pass.** A gate passes only on a complete read of the state; anything less is a wait.

| Condition | GitHub | Azure DevOps | Result |
|---|---|---|---|
| Network | Connection refused, DNS, TLS or timeout | The same | wait (infrastructure, 12.2), cause network |
| Server error | 5xx, or a GraphQL response with errors and no data | 5xx | wait, cause server |
| Rate limit | 429, or 403 with Retry-After or x-ratelimit-remaining 0 (primary and secondary limits) | 429, or any response carrying Retry-After (throughput units) | wait until the later of the backoff and the forge's reset, counting no attempt; cause rate-limit |
| Credential | 401, or 403 without a rate-limit header | 401, or 203 with an HTML sign-in page, or any body that is not JSON | wait, cause credential, and one andon request at once naming the identity (never its value): a person must act |
| Not found | 404 for the repository or the pull request | 404, or TF401019 (repository not found) | wait, cause not-found (the identity lost access), with the same request |

An infrastructure wait is bounded as 12.2 bounds one (default 6h); past it the item holds as infrastructure, naming
the forge and the identity. A pending wait is bounded by the gate's timeout; past it the item holds with the pending
list (who has not voted, which checks are still running). **Waking, without a timer storm** (24.9's rule): each item
with a waiting forge gate has one deadline, from 30 s doubling to a 10-minute cap with 20 per cent jitter, reset when
its presentation changes; one read per deadline; no other pull request is read, and nothing runs on a fixed interval.

**Evidence.** The state as read is stored as the gate's evidence blob (head, checks, votes, policies, mergeability,
protection, bypass and the forge's request ids), like any check's output. Voters in it are text, never principals.

### 25.4 Votes: a reviewer's verdict on the forge, and a person's approval read from it

**A verdict cast as a vote.** A reviewer agent's pool entry names its review identity (agents.toml [agents.X]
review_identity = "review-gemini"). When that reviewer's approval or judge gate records its verdict on revision R of a
forge-pr story, the driver casts the verdict on the story's pull request as that review identity, after the verdict
event is recorded: the vote reports a recorded fact, never an agent's output, and the agent session never holds the
identity's credential.

| Verdict | GitHub | Azure DevOps |
|---|---|---|
| approve | A review APPROVE with commit_id R, naming the story, the revision, the agent and its family | The identity's own vote 10 (PUT pullRequests/{id}/reviewers/{its own id}) once lastMergeSourceCommit is R |
| reject | A review REQUEST_CHANGES with commit_id R and the finding IDs with their text | Vote -5 (waiting for author) and one thread with the finding IDs and their text |
| a new presentation | The forge dismisses the stale approval (a required branch setting, below) | The forge resets votes on push (a required policy setting); the driver resets its own vote to 0 if it is still set |

The driver records forge.vote (item, revision, identity name, value, the forge's response id). A cast that fails is a
driver wait retried on the item's deadline: the verdict stands in the ledger, and the forge gate waits for the
missing vote. A review identity is an account no person uses: on GitHub a machine user with write access, on Azure
DevOps a service principal, so that the forge's own policy counts it as the business factory's required agent
reviewer. The forge must void a vote on a new push (GitHub: dismiss stale pull request approvals when new commits are
pushed; Azure DevOps: reset votes on new pushes), because Satelle's approval binds the exact revision (11); satelle
doctor reports a forge-pr member whose main lacks it.

**A person's approval is read from the forge, not recorded by Satelle on their behalf.** Satelle holds no person's
forge credential in this mode and casts no vote but its review identities'. A person's vote, approval or rejection on
the forge is read by the forge gate and appears only in its evidence, as text; Satelle records no approval, word,
vote or principal for that person, and a Satelle approval or word gate (12.1) is never satisfied by a forge vote. A
factory whose authority is its forge's people uses the forge gate: the forge decides whether its people's policy
passed, and Satelle reads that decision. Review identities must not belong to any group a forge policy requires people
from (an Azure DevOps required reviewer group, a GitHub CODEOWNERS team); satelle doctor reports one that does where
the forge lets the identity read the group, and the spike checks that a review identity's vote does not satisfy a
policy that requires a person.

### 25.5 Landing: completing the pull request

**One pull request per story, and one story per candidate.** The design chooses one pull request per story, not one per
candidate, because:

- the forge's policies judge one change: the risk score build, the people required by risk and the agent's vote all
  read the story's diff, which is what people read and what the agent voted on. A candidate pull request would bundle
  stories, take the highest risk among them, and ask people either to approve again what they approved per story or
  to approve a bundle they did not read;
- the story's pull request (25.2) stays the one record from its first present to its landing;
- completing several story pull requests one after another would put on main trees no gate tested (each intermediate
  merge) and would land part of a candidate when the forge refuses one in the middle.

So a forge-pr member's train selects one story per candidate (select max = 1, which validate holds), and landing a
single story and landing a release train candidate are one act: the candidate carries one story and its land station
completes that story's pull request. The cost is throughput: candidates for the member's main are serial and each runs
the integration gate. It is accepted; open question 1 asks when to revisit it.

**Before.** Today's land contract holds (every gated station passed, enforced, on this revision; the member's main is
still the candidate's base). The land station's forge gate reads the state for the story's approved revision and must
pass. A pending result there waits at most land_wait (default 15m); past it the story is extracted to the station its
train names for extraction, with the pending list as its finding and no round counted, and the candidate is rebuilt
without it, so a person's absence never holds the train's lock (14).

**Complete.** The driver, as the land identity:

- **GitHub:** PUT /repos/{owner}/{repo}/pulls/{number}/merge with sha = the approved revision, merge_method merge and
  commit_title "Merge <id>: <title>", the subject satelle validate --candidate reads (satelle help release);
- **Azure DevOps:** PATCH pullRequests/{id} with status completed, lastMergeSourceCommit = the approved revision and
  completionOptions mergeStrategy noFastForward, mergeCommitMessage "Merge <id>: <title>", deleteSourceBranch false,
  transitionWorkItems false and bypassPolicy false. Completion there is asynchronous: the driver reads the pull request
  on the item's deadline until it is completed (lastMergeCommit) or stays active with mergeStatus conflicts,
  rejectedByPolicy or failure, which is a refusal (25.6).

Only the forge's merge commit is used. Squash and rebase merges are refused: they would drop the approved revision
from main's history, which the approval's binding, the patch-id carry (14) and the tree check below read. A forge
whose merge-type policy forbids a merge commit refuses the completion and the item holds with that reason; satelle
doctor reports such a policy beforehand.

**What is recorded as the landed revision.** After completion the driver fetches the member's main and records the
landing only when main contains the forge's merge commit M, M's first parent is the candidate's base, its second
parent is the story's approved revision, and M's tree equals the tested candidate's tree. The train step landed
records landed = M, tested = the candidate revision, and the pull request (provider, number or id, URL). M is the
landed revision: the story is done at M, and post-land stations are given M as {sha}. The story branch is removed only
at its approved revision, as today; the forge's own branch deletion is off so the kernel's rule holds.

- **Main moved in the window.** If main holds M but M's first parent is not the base or its tree differs (the forge
  let a stale merge through), the landing stands and is never reverted: the story is done at M, the candidate holds
  post-land with cause landed-untested and both trees as evidence, and one andon request asks a person to decide. The
  spike checks that the required forge settings (GitHub's up-to-date requirement for required checks; Azure DevOps'
  build validation expiring when main is updated) make this a race only.
- **Unknown outcome.** A timeout or server error after the completion was sent is not a refusal: the driver reads the
  pull request; merged or completed, it records the landing as above (repaired, as a land push is today); still open,
  it completes again at the next deadline. There is never a second merge and never a push in its place.

### 25.6 The invariant

**In forge-pr mode Satelle never pushes to a protected branch and never uses a bypass permission. A land the forge
refuses holds the item with the forge's reason.**

How it is kept:

- **No land command.** Validate refuses one for a forge-pr member (25.1), and the land station runs no command for it.
- **A push guard.** Every push the kernel makes for a forge-pr member (the update station's story branch, the train's
  candidate ref) is refused before Git runs when its destination is the member's main or a branch the forge reports
  protected. Satelle pushes only story/<id> and its candidate refs.
- **No bypass in any request.** On GitHub Satelle never uses the admin merge and its identities are on no ruleset's
  bypass list; on Azure DevOps bypassPolicy is false, bypassReason is never set, auto-complete is never set, and no
  identity holds Bypass policies when pushing or when completing pull requests. The forge package has no field or
  argument that could ask for a bypass, and a test asserts every request the fake forges receive.
- **An identity that could bypass is not used.** The forge gate at the land station reads CanBypass and holds the item
  (forge-bypass) before completing, because a forge lets such an identity through a failing policy (GitHub merges for
  an administrator when administrators are not included in the protection). Equally, an unprotected main holds the item
  (forge-unprotected): with no policy, nothing would be the authority.
- **A refusal holds.** A completion the forge refuses (GitHub 405 not mergeable, 409 head changed, 422; Azure DevOps
  an error naming a policy, or the pull request staying active with mergeStatus rejectedByPolicy or conflicts) records
  the train step failed with cause land-refused and the forge's status, error code and message (at most 2 KiB, stored
  as text and escaped wherever it is shown) and the policies not met, and holds the candidate and its story at the
  land station. Nothing retries it by itself, no other identity is tried, and nothing pushes in its place. A person
  fixes the forge's side and runs satelle resume, which reads the forge gate again on the current state and completes,
  or cancels the story, which closes its pull request.
- **Unreachable is not a refusal.** It is a wait (25.3), bounded as infrastructure.

### 25.7 Credentials

| Identity | Forge | What it is | Its access | Kept where | Which principal may use it |
|---|---|---|---|---|---|
| Land identity | GitHub | A GitHub App the factory's owner registers on the organisation that owns the member, installed on the member repositories only; not 24.10's satelle-2 App | Pull requests read and write, Contents read and write (to merge), Checks read, Commit statuses read, Administration read (branch protection and rulesets), Metadata read; on no bypass list | Its private key in a file of mode 0600 under serve's OS user, in $XDG_CONFIG_HOME/satelle/forge/ beside hubs.toml, named by .satelle/serve.local.toml; an installation token minted per call for one repository and revoked after it | The driver principal only, in satelle serve on the host the story is bound to: open, find, describe, draft, read state, complete, close |
| Land identity | Azure DevOps | A Microsoft Entra service principal added to the organisation and the member's project | Contribute and Contribute to pull requests on the member repositories; read on policy evaluations and on its own Git permissions; never Bypass policies when pushing, Bypass policies when completing pull requests or Force push | Its certificate's private key in a file of mode 0600 in the same directory, named by serve.local.toml; an Entra access token minted from it, held in memory for its lifetime and never written | As above |
| Review identity, one per reviewer | GitHub | A machine user (an account no person uses) with write access to the member repositories | A fine-grained token: Pull requests read and write, Metadata read, the member repositories only | Its token in a file of mode 0600 in the same directory, named by serve.local.toml | The driver principal only, to cast a verdict already recorded by the reviewer whose pool entry names it (25.4) |
| Review identity, one per reviewer | Azure DevOps | A Microsoft Entra service principal | Contribute to pull requests on the member repositories | As the land identity's | As above |

serve.local.toml names each identity, never a value:

```toml
[forge.identities.land]
provider = "azure-devops"
use = "land"
organization = "https://dev.azure.com/contoso"
tenant = "00000000-0000-0000-0000-000000000000"
client_id = "00000000-0000-0000-0000-000000000000"
certificate = "/home/satelle/.config/satelle/forge/land.pem"

[forge.identities.review-gemini]
provider = "azure-devops"
use = "review"
organization = "https://dev.azure.com/contoso"
tenant = "00000000-0000-0000-0000-000000000000"
client_id = "00000000-0000-0000-0000-000000000000"
certificate = "/home/satelle/.config/satelle/forge/review-gemini.pem"
```

**Rules.**

- These are Level 1 settings of the serve host (22.5 decision 7), issued and placed by a person (21, What needs a
  person: credentials). None is a server secret: the hub and satelle-server never hold one, and the workspace's App
  (24.10) has no pull request permission and is not used.
- serve refuses a key or token file readable by any other OS user, an identity used for a use it is not declared for,
  and a review identity named as a land_identity.
- No value, token or key appears in the ledger, a blob, any evidence, the applied policy, Git, a log line, an error,
  an agent session's environment or files, or a check gate's environment. The test (docs/stories-forge/02) configures
  marker values for every credential, runs open, state, vote and complete against fake forges, and searches the
  chain, every blob, the captured log, every session's environment and every check's environment for each marker.
- Story-branch pushes are unchanged: the agent user's and serve's own Git credentials, scoped to story branches (22.5
  decision 7). On a forge-pr member's protected main the forge refuses them too, which the spike checks.
- A person's own forge account is never configured as an identity. Where the forge tells (an App on GitHub, a service
  principal on Azure DevOps) serve checks it; a GitHub machine user is a person's assertion, recorded when the owner
  places it.

### 25.8 Relation to other sections

| Section | Relation |
|---|---|
| 6, 12.1 | builtin forge joins the check gate builtins |
| 11 | For a forge-pr member the driver opens and updates the story's pull request (25.2), not the pack's pr command |
| 12.2, 12.3 | An unreachable forge is an infrastructure wait; a refused land and forge-head, forge-closed, forge-unprotected and forge-bypass are faults that hold only the item |
| 14 | For a forge-pr member the land action completes the story's pull request (25.5), with one story per candidate |
| 21 decision 5 | Holds: landing is by pull request merged by the landing step; decision 26 records this design |
| 22.3 | An agent entry may name its review_identity; the description carries the story's effective risk |
| 22.5 | pr.opened, pr.published, pr.drafted and forge.vote are driver-credential commands, refused to lease credentials and person sign-ins; no /v1 command takes a forge identity |
| 22.6 | The forge gate, votes and completion run on the host the story is bound to |
| 24 | Not contradicted: no App permission is added and the hub opens, reviews and merges nothing; 24.8's rule that nothing reads the hub's posts back stands, since the forge gate never reads a satelle/ check, and 24.8 now points here for a forge-pr member's pull request; a forge-pr member works on a local hub and a workspace alike |

### 25.9 Rejected

- *One pull request per candidate.* People would approve a bundle they did not read, or approve again what they
  approved per story, and the candidate's risk would be the highest of its stories' (25.5).
- *Several stories per candidate, their pull requests completed one after another.* Main would hold trees no gate
  tested, and a refusal in the middle would land part of a candidate.
- *Auto-complete on Azure DevOps, or GitHub's auto-merge.* The forge would merge later, outside the train's lock and
  the kernel's check that main is still the candidate's base.
- *Squash and rebase merges.* They drop the approved revision from main's history (25.5).
- *A land command that calls gh or az.* The invariant would rest on a script's text; a typed interface lets the kernel
  tell pass, fail, wait and refusal apart and leaves no way to ask for a bypass.
- *Reading forge state at the hub through the workspace's App.* The App has no pull request permission by design
  (24.11), gates run on the bound host, and the land credential would become a server secret.
- *Recording a person's forge approval as a Satelle approval or word.* Satelle would be approving on their behalf; the
  forge is the authority for its people and Satelle reads its decision.
- *A person's credential as the land or a review identity.* It acts as that person and outlives their role.
- *Reading every open pull request on an interval.* Only items waiting on a forge gate are read, each on its deadline.
- *Pushing main when the forge is unreachable or refuses.* Unreachable is a wait and a refusal holds.

### 25.10 Open questions, with recommendations

1. **Several stories per candidate.** Recommendation: not until a forge-pr member's flow (12.5) shows the integration
   gate as its bottleneck; then a GitHub merge queue, which tests the combination itself, and on Azure DevOps a
   candidate pull request designed then.
2. **Draft pull requests and build validation.** Recommendation: the spike records whether Azure DevOps runs build
   validation on a draft; if the risk score is needed before publishing and does not run on a draft, open published.
3. **An App's approval as GitHub's review identity.** Recommendation: if the spike shows an App's approving review
   counts toward required reviews, review identities on GitHub become Apps instead of machine users.
4. **A webhook to wake a waiting forge gate.** Recommendation: not now; per-item deadlines are enough, and a later
   workspace integration may add it.
5. **Environments.** Promotion between environments is out of scope; the people a forge requires per environment are
   its policies on each target branch, and Satelle lands on the member's main only.
6. **GitLab and Bitbucket.** Out of scope; the interface admits them later.

### 25.11 Stories, in build order

docs/stories-forge/README.md gives the reasons and the preconditions. Each is one behaviour and one coding session in
satelle-2, except the spike, which is a scratch repository's evidence.

1. docs/stories-forge/01-spike.md: a spike against a scratch repository on GitHub and one on Azure DevOps that records
   what each forge does for every call and setting this section relies on.
2. docs/stories-forge/02-forge-identities.md: forge identities on the serve host, tokens minted per call, and the
   credentials test.
3. docs/stories-forge/03-forge-state.md: the forge interface's State read, for GitHub and Azure DevOps, with
   unreachable classified as a wait.
4. docs/stories-forge/04-landing-mode.md: landing = "forge-pr" and its validate rules.
5. docs/stories-forge/05-pull-request.md: the story's pull request, opened at the first present, published, updated
   on rework, never a second.
6. docs/stories-forge/06-forge-gate.md: the forge gate's results, its deadline and its evidence.
7. docs/stories-forge/07-votes.md: a reviewer's verdict cast as a forge vote by its review identity.
8. docs/stories-forge/08-complete.md: landing by completing the pull request, the landed revision, the push guard and
   refusals held with the forge's reason.

## 26. After a landing: proof before done

Owner (story sto_4fff65d5, 2026-12-18): "an owner whose stories are only finished when a deploy proves them". The
gap map for the first business factory (2026-12-18) found three things Satelle 2 cannot route that 1.x expresses: a
story is recorded done before its post-land run; a failed post-land run holds the candidate and cannot return the
story; and a person's act after landing (running a break-glass script with a one-time code) followed by a verify
step has no form.

This section defines the stations after a landing (26.2), what a failed one does (26.3), a person's act after the
landing and its verify (26.4), and what the release train may start meanwhile, with the limit that keeps one
environment from receiving two candidates at once (26.5). 26.6 lists the events and validate rules, and the stories
that build it are in docs/stories-postland/, in build order at the end. It amends 14 and A.6, and leaves 22.1
decision 5's settle = "upgrade" as written: an upgrade that rolls back becomes a failure of its station (26.3).

**Today.** The land step records the landing and, in the same transaction, moves each selected story from its
selection station (approved) to that station's next, done (factory/train.go, StepLanded); the candidate then moves to
its own next station, the terminal or a post-land command station. A post-land station (action = "run") stands only
on a train, only after land on the normal path, and takes no gates, return or extract (kernel/process_validate.go
diagnoseRun); the driver runs the member's named command in the member checkout and records ran (the candidate moves
on) or failed (factory.StepFailed counts a round; past its rounds the candidate is held, with the recovery "the
candidate landed and its stories stay done; fix the cause, then satelle unpark to run the post-land command again",
factory/train.go trainHold). So a deploy that fails leaves done stories behind it and a held candidate with no route.
The train lock refuses a new candidate while an unfinished, unheld candidate of the member exists (factory.OpenTrain):
the lock therefore covers the post-land stations, and a candidate held at one releases it, so the next candidate may
land and run the same deploy over an environment whose last deploy failed. A request links to an item in flight and is
raised by its lease holder or a person (factory/andon.go); no station raises one, the driver never does, and a person
action needs a receipt to be answered. The release-train pack's release workflow ends in a publish run station;
satelle-2-factory's release workflows end at land, and satelle-2-infra's deploy command is declared for people and run
by no station, so a person runs it from the landed main (the factory constitution says so).

**1.x.** id4me's delivery workflow holds a story at merged until main's CI run and its dev deploy pass (push-check),
and only then moves it to done. Its infrastructure-breakglass workflow lands, then waits at apply for "the operator's
break-glass run of the story's OTP script from main, recorded with executed on its Approvals card", then an executor
verifies at verify, and a reviewer passes applied-review before done.

### 26.1 Starting position, confirmed or corrected

1. *A story is finished only when the steps after its landing pass.* **Confirmed, as a declaration:** a workflow says
   which stations prove a landing; a story on a workflow that declares none is done at its landing, as today.
2. *A failed deploy un-lands nothing.* **Confirmed:** the landed revision stays on main. What changes is that the
   candidate moves to a recovery station the workflow names, and its stories are not done.
3. *A person's act after landing is a request.* **Confirmed, with one precision:** the workflow raises it, not an
   agent, so it is not screened (15.2 screens an agent's judgement that a person is needed; a station that names a
   person-only act has already decided that), and the station passes only when a verify command confirms the act's
   effect. The person's word is the receipt, never the proof.

### 26.2 Post-land stations, and done only when the last passes

**Where they stand.** A post-land station stands after a landing on the normal path: after the land station of a
train (as today), or after the land or apply station of a story workflow that lands its own change (the substrate
workflow: land, then apply). Each post-land station is one of two kinds, and nothing else may follow a landing:

- **A command** (action = "run", built): the driver runs the member's declared command named by command, with the
  land command's placeholders ({sha} is the landed revision) and environment, in the member checkout, as today.
  Exit 0 passes; any other exit fails (26.3); a launch failure, a busy service or an unreachable hub is a wait, never
  a failure (12.2).
- **A request to a person** (action = "request", new): the driver raises a person-action request for an act only a
  person can do, waits for its answer with a receipt, then runs the station's verify command; the station passes
  only when verify exits 0 (26.4).

Each post-land station names its recovery station (recover, 26.3) and may name an environment (26.5). It still takes
no gates, return or extract, and no agent, task, skill or worktree: the landed revision is fixed and the driver acts.

**The story's side: landed.** A story workflow selected by a train declares a station after its selection station,
landed = { wait = "landed", return = "code", next = "done" }. At the landing the kernel moves each selected story
from approved to landed, not to done. The story stays there, in flight and leased to no one, while its candidate runs
its post-land stations. **A story is recorded done only when the last post-land station of its candidate passes:** in
the transaction that records that pass, the kernel moves the candidate to its terminal and each of its stories from
landed to done (the advance names the candidate, the station that passed last, the landed revision and the evidence
of every post-land station), and only then records improvement.due (12.5); the follow-ups a review raised (12.1)
are still raised at the landing. On a story workflow that lands its own change, the story itself stands at the post-land stations and is done when it
reaches the terminal after the last. A candidate with no post-land station moves its stories through landed to done
in the landing transaction, so a factory may declare landed before it declares any post-land station.

A landed story or candidate is not cancelled: its revision is on main, and it ends only through its post-land
stations or its recovery (26.3). status, tui and satelle
show list a story at landed as "landed at REV, not proven: CANDIDATE at STATION", so a landing is never read as done.

### 26.3 A failed post-land station: recovery

**Rounds, then recovery.** A failed command or verify counts a round at its station, as today, and the next attempt
runs at a later sweep. At its rounds-th failure (as today; rounds of 0 or 1: the first), or when an install
declared settle = "upgrade" records driver.rolled-back (22.1 decision 5), or when a request expires (26.4), the kernel records
postland.failed (station, landed revision, the command, its exit and the output blob of the last attempt, or the
expiry) and moves the candidate to the station named by recover, a recovery station on the same workflow. **The landed
revision stays landed** and nothing reverts it on its own. **The stories stay at landed, not done.** The candidate is
never held for this: a hold is for a fault (12.3), and a failed deploy is a routed outcome. A recovery station names
its route, and validate requires one; there is no default.

    deploy-failed = { action = "recover", route = "decide", policy = "post-land-failure", next = "done" }

- **route = "decide": a person's decision.** The kernel raises a decision request under the named policy (mode
  decision), linked to the candidate, with the failure's output as evidence and options, each with its consequence:
  retry (the candidate returns to the failed station and its rounds reset), follow-up and revert (the two routes
  below, taken for this candidate). On a story workflow that lands its own change the options are retry and
  follow-up; for a revert candidate's own failure they are retry and hold (below). It is forwarded without screening
  (26.1). Until it is answered the candidate keeps its environments and its unproven place (26.5).
- **route = "follow-up": a story to fix it.** The kernel raises one story, origin post-land, on the workflow the
  station names (workflow, else the member's default_workflow), through the inbox: its text cites the candidate, the
  station, the landed revision and the output's digest, and asks that the station pass. It records the candidate's
  stories as follow_up_of and waits unconfirmed like any other story (12.1): no driver claims it until story
  confirm. One follow-up is open per
  member and station: a later failure at the same station while one is open links to it (postland.linked) and raises
  none. The candidate then waits at the recovery station for proof by a later landing. **Proof is a later candidate's
  finish, never one station:** when a later candidate of the same member passes its last post-land station (it
  reaches its terminal through every post-land station, not through a recovery) and its landed revision contains
  this one's (git merge-base --is-ancestor, the result recorded), the kernel moves this candidate to its next, which
  validate requires to be the terminal, and its stories from landed to done in the same transaction as the later
  candidate's own, each advance naming proved_by that candidate. Every candidate waiting at a follow-up recovery whose
  landed revision the proving candidate contains is proved together, whichever station it failed. So a story is done
  only once a revision containing it has passed every post-land station after the landing, the last included. On a
  story workflow that lands its own change, the proof is a later story of the same member reaching its terminal
  through every post-land station on a revision that contains this one's. While it waits the candidate holds no
  environment and takes no unproven place (26.5), so the follow-up can land.
- **route = "revert": a revert candidate.** The kernel opens a revert candidate on the same train workflow, carrying
  no story: its one commit reverts the candidate's landed range (base..landed revision) on current main. It is
  integration-tested, approved by a reviewer of another family and landed like any candidate. **Nothing lands before
  it.** It opens even while a fresh candidate of the member is open and unlanded (the train lock passed at the
  landing, 26.5): that candidate stops where it stands (driver.wait cause revert, naming the revert candidate, no
  round) until the revert candidate has landed, and then, main having moved, rebuilds at its merge station on the new
  main and is tested again (14). While a candidate of the member is at a revert recovery, no candidate of the member
  lands but its revert candidate, whatever unproven allows; the reverted candidate keeps its unproven place and its
  revert candidate lands in it (the two count as one). **Its environments pass to the revert.** In the transaction
  that opens the revert candidate, each environment the reverted candidate holds passes to it (environment.left on
  the one, environment.entered on the other), so no other candidate enters between the failed deploy and its revert,
  and one candidate is in an environment at a time; an environment the revert candidate reaches that no candidate
  holds it enters before any waiting candidate. When the revert candidate has passed its own last post-land station,
  the kernel moves the reverted candidate to its next and returns its stories from landed to the landed station's
  return station (code), each with the post-land output as its findings, approval revoked, and no round counted (the
  failure is not attributed to one story). A revert candidate that fails a post-land station goes to that station's
  recovery station but always takes the decide route there, under the policy the revert recovery station names (mode
  decision), with the options retry and hold: hold holds the revert candidate as a fault with cause post-land (12.3),
  keeping the environments, its unproven place and the bar on landings, so nothing lands until a person resolves it;
  a failed revert is never another revert or a follow-up waiting on a landing that cannot happen. Revert is only for
  a train: on a story workflow that lands its own change validate refuses it.

Under no route is a story done unless every post-land station after its landing, the last included, passed on its
landed revision or on a later revision that contains it, and every route is a recorded station move with the
evidence. A recovery station counts rounds of its
own only for decide (a decision answered retry and failing again comes back here; past rounds the candidate is held as
a fault with cause post-land, 12.3, and its signature counts toward a correction, 12.4).

### 26.4 A person's act after landing, and its verify

    break-glass = { action = "request", policy = "break-glass", environment = "azure-prd",
                    act = "Run scripts/breakglass/{candidate}.sh from main at {sha} with your one-time code.",
                    receipt = "the run's id from the break-glass log", verify = "breakglass-verify",
                    expires = "24h", rounds = 2, recover = "break-glass-failed", next = "done" }

**The request.** When the candidate reaches a request station (and holds its environment, 26.5), the driver raises
one request under the station's policy, whose mode must be person: linked to the candidate, its question the act text
with the placeholders filled, the receipt it expects, the landed revision, the stories the candidate carries and the
expiry. It is not screened (26.1) and counts toward no agent's open cap. The candidate waits at the station (wait
cause andon, naming the request) and holds no lease. satelle status, tui and the web show it with its age and expiry.

**The answer.** A person holding the policy's role answers it as any person request (15.4): done with a receipt, or
decline with a reason. A receipt is evidence and never a secret: it names the run (an id, a log line, a URL), and the
one-time code stays with the person; the act text says so. An agent cannot answer it (15.4). A decline routes the
candidate to its recovery station at once, with the reason as evidence.

**The verify.** After a done answer the driver runs the station's verify, a member's declared command, as a
post-land command (26.2), with SATELLE_REQUEST, SATELLE_RECEIPT and SATELLE_ANSWERED_BY in its environment. It checks
the act's effect, not the person's word: the break-glass verify reads the environment the script changed. Exit 0
records postland.verified (request, receipt, output) and moves the candidate to its next. A failure counts a round and
raises a new request citing the verify output ("the act did not take: ..."); past rounds the candidate goes to its
recovery station (26.3).

**Unanswered.** A request station requires expires. While the request is open the candidate keeps its environment
and its unproven place (26.5), and its stories stay at landed. The stories behind it are not stopped: those not yet
selected are selected, merged and integration-tested into the next candidate, which then waits at its land station
while the unproven limit is full (driver.wait cause unproven, naming the candidate and the request, no round). At
expiry the kernel records request.expired on the request (it can no longer be answered) and routes the candidate to
its recovery station with the expiry as evidence. A decide recovery raises its decision as a new request, so an
unanswered act becomes a person's decision, never a silent done.

### 26.5 What the train starts meanwhile, and one candidate per environment

**The train lock passes at the landing.** One candidate per member main (14) holds from select to land: main is what
the lock protects, and once a candidate has landed main contains it. In the landing transaction the candidate leaves
the lock, so the next candidate may be selected, merged on the new main and integration-tested while the landed one
runs its post-land stations.

**At most unproven landed candidates are unfinished.** The land station declares unproven (default 1): a candidate
lands only while fewer than that many landed candidates of the member are unfinished; otherwise it waits at its land
station (driver.wait cause unproven, no round), keeping its test evidence and its approval while main is unchanged.
With the default, a landed candidate's post-land stations finish (or reach recovery) before the next lands. A
candidate waiting at a follow-up recovery is not counted (it waits for a later landing, 26.3); one at a post-land
station, a decide recovery or a request station, or held as a fault, is. A candidate at a revert recovery is counted,
with its revert candidate in the same place, and while it is there no other candidate of the member lands (26.3).

**One candidate in an environment at a time.** A post-land station may name an environment, a name the factory
chooses (fly-staging, azure-prd), shared by every station and workflow that names it. The hub keeps one lock per
member and environment, recorded as environment.entered and environment.left on the candidate: a candidate takes it
when it reaches the first station naming the environment and keeps it until it leaves the last station naming it on
its path, or reaches a follow-up recovery; at a revert recovery its environments pass to its revert candidate in one
transaction (26.3). A candidate that reaches a station whose environment another
candidate holds waits there (driver.wait cause environment, naming the holder, no round). Candidates enter an
environment in landing order, so an older landing never deploys over a newer one, except that a revert candidate
enters before any other (26.3). A held candidate, or one at a decide recovery or a request station, keeps its
environment, and one at a revert recovery hands it to the revert, so an environment whose deploy failed receives no
fresh candidate until the failure is decided or reverted. A station with no environment (a
notification, a publish) takes no lock.

The two limits are independent: unproven bounds how much landed work is unproven, and environments order deploys
when unproven is raised above 1. Both are substrate; the kernel only enforces what the workflow declares.

### 26.6 Events and validate

Events: postland.failed, postland.verified, postland.linked and postland.proved (on the later candidate, naming the
candidates it proved), environment.entered and environment.left, request.expired, and the advances from landed to done
or to the return station, each naming the candidate and the evidence. Each is the hub's (22.5): agents record none.

Validate (errors unless marked):
- a post-land station (run or request) not after a landing on the normal path; nothing but a post-land station or the
  terminal after a land or apply station (as today, extended to request and to story workflows);
- a post-land station without recover, or whose recover names no recovery station of the workflow;
- a recovery station without a route, whose next is not the terminal, with route revert on a workflow that is not a
  train, or with route decide or revert without a policy of mode decision;
- a request station without a policy of mode person, act, receipt, verify or expires, or whose verify is not a
  command the member declares;
- a train with post-land stations whose selected workflow's selection station is followed by anything but a
  wait = "landed" station (the stories would be done before their proof); a landed station without a return station
  that has a worktree, or whose next is not terminal;
- advisory: a landed station on a workflow no train with post-land stations selects (it passes at the landing).

The release-train pack's publish station and any factory's run station gain recover; until a factory adds it,
validate reports the error and the policy is not applied (13), so no factory runs a post-land station with nowhere to
go.

### 26.7 Rejected

- *Gates on a post-land station* (a check that passes or returns). There is nothing to return to: the revision has
  landed. A command, a verify and a recovery route say the same without pretending the landing can be undone.
- *Done at landing with a separate "deployed" flag.* Done is what flow, Kaizen and goals read (12.5, 14); a flag
  beside it would leave every reader counting an unproven landing as finished.
- *Reverting automatically on any failure.* A failed deploy is often the environment's, not the change's; the
  workflow chooses revert, and decide lets a person weigh it.
- *Holding the candidate as a fault* (today). A hold is for abnormal work and has one recovery, rerun; a failed
  deploy is a normal outcome with three, and a hold released the train lock onto a broken environment.
- *A post-land act as an agent's request.* The screener would rightly settle many of them, and the act is the
  workflow's decision, made once in the station, not each time by an agent.
- *Trusting the receipt.* A person can answer done by mistake; verify checks the effect.
- *A one-time code in the receipt or the ledger.* The ledger is replicated and served to every bound principal.
- *Holding the train lock until the post-land stations finish.* The next candidate's tests could not start, and a
  long deploy or an unanswered act would stop all selection; unproven and environments bound what matters.
- *Promotion between environments and schedules* (dev, then staging, then production on a timetable). Out of scope;
  a later design builds on environments (26.8).

### 26.8 Open questions, with recommendations

1. **Which stories does a revert return to code?** Recommendation: all of the candidate's, with no round counted, as
   26.3 says; the post-land stations do not isolate a culprit. Revisit if candidates grow beyond a handful.
2. **A follow-up that never lands.** Recommendation: the follow-up is a story like any other and shows in flow's
   stale list (12.5); the waiting candidate is listed with it. No timer moves either.
3. **Promotion between environments.** Recommendation: a later design story; environments here are the lock it
   needs, and a promotion is a post-land station of a later workflow naming the next environment.
4. **Should decide offer retry when the failure was an expiry?** Recommendation: yes; retry raises the request again
   with a new expiry.
5. **unproven above 1 for satelle-2-infra.** Recommendation: keep 1 until environments are built and used.

### 26.9 Stories, in build order

docs/stories-postland/README.md gives the reasons and the preconditions. Each is one coding session in satelle-2 and
one behaviour.

1. docs/stories-postland/01-landed-before-done.md: stories wait at landed; done only when the candidate's last
   post-land station passes; validate refuses a train whose stories would be done before their proof.
2. docs/stories-postland/02-lock-passes-at-landing.md: the train lock passes at the landing; unproven bounds the
   landed candidates that are unfinished, held ones included.
3. docs/stories-postland/03-recovery-and-follow-up.md: a failure past rounds moves the candidate to its recovery
   station with the output; route follow-up raises one follow-up story; a later candidate reaching its terminal
   through every post-land station proves the earlier one.
4. docs/stories-postland/04-revert-candidate.md: route revert opens a revert candidate that lands before any other;
   once it has passed, the stories return to code.
5. docs/stories-postland/05-recovery-decide.md: route decide raises the decision (retry, follow-up, revert; for a
   failed revert, retry or hold), and the fault past the recovery's rounds.
6. docs/stories-postland/06-environments.md: one candidate per member and environment, in landing order; a revert
   takes over the failed candidate's environments.
7. docs/stories-postland/07-post-land-request.md: action request raises a person-action request, the answer with a
   receipt, a decline routes to recovery.
8. docs/stories-postland/08-verify-after-answer.md: verify runs after the answer; a failure asks again within
   rounds, then recovery.
9. docs/stories-postland/09-unanswered-request.md: expires; an expired request routes to recovery.
10. docs/stories-postland/10-story-workflow-post-land.md: post-land stations after a story workflow's own land or
    apply act on the story.
