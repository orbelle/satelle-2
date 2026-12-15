Kaikaku: the process changes only by applying a reviewed policy revision.

MECHANISM

The applied policy is a commit of the control repository; the ledger records it. Editing or pulling .satelle/
changes nothing live: hooks and gates read the applied revision with git show.

- First apply: a person with role owner runs satelle policy apply REV. Satelle resolves REV to a commit,
  validates that commit against the hub's principal grants (never as a file-only preview), records policy.apply
  and places waiting stories. Until landing is automated, REV must be the tip of the control branch (local or
  origin): merge the branch first, then apply main. The owner names the control branch at the first apply
  (--branch, default main); the ledger keeps it, and a candidate cannot move it with members.self.main.
- A changed workflow takes a higher version. Until migration is built, a workflow with items in flight cannot
  change, and a member with items in flight cannot be removed: finish those items first.
- From then on, until the applied policy has a substrate workflow (one with an apply station), policy apply stays
  the policy writer. Once it has one, policy apply is refused: process changes are items on that workflow
  (change -> review -> apply), judged by the policy in force, never by themselves.
- Migration: a changed workflow increments version and maps stations ([migrate.from.1] stations = {test =
  "code"}). Removing a station items stand on, or changing the prefix of a kind with items, needs a migration.

FORMAT: a substrate workflow (from the kaikaku pack)

~~~toml
# .satelle/satelle.toml
name = "my-repo"

[members.self]
origin = "git@github.com:me/my-repo.git"

[members.self.commands]
land = ".satelle/scripts/land.sh"
~~~

~~~toml
# .satelle/agents.toml
[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]

[agents.grok]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true

[rosters]
constitution = ["grok"]
~~~

~~~toml
# .satelle/gates.toml
[gates]
scope = { kind = "check", builtin = "scope" }
policy-validate = { kind = "check", builtin = "policy-validate" }
migration-preview = { kind = "check", builtin = "migration-preview" }
weakening = { kind = "check", builtin = "weakening" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer" }
~~~

~~~toml
# .satelle/workflows/substrate.toml
name = "substrate"
kind = "process"
prefix = "prc"
version = 1
start = "change"

[stations.change]
role = "developer"
agent = "claude"
skill = "substrate"
worktree = true
scope.write = [".satelle/**"]
scope.deny = [".satelle/runtime/**"]
gates = ["scope", "policy-validate", "migration-preview", "weakening"]
return = "change"
rounds = 3
next = "review"

[stations.review]
gates = ["constitution", "process-approve"]
return = "change"
rounds = 2
next = "apply"

[stations.apply]
action = "apply"
command = "land"
next = "done"

[stations.done]
terminal = true
~~~

EXAMPLE

    satelle principal add claude --kind agent --roles developer
    satelle principal add grok --kind agent --roles reviewer
    satelle validate --rev satelle/setup --plan
    satelle policy apply main          # a person; prints the revision and the stories it placed

DIAGNOSTICS

policy apply refuses: a revision with validation errors (exit 2), a revision that is not the main tip, an actor
who is not a person with role owner, a kind prefix that changes under existing items or that items of another kind
carry, a changed workflow at the same version, a change under items in flight, a removed member or station under
an item, and any apply once a substrate workflow is applied. validate itself refuses a prefix that is not three
lowercase letters, two prefixes for one kind, a request prefix other than req, and two kinds sharing a prefix
(stories keep sto unless a workflow redeclares kind story). Advisory no-process-route until a workflow writes
.satelle/ and passes policy-validate before an apply station, and jidoka.correction names a workflow.
