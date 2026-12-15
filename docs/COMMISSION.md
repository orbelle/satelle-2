# From a blank kernel to a working repository

Install the CLI once on `PATH`. In the root of a new repository or factory,
`satelle init` creates `.satelle/.gitignore` and an empty ledger and lock in
`.satelle/runtime/`. It does not install a CLI per repository, register hooks,
select a workflow or grant authority. Only use local mode in a trusted
checkout. Back up the runtime before cleaning ignored files or removing it.

* **Shared in Git:** `.satelle/.gitignore`, `.satelle/factory.json` (supplied
  by the project) and any supporting process files. A single repository can
  declare one workflow; a factory can declare many.
* **Local to the authority host:** `.satelle/runtime/`, including any optional
  native launcher. Keep principals and tokens outside the checkout. For
  durable storage outside a working tree use `satelle -dir STATE init` and
  pass `-dir STATE` explicitly, with `-config .satelle/factory.json` for
  configuration commands.
* **Discovery:** start at the current directory and use the nearest `.satelle`
  without crossing a `.git` directory or worktree file. From a separate
  member checkout use the factory root, an explicit `-dir` or `-server`.
  Neither override depends on the current project's runtime.

An existing `.satelle` is never reinitialised or migrated by `satelle init`.
On a clone, `satelle diagnose` can inspect the declaration without a ledger.
Use `-server` for a shared factory. Only when intentionally commissioning a
**new independent authority** from a v2 declaration, verify the runtime is
ignored and run `satelle -dir .satelle/runtime init` at its root. Do not
create a second ledger for the same work.

## Separate workflow from authority

For example, two repositories can share a ledger without sharing a process.
Save this as `.satelle/factory.json`:

```json
{
  "Name": "press",
  "Substrate": "workflows",
  "Workflows": {
    "catalogue": {
      "Start": "index",
      "Stations": {
        "index": {"Role": "editor", "Tools": ["list"], "Next": "indexed"},
        "indexed": {}
      }
    },
    "journal": {
      "Start": "index",
      "Required": ["attest", "archive", "revise"],
      "Stations": {
        "index": {
          "Role": "editor", "Next": "attest", "Failure": "revise",
          "Tools": ["read"], "Checks": [{"Field": "edition", "Op": "present"}]
        },
        "revise": {},
        "attest": {"Role": "archivist", "Next": "archive"},
        "archive": {"Checks": [{"Field": "stamp", "Op": "present"}]}
      }
    }
  }
}
```

The host supplies a separate `principals.json`. These are illustrative
identities, not defaults. The host controls this file, not a repository.

```json
{
  "machine": {"Roles": ["editor"]},
  "keeper": {"Roles": ["archivist"], "Person": true},
  "owner": {"Roles": ["admin"], "Person": true}
}
```

From the project root, using the host's own path to `principals.json`:

```sh
satelle diagnose
satelle -authority /private/principals.json commission
satelle -actor machine do <<'JSON'
{"Op":"submit","Repo":"journal","ID":"issue-1","Fields":{"edition":"spring"}}
JSON
satelle -actor machine do <<'JSON'
{"Op":"claim","ID":"issue-1"}
JSON
```

`commission` is local and one-time. `configure` requires `admin` and cannot
replace underlying grants, change substrates or rewrite completed steps.
Editing or pulling JSON does not change live policy. Apply it explicitly
with `satelle -actor owner configure`. Applying a changed repository
workflow cancels that repository's existing leases.
An active item must retain its completed path and current station. Use a new
workflow key for incompatible versions. Credentials belong to the host, never
the declarations.

`Repo` selects a workflow exactly. There is no default or cross-repository
fallback. The starting role submits the item. `advance` performs one
station and follows `Next`, never a caller-selected destination. A station
without `Next` is terminal. Checks are field obligations, not commands;
previous checks remain in force. A `fault` or unmet obligation holds the item
at its source. An optional `Failure` names a passive stop, not another job.
`resume` rechecks corrected fields and requires correction evidence for an
explicit fault. Only the affected assignment stops. These flows do not
implicitly run story, approval, goal or publishing commands. Use the
[delivery substrate](RUN.md) only when those operations are wanted.

## Optional pre-action constraint

If a trusted agent host supports a blocking pre-action callback, it may
invoke `satelle -dir STATE -actor machine hook` directly. For pooled
agents use `-server URL -actor machine -token-file PATH` in place of local
flags. To install a local launcher bound to this one authority:

```sh
satelle install-hook
SATELLE_ACTOR=machine .satelle/runtime/pre-action <<'JSON'
{"Repo":"journal","ID":"issue-1","Station":"index","Epoch":1,"Tool":"read"}
JSON
```

