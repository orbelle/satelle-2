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
