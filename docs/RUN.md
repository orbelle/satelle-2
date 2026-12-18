# Running a disposable factory

## Install a release

A host joins a factory without a source checkout or a Go toolchain. On Linux
or macOS (amd64 or arm64) with curl or wget:

```bash
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
```

What it verifies and does:

- It downloads `satelle-<os>-<arch>` and `SHA256SUMS` from the release, checks
  the binary's SHA-256 against `SHA256SUMS` and runs it once (`version`) before
  installing. A checksum mismatch, an unsupported OS or architecture, a failed
  download or a binary that does not run as Satelle 2 exits non-zero and
  installs nothing.
- It prints the installed path and its `satelle version` line: the version, the
  commit and `release`. A `make build` binary prints `dev` instead.

Coexistence with Satelle 1.x (names keep the `-2` suffix until 1.x is parked):

- When `satelle` on PATH reports a 1.x version (or no 2.x version), that file
  is left untouched and Satelle 2 is installed as `satelle-2` in the same
  directory. Use it as `satelle-2` (for example `satelle-2 help start`).
- With no `satelle` on PATH (it then installs into `~/.local/bin`), or one that
  reports 2.x, it installs or replaces `satelle` and keeps the replaced file as
  `satelle.prev` beside it. Any replaced file is kept as `<name>.prev`.
