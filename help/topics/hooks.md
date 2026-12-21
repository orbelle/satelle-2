Hooks: per-repository harness wiring that gives context, records sessions and never blocks by failing.

MECHANISM

satelle install writes Satelle's configuration only for the harnesses the applied policy requires: the harness of
every agent in agents.toml (roster entries are agents) and [orchestrator] harness when satelle.toml sets it. It writes
repository files only (.claude/settings.json and the like), merging into existing settings. It lists each required
harness this build cannot configure yet with the story that adds it (pi and cursor:
harness-04-orchestrator-pi-cursor.md), writes nothing for a harness outside the set, and refuses
--harness NAME outside it. What it wrote for a harness the policy no longer requires is removed by manifest, as
uninstall does, by install and by policy apply; hand-written entries stay. For a required harness whose CLI is missing,
or is not that CLI, it prints the doctor --agents check's line with the vendor's install route and carries on:
Satelle never downloads or installs a CLI. The registrations are shims that run satelle hook <harness> <event>;
every decision is made by the binary from the applied policy revision, never from files in the worktree.

With no applied policy the hooks do three things: context at session start (Satelle is here, no workflow yet,
see satelle help), one session.seen record per session, and print no decision (a printed allow would bypass the harness's own
permission prompts). A missing binary, a crash or a timeout also prints no decision and appends a gap line. With a policy, pre-action refusal covers file-tool writes only (no lease, out of
scope, into .satelle/, from an unbound session); shell and Code Mode writes are caught after the fact by the
tripwire and the scope gate. Refusals happen only in enforce mode, promoted per harness with observe evidence, except at the factory
boundary (BOUNDARY below), which is refused in every mode.

CONSTITUTION. With an applied policy, the claude SessionStart hook gives Satelle's own lines, then the
constitution a session of this checkout receives (satelle help constitution): the factory's, then the member's.
The member is the story's in a story worktree, the checkout's own in a member checkout, and none in the control
checkout. The text is the one section every driven prompt carries, read with git show at the applied revision. It
is given again after compaction (SessionStart with source compact); a UserPromptSubmit gives it only when no
SessionStart delivered context to that session. If the control checkout cannot be read, git show fails or the
policy is not read within the hook's budget (3 seconds), the context says so in one line, the hook gives no
decision and the gap is recorded (hook.gap). A member checkout is found through the factory pointer that satelle
member add, and every story worktree made from it, leave in its Git directory (satelle-factory.json): its hooks
give context, record the session and refuse a write outside the factory boundary in every mode (BOUNDARY), and
judge no scope or lease rule on a write inside it.

CONTEXT LIMIT. [hooks.<harness>] context_limit_bytes declares how much session-start context a harness keeps (a
number measured for that harness; Satelle 1.x found Claude Code keeps only a short preview of hook context above
about 10 KB). When Satelle's lines and the constitution together would exceed it, the hook gives a short index
instead, naming the constitution files and satelle constitution [--member M], and records the fact (hook.gap).
Unset means no limit: none is assumed without a measurement. satelle doctor lists, for each required harness,
whether its hooks deliver session-start context, the declared limit, the composed constitution's size for the
factory and each member, and the headroom left for Satelle's own lines; for a required harness with no
session-start hook in this build (agy, grok, pi, cursor), doctor says so. It lists no harness outside the set.

MODES. The claude hooks run in the applied policy's mode: [hooks.claude] mode, else the top-level mode (the most
specific wins; observe when neither is set). In observe a write a check would refuse is recorded as would_refuse and
nothing is printed. In enforce the same write is denied (permissionDecision deny, exit 0) and recorded as refused,
with the same fields (rule, path, reason, instead, checks, policy, mode). The refusal text names the rule, the path,
why, and what to do instead, for example:

  Satelle refused this write (rule no-lease): src/a.go. Why: No live lease covers this checkout; file-tool writes
  belong in a leased story worktree. Instead: open a story lease with satelle open ITEM and write in its worktree.

The session bound to a worktree's lease writes inside its station's scope with nothing refused. .satelle/ process
files are written only by a process story: one bound to a workflow with an apply station whose station scope
declares the path. .satelle/runtime/ and .git/ are refused to every file tool. Calls no check refuses, and Bash and
Code Mode, print no decision in either mode: a printed allow would bypass the harness's own permission prompts.

