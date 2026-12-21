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
- It also downloads `satelle-upgrade-guard-<os>-<arch>`, verifies it against
  `SHA256SUMS` before installing anything and installs it beside `satelle` as
  `satelle-upgrade-guard` (a replaced guard is kept as
  `satelle-upgrade-guard.prev`), so `satelle service install` writes a guarded
  unit. A release that lists no guard leaves the guard beside it unchanged.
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
  an agent ports each factory's process and `satelle migrate repo` carries its
  stories ([Move from a Satelle 1.x install](#move-from-a-satelle-1x-install)).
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
  build` stamps it (`go run ./cmd/dist -version` prints it), and so do the
  release build and `satelle-server.Dockerfile` (through
  `scripts/build-satelle-server.sh`), so satelle-server reports the version of
  the satelle release built from the same commit.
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
No test run uses the race detector. The full suite runs once a day in the
nightly regression (see
[Where the full suite runs](#where-the-full-suite-runs)), and a release is
refused while the latest nightly run on main failed.

1. The workflow first reads the latest completed `Regression` run on main
   (`go run ./cmd/regression nightly`), nightly or dispatched; a cancelled or
   skipped run is passed over. If that run failed, the release is refused
   before anything is built, naming the run, its commit and its URL: fix
   main and dispatch `regression.yml` on main, or wait for the next nightly
   run. If it passed, or none has run yet, the release goes on and its notes
   name that run's id, commit and result, or say none has run.
   Then it runs `go vet ./...` and `go test -count=1 ./...` on the commit,
   with Postgres and the integration package included, and beside them the
   server load test once on the same commit (see
   [Server load test](#server-load-test)) and the cost gate under 6.25% of
   one core (see [Cost gate](#cost-gate)); a failure of any of them
   publishes nothing.
2. It checks out the commit, refuses one that is not a commit of
   main, and runs `go run ./cmd/dist -release`, which computes the commit's
   version (see Version numbering), refuses a commit that is not on main's
   first-parent history and a tag of that version on another commit, then
   builds `satelle` for linux and darwin, amd64 and arm64, with the version,
   commit and `release` stamped, adds `scripts/upgrade-guard.sh` as
   `satelle-upgrade-guard-<os>-<arch>` for each of those platforms, adds
   `install.sh` and writes `SHA256SUMS` over every asset.
3. Beside the assets, after the tests and the load test pass, it builds the
   images and deploys nothing (see [Hosting](HOSTING.md)): after the site's
   link check and page render check pass, it builds
   `satelle-server.Dockerfile` and `satelle-site.Dockerfile` once at the
   commit and pushes `ghcr.io/orbelle/satelle-2-server:<commit>` and
   `ghcr.io/orbelle/satelle-2-site:<commit>`, signed in with the run's own
   `GITHUB_TOKEN`. A failure of any of these fails the run naming the step,
   and nothing is published.
4. It tags the commit `vMAJOR.MINOR.N` and publishes the release with those
   assets, the load test's record, `server-load.json`, and `images.json`
   (the tag, the commit and each image by digest), not marked latest. The
   notes carry the load test's numbers and the images. satelle-2-infra
   deploys the images; once it has the server at the commit deployed and
   validated, it reports so by dispatching the `Latest` workflow
   (`.github/workflows/latest.yml`) with the commit, which marks the release
   latest unless a later version already is. Until then `satelle update` and
   the install script keep to the previous release.
5. A failed dispatch or run fails the `publish` station: the failure and its
   output are recorded on the candidate, retried on a later sweep and, past
   its rounds, the candidate holds at `publish`. The landing stands: its
   stories stay done and main is never rolled back (`satelle unpark CANDIDATE`
   publishes again). The host that drives the train needs `gh` signed in with
   the right to dispatch workflows on the member's repository.

`make dist-release` builds the same assets locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform); it never
publishes.

## Server load test

Every release is gated by a load test of satelle-server at production scale,
`TestAC1AC2AC4ServerLoadAtProductionScale` in
`integration/server_load_test.go`. It is built only with the `serverload`
tag, so no story gate, the release's `go test ./...` and the nightly
regression never run it; the release workflow's `load` job runs it once on
the release's commit and the release job waits for it:

```
go test -tags serverload -count=1 -timeout 45m -run '^TestAC1AC2AC4ServerLoadAtProductionScale$' ./integration
```

It needs docker and Go, nothing else, and runs the same way on a host
(about 15 minutes). `internal/serverload` holds the harness and
`serverload.Production` its numbers:

- It generates a ledger of 30,000 events (500 stories, then tag changes)
  whose folded state is at least 3 MiB, with blobs that make its seed
  archive at least 500 MiB.
- It builds satelle-server, starts Postgres (`postgres:17-alpine`) and
  satelle-server each in a container on one docker network, satelle-server
  limited to one CPU (`GOMAXPROCS=1`) at a 25% quota (`--cpus 0.25`) and
  1 GiB of memory without swap, behind a local proxy that forwards as Fly's
  does (`--behind-proxy`). The owner's sign-in and the driver's device grant
  are minted in the database, so no OIDC provider is needed.
- It inits a blank ledger and seeds the generated one over it, as `satelle
  hub seed URL --replace-blank` does. The seed must succeed with
  satelle-server's anonymous memory (its cgroup's `anon`, read every second)
  under its limit and no out-of-memory kill. A phase in which no reading was
  taken, or a reading failed, breaks the memory limit, since its peak is
  then unknown.
- For 10 minutes a simulated driver keeps one long poll, renews the driver
  lease every 30 s and sends a command every 2 s, while two simulated TUIs
  pull the whole ledger and then long-poll. The 95th percentile of commands
  must be under 1 s, no request may take more than 5 s (a long poll beyond
  its 25 s wait), no request may fail, and the median of the driver's
  requests in the last minute may be no more than 50% over the first
  minute's; a minute in which the driver completed no request breaks that
  limit too. When the 10 minutes end no new request starts, and the requests
  still in flight run to their answer or failure and are judged with the
  rest.

A broken limit fails the test with a line naming the limit, which the `load`
job also prints as an error annotation. Every run writes its record to
the file `SERVER_LOAD_RECORD` names: the commit, the ledger's size, the
seed's time, the commands' p50, p95 and slowest request, the minute
medians and satelle-server's memory peak with the number of readings it
was taken from. The release attaches it as
`server-load.json` and puts its summary in the notes, so a regression
between releases shows in their records.

## Cost gate

Every release is gated on what one act costs the hub, under a cgroup of
6.25% of one core, the share a shared-cpu-1x Fly machine allows. The
release workflow's `cost` job runs `scripts/cost-gate.sh --sudo`; the
images and the release wait for it. The script builds the test binaries
first, then runs them in a `systemd-run` scope with `CPUQuota=6.25%` and
fails unless the scope's `cpu.max` reads `6250 100000`. Without `--sudo`
it uses the user's own systemd manager (`systemd-run --user`), so the same
gate runs on a host with Go and docker or `SATELLE_TEST_POSTGRES_URL`:

```
sh scripts/cost-gate.sh
```

It runs:

- `TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget`
  (`server/cost_test.go`): a hub whose ledger is in Postgres answers one
  request on each `/v1` route and one command of each op `hub.Accepted`
  lists, a driver and an agent on a lease included. Every command op is
  sent on its success path, with the items, leases, gates, trains and
  pending applies it needs set up first, and must answer 200: a command
  the hub refuses commits nothing and would guard nothing. The seed routes
  are measured on a blank and on an unseeded hub of their own. The hub's
  clock stands still, so the lease expiries are read from Postgres once
  and then served from the cache for the whole run. The server's pgx
  tracer counts the statements each request sends and the argument bytes
  of its INSERT, UPDATE, DELETE, MERGE and COPY statements, and of a WITH
  statement holding one, whatever whitespace follows the verb
  (`satelle_postgres_statements_total` and
  `satelle_postgres_written_bytes_total` by route on `/metrics`). Each
  must stay within `server/testdata/cost-budget.json` and answer the status
  recorded there; an op or route without a budget fails too. A story that
  accepts a higher cost records the file again:
  `go test ./server -run '^TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget$' -record-cost-budget`.
- `TestAC4TheBudgetFailsWithTwoPointTwoPointOneNinetyFoursPerRequestExpiryRead`:
  the same requests with the lease expiries read from Postgres on every
  request, as 2.2.194 did, go over the budget: the expiry cache's clock
  moves an hour on every read, so the cache never serves a request.
- `TestAC2TheSameCommandsWriteTheSameBytesAt500And20000Items`, and under
  the `perf` tag `TestAC2TheSameCommandsCostTheSameCPUAt500And20000Items`
  and `TestAC2TheSameCommandsWriteTheSameWALAt500And20000Items`
  (`server/ledgerpg`): the same 100 commands on a ledger of 500 items and
  one of 20,000 write the same row bytes and WAL and cost the same CPU per
  command, within a factor of 1.5.
- `TestAC4UnderOverloadNoCommandCommitsForAGoneClientAndTheHubRecovers`
  (`server/ledgerpg`): offered more than the store sustains, no command
  commits after its client has gone, and the hub answers again once the
  load drops.

## Where the full suite runs

The full suite (`go vet ./...` and `go test -count=1 ./...` with
Postgres, the internal, integration and acceptance tests included) runs in
the `Regression` workflow (`.github/workflows/regression.yml`) on GitHub, off
the story path. Story gates and the release train's gates do not run it:
they run fast checks of the changed packages, and a regression is caught here
instead.

- It runs on main once a night and when dispatched
  (`gh workflow run regression.yml --ref main`). It runs `go vet` and the
  whole suite, the integration package included, once and without the race
  detector, which no test run uses. A release is refused while the latest
  run failed (see [Publish a release](#publish-a-release)).
- After a job checks that the commit is on main, `go vet` and four parts of
  the suite run at once, each its own job: part 1 is every package but the
  integration package, and parts 2 to 4 each run a third of the integration
  package's tests, so every test runs in exactly one part
  (`go run ./cmd/regression part -part N -of 4` prints a part's `go test`
  arguments). The integration package is the longest, so splitting it keeps
  the run within a few minutes. A report job joins the parts' results.
- Postgres is a `postgres:17-alpine` service container, named to the tests
  by `SATELLE_TEST_POSTGRES_URL`.
- Each run records the commit it tested: in its title, its summary and its
  `regression-<commit>` artifact, which also holds the `go test -json`
  output.
- A failing run opens the issue titled
  `Regression: the full suite fails on main`, or updates it when it is
  already open, listing the failing tests, the last commit a regression run
  passed on and the merge commits on main since. A passing run closes it.
  Raising a factory story from that issue is still done by hand.

## Cost and timing tests

A test whose pass depends on wall time, CPU time or allocation bytes
carries the build tag `perf`, so `go test ./...` without tags (the story
gates, `make check`, the nightly regression) never runs it, and a busy host
cannot fail a story on a millisecond.
`TestAC1NoTestBuiltWithoutThePerfTagMeasuresWallTimeCPUTimeOrAllocation`
(`integration/perf_tag_test.go`) fails on any test built without the tag
that measures (`time.Since`, `runtime.ReadMemStats`, `Getrusage`,
`testing.AllocsPerRun`, `testing.Benchmark` or `internal/perf`), and on
any `Sub` of a time read from `time.Now()` in the same function: a
variable, slice slot or struct field set from it. A test of how a wait is
woken proves the cause instead of timing it: it makes every other cause
wait longer than the test, as `hub.Server.Probe` (`HeadProbe` in
`server.Config`) does for the head watcher's probe.

A perf test measures and reports; it asserts no bound of its own. It calls
`perf.ReportDuration`, `perf.ReportBytes` or `perf.Report`
(`internal/perf`) with a metric name, the value, a ratio and an absolute
floor; lower is better. `perf.Measure` and `perf.Span` take the CPU time,
wall time and bytes allocated of a piece of work.

```sh
scripts/perf.sh BASE        # e.g. scripts/perf.sh origin/main
PERF_ROUNDS=5 scripts/perf.sh BASE   # up to 5 rounds for a package that exceeds BASE
scripts/perf-under-load.sh BASE     # perf.sh 3 times beside a CPU-bound load on half the cores
```

`scripts/perf.sh` (`go run ./cmd/perf`) builds the perf tests of the work
tree (HEAD) and of BASE (a copy of that commit), four packages at a time, then runs them one at a
time, BASE and HEAD in turn, so both sides see the same host load. A
package whose metrics at HEAD exceed BASE's is measured again, the order
of the sides alternating, up to three rounds (`PERF_ROUNDS`); a package
within its bounds is not measured again. It keeps the lowest value of each metric on each side and
fails only when HEAD's value exceeds BASE's by more than the metric's
ratio and by more than its floor, or when a perf test fails at HEAD. Each
failure names the test and the metric. A metric BASE does not report is
shown, not compared. The test binaries are built with `-trimpath`, so
BASE's unchanged packages come from the build cache.

`scripts/perf-under-load.sh BASE [RUNS]` runs `scripts/perf.sh BASE` RUNS
times (3 by default) beside one CPU-bound process for every second core,
and stops both the load and the run in progress once
`PERF_UNDER_LOAD_SECONDS` (600 by default) have passed, failing the runs
that did not finish. It proves perf.sh holds on a busy host; run it on a
gate host with no coding sessions, or once on a shared host, never on
every core and never unbounded.

## GitHub checks as a factory signal

A member names the GitHub Actions workflows whose runs the factory watches
in `checks`, beside its origin on github.com:

    [members.app]
    origin = "git@github.com:owner/app.git"
    checks = ["Regression", "Native platform checks", "Release"]

The primary driver reads, every five minutes and through `gh`, the latest
completed run of each such workflow on the member's main and on each of its
open pull requests. A failed run (failure, timed out or startup failure) is
recorded once as a `check.run` event with its run URL, commit and the
failing tests from the run's failed log, and `satelle status --attention`
lists it (kind `check`) until a later run of that workflow on that branch
passes or the pull request closes, both recorded as `check.run` too. When
`gh` is not signed in on the host the driver says so once in its log and
goes on with its sweep; it reads the runs again once `gh` is signed in.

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
changes nothing and exits non-zero naming the cause. They also download the
release's `satelle-upgrade-guard-<os>-<arch>`, verify it against `SHA256SUMS`
before replacing anything, and install it beside the binary as
`satelle-upgrade-guard`, keeping the previous guard as
`satelle-upgrade-guard.prev` with `<name>.prev`. `--rollback` swaps
`<name>.prev` back in and keeps the build it replaced as `<name>.prev`, and
swaps the guard with `satelle-upgrade-guard.prev` the same way when it is there.
`SATELLE_RELEASE_BASE` points it at a mirror, as for `install.sh`.

`satelle status` and `satelle doctor` print a line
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

The same table overrides the policy's admission rule for this host:
`pressure = { cpu = 30.0 }` (the /proc/pressure "some" avg60 percentage above
which serve starts no new session), `buffers = { unit = 4 }` (the work bound
for a check resource or station before its upstream stations start no new
session) and `pressure_dir` (where the pressure files are read, default
`/proc/pressure`).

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

A host runs fewer performer sessions than the policy's `[driver]
max_parallel` with its own limit in the same file:

```toml
[driver]
max_parallel = 2   # this host only; 0 starts no session here
```

The host's serve keeps at most that many agent sessions while the other hosts
keep the policy's limit. With `0` it starts none, and as primary it still runs
the gates, the reviews and the train. A host can lower the factory's limit,
never raise it: a value above the policy's is refused, naming both values, by
`satelle validate` and by `satelle serve` at start, and a serve whose applied
policy is later lowered below it logs the refusal and keeps the policy's
limit. `satelle status` lists each host's sessions against its own limit.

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
explicit recovery for a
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
open_days = 3     # optional: the limit follows 3 days of the factory's throughput
over_limit_roles = ["owner", "operator"]   # the default
```

The limit in force is the larger of `open_limit` and `open_days` times the
stories done per day over the last 7 days (stories done, never cancelled,
counted by their last advance, story done or story close in the window, and
rounded up). Without `open_days` it is `open_limit`.

The limit bounds the unstarted backlog: the stories not yet started, those in
the inbox (unconfirmed included) and those queued at their workflow's start
station. A story at a later station (running, approved, waiting for the
train) is not counted, nor is a cancelled story, such as one raised to
record work done outside the factory and cancelled with `--landed-at`. The
limit applies to agent principals only: at or above it, an agent's `satelle
story new FILE` raises the story unconfirmed into the inbox with the reason
(`over_limit` on `story.new`), and only a principal holding a role
`over_limit_roles` names confirms it (`satelle story confirm ID`), a person
or an agent alike; a principal without one is refused with the role it lacks
and the command a holder runs. Below it, the story is
raised as with no limit. A person's story new, `satelle story new FILE
--superseding ID` (ID an open story it replaces) and a story an open story
names in its dependencies are raised as with no limit. `satelle status` (and
`status --json`, under `flow`) shows the unstarted count against the limit
in force, how it was computed (`limit_in_force`) and the stories waiting for
a role to confirm them (`awaiting_person`), oldest first. Story
new no longer defers: `flow.deferred` files an earlier limit deferred are
still listed while waiting. `satelle validate` refuses zero, a negative or a
non-integer value at `flow.open_limit`. The kernel holds no default limit.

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

Moving to Satelle 2 is three steps: update the host, port each factory's
process, then carry its items.

```bash
satelle-2 migrate host --plan    # every 1.x binary, service, global hook entry, cache and state directory, and each checkout with 1.x hooks; changes nothing
satelle-2 migrate host           # from here on satelle is Satelle 2
# an agent ports the process: it reviews the 1.x .satelle against the Satelle 2 substrate, writes the factory's own, removes the 1.x files;
# the owner lands it, then satelle init --first-ledger, the grants and satelle policy apply main
cd REPO && satelle migrate repo --plan   # the open 1.x stories it would carry; no process file
satelle migrate repo             # raises each into the inbox unconfirmed; satelle story confirm ID queues it
```

`satelle migrate host` reads each 1.x ledger's sync state with the 1.x binary
(`ledger status --json`) and archives the host whatever that state, grouping
the ledgers: synced; ahead of their store (unsynced 1.x changes, kept only in
the archive) or behind it, each named with the 1.x command that syncs it from
the archive (`cd PATH && SATELLE_HOME=ARCHIVE/state ARCHIVE/bin/satelle ledger
push`, or `ledger pull`); unreadable by 1.x, with the reason's first line;
Satelle 2 factories registered with 1.x, left as they are; and orphaned
ledgers naming a checkout no longer on the host, shown as a count. The record
(and `--json`) lists every ledger with its group and path. Then it stops, disables and removes the 1.x user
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

`satelle migrate repo` is input tooling only: it writes and removes no
process file, and opens no branch or pull request. Converting a factory's
workflows, gates, skills and principles is an agent's work: it reviews the
1.x `.satelle/` against the Satelle 2 substrate and transfers it by hand. The
command reads the factory's 1.x ledger directly (the project under the 1.x
state directory whose `repo.path` is the checkout), from `--v1-state DIR`,
`~/.satelle`, or the state archive the newest `satelle migrate host` record
names. `--plan` lists each open 1.x story with its status, member and title.
With a Satelle 2 policy applied, each open 1.x story is raised into the inbox
unconfirmed (`story.import`), carrying its 1.x id, status, a history summary
and its 1.x events (verified, or marked unverified); a story already carried is
not raised twice, and the output names the Satelle 2 story it became. With no
policy applied yet it writes a draft per story under
`.satelle/runtime/migrate/1x-stories/` and says the process must be ported and
applied before the drafts are raised.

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

`satelle doctor`, `satelle status` and every `satelle serve` start check
the host: the ledger (present or joined), the first apply, each member's
checkout and the declared principals' grants. A failing check is named with
its repair ("Host check failed: member lib: ...; repair: satelle factory
setup."); `satelle doctor` names a missing ledger too. A session's start
context carries no host check, no ledger totals and no list of workflows:
only what bears on its work. `satelle serve` refuses (exit 2) to drive while
the ledger is missing or a member's checkout is unmapped or gone, since it
would dispatch into a broken host.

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
The shared check protocol is separate.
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

`make check` runs gofmt, `go vet`, the whole test suite with Postgres
(`go run ./cmd/with-postgres go test -count=1 -timeout 15m -json ./...`)
and `check-goals` on that run. The train may use `make check` as is.

On a 16-thread host the race run took 96 seconds, against 291 seconds before
the integration suite ran its tests in parallel, both measured back to back
while other factory work kept the load average between 10 and 16. After
merging main at 3e47889, with about 270 more tests and Postgres, the run `make check` makes took 217 s. The 15 minute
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
