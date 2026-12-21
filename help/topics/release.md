Trains: approved items held, merged as one candidate, tested after the merge, landed locally on main.

MECHANISM

A train is not a special feature: it is one run of a contained, repeatable workflow (a task, in Satelle 1 terms) whose
stations perform declared actions instead of agent work. Nothing in the kernel or the driver names a release, a batch, a
station or a branch; any workflow may compose the same actions. satelle serve drives them beside the agent stations:

    select   the start station gathers items waiting at another workflow's station (select = { kind, workflow,
             station, min, max, max_wait }), oldest arrival first. select.workflow names that supplying workflow: only
             its items are selected, and the ledger refuses an item of any other. It must be a declared workflow of
             select.kind declaring select.station and every extract station of the train. Leave it out only when
             exactly one workflow of select.kind declares select.station; with more, satelle validate reports the
             rule as the ambiguous-selection advisory, an error from the release it names (satelle help kaikaku,
             COMPATIBILITY), since an unrelated workflow sharing a station name would feed the train. A
             candidate opens when min are waiting, when the oldest has waited max_wait, or at once to replace a
             held candidate. One unfinished candidate exists per member main: the
             ledger (the hub, when the factory is joined) refuses a second, so one machine holds the train at a time.
    merge    in a candidate worktree of its own (members.local.toml worktrees/ITEM), from the freshly fetched member main,
             merges each item's approved revision in arrival order (merge --no-ff), pushes the build to a ref of its
             own, KIND/ITEM-REVISION (derived by the ledger, never named by a caller, never moved or forced once
             pushed), so any machine can resume, and records the base, the revision, the ref and the members. An item
             that conflicts, or whose revision cannot be fetched, is extracted at once (no round counted).
             Before it builds, every commit on the member main must be reachable from a recorded landing: the
             train's last landing, a revision recorded by story close --landed, story done or story cancel
             --landed-at, or a main a person accepted. A commit none of them reaches is an untraceable change: the
             candidate is held (or waits, where a risk level's at_approval is andon) and one request asks the
             owner at once, naming the member, the commits and the act that accepts them (satelle unpark
             CANDIDATE); no second request is raised for the same main.
    gates    the station's check gates run on the candidate revision exactly as on a story, each in a fresh detached
             checkout of the member checkout under the driver's temp directory ($TMPDIR/satelle-check-*/tree, removed
             when the gate ends); the evidence names the candidate revision, its base, each member's revision and the
             applied policy revision. Kind and mode are the applied policy's. Only an enforced pass counts: a gate on a train station that is not enforce
             holds the candidate (gate-failed when it rejected, with would_refuse recorded; not-enforced when it
             passed), whatever the repository mode, so a candidate never lands on gates that do not bind.
    isolate  an enforced failure on a candidate of one item returns that item; on more, the driver rebuilds the
             candidate without one item at a time and reruns the gates. Exactly one passing rebuild names the culprit:
             it returns to the declared extract station with the failing output as its finding (satelle show ITEM)
             and the rest are rebuilt, retested and continue. When every rebuild without one item fails, the driver
             rebuilds each item alone on the candidate's base: every item whose rebuild alone fails is extracted in
             turn, its findings naming the tests that failed in it, and the rest are rebuilt, retested and continue.
             A failure every rebuild alone shows holds the candidate with cause base (the base is the cause, no
             item is extracted); every item passing alone (an interaction), or several passing rebuilds without one
             item (ambiguous), holds the candidate with the probe evidence. satelle show lists each probe with the
             tests that failed in it. rounds bounds the extractions before the candidate holds; the extractions of
             one isolation count as one round. A candidate whose
             last story is extracted (a conflict or a failing check) carries nothing and closes: it ends cancelled
             with train.emptied naming the reason and the extracted stories, and its lease and its member's train
             lock are released in the same step, so the next candidate opens or a held one unparks at once; an
             extracted story approved again rides a new candidate, never the closed one. Each probe's gates
             queue for the gate slot with the train's priority, under a key naming the candidate's failed revision and
             the story the probe leaves out or builds alone, so a probe that gives up after the queue wait keeps its ticket and place
             for the next sweep; while it is away no story check passes it (it waits behind the kept place), and the
             places of the probes still to run are reserved before the first runs and renewed while an earlier probe
             runs, however long its check takes, so no story check takes the slot between two probes. Each probe's
             gate results are recorded as it finishes (gate.probe, with their evidence) and the next probe or the
             extraction follows in the same sweep; a later sweep resumes after the probes already recorded. A probe
             that has waited longer than its gates' timeout with no result records one andon-class train.starved
             event naming the slot's holder; satelle status shows the candidate starved (not running) and satelle
             show CANDIDATE names the probe, the story it rebuilds without and how long it has waited.
    land     runs the member's declared land command once every gate passed, enforced, on this exact revision (the
             LAND CONTRACT below says what it is given and what it must do), then records every item done with the
             landed revision and removes its story branch (only at its approved revision), worktree and the
             candidate's own refs (each only at the revision it was pushed for). A member's main is never deleted.
    run      a post-land station after land runs the member's declared command once the candidate has landed (POST-LAND
             COMMANDS below): rebuilding the binary that drives the factory, publishing, notifying. Its stories are
             already done; a failure holds the candidate and never reverts or un-lands anything.