BOUNDARY. A factory's boundary is everything a session started in it may write: the control checkout, each member's
checkout and worktree root (.satelle/members.local.toml), the factory's runtime and its declared scratch directory
(scratch = "/abs/path" at the top of members.local.toml, for caches and temporary files); a session's own checkout is
always inside it. satelle factory doctor --json prints it under "boundary". A file-tool write outside it is refused
before it happens in every mode, observe included, for every session started in a factory checkout or worktree
(bound to a story, unbound, or orchestrating), with rule outside-factory, the path and the boundary, and is recorded
as refused. The boundary is not subject to observe promotion: observe exists to measure a check's false positives on
work the factory governs before it may stop that work, and a write outside the factory is never such work; it reaches
another factory or the host, where nothing Satelle records can undo it. An escape does not lift it. Inside the
boundary every rule above (outside-checkout, protected-path, no-lease, unbound-session, outside-scope) keeps its mode.

Containment is the factory boundary: a session works only inside its factory's repositories, and everything inside it,
pushing to the factory's own remotes included, works as it would without Satelle. Shell writes are watched by the
tripwire, never by reading the command text. Satelle configures no OS sandbox: satelle install --harness claude
and the launch settings Satelle passes with --settings (named in SATELLE_SETTINGS) hold no sandbox key, and satelle
doctor, satelle install and the session-start context state the boundary's roots and that shell writes are watched by
the tripwire. A sandbox key a person sets is left as it is; install and uninstall remove only the sandbox entries an
earlier Satelle wrote, as its manifest lists them. Under an applied policy the generated settings deny the Read tool the
runtime's hub.token and tokens/ (relative to the project root in .claude/settings.json; in the launch settings as
absolute //paths, with hub.local.toml's token_file). Harness files without a sandbox key that match their policy are
not drift. The after-action tripwire lists the entries beside the boundary's checkouts before and after each shell call
(Bash, REPL; reads, searches and file tools are not watched) and skips the parent of the scratch directory and the
host's temporary directories, where other processes create entries all the time; a new entry outside the boundary is
recorded (rule outside-factory) and, for a bound session, holds its item (obligation containment, released by satelle
unpark once a person has undone the write), in every mode.

SESSION DIRECTORY. Each story session the driver launches starts in a directory made for it,
.satelle/runtime/sessions/ITEM-EPOCH/, emptied at launch, holding only its context (context.md) and its log
(session.log); SATELLE_SESSION_DIR names it. A launched session's read (Read, Grep, Glob, NotebookRead, LS) of a path
under .satelle/runtime outside that directory, another session's context or log, a draft or the factory's state, is
checked with rule outside-session in the claude hooks' mode: recorded as would_refuse in observe, denied naming the rule
and recorded as refused in enforce. A search (Grep, Glob, LS) is checked at its root: its path, or the session's
working directory when it names none, joined for Glob with the fixed part of its pattern; a root that holds
.satelle/runtime, such as .satelle or the control checkout, is checked the same way. Once the session's lease has
ended and its process has stopped, the driver's sweep stores the log as a blob, records session.log.stored on the item
naming it, and removes the directory; satelle show lists the blob under Evidence (field log) and MCP serves it as an
attachment. A session.log that is a symbolic link, has other hard links or is replaced while read is not followed:
the record names why it was withheld and the blob is empty. A log over the blob limit (16 MiB) keeps its last 16 MiB;
the record names the bytes dropped from its head. The next session of the story reads the last one only through the
log tail the kernel puts in its context.

ORCHESTRATOR SCRATCH. An orchestrator session (an interactive session outside every lease, or a herdr orchestrator) gets its own scratch
directory at SessionStart, .satelle/runtime/sessions/orchestrator-SESSION/, keyed by the harness session id; the
boundary names it as its scratch and the session's context names its path. A compacted or resumed session keeps the
same directory and its files. It is the only place under .satelle/runtime the session writes: a file-tool write
anywhere else under the runtime is refused in every mode, observe included (rule outside-scratch), naming the scratch
path. A read under another session's directory in .satelle/runtime/sessions is checked with rule outside-session as
for a story session. After each shell call the tripwire compares the entries under .satelle/runtime, the kernel's
stores and session directories aside, and records a new entry outside the scratch against the session (rule
outside-scratch); it holds nothing. Once the session's SessionEnd has run, or its record has been silent for six
hours, the driver's sweep ends every process started from a script in the directory (named by path, or run from it
as the working directory, with their children) and removes it.