- Installed beside a 1.x `satelle`, it prints the next step, `satelle-2
  migrate host --plan`: moving a host off 1.x is `satelle migrate host`, then
  `satelle migrate repo` in each repository it names ([Move from a Satelle 1.x
  install](#move-from-a-satelle-1x-install)).
- `satelle-2 install --harness claude` pins that file in
  `.satelle/runtime/hook-binary`, so the hooks run it; `satelle-2 serve` gives
  each session `SATELLE_BIN` naming it and puts a `satelle` link to it first on
  the session's PATH (`.satelle/runtime/bin`), so hooks, gates and sessions
  never fall back to the 1.x `satelle`.

Pin a release, a name or a directory by setting these in front of `sh`:

```bash
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh |
  SATELLE_VERSION=2.2.0 SATELLE_INSTALL_NAME=satelle-2 SATELLE_INSTALL_DIR=/opt/satelle/bin sh
```

`SATELLE_VERSION` takes `X.Y.Z` or `vX.Y.Z`; without it the latest release is
installed. `SATELLE_RELEASE_BASE` points the script at a mirror of the
releases (`<base>/latest/download/…`, `<base>/download/vX.Y.Z/…`).

## Version numbering

Every landing of main is a version. `.version` holds only the major and minor
(`satelle-hub.version: 2.1`), and a person raises them by editing `.version`
and tagging the first commit of the new line on main `vMAJOR.MINOR.0`. The
patch is never written down: it is computed when the binary is built, as the
number of first-parent commits on main since that tag (each first-parent
commit of main is one landing of the release train).

- A build of a commit of main reports `MAJOR.MINOR.N` and its commit: `make
  build` stamps it (`go run ./cmd/dist -version` prints it), and so does the
  release build.
- A build of a commit that is not on main's first-parent history (a story
  branch, an unlanded change) reports `MAJOR.MINOR.N-dev`, where N counts the
  landings of main it builds on.
- No commit is made to change a version, and nothing rewrites `.version`.
  Main is read from `refs/remotes/origin/main`, else `refs/heads/main`; a
  checkout without the tag (a shallow clone) builds as `MAJOR.MINOR.0-dev`
  and says why (`git fetch --tags`).

## Publish a release

A release is published for every landed train: the release-train pack's
`publish` station runs after the land station (`publish = { action = "run",
command = "publish", rounds = 2, next = "done" }`) and the member's `publish`
command, `sh {scripts}/publish.sh {sha} {main}`, dispatches the `Release`
workflow (`.github/workflows/release.yml`) with `gh` for the landed commit
and waits for its run. A person can dispatch it too, for example `gh workflow
run release.yml --ref main -f commit=SHA`. A push to main publishes nothing.
A release publishes only a commit the full regression suite passed on (see
[Where the full suite runs](#where-the-full-suite-runs)).

1. The workflow first looks for a passing `Regression` run on that exact
   commit (`go run ./cmd/regression passed`). With none, it runs the
   regression workflow on the commit first, which can take an hour; if that
   run fails, the release publishes nothing and the run fails.
2. It checks out the commit, refuses one that is not a commit of
   main, and runs `go run ./cmd/dist -release`, which computes the commit's
   version (see Version numbering), refuses a commit that is not on main's
   first-parent history and a tag of that version on another commit, then
   builds `satelle` for linux and darwin, amd64 and arm64, with the version,
   commit and `release` stamped, adds `install.sh` and writes `SHA256SUMS`
   over every asset.
3. It tags the commit `vMAJOR.MINOR.N` and publishes the release with those
   assets, marked latest unless a later version is already published.
4. A failed dispatch or run fails the `publish` station: the failure and its
   output are recorded on the candidate, retried on a later sweep and, past
   its rounds, the candidate holds at `publish`. The landing stands: its
   stories stay done and main is never rolled back (`satelle unpark CANDIDATE`
   publishes again). The host that drives the train needs `gh` signed in with
   the right to dispatch workflows on the member's repository.

`make dist-release` builds the same assets locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform); it never
publishes.

## Where the full suite runs

The full suite (`go vet ./...` and `go test -race -count=1 ./...` with
Postgres, the internal, integration and acceptance tests included) runs in
the `Regression` workflow (`.github/workflows/regression.yml`) on GitHub, off
the story path. Story gates and the release train's gates do not run it:
they run fast checks of the changed packages, and a regression is caught here
instead.

- It runs on main once a night, when dispatched
  (`gh workflow run regression.yml --ref main`) and before a release
  publishes (the `Release` workflow, which the train's `publish` station
  dispatches after a landing, runs it on the commit it releases when no
  passing run of that commit exists).
- Postgres is a `postgres:17-alpine` service container, named to the tests
  by `SATELLE_TEST_POSTGRES_URL`.
- Each run records the commit it tested: in its title, its summary and its
  `regression-<commit>` artifact, which also holds the `go test -json`
  output.
- A failing run opens the issue titled
  `Regression: the full suite fails on main`, or updates it when it is
  already open, listing the failing tests, the last commit a regression run
  passed on and the merge commits on main since. A passing run closes it.
  Raising a factory story from that issue is still done by hand. A run the
  `Release` workflow makes counts for that release only: the last passing
  commit is taken from the nightly and dispatched runs.

`make check` runs the same suite locally (see
[Checking a revision with make check](#checking-a-revision-with-make-check)).

## Update an installed release

An installed release build updates itself from the published releases (a
build from source never does: update the checkout and `make build`).

```bash
satelle update --check        # installed and latest version, how many versions behind; exit 0 current, 1 behind; changes nothing
satelle update                # install the latest release
satelle update --to 2.1.90    # pin: install that published version, newer or older
satelle update --rollback     # restore the build kept as <name>.prev
```

`satelle update` and `--to` download `satelle-<os>-<arch>` of the release,
verify it against the release's `SHA256SUMS`, run the new binary's self-test
(`version --self-test`, which must report that release), then replace the
installed file, keeping the old one as `<name>.prev` beside it, and print
both versions. A failed download, a checksum mismatch or a failed self-test
changes nothing and exits non-zero naming the cause. `--rollback` swaps
`<name>.prev` back in and keeps the build it replaced as `<name>.prev`.
`SATELLE_RELEASE_BASE` points it at a mirror, as for `install.sh`.

`satelle status`, `satelle doctor` and the session-start context print a line
when the installed release is behind the latest one: the installed version,
the latest version and `satelle update`. The latest version is cached in
`$XDG_CACHE_HOME/satelle/latest-release.json` for an hour, and a refresh
waits at most 2 seconds, so no command waits longer on the network.

To let `satelle serve` update itself, set in the host's
`.satelle/host.local.toml` (machine-local, never committed):

```toml
[driver]
update = "release"
update_every = "15m"   # optional; how often serve looks for a newer release
```

Between sweeps serve then looks for a newer release, installs it by the same
steps as `satelle update`, records `driver.updated` (host, old and new
version, path) on the ledger and re-executes into the new build in place,
handing its live sessions over so none is stopped. With the key absent serve
never updates itself, and a serve built from source ignores it. Pin a host by
leaving the key out and running `satelle update --to VERSION`; undo an update
with `satelle update --rollback`. A serve whose `[driver] reload` lists
`binary` (the default) re-executes into the file either command installs;
while `update = "release"` is set it installs the latest release again at its
next look, so remove the key to stay on a pinned or rolled-back build.

## Finish the greeting example

Continue in the same Bash session as the [delivery example](../README.md#optional-delivery-example).
The `en` story has passed intake and planning. The commands below use a
trusted local owner's ability to exercise each role. Do not give worker
machines access to the authority directory or use these sample identities
as a security boundary.

```bash
sat() { bin/satelle -dir "$root/state" "$@"; }
act() { sat -actor "$1" -runner "$PWD/bin/labels" do <<<"$2"; }

act operator '{"Op":"goal","ID":"welcome","Fields":{"objective":"Greet people in English and French"},"Options":["en","fr"],"Items":["en","fr"],"Files":{"en":"en","fr":"fr"}}'
act worker '{"Op":"submit","ID":"fr","Fields":{"intent":"French greeting","label":"Bonjour"}}'

for step in {1..7}; do sat -actor worker2 -adapter "$PWD/bin/labels" work || break; done
for step in 1 2; do sat -actor reviewer -adapter "$PWD/bin/labels" work || break; done
sat report
```

Each `work` invocation performs one eligible station. Both stories should
now be `done`, each with a revision and an independent approval. There
should be two proposals under `$root/forge/proposals` and **no release**.
The original goal is still open. In a new factory, define that goal first;
the associated IDs need not exist yet.

```bash
act scheduler '{"Op":"build","ID":"both","Items":["en","fr"]}'
act tester '{"Op":"integrate","ID":"both"}'
act evaluator '{"Op":"validate","ID":"welcome","Revision":"both"}'
act publisher '{"Op":"release","ID":"both"}'
act evaluator '{"Op":"close","ID":"welcome"}'
sat report
tar -tvf "$root"/forge/releases/*.tar
```

Expect `welcome.Closed` to be true and the archive to contain `self/en.txt`
and `self/fr.txt`. Integration checks that both labels are distinct and
nonempty. The independent outcome run checks their actual translations.
Try `Hola` instead of `Bonjour` in a fresh run: integration succeeds but
validation, publication and closure must fail. Use `status` for the full
event history. `report` is a compact snapshot, not a fresh check of
external files. A failed command can have committed a hold.

To repair that negative example, use the reported **story** revision in
`{"Op":"rework","ID":"fr","Revision":"…","Evidence":"Expected Bonjour, got Hola"}`
as `evaluator`. As `worker`, send
`{"Op":"advance","ID":"fr","Station":"code","Fields":{"label":"Bonjour"},"Files":{"fr.txt":"Bonjour\n"}}`.
Run two worker steps and one reviewer step, then repeat shared delivery
with a **new** candidate ID. Do not edit the goal, ledger or old proposal.

## Declare a delivery factory

`bin/satelle -forge "$root/forge" example` prints a complete JSON configuration.
For a second factory, save a copy, choose a new `Name`, set `Repositories`
to a map of logical names to existing absolute forge directories and select
one as `Own`. A `submit` command can select another registered `Repo`.
The labels adapter is specific to `self`; use an adapter that understands
your project for other layouts. See `integration/dispatch_test.go` for a
two-repository example.

```bash
bin/satelle -config factory.json diagnose
bin/satelle -dir "$root/second" init
bin/satelle -dir "$root/second" -config factory.json -authority principals.json commission
bin/satelle -dir "$root/second" -actor admin-user -config factory.json configure
```

`diagnose` checks the flow graph without edits. `commission` and `configure`
also enforce substrate gates and verify new bindings. The required
`principals.json` supplies the entire authority; it inherits no sample roles. It is
a map such as `{"admin-user":{"Person":true,"Roles":["admin","operator"]},"machine-a":{"Roles":["worker"]}}`.
Add separate principals for the remaining roles before commissioning.
Factory configuration cannot grant a role. `configure` is local and
requires the admin role; use it only for intentional changes.

## Offer workers from local or remote hosts

Use one authority on one [supported host](PLATFORMS.md). For multiple machines, run
[satelle-server-2](SERVER.md) there with a trusted `-test-runner`, TLS
and distinct per-actor credentials. Workers need only their own token,
the client and their own adapters. For example:

```bash
bin/satelle -server https://factory.example:27652 -actor machine-a \
  -token-file /private/machine-a.token -adapter /opt/factory/station -loop work
```

The authority host may offer a worker too, or none. Filter with `-repo`
or `-station` when needed. Omit `-loop` for one attempt. Use the same remote
flags with `report`, `status` or `do command.json` for actions and approvals.
Every registered client with credentials can read the entire snapshot.
Keep credentials out of the ledger. Never sync or mount the state directory
on multiple machines. If a response is lost, reread the authority before
retrying. A lost lease cannot commit over a new claim.

For unattended shared delivery, explicitly opt in **before** building.
Set this member of the factory configuration, omitting gates you want
to keep manual:

```json
{"Delivery":{"build":{"Automatic":true},"integrate":{"Automatic":true},"validate":{"Automatic":true},"release":{"Automatic":true},"close":{"Automatic":true}}}
```

Offer `-goal welcome -loop work` instead of `-adapter … -loop work` on
separate scheduler, tester, evaluator and publisher clients. Locally use
`-dir` and `-runner` as in the example. The service selects its own runner.
Each dispatch uses the normal gate. An extra `Role` narrows a gate. The
automatic path waits for the full goal set and stops on a hold; use
[explicit recovery](DELIVERY.md#failure-isolation-and-recovery) for a
retest, a different subset or a correction. A person is not a pool worker.

## Keep a factory's serve running (Linux)

`satelle serve` is a factory's driver. Started in a terminal it stops with
that terminal, and nothing starts it again. On a Linux host with a systemd
user manager, run this once in each factory's control checkout (the
repository whose `.satelle/` holds `satelle.toml`):

```sh
satelle service install [--bin PATH] [--env NAME]... [--watchdog DURATION]
```

It writes `~/.config/systemd/user/satelle-serve-<name>.service`, where
`<name>` is `satelle.toml`'s name (letters, digits, `-`, `_` and `.` only),
then runs `systemctl --user daemon-reload`, `enable` and `start` for it and
prints each step. The unit, when no upgrade guard stands beside the
executable (with one, it also carries the guard and the watchdog: see [Run
satelle serve as a user unit](#run-satelle-serve-as-a-user-unit-a-driver-that-upgrades-itself)):

```ini
[Service]
Type=simple
WorkingDirectory=<the control checkout>
EnvironmentFile=<~/.config/satelle/service/<name>.env>
ExecStart=<the satelle executable> serve
Restart=always
RestartSec=5
KillMode=process
TimeoutStopSec=60

[Install]
WantedBy=default.target
```

- `ExecStart` runs the executable `satelle service install` ran from, or
  `--bin PATH`. Point `--bin` at the stable path the build is installed to
  (for example `~/.local/bin/satelle`), so serve's self-reload sees a new
  build there.
- `Restart=always` restarts serve 5 seconds after it stops for any reason,
  including a clean exit 0; `WantedBy=default.target` starts it with the
  user manager.
- `KillMode=process`: on stop or restart systemd sends SIGTERM to serve only.
  Serve hands its live sessions over and exits 0; the agent sessions it
  launched have their own process groups but stay in the unit's cgroup, and
  systemd's default (`KillMode=control-group`) would kill every one of them
  at each restart. The next serve adopts them. `TimeoutStopSec=60` leaves
  room for serve's 30 second hand-over.
- The environment: the unit holds no variables. `PATH` from the shell
  install runs in, and each `--env NAME`'s current value, go to
  `~/.config/satelle/service/<name>.env` (mode 0600), which the unit names
  with `EnvironmentFile=`. Install refuses a `--env` variable that is unset.
  Run install again from a shell with the right `PATH` when it changes.

Install again at any time: an identical unit and env file are kept and the
running serve is not restarted; a different one is rewritten and the unit
restarted, saying why (`changed`, `environment changed`, or `was <old
executable>`). Install refuses a factory name that cannot name a unit, and a
`satelle-serve-<name>.service` that another checkout installed (it names
both paths and changes nothing).

```sh
satelle service restart     # in the checkout: systemctl --user restart, prints the new main PID
satelle service status      # anywhere: every satelle-serve-*.service with its factory, checkout,
                            # executable, state and main PID, whether the running process
                            # (/proc/<pid>/exe) is the unit's file, and lingering
satelle service uninstall   # in the checkout: disable --now (serve hands over; no session is
                            # killed), remove the unit and env files, daemon-reload
```

Uninstall leaves the checkout and its runtime alone. `satelle doctor` in a
control checkout reports the factory's unit as active, inactive, stale (its
`ExecStart`, `WorkingDirectory` or settings differ from what install would
write, or the guard now stands beside the executable and the unit lacks it:
install again) or absent (an advisory). `satelle service status` and
`satelle doctor` both say whether each unit carries the upgrade guard and
the watchdog.

**Lingering.** A user manager runs only while its user is logged in, unless
lingering is enabled. Without it the factories stop at logout and do not
start at boot. `satelle service status` reports it and prints the command,
which satelle never runs:

```sh
loginctl enable-linger <user>
```

One serve runs per factory per host. A `satelle serve` started by hand
beside the unit is refused before its first sweep, naming the running one.
If a hand-started serve already holds the factory when the unit starts, the
unit's serve is refused and retried every 5 seconds until the hand-started
one stops (interrupt it, or `satelle serve --drain`); the unit's serve then
takes over and adopts its live sessions. Serve's self-reload re-executes in
place, so the unit's main PID and serve's claim survive a reload; only a
restart (`satelle service restart`, or `Restart=always` after an exit)
starts a new process.

Each factory is its own unit, restarted and stopped on its own; there is no
host-wide service or timer (the replica syncs on each command). Factories on
one host still share one gate slot (the per-host gate lock). Without a
systemd user manager, or on macOS or Windows, `install`, `restart` and
`uninstall` print the unit they would write and the `satelle serve` command
to run by hand, change nothing and fail.

## Change the policy of a governed repository

`.claude/settings.json` and `.satelle/harness/claude.manifest` are generated
from the policy and tracked, so they are part of the change that changes the
policy. The order is: edit policy, install, validate, commit, merge, apply.

```bash
# in the process story's worktree
$EDITOR .satelle/workflows/delivery.toml        # edit policy
satelle install --harness claude                 # install: writes the two files here, from this worktree's policy
satelle validate                                 # validate: fails on harness drift
git add .satelle .claude/settings.json && satelle commit -m "..."   # commit them with the policy
# the story merges into main; then, in the control checkout
git merge --ff-only                              # merge
satelle policy apply main                        # apply: records the revision, writes no tracked file
```

`satelle validate` exits non-zero when the committed files differ from what
the tree's policy generates (drift), naming each file and "run satelle
install --harness claude and commit". `satelle policy apply` writes neither
file in the control checkout, so `git pull` and `git merge --ff-only` keep
working there; at a drifted revision it refuses before the ledger or any file
changes, names the files and says a process story must commit them. Only a
blank install's manifest (no rules generated yet) is regenerated in place at
the first apply, for the owner to commit with the bootstrap. See `satelle
help policy`.

### Set a limit on open work

The balance between work raised and work done is a setting of the factory's
policy, changed like any other policy (above):

```toml
# .satelle/satelle.toml
[flow]
open_limit = 50   # a positive integer; no [flow] table (or no key) is no limit
```

Open is every story neither done nor cancelled, parked stories included. The
limit applies to agent principals only: at or above it, an agent's `satelle
story new FILE` raises nothing, exits 2 naming the limit and the count,
records `flow.deferred` with the file's path and content digest, and leaves
the file unchanged. A person's story new, `satelle story new FILE
--superseding ID` (ID an open story it replaces) and a story an open story
names in its dependencies are raised as with no limit. `satelle status` (and
`status --json`, under `flow`) shows the open count against the limit and the
deferred files still waiting, oldest first; once stories are done or
cancelled below the limit, `satelle story new FILE` raises one. `satelle
validate` refuses zero, a negative or a non-integer value at
`flow.open_limit`. The kernel holds no default limit.

### Choose where a story lives

A story is a file you write before it is raised; after it is raised, the
ledger holds it whole (front matter, every section, its criteria, the path it
was raised from and the digest of its content), so the file is a copy. The
applied policy's `[stories]` table says whether that copy stays (before the
first apply, the working tree's `satelle.toml` is read):

```toml
# .satelle/satelle.toml
[stories]
keep_files = false   # the ledger is the only copy; absent or true keeps files
```

- `keep_files` absent or true: `satelle story new FILE` writes the minted id
  back into FILE, which stays in the repository (commit it) before and after
  the story finishes, until `satelle story archive` removes it.
- `keep_files = false`: after it is raised, a story lives only in the ledger.
  `satelle story new FILE` writes the id into no file and removes FILE from
  the working tree (a file outside the checkout is left as it is); it prints
  the id on stdout and, on stderr, the path removed and `satelle story export
  ID`. When a story is done or cancelled, `satelle serve` removes any file
  still holding it from the control checkout in its next sweep and records
  `story.file.removed` naming the path. `satelle factory doctor` lists the
  tracked files that still hold raised stories and names one command,
  `satelle story archive --raised`, which removes them. Commit the removals
  yourself.

`satelle story export ID` writes the story out as raised: it carries the id,
its content has the digest the ledger recorded, and `satelle story new` refuses
it as already raised.

## Start the first host of a factory whose substrate is tracked

A factory whose Satelle 2 substrate was written and reviewed before any
ledger existed (moved from Satelle 1.x, or authored on a branch and merged)
has no ledger anywhere. Plain `satelle init` in its clone changes nothing and
points to `satelle factory setup`. The roles to grant are declared in the
repository, so setup needs no person to type them: `satelle.toml` declares
each agent principal under `[principals]`, with its kind and roles, and a
change to that table is a process change the substrate workflow reviews (the
weakening check reports it, so its approval needs a second reviewer).

```toml
[principals.claude]
kind = "agent"
roles = ["developer"]

[principals.gemini]
kind = "agent"
roles = ["reviewer"]
```

`satelle validate` checks the table: a plain name, kind `agent` or
`person`, at least one role, each role one the kernel requires (owner,
operator, intake, driver, probe) or a station, gate or request policy
names, no `os_user` on an agent, and owner held by no declared principal (an
agent never holds it; a person is granted it at the hub). In the control
checkout, an agent or a person runs, in this order:

```bash
git clone ORIGIN FACTORY && cd FACTORY   # the control repository, substrate committed on main
satelle validate --rev HEAD             # the substrate is valid as committed
satelle factory setup                   # ledger, grants, first apply, members, harness rules, doctor
satelle factory doctor                  # every check passes before this host claims a story
```

Setup prints one line per step, `STEP: RESULT: DETAIL`, with RESULT one of
`done`, `already done`, `needs a person`, `to commit`, `skipped` or `failed`:

- `ledger`: the first ledger of the factory `satelle.toml` names, from the
  substrate at the control branch (`[members.self] main`, default main). The
  owner is the person the host's git identity names (`git config user.name`,
  lower-cased letters and digits: "Ada Lovelace" is `adalovelace`; the OS
  user when git names none), mapped to the OS user. The `init` event records
  which principal ran the command (`run_by`, `run_by_kind`): the agent of a
  driver session (`SATELLE_AGENT`) or of a claude session, else the owner.
  Setup refuses where the owner would be an agent principal. Where the
  factory already has a ledger (this checkout's or the main worktree's
  `runtime/`, or a joined hub) it reports it and creates none.
- `principals`: each declared principal granted by the owner, keeping any
  role already granted by hand.
- `policy`: the first apply of the control branch's tip. A later tip is left
  to the owner (`satelle policy apply main`).
- `member NAME`: each member mapped from `ROOT/NAME`, or cloned there.
- `harness NAME`: `satelle install --harness claude` from the applied policy.
- `harness files`: where the regenerated `.claude/settings.json` or
  `.satelle/harness/claude.manifest` differ from the tracked ones, the files
  and the branch-and-pull-request command that commits them. Setup never
  pushes to the control branch.
- `doctor`: the doctor's summary and every check that did not pass.

Run it again at any time: a finished step is reported as `already done` and
nothing is repeated. It exits 0 when every step is done and the doctor
passes, 2 when a step needs a person or the doctor still fails, and 1 when a
step failed. `satelle init --first-ledger` is still there for a person who
wants the ledger alone: it writes only `runtime/` and prints the grants,
`satelle policy apply main` and `satelle factory setup`.

## Move from a Satelle 1.x install

A Satelle 1.x `.satelle/` (its `satelle.toml` has `[workflows]`, `[hook]`,
`[board]` or `[repo]` and no `name`) is not a Satelle 2 install. `satelle
init` and `satelle factory setup` refuse it (exit 2) and `satelle factory
doctor` fails (exit 1); each changes nothing and lists the 1.x `.satelle/`
and the 1.x hook files it finds among `.claude/settings.json`, `.grok/`,
`.cursor/` and `.agents/`, and says the repository awaits migration.

Moving to Satelle 2 is the same two steps on every host: update the host, then
migrate each repository.

```bash
satelle-2 migrate host --plan    # every 1.x binary, service, global hook entry, cache and state directory, and each checkout with 1.x hooks; changes nothing
satelle-2 migrate host           # from here on satelle is Satelle 2
cd REPO && satelle migrate repo --plan   # the Satelle 2 substrate it would write, the 1.x files it would remove, what it cannot convert
satelle migrate repo             # a branch and a pull request; nothing is written to the default branch
# merge the pull request, then the commands it prints: satelle init --first-ledger, the grants, satelle policy apply main,
# satelle factory setup --clone and satelle factory doctor
```

`satelle migrate host` reads every 1.x ledger's sync state with the 1.x binary
(`ledger status --json`) and archives the host whatever that state is (the
owner's ruling of 2026-12-18: the move from 1.x is a breaking upgrade, and the
archive is never deleted). The plan and the apply group the ledgers: synced;
behind or ahead of their store, each named with the 1.x command that syncs it
from the archive (`cd PATH && SATELLE_HOME=ARCHIVE/state ARCHIVE/bin/satelle
ledger pull` or `push`), a ledger whose local copy has events its store lacks
named as having unsynced 1.x changes kept only in the archive, with its
archived path; unreadable by 1.x, with the reason's first line; Satelle 2
factories registered with 1.x, left as they are; and orphaned (a ledger whose
checkout no longer exists), shown as one count, with `record.json` holding
every path. `satelle migrate host --json` prints the record (with `--plan`,
the plan) as one object listing every ledger with its group and path. It
stops, disables and removes the 1.x user
services (`satelle.service`, `satelle-sync.service`, `satelle-sync.timer`,
`satelle-follow.service`), removes only the 1.x entries from
`~/.claude/settings.json` (its `satelle hook ... --harness` hooks and the
`autoMode.environment` lines the registered projects' `auto-mode.md` gave) and
from the agy settings and hook files, backing each file up first, deletes the
1.x caches (`~/.cache/satelle-*` other than `satelle-2*`, and each
`cache.db`), moves the 1.x `satelle` and `satelled` into the archive and
installs Satelle 2 as `satelle` where the 1.x one was, and moves
`~/.satelle` into the dated archive
`~/.local/share/satelle/1x-archive/<UTC stamp>/` (never deleted), with
`record.json`. Each checkout that still carries 1.x hook files has its hooks
replaced by a stub that allows the action and prints `satelle migrate repo
--plan`, so no hook fails closed once 1.x is gone, and `satelle factory
doctor` reports the checkout as awaiting migration (check `v1`) until it is
migrated.

`satelle migrate repo` writes the Satelle 2 substrate from the reference packs
(jidoka-delivery's delivery workflow, kaikaku's substrate workflow, the andon
request policies), members from `repos.toml` with only the commands the 1.x
factory declared (a command inferred from a member's `go.mod`, `Cargo.toml`,
`package.json`, `Makefile` or `pyproject.toml` is printed in the plan as a
commented-out suggestion, never written to `satelle.toml`), the factory
constitution and each member's carried from the 1.x principles and
constitutions, and each open 1.x story as a draft under
`.satelle/stories/inbox/`. It removes the 1.x `.satelle/` and hook files, and a
member's own `.satelle/` and hook files on a branch and pull request in that
member. After `satelle migrate host` it reads 1.x stories with the archived 1.x
binary and state.

A 1.x workflow, queue, skill, script or test that is not byte-identical to a
file a 1.x pack recorded in `.satelle/packs.toml` or 1.x `init` shipped is the
factory's own process, and Satelle 2 has no counterpart for it. `satelle
migrate repo --plan` states first, per member, how many of each kind it would
remove and that applying is refused, and lists every such file; `satelle
migrate repo` then exits 2 having changed and pushed nothing. With
`--accept-loss workflows,queues,skills,scripts,tests` (every kind it counted)
it proceeds, and each pull request lists the removed files under "Removed with
no Satelle 2 counterpart". `satelle migrate host --plan` names each registered
factory it would refuse as not convertible.

By hand instead, in this order:

```bash
satelle factory doctor                  # lists what to archive or remove
mv .satelle ../REPO-satelle-1x && git rm -r -q --cached .satelle   # archive outside the repository; history keeps it
git rm .grok/hooks/satelle.json .cursor/hooks.json .agents/hooks.json   # the 1.x hook files it listed
# edit the "satelle hook ... --harness" entries out of .claude/settings.json, then commit
# write the Satelle 2 substrate on a branch (satelle help start), validate it and merge it to main
satelle factory setup                   # the first ledger and every step after it (above)
```

With no Satelle 2 substrate to bring, run plain `satelle init` after the
archive instead: a new factory. While `satelle` on PATH is still 1.x,
`satelle factory doctor`'s `binary` check warns which commands would reach
it (the harness hooks without a pin, check gates whose member command runs
`satelle`) and what pins them: `satelle install --harness claude --binary
PATH`, and Satelle 2 named by absolute path in those commands or first on
`satelle serve`'s PATH.

## Run satelle serve as a user unit (a driver that upgrades itself)

A factory whose release train installs a new satelle after each landing
(`settle = "upgrade"`, `[driver] reload = ["binary"]`; `satelle help
release`, SETTLE ON THE UPGRADE and INSTALL CONTRACT) runs `satelle serve`
as a systemd user unit that restarts serve, kills a build that stops
sweeping, and runs the guard script that restores the previous build
without running the new one. This is the host's Level 1 setup (Linux
first; the owner sets it up before the self-upgrade substrate is applied),
and `satelle service install` writes it: no unit is written by
hand. Once the install contract has placed the guard beside the executable,
run in the factory's control checkout:

```sh
satelle service install --bin ~/.local/bin/satelle [--watchdog 5m]
```

When `satelle-upgrade-guard` stands beside the executable the unit runs,
install writes the unit with the guard and the watchdog, and says so:

```ini
# ~/.config/systemd/user/satelle-serve-<name>.service
[Unit]
Description=satelle serve for factory <name>

[Service]
Type=notify
NotifyAccess=main
WatchdogSec=5min
WorkingDirectory=<the control checkout>
EnvironmentFile=<~/.config/satelle/service/<name>.env>
ExecStartPre=-/bin/sh <the executable's directory>/satelle-upgrade-guard start <the control checkout>/.satelle/runtime/driver-upgrade.json
ExecStart=<the executable's directory>/satelle serve
ExecStopPost=-/bin/sh <the executable's directory>/satelle-upgrade-guard stopped <the control checkout>/.satelle/runtime/driver-upgrade.json
Restart=always
RestartSec=5
KillMode=process
TimeoutStopSec=60

[Install]
WantedBy=default.target
```

- `Type=notify`: serve sends `READY=1` once it has opened the ledger and
  taken its runtime files, before its first sweep, and again after each
  re-execution; without `NOTIFY_SOCKET` it sends nothing. The unit's
  executable must be a build that sends it (this one or later): systemd
  fails a start that sends no `READY=1` within `TimeoutStartSec`.
- `Restart=always` starts serve again after a new build exits (status 75
  when it did not complete three sweeps that reach the hub within `[driver]
  health`) or is killed.
- `WatchdogSec` (default 5 minutes, `--watchdog DURATION` to change it)
  kills a build that stops sweeping: serve sends `WATCHDOG=1` once per
  completed sweep, so keep it above the longest sweep plus the sweep
  interval. `NotifyAccess=main` lets serve's messages through (the
  re-executed build keeps the same process ID). A serve joined to another
  host's hub pings it from its follow loop.
- `ExecStopPost` records the exit status the service reports in a pending
  attempt; `ExecStartPre` restores `satelle.prev` over the executable when a
  service start finds the attempt still pending (a re-execution is no
  service start) and marks it rolled back, before any satelle code runs.
  The guard is POSIX sh (`scripts/upgrade-guard.sh`), placed beside the
  binary as `satelle-upgrade-guard` by the install contract; the unit runs
  it with `/bin/sh`, so it needs no execute bit, and the leading `-` lets
  serve start even if the guard is gone. It always exits 0.
- The restored serve records `driver.rolled-back` (the failed digest and the
  exit status) with a fault on the candidate, removes the attempt file and
  does not try that build again until the executable's content changes.

With no guard beside the executable, install writes the `Type=simple` unit
above without these lines and says that rollback is best effort. Keep the
factory running after you log out with `loginctl enable-linger` (`satelle
service status` reports it). Without the guard and watchdog in the unit
serve still re-executes, but it warns at reload that rollback is best
effort and `satelle doctor` reports it; `satelle doctor` warns when
`[driver] reload` includes "binary" and the factory's unit lacks them, and
also reports an unsettled attempt, while which the install contract refuses
to replace `satelle.prev`. A reboot inside a health window rolls back too
(conservative): run the install again. Hosts without systemd are best
effort.

## Add a host to a factory

Use `satelle init` only to create a new factory: it starts a new ledger
owned by the person running it. To run an existing factory on another host
(a remote machine such as nuc-agents, set up over ssh), clone its control
repository and run `satelle factory setup`. In such a clone `satelle init`
refuses and points here. A factory whose ledger is at a hub names it in
`satelle.toml` (`hub = "URL"`); setup then joins that hub with this host's
sign-in and creates no second ledger. With no sign-in it says so (`needs a
person: ... satelle login URL`), creates nothing and exits 2.

```bash
git clone git@github.com:ORG/FACTORY.git && cd FACTORY   # the control repository
satelle login URL                       # sign in to the factory's hub (a person, once per host)
satelle factory setup                   # join the hub, grants, members cloned beside it, harness rules, doctor
satelle login URL --device --as PRINCIPAL   # the driver principal's device grant; a person with role owner approves it
satelle service install                 # run satelle serve as a user service (service-01; until then start it yourself)
satelle factory doctor                  # every check passes before this host claims a story
```

For each member, setup records a checkout at `ROOT/NAME` whose origin
matches (ROOT is `--root DIR`, by default the control checkout's parent;
story worktrees go under `ROOT/NAME-wt`) and clones a missing one from its
declared origin at its main (`--no-clone` only maps). Git never prompts
(`GIT_TERMINAL_PROMPT=0`, ssh in batch mode), so a clone that needs
credentials fails and is reported with its command; clone it yourself and
run setup again. It never clones into a non-empty directory and never changes
an entry that points elsewhere. What only a person can do (sign-in, the
device grant, Git credentials, the service, `loginctl enable-linger USER`) is
printed as the exact command after the doctor's summary.

Every session start in a governed checkout and every `satelle serve` start
checks the host: the ledger (present or joined), the first apply, each
member's checkout and the declared principals' grants. A failing check is
named with its repair, `satelle factory setup`, in the session's start-up
context ("Host check failed: member lib: ...; repair: satelle factory
setup."). `satelle serve` refuses (exit 2) to drive while the ledger is
missing or a member's checkout is unmapped or gone, since it would dispatch
into a broken host.

`satelle factory doctor` is read-only: it checks the control checkout
(origin, applied revision, HEAD, uncommitted substrate changes), the
substrate at the applied revision (`satelle validate`'s checks and absolute
host paths in member commands), each member's checkout, origin and worktree
root, the agent CLIs the stations and rosters name, and the hub (reachable,
signed in, the driver's device grant). Each warn or fail names the command
that fixes it. `--json` prints the same report for a program, such as the
hub's registered hosts. Nothing runs on a timer: run the doctor when the host
or the factory changes.

## Move a repository off Satelle 1.x

SPEC 23 orders the whole cut-over; this is one repository's step (C5). A
repository is driven by one Satelle version at a time. Satelle 2 never edits
user-level settings, so host-level 1.x changes are printed as the 1.x
commands that make them; below, `satelle-1` stands for the 1.x binary under
whatever name it has (until the swap it is `satelle` on PATH, and Satelle 2
is run by its absolute path).

```bash
# in 1.x: finish, park or cancel the repository's items in flight; release seats on their machines
satelle-1 story release ID --session
# with Satelle 2, read-only first
satelle factory doctor --json                    # v1.* checks: what 1.x still holds here
satelle migrate-1x member ../id4me-planning --from ../id4me-operations-factory \
    --into . --dry-run                           # refusals, tags, commits and commands it would make
satelle migrate-1x member ../id4me-planning --from ../id4me-operations-factory --into .
git -C ../id4me-operations-factory push          # the owner pushes the 1.x control repository's commit
satelle story new .satelle/stories/member-id4me.planning.md   # the process item that declares the member
satelle factory doctor                           # v1.origin, v1.hooks and v1.substrate pass for it
```

`member` moves a target of a 1.x control repository into an existing
Satelle 2 factory; `self` turns a 1.x project that governs only itself into
its own factory in place (it runs `satelle init` and `satelle install
--harness`, writes the hook pin and prints `satelle-1 project remove PATH` and
`satelle service install`); `control` retires a 1.x control repository whose
targets have all moved. Each tags the commit before its change
`satelle-1x/<repo>/<UTC stamp>`, pushes nothing, copies machine-local 1.x
files to `~/.local/share/satelle/1x-archive/<stamp>/` with a SHA-256 manifest,
and writes `record.json` there. It refuses while the repository has 1.x items
in flight, a seat, unsynced 1.x events, a dirty checkout or an unmerged 1.x
branch (unless `--leave-branches`).

To go back while 1.x is not parked:

```bash
satelle migrate-1x list
satelle migrate-1x restore ~/.local/share/satelle/1x-archive/STAMP/record.json --dry-run
satelle migrate-1x restore ~/.local/share/satelle/1x-archive/STAMP/record.json
# then the printed commands: satelle-1 project add PATH, and the process item removing the member
```

Restore reverts its commits with `git revert` and never rewrites history. It
refuses while Satelle 2 has a story in flight on the repository, and once the
host carries the parked marker that `satelle migrate-1x parked --record ITEM`
writes at parking (SPEC 23.7, 23.11); the 1.x binary still on PATH does not
make restore possible after that. Unparking runs `satelle migrate-1x parked
--clear` on each host.

**1.x parked** (SPEC 23.11): no 1.x unit runs on any host, no 1.x project is
registered, 1.x's server is stopped and its data is kept until the retention
end. `satelle factory doctor` then reports only `v1.binary` until the binary
swap (SPEC 23.12) makes `satelle` on PATH Satelle 2.

## Adapter and operating limits

The station executable reads one JSON `factory.Item` on stdin and writes one
`factory.Command` with `Op` `advance` or `fault` on stdout. The client binds
ID, station and lease epoch. Return a full relative file map at code,
explicit test output at unit and the reviewed revision at approval. A worker
adapter must be trusted, retryable and free of publishing side effects.
The [shared check protocol](DELIVERY.md#trusted-runner-boundary) is separate.
The [example](../examples/labels/main.go) implements both protocols; it is
not a coding agent, Git provider or sandbox.

The local store rewrites a snapshot including evidence and artifacts under
a file lock. Use small, trusted fixtures (remote command limit: 1 MiB).
There is no offline commit queue, replica failover or production rollout.
To stop, interrupt workers, let active checks finish and stop the service.
Back up the authority and all matching forges together while offline.
Restore them as a set with the same paths and compatible binaries. Do not
point this example at an existing installation.

## Checking a revision with make check

### Prerequisites

- Go at the version `go.mod` names, `make` and `git`.
- Postgres for the Postgres tests: `SATELLE_TEST_POSTGRES_URL` set to a
  server whose user may create schemas, or Docker, which `cmd/with-postgres`
  (and a plain `go test`, once per package) uses to start a throwaway
  `postgres:17-alpine` container.
- Rootless Docker is supported, as is rootful Docker. `with-postgres` needs
  three things from it: the `docker` CLI on PATH talking to a running daemon
  (the current Docker context, or `DOCKER_HOST`); the `postgres:17-alpine`
  image, or the network to pull it; and a container port published on
  `127.0.0.1` reachable from the host. It publishes on a free port it picks
  below the host's ephemeral range (the first number in
  `/proc/sys/net/ipv4/ip_local_port_range` on Linux, 32768 elsewhere),
  because rootlesskit's implicit port driver with the pasta network
  forwards only ports outside that range, and it tries another port when
  Docker reports one already allocated. It changes no Docker or sysctl
  setting. If Postgres in the container logs it is ready but the published
  port still refuses connections 10 seconds later, `with-postgres` removes
  the container and exits 1 with a message naming the port, the Docker
  context and "published port not reachable from the host": the host's
  port forwarding is the thing to fix.

`make check` runs gofmt, `go vet`, the whole test suite under the race
detector with Postgres (`go run ./cmd/with-postgres go test -race -count=1
-timeout 15m -json ./...`) and `check-goals` on that run. The train may use
`make check` as is: it no longer needs to drop `-race` to stay inside its
time limit.

On a 16-thread host the race run took 96 seconds, against 291 seconds before
the integration suite ran its tests in parallel, both measured back to back
while other factory work kept the load average between 10 and 16;
[SUITE-TIMING.md](SUITE-TIMING.md) records the totals and the ten slowest
tests before and after. After merging main at 3e47889, with about 270 more
tests and Postgres, the run `make check` makes took 217 s. The 15 minute
timeout leaves room for a host that is busier still. The integration package is the longest: its tests run in
parallel (`t.Parallel()`), each with its own temporary directories, ports
and gate slots. The satelle commands a test runs carry its slot directory
(`SATELLE_GATE_LOCK` in `cli.env`), and a driver, train or gate run it
holds in process takes its check and review slots there too
(`driver.Driver.SlotDir`, `gate.WithSlotDir`), never in the process's
shared scope. A test that must change the process environment
(`t.Setenv`) or that measures a wall-clock budget runs before them, on its
own. A new integration test should be parallel unless it needs
one of those, should take its environment through the command it runs
(`cli.env`), should write its files with `writeLocked` (a file written
while another test forks can fail to run with "text file busy"), and
should poll for a condition rather than sleep for a fixed time.