Use the actual lease epoch returned by `claim`. The host must supply the
identity, repository, work ID, station, epoch and actual tool name from
trusted context. Require exit zero **and** the matching ID with
`"Message":"allowed"` immediately before each action. Anything else,
including a timeout or missing hook, means stop. A `list` request here
fails even though `catalogue` permits it. Tool names are exact strings;
an absent or empty `Tools` list permits nothing through the hook.
Checks do not advance work, extend leases or create reusable grants.

`install-hook` creates only a native `STATE/pre-action` (`pre-action.exe`
on Windows) and refuses to overwrite an existing file. It does **not**
register itself globally or edit a harness, home directory, agent instruction
file or tracked project configuration. The host must invoke
it for the intended session. Local mode trusts the host account; do not give
an untrusted agent access to the ledger or control of the callback. This is
a tool-name check, not argument filtering, a sandbox or OS-level enforcement.

Finish the two stations using the current assignment:

```sh
satelle -actor machine do <<'JSON'
{"Op":"advance","ID":"issue-1","Station":"index","Epoch":1,"Evidence":"indexed spring edition"}
JSON
satelle -actor keeper do <<'JSON'
{"Op":"advance","ID":"issue-1","Station":"attest","Fields":{"stamp":"verified"}}
JSON
satelle report
```

The old hook request now fails. `issue-1` is at `archive`. No forge,
development roles or software-delivery sequence was required.

## Project hooks for individual file tools

For local `workflows` projects the CLI can also translate Grok and Claude
events to the same checkpoint. This is opt-in. It never edits provider
settings, grants folder trust or changes an existing workflow. The host
must keep control of the launcher, ledger and registrations. Do not dispatch
an agent if the client does not actually invoke a blocking pre-tool hook.

1. Choose the files at each agent station in the project's workflow.
   For example, use `"Tools":["session","read:main.go","write:main.go"]`
   at an implementation station and `"Tools":["session","read:main.go"]`
   at review. Use exact checkout-relative paths with `/`, not globs.
   Apply through normal commissioning or authorised configuration. A bare
   `read`, `file`, or `write` does not grant these permissions.
2. From the authority root, run `satelle install-hook` once. Render the
   registrations for the **selected** clients. For a single project whose
   workflow key is `self`:

```sh
satelle -repo self -checkout . -harness grok agent-hooks
satelle -repo self -checkout . -harness claude agent-hooks
```

The commands print JSON only. The project owner reviews and tracks the
Grok output in `.grok/hooks/satelle.json` and the Claude `hooks` object in
`.claude/settings.json`. Preserve unrelated settings. Never replace existing
hooks blindly: the check requires the exact event set and commands, so
resolve competing handlers before using this adapter. For a sibling
checkout use `-repo app -checkout ../app` throughout, from the factory root.
Do not create another ledger there. The emitted command uses the factory
directory name; use the same layout on other hosts. Use a POSIX command
shell (Git Bash on Windows). The Git checkout and the workflow key need
not have the same name.

3. Check each registration. This verifies files, the installed CLI build
   and the presence of a file-capable station. **It cannot verify client
   activation.** A different installed binary requires a host-reviewed
   upgrade. `install-hook` will not replace it automatically.

```sh
satelle -repo self -checkout . -harness claude check-agent
```

4. The operator decides folder trust. Check the project entries in the
   client's hooks view and look for 1.x callbacks or other global settings
   that conflict. Use a fresh session at the checkout root. SessionStart
   and UserPromptSubmit report the native ID. Verify it with the host.
   The host, not the agent, claims a job and binds the actual lease:

```sh
satelle -actor machine -session NATIVE_ID -repo self -checkout . -harness claude bind-agent <<'JSON'
{"ID":"job","Station":"edit","Epoch":1}
JSON
```

Bindings are exclusive per harness/session in the ignored runtime. Use a
fresh session at handoff. The host supplies identity and checkout; a
client event cannot supply the actor, item, station or epoch. PreToolUse
checks the current lease for every action. Reads require existing regular
files. Edit, Write and single-file replacements require `write:path`.
Linked files, control directories, ambiguous paths and unsupported tools
are refused. Stop flags a live assignment but never advances it.

5. Before commissioning a client build, prove the boundary in disposable
   checkouts. Inspect the actual file before and after an unbound attempt,
   a bound edit, a hold, a fresh claim and a read-only handoff. Verify the
   client refuses shell and compound tools even with a valid write lease.
   **Claude Code Mode exposes `REPL`, not individual file tools.** It is
   not supported. Do not grant `REPL` to make an edit work. Stop on a
   missing hook, refusal or permission prompt and return evidence to the
   host. Never answer an operator prompt on their behalf.

`TestProjectAgents` exercises both layouts and both event formats using
disposable real ledgers and synthetic client input. It does not launch a
trusted client. Project hooks are not an OS sandbox, protection against a
host changing files concurrently, or proof that a client loaded them.
