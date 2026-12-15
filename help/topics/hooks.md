Hooks: per-repository harness wiring that gives context, records sessions and never blocks by failing.

MECHANISM

satelle install --harness claude (also grok, pi, cursor) writes repository files only (.claude/settings.json and
the like), merging into existing settings. The registrations are shims that run satelle hook <harness> <event>;
every decision is made by the binary from the applied policy revision, never from files in the worktree.

With no applied policy the hooks do three things: context at session start (Satelle is here, no workflow yet,
see satelle help), one session.seen record per session, and allow every tool call. A missing binary, a crash or a
timeout also allows (fail open). With a policy, pre-action refusal covers file-tool writes only (no lease, out of
scope, into .satelle/, from an unbound session); shell and Code Mode writes are caught after the fact by the
tripwire and the scope gate. Refusals happen only in enforce mode, promoted per harness with observe evidence.

FORMAT (.satelle/satelle.toml)

~~~toml
# .satelle/satelle.toml
name = "my-repo"
mode = "observe"

[hooks.claude]
mode = "observe"
~~~

DIAGNOSTICS: an unknown hooks.<harness>.mode is an error.

STATUS IN THIS BUILD: install and the Claude hook protocol arrive with stage 3; earlier builds have none.
