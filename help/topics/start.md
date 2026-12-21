Turn a blank install into a working, governed repository.

Satelle is a kernel for running coding agents in Git under two ideas:

- Jidoka: stop abnormal work at its source. A failed gate, a scope breach or a fault holds only the item it
  concerns, with evidence; a fault that repeats opens a correction to the process.
- Kaikaku: change the process as governed work. Workflows, gates and skills are tracked files under .satelle/,
  and they change only by applying a reviewed revision, never by editing them in place.

The binary ships no process. Everything that names one (workflows, stations, gates, skills, agents, rosters,
request policies) is substrate you write under .satelle/ and own.

INSTALL

A host needs no source checkout or toolchain. On Linux or macOS (amd64 or arm64), with curl or wget:

  curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh

It downloads the binary for this OS and architecture from the latest release, verifies it against the release's
SHA256SUMS (a mismatch, an unsupported platform or a failed download exits non-zero and installs nothing), installs
it with the release's upgrade guard beside it as satelle-upgrade-guard (verified the same way, so satelle service
install writes a guarded unit) and prints the installed version, commit and path. satelle version on a release build ends in "release"; a
make build ends in "dev".

Coexistence with Satelle 1.x: when satelle on PATH reports 1.x, install.sh leaves that file untouched and installs
Satelle 2 as satelle-2 in the same directory; use it as satelle-2 (for example satelle-2 help start). With no satelle
on PATH, or one that reports 2.x, it installs or replaces satelle and keeps the replaced file as satelle.prev.
satelle-2 install --harness claude pins that file for the hooks, and satelle-2 serve gives its sessions that file as
SATELLE_BIN and as the first satelle on PATH, so nothing falls back to the 1.x satelle. Installed beside 1.x, it
prints the next step: satelle-2 migrate host --plan (MOVING FROM SATELLE 1.x).

Pin a version, name or directory by setting, in front of sh: SATELLE_VERSION=2.2.0 (a release), SATELLE_INSTALL_NAME
and SATELLE_INSTALL_DIR. For example:

  curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | SATELLE_VERSION=2.2.0 sh

VERSIONS AND UPDATES

Every landing of main is a version: .version holds MAJOR.MINOR (2.1) and the patch is the number of first-parent
commits on main since tag vMAJOR.MINOR.0, computed when the binary is built, so no commit ever changes a version. A
build of a commit that is not on main reports MAJOR.MINOR.N-dev. A person raises the major or minor by editing .version
and tagging the line's first commit. A release is published for every landed train: the release train's publish
station dispatches the release workflow for the landed commit, tagged with its version (satelle help release).

An installed release build updates itself; a build from source never does:

  satelle update --check          installed, latest and how many versions behind (exit 1 when behind); changes nothing
  satelle update                  download the latest release, verify SHA256SUMS, self-test it, replace the file
                                  keeping the old one as NAME.prev, install the release's satelle-upgrade-guard
                                  beside it (the old guard kept as satelle-upgrade-guard.prev), and print both versions
  satelle update --to 2.1.90      pin: install that published version
  satelle update --rollback       restore NAME.prev

satelle update, satelle version and satelle help never open the ledger, so they work in a factory whose ledger a
newer satelle wrote. Every other command refuses that ledger, changes nothing and exits 2: its first line says a newer
satelle wrote the ledger, names this build's version and gives the repair, satelle update; the store's own error
follows on the next line.

satelle status and satelle doctor say when the installed release is behind, naming both
versions and satelle update; the latest version is cached for an hour and a refresh waits at most 2 seconds. With
[driver] update = "release" in the host's .satelle/host.local.toml (update_every, default 15m, how often it looks),
satelle serve updates itself between sweeps by the same steps, records driver.updated with the old and new version
and re-executes in place without stopping a running session; without the key it never updates itself. A failed
download or self-test keeps the installed build and records driver.update-failed once per release. At start and after
an update serve re-pins hooks whose .satelle/runtime/hook-binary names an older binary to its own and records
hook.repinned; satelle status names each host whose serve or hooks run a build older than the latest release, both
versions and the repair.
[driver] max_parallel in host.local.toml lowers the policy's max_parallel for that host only (0 starts no agent
session there; as primary it still runs gates, reviews and the train); a value above the policy's is refused by
satelle validate and satelle serve, naming both. satelle status lists each host's sessions against its own limit.
[driver] pressure in host.local.toml sets that host's CPU and IO pressure limits (percent, PSI some avg60) in
place of the policy's [driver] pressure; satelle status names a host over one as the constraint.
satelle update names each satelle serve running on this host and the step that moves it onto the updated binary; a
serve started from that binary reloads onto it by itself (satelle help release, A PUBLISHED RELEASE AND THE DRIVER).

