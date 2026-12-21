Kaikaku: the process changes only by applying a reviewed policy revision.

MECHANISM

The applied policy is a commit of the control repository; the ledger records it. Editing or pulling .satelle/
changes nothing live: hooks and gates read the applied revision with git show.

- First apply: a person with role owner runs satelle policy apply REV. Satelle resolves REV to a commit,
  validates that commit against the hub's principal grants (never as a file-only preview), records policy.apply
  and places waiting stories. Until landing is automated, REV must be the tip of the control branch (local or
  origin): merge the branch first, then apply main. The owner names the control branch at the first apply
  (--branch, default main); the ledger keeps it, and a candidate cannot move it with members.self.main.
- A changed workflow takes a higher version. A member with items in flight cannot be removed, and a command an
  in-flight item's workflow needs cannot be dropped: finish those items first.
- From then on, until the applied policy has a substrate workflow (one with an apply station), policy apply stays
  the policy writer. Once it has one, a person running policy apply with no item is refused: process changes are
  items on that workflow (intake -> propose -> validate -> review -> land -> apply). The apply station's declared action is
  satelle policy apply of the merged control-branch tip. It is judged by the policy in force. A land station
  declaring action = "land" (outside a train, followed by the apply station) is the primary's: at each sweep it
  lands the stories waiting there one at a time in queue order, running the member's land command as satelle land
  does and recording the landed tip with the command's output (item.land). Before and after the command it fetches
  the control branch: a reviewed revision already on it is recorded as landed without running the command again,
  and the command is not run when the control branch's .satelle tree changed since the reviewed revision's base, a
  refusal. It renews its primary lease just before the command and runs nothing once fenced. A refusal returns the
  story along the station's return within its rounds with a finding naming it, and holds it naming the refusal
  otherwise. At a
  land station without that action, a person with role owner lands, or an agent principal with role
  orchestrator for an item that passed every gate and that it did not perform or review: satelle land ITEM. Any
  other agent is refused.
- The apply station acts by itself: at each sweep the primary fetches the control branch and takes its tip. The
  stories waiting at apply whose landed commit that tip contains are carried by one pending apply of the tip
  (policy.pending, naming them as items), which applies when clear like any other; when it applies, each moves
  to done naming the applied revision. A story landing while that apply is pending moves it to the new tip
  (policy.pending.moved) instead of recording a second one. The tip is checked as satelle validate checks it
  first: when it fails, no apply is recorded and the stories at apply wait naming the validation errors. A story
  whose landing the tip does not yet contain waits naming that landing. An orchestrator or owner may still
  apply through one item with SATELLE_ITEM=ITEM satelle policy apply REV --when-clear.
- Weakening: the validate station's weakening check compares, per station of every workflow, the applied
  policy's gate sets and modes with the revision's, and reports each gate removed (also when its station is
  still declared but no longer on the workflow's route), weakened (another command or builtin, a wider scope,
  fewer field predicates, a looser kind shape for a shape = true gate, a lower panel, another roster, role or
  skill) or demoted
  (enforce to observe) with workflow, station and gate. A constitution file (.satelle/constitution.md or
  .satelle/members/<member>/constitution.md) the revision adds, changes or removes is reported too, as
  constitution-changed with the file: it frames every agent, so it never changes on one reviewer's word. It
  passes with that report as evidence: weakening is a review matter. When it has findings, the review station's approval needs a second reviewer, a different agent
  also of another family than the author's, and the item does not advance on one approval (from round 2 a vote
  whose every finding is unchanged counts as approving, as the panel counts it) (satelle validate
  --plan lists second-approval on that station, naming the constitution rule). The constitution judge
  (skill constitution-review, rubric id contradicts-constitution) judges by the constitution in force, the
  applied policy's, carried in its prompt; a constitution in the diff is the proposal under review.
- Migration: a changed workflow increments version and may map stations ([migrate.from.1] stations = {plan =
  "design"}). Removing or renaming a station items stand on, with no map, stays refused and nothing is written.
  With a map, the items move and their leases are fenced in the same transaction as the policy. Changing the
  prefix of a kind with items stays refused.
