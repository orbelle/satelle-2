Hooks: per-repository harness wiring that gives context, records sessions and never blocks by failing.

MECHANISM

satelle install --harness claude (grok, pi and cursor at stage 15) writes repository files only (.claude/settings.json and
the like), merging into existing settings. The registrations are shims that run satelle hook <harness> <event>;
every decision is made by the binary from the applied policy revision, never from files in the worktree.

With no applied policy the hooks do three things: context at session start (Satelle is here, no workflow yet,
see satelle help), one session.seen record per session, and print no decision (a printed allow would bypass the harness's own
permission prompts). A missing binary, a crash or a timeout also prints no decision and appends a gap line. With a policy, pre-action refusal covers file-tool writes only (no lease, out of
scope, into .satelle/, from an unbound session); shell and Code Mode writes are caught after the fact by the
tripwire and the scope gate. Refusals happen only in enforce mode, promoted per harness with observe evidence.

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
install also warns when a file it wrote is ignored by Git, such as .claude/ in a user-level ignore. After policy
apply regenerates the rules it lists the tracked generated files that changed, to commit with the next change.

FORMAT (.satelle/satelle.toml)

~~~toml
# .satelle/satelle.toml
name = "my-repo"
mode = "observe"

[hooks.claude]
mode = "observe"
~~~

DIAGNOSTICS: an unknown hooks.<harness>.mode is an error.

STATUS IN THIS BUILD: install, uninstall and the Claude hook protocol are built, in observe mode only (nothing
refuses until a process item promotes a hook). The generated files are committed by the process story that
changes the policy (satelle help policy: edit policy, install, validate, commit, merge, apply): in a story
worktree install generates from the worktree's policy, satelle validate refuses harness drift, and satelle policy
apply never writes them in the control checkout (it refuses a drifted revision). Only a blank install's manifest,
at the first apply, is still regenerated in place.