Every step is a fenced ledger record under the candidate's lease, so a driver killed anywhere resumes from the ledger:
mid-merge or mid-test the work is redone; between push and record the next driver sees origin main already holding the
candidate revision and records the landing as repaired, without pushing again. No pull request is required, no GitHub
check is waited for and Satelle merges nothing through the forge; a pull request a pack opens is a record only, but the
forge may still mark it merged when the land push reaches its head (see DRIVER IDENTITY AND THE FORGE).

DRIVER IDENTITY AND THE FORGE

Git identity. Every commit the driver makes itself (each merge --no-ff of a candidate) is authored and committed as
the [driver] git_name and git_email of .satelle/satelle.toml, or Satelle <satelle@localhost> when neither is declared,
never as the host's git config user.name and user.email: an automated landing is not attributed to a person in Git
history. Declare both or neither; satelle validate errors on one alone, a blank value, a name or email with angle
brackets or control characters, or an email without user@domain. Commits agents make in story worktrees keep their
own identity.

Forge attribution. A forge (GitHub, for one) marks an open pull request merged on its own when the pull request's head
commit reaches main, and shows it merged by the account whose credential pushed: here the land command's git push. Run
with a person's credential, the land push makes the forge show that person as having merged every pull request whose
head the candidate carries, although the driver tested and landed it. Separate forge attribution needs a driver/bot
credential (a bot account or a GitHub App token) for the PR and land commands: the command that opens pull requests and
the member's land command (for example a credential helper or GH_TOKEN set in the land command's environment); Satelle
provisions no such credential. Pull requests the driver opens for a story should take the story title (satelle show
ITEM), not the last commit subject (what gh pr create --fill takes), which after rework is often a fix-up.