- Applying when clear: a story presented and waiting on its gates under the applied policy would be stranded by
  a new one, so a plain policy apply then refuses and names --when-clear. satelle policy apply REV --when-clear,
  or the apply station, compares the revision with the applied policy: a station is changed when it, its
  workflow's mode or one of its gates differs (a gate's definition, the member command it runs, or the kind
  shapes a fields gate reads); a scope gate changes with any station of its workflow, and a judge, approval or
  assess gate, a check whose command runs the policy's {scripts}, or a builtin that reads the policy
  (weakening, policy-validate, migration-preview) with every apply, since the skills, constitution, pool and
  scripts it reads are not in the ledger. With no story due a gate run at a changed station it
  applies at once; otherwise it records policy.pending naming the revision, the changed stations and gates and
  the stories it waits for, returns at once and applies nothing. While it is pending only gate runs and reviews at a changed station are
  paused; every other gate run goes on, and sessions start at agent stations as without it. The driver applies
  the revision (by satelle, with waited_ms and requested_by) in the first sweep in which no gate run or review
  at a changed station is in flight, whether or not other runs or reviews are: each gate host named for a changed
  station reports the pending apply and the gate runs it has in flight with its driver.report, and the driver
  waits for that report and for those runs; the result of a run at an
  unchanged station still in flight is recorded when it ends. The paused stories are re-presented
  under the new policy and their gates run then. No candidate opens while it is pending. A parked or held story
  never blocks the apply. satelle status, satelle show and a repeated satelle policy apply print the pending
  revision, the changed stations and gates, and only the stories whose run at a changed station may still be in
  flight: due there since before the apply was recorded and not yet paused, or reported in flight by a gate host. Past [driver] apply_wait (default
  10m) the driver records one andon.apply_overdue naming them, status shows the apply overdue, and it keeps
  waiting; an owner withdraws the pending apply with satelle policy apply --cancel [--why REASON]
  (policy.pending.cancel) and gate runs resume. A source that cannot be read leaves it pending for the next
  sweep; only a revision the apply refuses (or one already applied) drops it, with the reason. The driver that
  applies is the one holding the driver lease, a joined serve as much as a local one: it reads the revision from
  its control checkout, fetching it from origin first when the checkout lacks it or its main tip is behind, and
  a joined serve uploads that policy to the hub with policy.apply-pending (command set 5). A revision it cannot
  fetch keeps the apply waiting, named in the log and in the overdue andon. An apply that cannot complete (the
  hub refuses policy.apply-pending because it serves an older command set, the source cannot be read, or the
  revision cannot be fetched) pauses no gate run, so it never holds up the stories that would repair it: the
  driver raises one andon request naming the cause and its repair (through policy.apply-stalled, command set 7,
  which no cap on open requests refuses; to an older hub it asks as any request), and another when the cause
  turns from the hub to the application or back, every story at apply waits naming the cause,
  and each sweep the driver reads the hub's command set from /v1/hub and retries the apply once no gate run it
  changes is in flight. Every gate host reads the same: it pauses no gate run while the hub refuses the command
  or while the latest such andon names an application that fails, and reads the hub at most once in 30 seconds.
  A hub that cannot be read keeps a refused apply stalled.
  Once the hub accepts the command, the apply pauses the changed gate runs again and proceeds as above; a wait
  for a gate host's run in flight is a wait, not a stall. The pending apply is bound to the
  policy it was requested with (its process digest, and its uploaded tree when it was requested through a hub):
  an upload of another tree or a source that loads another policy for that revision keeps it waiting and applies
  nothing. The other hosts fetch the applied revision at their next sweep and run gates under it.