A later story that configures an OS sandbox must first show, under the real sandbox and with no stub, that a session
can still finish its story: satelle push reaches the factory's own remotes (network and Git key), the placeholder
entries the sandbox puts in the tree (.bashrc, .gitconfig, .mcp.json and others) do not make satelle done refuse it,
and the member's test command can write its build caches (the Go build cache and the like).

A session started outside every factory (no factory checkout or worktree above its directory) is not governed: its
hooks find no factory, refuse nothing and record nothing. Host setup and work across factories are done from such a
session.

PROMOTION. A harness moves to enforce by a process story whose revision sets its mode (SPEC 10.2). satelle validate,
and so satelle policy apply, refuse that revision until the ledger holds that harness's observe evidence: at least
10 runs over 3 items, every would-refuse classified (satelle classify EVENT|OBSERVATION tp|fp) and no false positive among the
last 10 would-refuse events. The error names each shortfall with its count. satelle status --observe shows the
evidence. A harness already enforcing under the applied policy is not asked again; demotion is also a process story.

OBSERVATION LOG. What the hooks record (would_refuse, hook.run, tripwire, session.seen, hook.gap) is appended to the
hub's observation log, one line each chained by the hash of the line before; it never rewrites the ledger. The file
store keeps it in .satelle/runtime/observations/log.jsonl, the SQLite store in ledger.db's observations table and
satelle-server's Postgres in hub_observations, both append-only (satelle ledger migrate --to sqlite moves the file's
lines into the table). An enforce refusal on a bound item, or one a replica sends late under a lease, is a ledger
event on that item. The hub's next command anchors the log in the ledger (observe.anchor: the last line, its hash, the
count per operation since the anchor before and the running total) once the last anchor is 15 minutes old or 500
lines behind; satelle doctor reports a line changed after its anchor as tampered and exits non-zero. satelle status
--observe and promotion read the ledger and the log alike. Replicas never hold the log: on a joined machine satelle
status --observe prints the report the hub computes (GET /v1/observations), satelle validate checks promotion with the
hub's evidence and says when it is unavailable offline, satelle classify OBSERVATION is recorded at the hub, and a
replica's count of sessions recorded is the one at the hub's latest anchor.

ESCAPE. A person's escape recorded in the ledger (scope all, or the item) makes enforce behave as observe until its
window ends; the would_refuse it records says escaped. An escape recorded by anyone not a person is ignored.

BREAK-GLASS. A sev-1 is a person's recorded, time-limited act, never an agent's: satelle breakglass open --why REASON
--for DURATION, run by a person with role owner outside any agent session, records breakglass.open on the hub (one at a
time, at most the applied policy's [breakglass] max_duration when it declares one) until it expires or satelle
breakglass close ends it. While it is open, satelle status and the
factory page show it, and the hooks allow what enforce refuses (a refused file-tool write, an owned program, a publish
workflow dispatch or satelle update, a call refused because the policy cannot be loaded), recording each as would_refuse
with mode breakglass, the break-glass ID and its person. Once it ends, the same act is refused again. What a session is
told in chat changes none of this.

FAIL CLOSED. When the hook cannot load the applied policy (a stale binary, an unreadable revision) and the factory runs
in enforce mode (the applied revision's satelle.toml, read leniently, or the ledger's applied mode says so), every shell
and file-tool call is refused under rule policy-unreadable, naming the load error; reads are allowed. In observe mode
such a hook still allows and records the policy fault.

REMOTE HOSTS. satelle serve on a host joined to another host's hub, while another host holds the live driver lease (a
non-primary remote), refuses to drive unless the applied policy's top-level mode in satelle.toml and every
[hooks.<harness>] mode it declares are enforce, naming each that is not and enforce mode as the repair: an observe-mode
remote would refuse nothing an agent session does there.