MECHANISM

1. satelle init (done once by a person) writes .satelle/satelle.toml, .satelle/.gitignore and this machine's
   ledger under .satelle/runtime/, recording the person as principal with roles owner, operator and intake.
   Mode is observe: Satelle records what it would refuse and refuses nothing.
2. You (the agent) write the process files on a branch: satelle.toml members and commands, agents.toml,
   gates.toml, requests.toml and workflows/<name>.toml. Prefer the reference shape below: a delivery
   workflow whose writing station is followed by a scope check and a named test, then a judge of another
   model family, with every gated station returning to the writer within rounds.
3. Principals and roles are trust, held by the hub and granted by the owner, never written in a file: each agent
   a station names needs its role (here: satelle principal add claude --kind agent --roles developer). init already
   gave the owner owner, operator and intake and mapped them to their OS user: do not re-add the owner. A person
   re-granted with satelle principal add keeps the OS user it had unless --os-user names another; give --os-user
   when adding a second person (the OS user is how a command finds who runs it, without -actor).
4. satelle validate --rev HEAD --plan checks the committed files exactly as they would apply, against the hub's
   grants. Fix every error. Read every advisory: each names a missing Jidoka or Kaikaku property (DIAGNOSTICS).
5. The person merges the branch into main and runs satelle policy apply main. Until landing is automated, only
   the tip of the control branch (local or origin) is accepted: main, or the branch the owner names with --branch
   at the first apply; later applies keep the recorded branch. Apply records the policy revision in the ledger and places
   waiting stories at their workflow's start station.
6. Stories are raised with satelle story new FILE (satelle help stories).

FORMAT: the smallest complete policy

~~~toml
# .satelle/satelle.toml
name = "my-repo"
mode = "observe"

[members.self]
origin = "git@github.com:me/my-repo.git"
default_workflow = "delivery"

[members.self.commands]
test = "go test ./..."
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
code-review = ["grok"]
~~~

~~~toml
# .satelle/gates.toml
[gates]
scope = { kind = "check", builtin = "scope" }
unit = { kind = "check", command = "test", timeout = "15m" }
cold-review = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all" }
~~~

~~~toml
# .satelle/workflows/delivery.toml
name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
review = { gates = ["unit", "cold-review"], return = "code", rounds = 3, next = "done", category = "test" }
done = { terminal = true, category = "release" }