- Generated harness files: .claude/settings.json and .satelle/harness/claude.manifest are generated from the
  policy and tracked, so they belong to the change that changes the policy. The order of a policy change is:
  edit policy, install, validate, commit, merge, apply. In the process story's worktree: edit .satelle/, run
  satelle install --harness claude (it writes the two files there, from the worktree's policy, never in the
  control checkout), satelle validate, and commit the files with the policy; the story merges; then satelle
  policy apply records the merged revision. validate exits non-zero on harness drift (committed files that
  differ from what the tree's policy generates), naming each file and "run satelle install --harness claude and
  commit". policy apply writes neither file in the control checkout, so git pull and git merge --ff-only keep
  working there; at a drifted revision it refuses before the ledger or any file changes, names the files and
  says a process story must commit them. Stale tracked files, such as a blank install's manifest at a new
  factory's first apply, are not rewritten either: apply reports them stale and names this route, so nothing is
  left that only a push to main could commit. Review accepts the process story: a .claude/settings.json that
  differs from the applied revision's passes the review wiring check when both files are exactly what the
  candidate's own policy generates and its other settings are unchanged; otherwise the wait names the file and
  the first differing rule. The reviewer still runs under the applied revision's rules, never the candidate's.
  The files carry no host path and no checkout remote (rules are chosen with members.self's declared origin), so
  every host generates the same bytes; host paths live only in ignored files such as the runtime hook-binary pin.

- Risk by default: the substrate workflow assesses a process story at its intake station (gate risk, skill
  riskelle) and returns one rated high to be split without asking a person; its validate station runs the riskelle
  check beside scope, validate and weakening, and process-approve uses skill approve with the same two levels,
  normal and high, and actions as delivery (satelle help jidoka, RISK BY DEFAULT). A weakening finding still needs
  its second approval at either level. To remove the check, drop riskelle from validate's gates and from gates.toml
  (and the riskelle command). To remove the assessment, remove the intake station and set start = "propose", at a
  new workflow version that maps intake = "propose": an intake left with no gates is never run and strands every
  process story there. Both are process items.

FORMAT: a substrate workflow (from the kaikaku pack)

~~~toml
# .satelle/satelle.toml
name = "my-repo"

[members.self]
origin = "git@github.com:me/my-repo.git"

[members.self.commands]
validate = "satelle validate --rev HEAD"
land = "sh {scripts}/land.sh"
riskelle = "sh {scripts}/riskelle-score.sh"

[jidoka]
repeat = 2
window = "14d"
correction = "substrate"
~~~

~~~toml
# .satelle/agents.toml
[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]

[agents.grok]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true

[rosters]
constitution = ["grok"]
risk = ["grok"]
~~~

~~~toml
# .satelle/gates.toml
[gates]
scope = { kind = "check", builtin = "scope" }
risk = { kind = "assess", skill = "riskelle", roster = "risk", panel = 1, mode = "enforce" }
validate = { kind = "check", command = "validate" }
weakening = { kind = "check", builtin = "weakening" }
riskelle = { kind = "check", command = "riskelle", mode = "enforce", report = "whole" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer", skill = "approve" }
~~~

~~~toml
# .satelle/requests.toml
[policies]
risk-approval = { mode = "approval", role = "operator", version = 1 }
~~~

~~~toml
# .satelle/workflows/substrate.toml
name = "substrate"
kind = "story"
prefix = "sto"
version = 3
start = "intake"

[stations.intake]
gates = ["risk"]
return = "intake"
rounds = 2
next = "propose"

[stations.propose]
role = "developer"
agent = "claude"
skill = "substrate"
worktree = true
scope.write = [".satelle/**", ".claude/settings.json"]
scope.deny = [".satelle/runtime/**", ".satelle/*.local.toml"]
next = "validate"

[stations.validate]
gates = ["scope", "validate", "weakening", "riskelle"]
return = "propose"
rounds = 3
next = "review"

[stations.review]
gates = ["constitution", "process-approve"]
return = "propose"
rounds = 2
next = "land"

[stations.land]
command = "land"
next = "apply"

[stations.apply]
action = "apply"
next = "done"

[stations.done]
terminal = true

[risk.levels.normal]
at_raise = "proceed"
at_approval = "proceed"

[risk.levels.high]
at_raise = "return"
at_approval = "andon"
request = "risk-approval"

[migrate.from.2]
stations = { propose = "propose", validate = "validate", review = "review", land = "land", apply = "apply" }
~~~

COMPATIBILITY

A kernel release must not stop a factory's process route. A new validation rule that rejects a policy the
previous release accepted is a tightening: it is reported as an advisory naming the release in which it becomes an
error ("ambiguous-selection: ...; an error from release 2.4.0"), so validate, the validate gate and policy apply
still pass and the owner migrates the policy through a process story in time. The kernel's tests hold every
tightening to a later release than the current one, and validate the reference packs and the policy fixtures of
the previous release (policy/testdata/compat/RELEASE) with no error that release did not report. Two checks guard
the factory as well: a kernel candidate's integration gate runs satelle validate --candidate on the applied policy
(satelle help release, A KERNEL CANDIDATE), and satelle serve does not reload onto a build that rejects it (satelle
help workflows, DRIVER SELF-RELOAD). When the applied policy has an error under the running build, satelle status
and satelle factory doctor say so on their first lines (POLICY INVALID) with each diagnostic and its repair.

EXAMPLE

    satelle principal add claude --kind agent --roles developer
    satelle principal add grok --kind agent --roles reviewer
    satelle validate --rev satelle/setup --plan
    satelle policy apply main          # a person; prints the revision and the stories it placed
    satelle policy apply main --when-clear   # stories wait on gates: applies at the first clear sweep

DIAGNOSTICS

policy apply refuses: a revision with validation errors (exit 2), a revision that is not the main tip, an actor
who is not a person with role owner, a kind prefix that changes under existing items or that items of another
kind carry, a changed workflow at the same version, a removed member or a dropped command under an item, a
removed station under an item with no migration map, and a person's apply once a substrate workflow is applied.
Without --when-clear it refuses while a story waits on its gates under the applied policy, naming the story and
--when-clear; with it, or at the apply station, it records a pending apply instead. While one is pending, another
apply of a different revision, or with no flag, is refused until it is applied or cancelled.
After that, only an item at the apply station applies, and only the revision its land station recorded.
At a land station the primary does not perform, a person with role owner lands, or role orchestrator under the
same conditions as above. satelle land ITEM, and the primary at a land station with action = "land", runs the member's
land command from the applied policy (item id as $1 and SATELLE_ITEM; shell-quoted, {sha} and SATELLE_SHA are the
reviewed revision, {main} and SATELLE_MAIN the member's main (members.X.main, default main), {remote} and
SATELLE_REMOTE the remote the release train uses (origin), {base} and SATELLE_BASE the merge base of the reviewed
revision with main, {item} the item id and {branch} and SATELLE_BRANCH story/ITEM; {scripts} and SATELLE_SCRIPTS
name a private copy of the applied revision's .satelle/scripts, read from Git and never from the working tree, so an
uncommitted or checked-out edit to a script never runs; a symlink or a path leaving the directory refuses the
command; the copy is removed afterwards) and records the first control-branch tip (local, else origin's, so a land
command that pushes to the remote lands too) of which the reviewed revision is an ancestor, when both have the same
.satelle tree; otherwise satelle land refuses and records nothing, and the primary records the refusal. satelle policy apply
with SATELLE_ITEM then applies that tip. An agent is refused at both stations. A driver lease still passes
SATELLE_ITEM and SATELLE_EPOCH. The item then leaves the station. validate itself
refuses a prefix that is not three lowercase letters, two prefixes for one kind, a request prefix other than
req, and two kinds sharing a prefix (stories keep sto unless a workflow redeclares kind story). Error
ungated-apply: an apply station is reachable from the start without a policy-validate check and a review gate.
Land placeholders, the same for satelle land and the release train: {sha} {main} {remote} {base} {item} {branch} {scripts}.
satelle validate errors on any other {name} a land or post-land command names, naming the placeholder and the member.
Advisory no-process-route until a workflow writes .satelle/ and passes policy-validate (a check whose command
is satelle validate, or the policy-validate builtin) before an apply station, and jidoka.correction names a
workflow.