WHICH BINARY RUNS. The shim runs one process per hook, "satelle hook-v2 claude EVENT", a top-level command only Satelle 2 has
(satelle hook claude EVENT is kept as an alias for people). Satelle 1.x rejects hook-v2 and exits nonzero, so a 1.x
binary first on PATH is never asked to run a hook. The shim forwards the output only when the process exits 0; on any
failure, or a run past 8 seconds, it discards the output, records a gap line (hook.gap at the next hook run) and allows.
The 8-second bound uses "timeout -k 1 8" and applies only where the timeout utility exists; without it a stalled hook
is unbounded until the harness's own 10-second limit. satelle install says which
binary the hooks will run, and satelle install --harness claude --binary /abs/path/satelle pins one in
.satelle/runtime/hook-binary (machine-local, ignored by Git). SATELLE_BIN in the session's environment overrides
PATH; a pin wins over both.

PERMISSIONS. install derives permissions.allow from the named commands of the stations of every workflow, looked up
from every member that declares the full command set of the workflow (its runners): the member a story is
placed on by its own workflow name, the member's category route (members.<m>.workflows), its default_workflow or the
sole workflow of its kind. Runners whose origin is this repository or whose default or category route it is are preferred when there are any; every distinct template of a command gets a
rule. validate reports a workflow no member can run in full before apply.
install also warns when a file it wrote is ignored by Git, such as .claude/ in a user-level ignore. A tracked
generated file that differs from what the tree's policy would generate is drift: satelle validate and satelle policy
apply refuse it until a process story runs satelle install --harness claude and commits the files.

ORCHESTRATOR SESSIONS. A factory always has an orchestrator, and Satelle writes no orchestrator settings: install and
policy apply write none, and there is no satelle orchestrate. An interactive agent session (CLAUDECODE, GEMINI_CLI,
GROK_SESSION_ID or AI_AGENT set) outside every item lease (no SATELLE_ITEM, SATELLE_EPOCH, SATELLE_AGENT,
SATELLE_RECOVERY or SATELLE_PRINCIPAL) on a machine where a person with role operator or owner is signed in runs each
guarded command as an orchestrator session. Its first guarded command asks the hub, with the person's sign-in, to open
one (orchestrator.open): the hub names it orchestrator:PERSON:DIGEST, DIGEST drawn from the host and the harness
session id (CLAUDE_CODE_SESSION_ID, GEMINI_SESSION_ID, GROK_SESSION_ID or SATELLE_SESSION), gives it role orchestrator
while it is live, and issues a session-bound credential the CLI keeps at runtime/orchestrator/sessions/NAME (mode
0600). Every later command carries that credential and never the person's: its event's actor is the session, its host
and session are the session's, and the open names the person whose sign-in authorised it. A session lives 15 minutes
from its last renewal and its commands renew it; the hub refuses a lapsed session's credential. Any number of sessions
on one or more machines are orchestrators at once, and satelle status (orchestrators) and the factory page at
/f/FACTORY list each with its host and authorising person. A headless session a workflow station launched under an
item lease is never one: it acts as its lease's agent, so an orchestrator command is refused there.

WORKER ALLOCATION. While no person-signed-in orchestrator session is live, the primary satelle serve's sweep asks the
hub (orchestrator.sweep) to allocate the orchestrator role to one registered worker, a joined host whose report is
live and whose principal has role driver, and the hub records it (orchestrator.allocate). That worker's satelle serve
opens a worker orchestrator session, keeps its credential at runtime/credentials/orchestrator-HOST, runs the
orchestrator headless in the control checkout with SATELLE_ORCHESTRATOR and SATELLE_TOKEN_FILE set, and claims no
story while it holds the role. When a person-signed-in session becomes live the hub ends the allocation
(orchestrator.release); the worker stops and closes its orchestrator session and works stories again.

