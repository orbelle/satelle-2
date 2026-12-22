# Running a factory

## One machine

`make build` builds the program, `bin/satelle`. In the root of a Git
repository that is to be the factory:

```sh
satelle init          # writes .satelle/satelle.toml and .satelle/.gitignore, and no workflow
satelle check         # checks the workflows written under .satelle, and changes nothing
satelle apply         # applies the committed .satelle folder
satelle story new story.toml
satelle serve         # does the work, until it is stopped
satelle status
```

`satelle help` lists every command. No hub, sign-in or network is needed.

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
- It prints the installed path and what the installed program says its version
  is.

Coexistence with Satelle 1.x (names keep the `-2` suffix until 1.x is parked):

- When `satelle` on PATH reports a 1.x version (or no 2.x version), that file
  is left untouched and Satelle 2 is installed as `satelle-2` in the same
  directory. Use it as `satelle-2` (for example `satelle-2 help`).
- With no `satelle` on PATH (it then installs into `~/.local/bin`), or one that
  reports 2.x, it installs or replaces `satelle` and keeps the replaced file as
  `satelle.prev` beside it. Any replaced file is kept as `<name>.prev`.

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

satelle-2 builds and publishes its release; satelle-2-infra deploys it.
satelle-2 runs no `fly` or `flyctl` command, pushes no image to any
registry and never reads a Fly token; satelle-2-infra owns every change to
Fly: satelle-2-infra pushes each image to registry.fly.io from the archive
the release carries and deploys it by the digest that push reports. Tests run in the factory's
stations, so GitHub runs no tests (see
[Where the full suite runs](#where-the-full-suite-runs)).

The release train runs `scripts/release/` on a factory host for the landed
commit. satelle-2 is one repository holding the CLI and the services: the
services are built on factory hosts under the orchestrator's queue, and the
CLI, which users download from the GitHub release, is built by GitHub. Its
one workflow, `.github/workflows/cli-release.yml`, runs on a pushed `v*` tag:
GitHub builds the CLI and publishes its release, and runs no test, builds no
image, pushes to no registry and deploys nothing
(`cmd/regression/workflow_test.go` fails if any workflow does). Each command
takes the full 40-hex commit, keeps its state in `$RELEASE_DIR` (default
`${TMPDIR:-/tmp}/satelle-2-release/<commit>`), and on a failure exits
non-zero with one line naming the step, the service or asset and the cause,
and changes nothing after that step. The release-services train runs them in
this order, and `integration/release_scripts_test.go` runs the same order
against stub git, gh and services.

1. `scripts/release/build.sh COMMIT` refuses a
   commit that is not on main (`$RELEASE_MAIN`, default
   `refs/remotes/origin/main`) and a commit already built, checks the commit
   out into a scratch worktree and runs the cost gate there under 6.25% of
   one core (see [Cost gate](#cost-gate)), writing its output to
   `$RELEASE_DIR/cost-gate.log`. A failed cost gate fails the build naming
   `running the cost gate`, before anything is built, so nothing is pushed,
   tagged or deployed. Then it reads the commit's version with `go run
   ./cmd/dist -version` (see Version numbering), refusing a `-dev` version.
   It builds
   `satelle-server.Dockerfile` and `satelle-site.Dockerfile` once each at
   the commit, with `VERSION` and `COMMIT` stamped, as the local images
   `satelle-2-server:<commit>` and `satelle-2-site:<commit>`, pushes neither
   to any registry, saves each with `docker save` as an OCI image layout
   archive,
   `satelle-2-server-<commit>.oci.tar` and `satelle-2-site-<commit>.oci.tar`,
   and writes the release record `release.json` beside them: the record
   satelle-2-infra's `scripts/release-deploy.sh` reads. It names the commit
   (40 hex), the version `vX.Y.Z`, the CLI assets the release must carry
   (`go run ./cmd/dist -assets`) and, for each image, its kind (`server` or
   `site`), app, service URL, archive and the archive's sha256, and names
   no registry and no registry digest. `integration/release_record_contract_test.go` runs a
   pinned copy of `release-deploy.sh --dry-run` against a record `build.sh`
   wrote. It builds no CLI binary.
2. `scripts/release/tag.sh COMMIT` reads the release record, refuses a
   commit that is not on main and a tag `vVERSION` that `$RELEASE_REMOTE`
   (default `origin`) already holds at another commit, and pushes the tag at
   the commit. The tag starts `cli-release.yml`, which builds the CLI for
   linux and darwin, amd64 and arm64 with `go run ./cmd/dist -release`,
   checks the commit builds as the pushed tag, checks `SHA256SUMS` and
   publishes the GitHub release with every asset through `gh release
   create`.
3. `scripts/release/verify.sh COMMIT` checks each service the release
   record names: its `/healthz` answers `200` naming the commit. It then
   checks that the GitHub release `vVERSION` carries every CLI asset the
   record names, `SHA256SUMS` among them. It retries each check
   (`$RELEASE_VERIFY_ATTEMPTS`, default 30, every
   `$RELEASE_VERIFY_INTERVAL`, default 10 seconds) and fails naming the
   service or the missing asset.

satelle-2-infra deploys each service from the release record and the
archives beside it between `tag.sh` and `verify.sh`; satelle-2 takes no part
in it.

`make dist-release` builds the same assets locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform); it never
publishes.

## Server load test

A load test of satelle-server at production scale,
`TestAC1AC2AC4ServerLoadAtProductionScale` in
`integration/server_load_test.go`, measures a commit on a host. It is built
only with the `serverload` tag, so no story gate and no `go test ./...` runs
it, and GitHub does not run it: run it by hand on the commit to measure:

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
- It inits a blank ledger and seeds the generated one over it
  (`POST /v1/seed/replace-blank/sha256:<digest>`). The seed must succeed with
  satelle-server's anonymous memory (its cgroup's `anon`, read every second)
  under its limit and no out-of-memory kill. A phase in which no reading was
  taken, or a reading failed, breaks the memory limit, since its peak is
  then unknown.
- For 10 minutes a simulated driver keeps one long poll, renews the driver
  lease every 30 s and sends a command every 2 s, while two simulated readers
  pull the whole ledger and then long-poll. The 95th percentile of commands
  must be under 1 s, no request may take more than 5 s (a long poll beyond
  its 25 s wait), no request may fail, and the median of the driver's
  requests in the last minute may be no more than 50% over the first
  minute's; a minute in which the driver completed no request breaks that
  limit too. When the 10 minutes end no new request starts, and the requests
  still in flight run to their answer or failure and are judged with the
  rest.

A broken limit fails the test with a line naming the limit. Every run
writes its record to the file `SERVER_LOAD_RECORD` names (for example
`server-load.json`): the commit, the ledger's size, the seed's time, the
commands' p50, p95 and slowest request, the minute medians and
satelle-server's memory peak with the number of readings it was taken
from, so two commits' records can be compared.

## Cost gate

Every release is gated on what one act costs the hub, under a cgroup of
6.25% of one core, the share a shared-cpu-1x Fly machine allows.
`scripts/release/build.sh` runs `scripts/cost-gate.sh` at the commit before
it builds anything, and a failure stops the release. The script builds the
test binaries first, then runs them in a scope of the user's own systemd
manager (`systemd-run --user`) with `CPUQuota=6.25%`, fails unless the
scope's `cpu.max` reads `6250 100000`, and ends with one line naming the
packages whose cost tests failed. Postgres is the one
`SATELLE_TEST_POSTGRES_URL` names, or a throwaway `postgres:17-alpine`
container started with docker. A host with Go, docker and a systemd user
manager runs the same gate:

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

GitHub runs no tests. Tests run in the factory's stations, on its hosts:
story stations run the fast checks of the changed packages, and the release
train's `integration-tests` station runs the integration gate on the merged
candidate before it lands. `make check` runs the full suite (`go vet ./...`
and `go test -count=1 ./...` with Postgres, the internal, integration and
acceptance tests included) on a host, once and without the race detector.
No test run uses the race detector.

## Cost and timing tests

A test whose pass depends on wall time, CPU time or allocation bytes
carries the build tag `perf`, so `go test ./...` without tags (the story
gates, `make check`) never runs it, and a busy host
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
go test -tags perf -count=1 -v ./server/ledgerpg    # the measured values of one package
```

To compare two commits, run it at each on the same host and compare the
lowest value of each metric over several rounds. The cost gate above is the
one that stops a release.

## Checking a revision with make check

### Prerequisites

- Go at the version `go.mod` names, `make` and `git`.
- Postgres for the Postgres tests: `SATELLE_TEST_POSTGRES_URL` set to a
  server whose user may create schemas, or Docker, which `cmd/with-postgres`
  (and a plain `go test`, once per package) uses to start a throwaway
  `postgres:17-alpine` container. The container keeps its data in memory, on
  a tmpfs of at most 1 GB.
  A guard process in a session of its own removes the container when the run
  ends, also when the run is killed with SIGKILL.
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
parallel (`t.Parallel()`), each with temporary directories and ports
of its own. A test that must change the process environment
(`t.Setenv`) or that measures a wall-clock budget runs before them, on its
own. A new integration test should be parallel unless it needs
one of those, should take its environment through the command it runs
(`commandEnv`), should write its files with `writeLocked` (a file written
while another test forks can fail to run with "text file busy"), and
should poll for a condition rather than sleep for a fixed time.
