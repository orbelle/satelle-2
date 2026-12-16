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

## Publish a release

Releases are published only on request: a person or the release station
dispatches the `Release` workflow (`.github/workflows/release.yml`) on a
commit of main, for example `gh workflow run release.yml --ref main`. A push
to main publishes nothing, and the workflow runs no test suite (the tests run
locally and in the factory's gates first).

1. Raise `satelle-hub.version` in `.version` to the new plain `X.Y.Z` on main.
2. Dispatch the workflow. It runs `go run ./cmd/dist -release`, which fails
   before building when `.version` is not `X.Y.Z` or tag `vX.Y.Z` already
   exists (the version must be raised), then builds `satelle` for linux and
   darwin, amd64 and arm64, with the version, commit and `release` stamped,
   adds `install.sh` and writes `SHA256SUMS` over every asset.
3. The workflow tags the commit `vX.Y.Z` and publishes the release, marked
   latest, with those assets.

`make dist-release` builds the same assets locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform); it never
publishes.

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

## Add a host to a factory

Use `satelle init` only to create a new factory: it starts a new ledger
owned by the person running it. To run an existing factory on another host
(a remote machine such as nuc-agents, set up over ssh), clone its control
repository and use `satelle factory setup`, which never creates a ledger,
policy or principal. In such a clone `satelle init` refuses and points here.

```bash
git clone git@github.com:ORG/FACTORY.git && cd FACTORY   # the control repository
satelle login URL                       # sign in and join this checkout to the factory's hub
satelle factory setup --clone           # clone the members beside it, write members.local.toml, install the harness rules
satelle login URL --device --as PRINCIPAL   # the driver principal's device grant; a person with role owner approves it
satelle service install                 # run satelle serve as a user service (service-01; until then start it yourself)
satelle factory doctor                  # every check passes before this host claims a story
```

`satelle factory setup` makes only the fixes that need no person: for each
member it records a checkout at `ROOT/NAME` whose origin matches (ROOT is
`--root DIR`, by default the control checkout's parent; story worktrees go
under `ROOT/NAME-wt`), and with `--clone` it clones a missing member from
its declared origin at its main. Git never prompts (`GIT_TERMINAL_PROMPT=0`,
ssh in batch mode), so a clone that needs credentials fails and is reported
with its command; clone it yourself and run setup again. It never clones into
a non-empty directory and never changes an entry that points elsewhere. Once
the checkout has joined a hub with an applied policy, setup also runs
`satelle install --harness claude` when the claude CLI is installed. Everything
that needs a person (sign-in, the device grant, joining a hub, Git
credentials, the service, `loginctl enable-linger USER`, policy apply) is
printed as the exact command. Setup ends with the doctor's summary and exits
0 when the doctor passes, 2 when it still fails on a step left for a person
and 1 when a clone failed; running it again changes nothing.

`satelle factory doctor` is read-only: it checks the control checkout
(origin, applied revision, HEAD, uncommitted substrate changes), the
substrate at the applied revision (`satelle validate`'s checks and absolute
host paths in member commands), each member's checkout, origin and worktree
root, the agent CLIs the stations and rosters name, and the hub (reachable,
signed in, the driver's device grant). Each warn or fail names the command
that fixes it. `--json` prints the same report for a program, such as the
hub's registered hosts. Nothing runs on a timer: run the doctor when the host
or the factory changes.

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