HERDR. A Claude session started in a herdr terminal (HC_TERMINAL_ID set) in the control checkout, outside every lease,
is the factory's orchestrator, and so is every herdr sub-agent it starts there. Its
principal is SATELLE_PRINCIPAL when that principal is an agent with role orchestrator, else [orchestrator] principal,
else the first such principal by name. With SATELLE_ROLE=orchestrator its SessionStart context is the orchestrator
brief, rebuilt from the applied policy and the ledger at every SessionStart, compaction included: [orchestrator] role,
the facts of its environment, the scratch rule (files the session keeps for itself are working space and never
authority), its allow and soft_deny prose, the never-list, and each story held, waiting on an orchestrator's act or
on a dependency; past [hooks.claude] context_limit_bytes the story list is cut first and the cut names satelle story
list --state held, --state waiting, --state unconfirmed and --state queued.
SessionStart writes SATELLE_ROLE, SATELLE_PRINCIPAL, SATELLE_ORCHESTRATOR_REVISION and, on a joined checkout whose hub
credential is another principal's, SATELLE_TOKEN_FILE (runtime/credentials/principal-NAME) to CLAUDE_ENV_FILE; without
CLAUDE_ENV_FILE the brief names that exact prefix for each satelle command. Its allow list is generated from the
applied policy at each session start: the orchestrator's commands above, every command whose least role is
orchestrator, the release workflow's steps, host upkeep of the programs agents, gates and members declare, and for
each other joined host hc send to its terminal named after the principal and hc exec --on it. PreToolUse allows a
simple command on the list, read as the shell reads it; hc exec --on a joined host is allowed only when its inner
command is. A command whose least role is a person (owner) is never allowed and is named for the owner to run.
[orchestrator] least_roles raises a guarded command's least role (intake, orchestrator, owner), never lowers it.

AGY AND GROK. install and policy apply write no files for agy or grok. install and doctor name, per required harness
without hooks, each never-list entry no rule or hook enforces on it (unenforced until its pre-action hook exists).

FORMAT (.satelle/satelle.toml)

~~~toml
# .satelle/satelle.toml
name = "my-repo"
mode = "observe"

[hooks.claude]
mode = "observe"
context_limit_bytes = 10000

[orchestrator]
harness = "claude"
principal = "orchestrator"
role = "It raises and routes work and never performs a station's work itself."
allow = ["Run `make report` in the control checkout."]
soft_deny = ["Never edit the release notes by hand."]
least_roles = { "story confirm" = "owner" }

[orchestrator.agy]
allow = ["command(make report)"]

[orchestrator.grok]
allow = ["Bash(make report)"]
~~~

DIAGNOSTICS: an unknown hooks.<harness>.mode is an error.
DIAGNOSTICS: a negative hooks.<harness>.context_limit_bytes is an error.
DIAGNOSTICS: an [orchestrator] harness not in the registry is an error listing the registered names; an
[orchestrator] allow or soft_deny entry that takes the orchestrator's prose over 8 KB is an error naming the entry
(orchestrator.allow[N]), as is an allow entry whose backquoted command is on the never-list.
DIAGNOSTICS: an [orchestrator.agy] or [orchestrator.grok] allow entry that is not a rule in that CLI's syntax, that
matches a never-list rule, or (for agy) that is an unsandboxed(...) rule, is an error naming the entry
(orchestrator.agy.allow[N]) and, for a match, the never-list rule.
DIAGNOSTICS: hook-promotion (error) when a revision sets a harness to enforce without enough observe evidence from
that harness, at hooks.<harness>.mode or, when the top-level mode promotes it, at mode.

STATUS IN THIS BUILD: install, uninstall, orchestrator sessions and the Claude hook protocol are built, in observe
or enforce as the applied policy says; enforce refuses file-tool writes for claude only. agy and grok have no hooks in
this build. Configuration for pi and cursor arrives with harness-04-orchestrator-pi-cursor.md. satelle
escape is not built: the hooks honour a person's escape already in the ledger, but no command writes one yet, and the
hold after jidoka.refusals refusals (SPEC 9.5) is not built. The generated files are committed by the process story
that changes the policy (satelle help policy: edit policy, install, validate, commit, merge, apply): in a story
worktree install generates from the worktree's policy, satelle validate refuses harness drift, and satelle policy
apply never writes them in the control checkout (it refuses a drifted revision, and reports stale tracked files, such
as a blank install's at the first apply, with the process story route). Only untracked files are regenerated in place.