[stations.code]
category = "code"
role = "developer"
agent = "claude"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**", ".claude/**"]
commands = ["test"]
gates = ["scope"]
return = "code"
rounds = 3
next = "review"
~~~

EXAMPLE SESSION

    satelle help workflows                 # the station keys
    # the owner grants the role the code station needs first (an agent cannot grant roles):
    satelle principal add claude --kind agent --roles developer
    satelle validate --plan                # the working tree, with the hub's grants
    # an advisory the owner accepts once (recorded with who and why) stops repeating on validate and apply:
    satelle advisory accept 'no-andon@.satelle/requests.toml:policies' --why "no agent asks for decisions yet"
    git switch -c satelle/setup && git add .satelle && git commit -m "Add delivery policy"
    satelle validate --rev HEAD --plan     # exactly what apply would read
    # the person merges satelle/setup into main (here by hand), then applies it:
    git switch main && git merge --ff-only satelle/setup
    satelle policy apply main

DIAGNOSTICS

Errors stop apply. Advisories steer toward Jidoka and Kaikaku; the example above still gets three of them:
no-process-route (nothing may change .satelle/ through policy-validate and an apply station: add a kaikaku
substrate workflow, satelle help kaikaku), no-andon (no request policy: satelle help andon) and no-constitution
(no .satelle/constitution.md telling agents what the repository is: satelle help constitution).

A claude agent launched headless (-p) needs --permission-mode auto (or bypassPermissions): in acceptEdits, default,
plan or no mode at all no one can approve a command, so its sessions cannot run git add, satelle commit or the
station's checks. satelle validate reports that launch as the advisory headless-permission-mode, naming the agent and
the mode, and satelle factory doctor --agents reports it against each station that dispatches the agent. The repair is
the launch above: --permission-mode auto with --output-format stream-json --verbose and --settings {settings}.

FIRST HOST OF A FACTORY WHOSE SUBSTRATE IS ALREADY TRACKED

A factory whose Satelle 2 substrate was written and reviewed before any ledger existed (moved from Satelle 1.x, or
authored on a branch and merged) has no ledger anywhere yet. Plain satelle init in its clone changes nothing and points
to satelle factory setup, which an agent or a person runs: every step comes from what the repository declares. The
roles to grant are a table in satelle.toml, one entry per principal with its kind (agent or person) and roles:

    [principals.claude]
    kind = "agent"
    roles = ["developer"]

    [principals.gemini]
    kind = "agent"
    roles = ["reviewer"]

satelle validate checks it (a plain name, a known kind, each role one the kernel requires or a station, gate or
request policy names, no os_user on an agent, owner held by no declared principal), and a change to it is a process
change: the weakening check reports it, so its approval needs a second reviewer. In the control checkout, in this order:

    git clone ORIGIN FACTORY && cd FACTORY   # the control repository, substrate committed on main
    satelle validate --rev HEAD             # the substrate is valid as committed
    satelle factory setup                   # one line per step: ledger, principals, policy, members, harness, doctor
    satelle factory doctor                  # every check passes before this host claims a story

Each step prints STEP: RESULT: DETAIL (done, already done, needs a person, to commit, skipped or failed). The ledger is
created from the substrate at the control branch; its owner is the person the host's git identity names (git config
user.name, lower-cased letters and digits; the OS user when git names none) and its init event records, as run_by,
which principal ran setup (the driver session's agent, the claude session's agent, or the owner). No agent principal
ever receives owner. The declared principals are granted by the owner, the control branch's tip is applied (the first
apply only; a later tip is the owner's satelle policy apply main), members are mapped or cloned and the harness rules
installed. Regenerated harness files that differ from the tracked ones are named with the branch-and-pull-request
command that commits them; setup never pushes to the control branch. Run again, it reports each finished step as
already done and exits 0. satelle init --first-ledger still creates the ledger alone, for a person who wants each step
by hand. Neither creates a second ledger where the factory has one (runtime/ here or in the main worktree, a joined
hub).

MOVING FROM SATELLE 1.x

A Satelle 1.x .satelle/ (its satelle.toml has [workflows], [hook], [board] or [repo] and no name) is not a Satelle 2
install. satelle init and satelle factory setup refuse it (exit 2) and satelle factory doctor fails (exit 1); each
changes nothing, lists the 1.x .satelle/ and the 1.x hook files it finds among .claude/settings.json, .grok/,
.cursor/ and .agents/, and says the repository awaits migration.

Moving to Satelle 2 is three steps: update the host, port each factory's process, then carry its items.

    satelle-2 migrate host --plan    # 1.x binaries, services, global hook entries, caches, state, checkouts with 1.x hooks
    satelle-2 migrate host           # satelle is Satelle 2 from here on
    satelle migrate repo --plan      # in each factory: the open 1.x stories it carries; no process file
    satelle migrate repo             # raises them into the inbox unconfirmed (drafts in .satelle/runtime until a policy is applied)

migrate host archives whatever the 1.x ledgers' sync state, and groups them: synced, ahead or behind their store (with
the 1.x command that syncs each from the archive), unreadable, Satelle 2 factories left as they are, and orphaned. It
stops and removes the 1.x user services, removes only the 1.x entries from the global
agent settings (a backup goes to the archive), deletes the 1.x caches, moves the 1.x binaries to the archive and
installs Satelle 2 as satelle, and moves ~/.satelle to ~/.local/share/satelle/1x-archive/STAMP/ (never deleted). A
checkout still carrying 1.x hooks gets stubs that allow every action and print satelle migrate repo --plan; satelle
factory doctor reports it as awaiting migration (check v1).

The process is ported by an agent, not converted by a command: it reviews the 1.x .satelle (workflows, queues,
skills, principles, scripts) against the Satelle 2 substrate (satelle help workflows), writes the factory's own Satelle 2
process, removes the 1.x files and hooks, and the owner lands and applies it (satelle init --first-ledger, the grants,
satelle policy apply). satelle migrate repo is input tooling only: it reads the factory's 1.x ledger, from
~/.satelle or the archive migrate host recorded, and raises each open 1.x story into the inbox unconfirmed, carrying
its 1.x id, status and history; satelle story confirm ID queues it. Run again, it raises nothing twice. Before a
policy is applied it writes the drafts under .satelle/runtime/migrate/1x-stories/ instead.

By hand instead, in this order:

    satelle factory doctor                  # lists what to archive or remove
    mv .satelle ../REPO-satelle-1x && git rm -r -q --cached .satelle   # archive outside the repository; history keeps it
    git rm .grok/hooks/satelle.json .cursor/hooks.json .agents/hooks.json   # the 1.x hook files it listed
    # edit the "satelle hook ... --harness" entries out of .claude/settings.json, then commit
    # write the Satelle 2 substrate on a branch (MECHANISM 2 and 4, satelle validate --rev HEAD) and merge it to main
    satelle factory setup                   # the first ledger and every step after it (above)

With no Satelle 2 substrate to bring, run plain satelle init after the archive instead (a new factory, MECHANISM 1).
While satelle on PATH is still 1.x, satelle factory doctor's binary check warns which commands would reach it (the
harness hooks without a pin, check gates whose member command runs satelle) and what pins them: satelle install
--harness claude --binary PATH, and Satelle 2 named by absolute path in those commands or first on satelle serve's PATH.

WHERE MEMBER COMMANDS GO

In one repository the member commands (test, vet, pr, ...) go under members.self. In a factory, stories sit on a
member of their own: declare the commands under that member, the one with default_workflow. satelle install
--harness claude derives permissions from the commands of every member a workflow places stories on, and satelle
validate reports a station command none of them declares. A member command reaches the applied policy's scripts as
{scripts} (shell-quoted) or SATELLE_SCRIPTS: a private copy of .satelle/scripts at the applied revision, so it works
from a member checkout without .satelle/ and on any joined machine.

STATUS IN THIS BUILD

Built: init (and init --first-ledger), validate, policy apply, story (template, new, list, done), principal add, advisory accept, version,
install/uninstall (claude), doctor, member add, open, commit, push, done, status (human frame, --json, --raw,
--observe), classify, tui, help, hub (serve, token, seed, join), sync/pull, check/judge/approval gates (satelle
judge and via satelle serve), ask/answer (unscreened), fault (repeat-fault corrections), land, the driver
(satelle serve), its update of a story branch with main before review (action = "rebase"; satelle help
workflows) and the release train it drives (stations with action = "select", "merge", "isolate" or "land";
satelle help release), and service install/restart/status/uninstall (a systemd user unit per factory that keeps
its serve running; Linux only so far).
Not yet built: word gates, launched Andon screener, grok/pi/cursor harness hooks,
satelle work (kernel loop), resume, cancel, escape, and the agent command run.
An agent station with worktree = false (e.g. plan with outputs = ["plan"]) is built: its session reads a detached
checkout of the member's main at a recorded revision, writes nothing there (rule read-only-checkout), attaches its
records with satelle attach and presents them with satelle done, no revision and no story branch.
Station types not built in this build (validate reports an error for the first two):
- Declared outputs on a station that is not an agent station without a worktree: only satelle attach presents them.
- action = "rebase" with a command (e.g. pr = { action = "rebase", command = "pr" }): PR open/update is not built yet; the
  driver's rebase itself is built (it merges the member's main into the story branch before review; satelle help
  workflows).
- wait = "..." (e.g. approved = { wait = "candidate" }): the item waits there until something moves it; a release
  train's select station takes the items waiting at the station it names (satelle help release).