FORMAT (the release-train pack's workflow; the items it selects come from a workflow with a wait station)

    # .satelle/workflows/delivery.toml (excerpt): stories wait here for a candidate
    approved = { wait = "candidate", next = "done" }

    # .satelle/workflows/release.toml
    name = "release"
    kind = "candidate"
    prefix = "cnd"
    start = "approved-prs"
    [stations]
    approved-prs      = { action = "select", select = { kind = "story", workflow = "delivery", station = "approved", min = 1, max = 5, max_wait = "2h" }, lock = "member", next = "merge-candidate" }
    merge-candidate   = { action = "merge", extract = "code", next = "integration-tests" }
    integration-tests = { gates = ["integration"], action = "isolate", extract = "code", return = "merge-candidate", rounds = 3, next = "release" }
    release           = { action = "land", command = "land", return = "merge-candidate", rounds = 2, next = "publish" }
    publish           = { action = "run", command = "publish", rounds = 2, next = "done" }
    done              = { terminal = true }

    # .satelle/satelle.toml
    [members.self.commands]
    integration = "go test ./..."
    land = "sh {scripts}/land.sh {sha} {main} {remote}"
    publish = "sh {scripts}/publish.sh {sha} {main}"
    [driver]
    git_name = "Satelle"                   # the driver's merge commits' author and committer (both or neither;
    git_email = "satelle@example.com"      # default Satelle <satelle@localhost>, never the host's git config)

POST-LAND COMMANDS

A train workflow may declare stations after its land station whose action is run: generic substrate, not compiled-in
process. Nothing in the kernel or the driver names the command, the member or what it builds.

    release = { action = "land", command = "land", return = "merge-candidate", rounds = 2, next = "rebuild" }
    rebuild = { action = "run", command = "rebuild", rounds = 2, next = "done" }
    done    = { terminal = true }

    [members.app]
    needs = ["make"]                       # programs a host must have on its PATH to run the member's commands
    [members.app.env]
    DEPLOY_TARGET = "staging"              # the member's declared environment for its land and post-land commands
    [members.app.commands]
    rebuild = "make build && make -C \"$SATELLE_CHECKOUT\" install"   # any named command; the member must declare it

Validation (satelle validate): run is a built action; command is required and must be a named command the member
declares (a member that lacks it cannot run the workflow); the station must follow the land station on the normal path
(land's next, or another run station's) and be followed by another run station or the terminal station; it takes no
agent, task, skill or worktree, and no gates, return or extract (nothing can be returned after a landing); rounds, when
set, is not negative. A land station's next is the terminal station or a run station.

When the land step succeeds the stories it carried are recorded done at the landed revision first, and the candidate
moves to the run station keeping its lease, so the same pass runs the command: sh -c in a clean detached checkout of
the member at the landed revision (the candidate's worktree under the member's worktree root, reset to {sha}; the
member checkout itself is SATELLE_CHECKOUT), with the land command's placeholders ({sha} is the landed revision,
{main}, {remote}, {base}, {item}, {branch}, {scripts} from the applied policy's Git objects), the member's declared
environment ([members.X.env]) and its SATELLE_* environment (see LAND CONTRACT). A host that lacks a program the
member needs ([members.X] needs) does not run it: the candidate waits at the station (cause programs) and no round
is counted. The output is stored as an evidence blob. Exit 0 records a ran step and moves the candidate to next; at the terminal station the landed stories'
worktrees and branches are cleaned up, once: the driver then records train.cleaned on the candidate, which keeps it
in the active set until then, and no later driver cleans it again. A non-zero exit records a failed step (cause post-land) with the output as
evidence and its last 20 lines in the step's why, which the hold quotes, and is retried on a later sweep; once rounds failures are counted (at the first with no rounds) the
candidate holds. A held post-land candidate keeps its landing: its stories stay done, main is never rolled back, and
satelle unpark ITEM runs the command again at the same station (it never rebuilds). After the landing the ledger
refuses any step but ran, failed, hold and wait. The candidate stays the member's unfinished candidate while its
post-land command runs, so the next candidate opens once it is done or held.

A post-land command that rebuilds the executable satelle serve runs makes the new build take effect only when serve
re-executes itself: "binary" in [driver] reload, as an unset reload has by default (reload = ["binary"] also does,
reload = [] does not; satelle help workflows, DRIVER SELF-RELOAD); satelle status shows
the build serve runs and whether the member's main is ahead of it.

PUBLISH

The pack's publish station is a post-land run station: each landed candidate publishes its landed commit as a
release. Its command, sh {scripts}/publish.sh {sha} {main} [WORKFLOW], dispatches the forge's release workflow
(default release.yml) with gh for {sha} on {main} (gh workflow run WORKFLOW --ref MAIN -f commit=SHA), finds the run
the dispatch started (titled "Release SHA") and waits for it (gh run watch --exit-status). The workflow builds that
commit, so the release carries the commit's own version as its tag (vMAJOR.MINOR.N: VERSIONS in satelle help start).
gh missing, a dispatch that starts no run within 120s (SATELLE_PUBLISH_FIND_SECONDS) or a failed run exits non-zero:
the failure is recorded on the candidate as a post-land failure, retried on a later sweep and, past rounds, holds the
candidate at publish; the landing stands and its stories stay done. satelle unpark CANDIDATE publishes again. The
candidate stays the member's unfinished candidate while the run is watched, so the next candidate opens after it.
Publishing is substrate: a factory that does not publish drops the station and points land's next at done.

No test run uses the race detector. The satelle repository's GitHub runs no tests: tests run in the factory's
stations, and its release train's integration-tests station runs the integration gate before a candidate lands. The
satelle repository's release train runs its scripts/release/ commands on a factory host for the landed commit, in this
order: build.sh builds the server and site images once at the commit with VERSION and COMMIT stamped, pushes neither to any
registry, saves each as an OCI archive and writes a release record (release.json) naming the commit, the version
vX.Y.Z and each image's kind (server or site), app, service URL, archive and sha256, and no registry or registry
digest, the record satelle-2-infra reads to deploy the release, and builds no CLI binary; tag.sh pushes the tag vVERSION at the commit; verify.sh checks that each service the
record names answers /healthz 200 naming the commit, and that the GitHub release vVERSION carries every CLI binary and
SHA256SUMS. The tag starts the repository's one GitHub workflow, cli-release.yml, which builds the CLI binaries with
SHA256SUMS and publishes the GitHub release; it runs no test, builds no image, pushes to no registry and deploys
nothing. Each command exits non-zero with one line naming the step and the cause, and changes nothing after the failed
step. The satelle repository runs no fly or flyctl command: satelle-2-infra owns
every change to Fly: satelle-2-infra pushes each image to registry.fly.io from the archive the release carries, and
deploys it by digest.

A PUBLISHED RELEASE AND THE DRIVER

A published release reaches a driver only through satelle update: publishing changes no running satelle serve. satelle
update replaces the installed release build it runs as (the satelle on PATH, normally) and then names every satelle
serve running on this host (a factory's satelle-serve-NAME.service unit, the factory it is run in, or a running process
whose working directory holds a factory's .satelle/runtime/driver.json) and what moves each onto the updated binary:

    the serve runs that binary      it reloads onto the new release between sweeps through its binary reload
                                    ([driver] reload with binary, the default), its live sessions running on
    a unit that starts that binary  satelle service restart in the factory's control checkout
    a unit that starts another      satelle service install in the control checkout, run as the updated satelle: it
                                    points the unit at the updated binary and restarts it
    a serve started by hand         satelle serve --drain in the control checkout, then start the updated binary's
                                    serve there once the old one has stopped

To run the driver from the updated binary for good, start it from that file: satelle service install as the updated
satelle, or a hand-started serve from that path. A driver built from a checkout (make build, a dev build) is never
moved by satelle update or by a release. satelle status and satelle tui show the driver's version, commit and build
kind (release or dev) against the latest published release (how many releases behind it is, and which), from the
release check cached for an hour; with no network they say the latest release is unknown and show the rest at once.

SETTLE ON THE UPGRADE (a driver that upgrades itself)

A post-land station whose command installs the executable satelle serve runs declares settle = "upgrade", so the
candidate is not done before the new build has proved itself:

    release = { action = "land", command = "land", return = "merge-candidate", rounds = 2, next = "install" }
    install = { action = "run", command = "install", settle = "upgrade", rounds = 2, next = "done" }

    [members.satelle.commands]
    install = "sh scripts/install-landed.sh {sha}"   # the INSTALL CONTRACT below
    [driver]
    reload = ["binary"]                       # required: settle = "upgrade" is a validate error without it
    health = "2m"                             # the health window (a Go duration; default 2m)

When the command exits 0 the ran step records the installed executable's digest (the file serve runs from) and the
digest serve runs. Equal (an install that installs nothing): the candidate moves to next in the same step and the
member's train lock is released. Different: the candidate stays at the station, in flight, awaiting that upgrade:
the train does not claim it or run its install again and the ledger refuses any other step for it until the driver
records driver.upgraded (the candidate moves to next) or driver.rolled-back (a fault with cause upgrade on the
candidate, which holds at the station with the evidence; a repeat raises a correction). An upgrade still awaited
after the infrastructure bound (6h) holds the candidate as infrastructure naming the digest. A failed install
command counts a round and holds past the rounds, as any post-land command; the landing stands either way.

The upgrade itself (satelle help workflows, DRIVER SELF-RELOAD): serve sees its executable change between sweeps,
writes .satelle/runtime/driver-upgrade.json (from and to digests, the previous build's path, the candidate whose
install recorded the to digest, the deadline: now plus [driver] health) and re-executes. The new build must complete
three sweeps that reach the hub by the deadline; ticks at which the hub is unreachable do not count and the deadline
moves by the outage, and a re-execution due while the hub is unreachable waits for it. Proven, it records
driver.upgraded (host, from, to, build commit, candidate) and removes the file. Not proven by the deadline it exits
75; hung, the systemd watchdog (WatchdogSec, pinged once per completed sweep) kills it. The next service start runs
the guard script (ExecStartPre), which restores satelle.prev without running the new build and marks the attempt
rolled back; the restored serve records driver.rolled-back (the to digest, the exit status the service reported)
and the candidate's fault, removes the file, and does not try that build again until the executable's content
changes. The user unit is the host's setup, written by satelle service install once the guard stands beside the
executable (Type=notify, NotifyAccess=main, WatchdogSec, the guard as ExecStartPre; docs/RUN.md); without it serve
warns at reload that rollback is best effort and satelle doctor reports it.

INSTALL CONTRACT

The member's install command (scripts/install-landed.sh in the satelle repository is the reference) must:

    1. refuse while an attempt is pending: .satelle/runtime/driver-upgrade.json exists in the control checkout
       (SATELLE_CONTROL); exit non-zero naming it, so satelle.prev is never replaced by a build that has not
       passed its window (satelle doctor reports the attempt);
    2. build the landed sha ({sha}) in a clean detached checkout into a staging path beside the executable;
    3. run the staged binary's satelle serve --self-test in the control checkout (it loads the applied policy,
       verifies the ledger's chain and sealed snapshot read-only, makes a dry sweep and checks the hub's /v1
       protocol; exit 1 names the failure) and install nothing when it fails;
    4. place the guard script (scripts/upgrade-guard.sh, POSIX sh, none of satelle's code) beside the executable
       as satelle-upgrade-guard (a published release ships it as satelle-upgrade-guard-OS-ARCH, listed in
       SHA256SUMS, and install.sh and satelle update place it the same way);
    5. keep the running binary as satelle.prev beside the executable and rename the staged one into place.

The train runs it like any post-land command (LAND CONTRACT: placeholders, SATELLE_* environment) and adds
SATELLE_CONTROL (the control checkout) and SATELLE_DRIVER_BIN (the executable serve runs).

LAND CONTRACT

Before: land is refused unless every gated station passed, enforced, on this exact revision under the applied
policy (a policy applied since voids the pass: the candidate is rebuilt and retested) and the member's origin main
is still the candidate's base. A machine resuming here fetches the candidate revision from its ref first. The lease
is renewed just before the command runs; a lease that lapses unrenewed kills the command and everything it started.

Command: the member's declared land command (satelle.toml [members.X.commands] land), run by sh -c in the member
checkout (members.local.toml checkout; the control repository itself for members.self). Placeholders, shell-quoted:
{sha} {main} {remote} {base} {item} {branch} {scripts}. Environment: SATELLE_SHA, SATELLE_MAIN, SATELLE_REMOTE,
SATELLE_BASE, SATELLE_ITEM, SATELLE_BRANCH, SATELLE_CHECKOUT (the member checkout), and SATELLE_SCRIPTS when the
command names {scripts} or SATELLE_SCRIPTS. The member's declared environment ([members.X.env]: names of letters,
digits and underscores, never SATELLE_*, GIT_DIR or GIT_WORK_TREE) is added to the inherited one, and the SATELLE_*
variables follow it.
Land placeholders, the same for satelle land and the release train: {sha} {main} {remote} {base} {item} {branch} {scripts}.
satelle validate errors on any other {name} a land or post-land command names, naming the placeholder and the member.

Inherited environment and credentials: the command inherits satelle serve's own environment (every variable except
SATELLE_*, GIT_DIR and GIT_WORK_TREE), so it pushes with whatever the serve process can use: its SSH agent and keys,
Git credential helpers, forge tokens such as GH_TOKEN. Satelle adds and checks no credential; give the serve
process only the access landing needs. Check gates differ: they run with GIT_* and SATELLE_* removed, then
given SATELLE_CONTROL (the control checkout), SATELLE_POLICY (the applied policy revision the gate runs under),
SATELLE_BASE (the revision the change is measured from) and SATELLE_DRIVER_BIN (the satelle running the gate). At an
agent station with worktree = false, which presents records and no revision, a check gate runs on a checkout of the
recorded base and is also given SATELLE_RECORDS, a directory holding each presented record as a file named for it.

