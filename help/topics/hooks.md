Hooks: per-repository harness wiring that gives context, records sessions and never blocks by failing.

MECHANISM

satelle install --harness claude (grok, pi and cursor at stage 15) writes repository files only (.claude/settings.json and
the like), merging into existing settings. The registrations are shims that run satelle hook <harness> <event>;
every decision is made by the binary from the applied policy revision, never from files in the worktree.

With no applied policy the hooks do three things: context at session start (Satelle is here, no workflow yet,
see satelle help), one session.seen record per session, and allow every tool call. A missing binary, a crash or a
timeout also allows (fail open). With a policy, pre-action refusal covers file-tool writes only (no lease, out of
scope, into .satelle/, from an unbound session); shell and Code Mode writes are caught after the fact by the
tripwire and the scope gate. Refusals happen only in enforce mode, promoted per harness with observe evidence.

WHICH BINARY RUNS. The shim runs a binary only after it answers "satelle version" with "satelle 2.": a Satelle 1.x
binary first on PATH is never run for a hook; the shim records a gap line (hook.gap at the next hook run) and allows.
The check is made once per binary path and remembered in .satelle/runtime/hook-binary-ok. satelle install says which
binary the hooks will run, and satelle install --harness claude --binary /abs/path/satelle pins one in
.satelle/runtime/hook-binary (machine-local, ignored by Git). SATELLE_BIN in the session's environment overrides
PATH; a pin wins over both.

PERMISSIONS. install derives permissions.allow from the named commands of the stations of every workflow, looked up
in every member a workflow places stories on (members with a default_workflow; members.self when none) and in
members whose origin is this repository. validate reports a station command none of them declares before apply.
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
refuses until a process item promotes a hook). satelle policy apply regenerates an installed harness's rules from
the newly applied revision.