A KERNEL CANDIDATE AND THE APPLIED POLICY

A factory whose member builds its own satelle tests each candidate against the policy it will meet: its
integration command builds the candidate binary and runs satelle validate --candidate on it, for example

    integration = "go test ./... && go build -o \"$TMPDIR/cand\" ./cmd/satelle && \"$SATELLE_DRIVER_BIN\" validate --candidate \"$TMPDIR/cand\""

validate --candidate PATH runs PATH validate --rev REV --json in the control checkout (SATELLE_CONTROL, --control)
on the applied revision (SATELLE_POLICY, --rev; else the ledger's) and compares its errors with this build's. An
error this build does not report fails the gate (exit 2) with one SATELLE-FINDING policy-compat line per
diagnostic, naming the story whose "Merge ID: title" commit the candidate carries since SATELLE_BASE (--base); with
several, the train's isolation names which, and the story returns with the finding. The rule belongs in an
advisory first (satelle help kaikaku, COMPATIBILITY).

Scripts: {scripts} and SATELLE_SCRIPTS name a private directory holding .satelle/scripts of the applied policy
revision, read from the control repository's Git objects (never its working tree) and removed when the command ends,
so the member checkout needs no .satelle/, satelle.toml needs no absolute path, and a joined machine with other paths
runs the same reviewed script. A symlink, submodule or path leaving the directory in that revision's
.satelle/scripts refuses the land command without running it.

Must do: put {sha} on the member's {remote} {main}. scripts/land.sh pushes it as a plain fast-forward,
git push REMOTE SHA:refs/heads/MAIN, which Git refuses if main moved, never forced. A host whose branch protection
forbids a direct push may replace it with a forge merge of the candidate branch (see the comments in
scripts/land.sh, which reads main from a ref of its own and never from the shared FETCH_HEAD).

After: whatever the command's exit, satelle fetches the member's main and records the landing only if it then holds
the tested revision. Main moved: the candidate is rebuilt on the new main and retested. Main unchanged: the attempt is
recorded as failed with the command's output as evidence, counts a round and is retried on a later sweep; once the
station's rounds are spent the candidate holds (land).

Factory layout (control != member): in a factory the control repository (.satelle/, the ledger, the applied
policy and its scripts) is not the member repository the stories change. The land command, its {remote} and {main}
belong to the member: it runs in the member's checkout on this host, declared under that member's commands
([members.NAME.commands] land, not members.self), and pushes to the member's origin. Only {scripts} comes from the
control repository, by Git objects, which is why the member checkout needs no .satelle/. Each machine that drives a
train needs satelle member add NAME --checkout PATH --worktrees PATH for that member, and credentials for the
member's remote; a single-repository setup is the case where control and member are the same checkout.

EXAMPLE

    # satelle pack is not built in this build: write the workflow, gates and scripts/land.sh above into
    # .satelle/ by hand (the release-train pack in this repository is the reference), commit, then
    satelle validate --plan                 # stations, gates and the item migrations policy apply would make
    satelle policy apply main               # apply the committed policy
    satelle serve                           # drives the agent stations and the train
    satelle show cnd_1a2b3c4d               # the candidate: members, revisions, gate evidence, extractions
    satelle show cnd_1a2b3c4d --json        # the same as one JSON object
    satelle status                          # active and held candidates below the stories (also tui, status --json)

Across machines: join each machine to the hub (satelle hub join URL --token-file FILE) as a principal with role
driver and run
satelle serve there; a joined serve drives stories and trains, as that principal, and the hub's lock gives each
member's candidate to one machine while its lease is renewed. A live lease is refused to every other claim, the same
principal name included; a machine that cannot renew stops its work when the lease lapses and loses the candidate
to another. The driver role is checked on every step and renewal, so revoking it stops a machine at once.

DIAGNOSTICS

A candidate that cannot go on holds with a cause: not-built (a station action this build cannot perform, or a judge
or approval gate on a train station), interaction or ambiguous (isolation found no single culprit), base (every story rebuilt alone on the base fails), gate-failed or not-enforced (a gate that is not
enforce), candidate-ref (a ref of the build's name exists at another commit), rounds (the
declared rounds are spent), land (the land command failed: its output is the evidence), post-land (a post-land
command failed past its rounds; the landing stands), upgrade (the installed build was rolled back by the
service's guard: driver.rolled-back and a fault with cause upgrade), infrastructure (an upgrade awaited past 6h). satelle show ITEM [--json] gives the
evidence: the hold with its reason and recovery, the carried stories with their approved revisions, the extracted
stories, base and candidate revision, refs, passed stations, gate results with findings, every evidence blob digest,
and the land status with the land output digest (and its text when the blob is on this machine); satelle unpark ITEM (a person) resumes it from the merge station with its rounds reset, once no other
candidate runs for that member (a landed candidate held at a post-land station stays there and runs its command again); satelle park ITEM takes any item out of serve's hands.
A held candidate that must not run at all (its check would harm live state) is ended by satelle candidate abandon
CANDIDATE --why REASON (role orchestrator, or a person with role owner): it ends cancelled with train.abandon and the
reason, its candidate refs stay for inspection, and each story it carried waits at its approved station, carried by no
train, with train.release naming the candidate and the reason; satelle story cancel, a supersede or a later train then
takes it. A running candidate is refused (satelle park it first), a landed one is never abandoned, and an orchestrator
that performed or reviewed the candidate or a story it carries is refused, leaving it to another orchestrator or the owner. Extracted items
return to the extract station with a returned event whose evidence holds the cause, the candidate, the failing
gates (failed: gate, findings, output), as a gated return does, so the rework session is briefed with why. A workflow on a joined machine needs the hub principal to hold role driver; persons never drive a train.

STATUS IN THIS BUILD: a workflow whose first station has no select rule cannot yet be started as a run by a person or a
schedule ("satelle run WORKFLOW"); only select starts runs.
