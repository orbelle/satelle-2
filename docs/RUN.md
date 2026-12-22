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

`.version` holds the major and minor (`satelle-hub.version: 2.3`), and a
person raises them by editing it. The patch is never written down: it is the
number of commits along the first parents of the released branch since the
commit that began the line, so the commit that begins 2.3 is 2.3.0. No tag is
needed.

- `go run ./cmd/dist -version -branch BRANCH` prints the version. The branch is
  `main` when none is given, and is read from `origin`, else locally.
- A commit that is not among those first parents is `MAJOR.MINOR.N-dev`, where
  N counts the ones it builds on.
- A checkout without the branch or without the whole history builds as
  `MAJOR.MINOR.0-dev` and says why.

## Publish a release

satelle-2 builds and publishes the images and the program on the factory's
machine, and GitHub only delivers the images. A rollout is a swap of the image
and nothing else. satelle-2-infra owns apps, settings, secrets and tokens, and
an app's first deploy. Tests run in the factory's stations; GitHub runs no
tests and builds nothing.

Each command takes the full commit. `RELEASE_BRANCH` names the released branch
(default `main`) and `RELEASE_DIR` the directory of the build (default
`~/.cache/satelle-2-release/COMMIT`).

1. `scripts/release/build.sh COMMIT` builds the program for Linux and macOS
   with `install.sh` and `SHA256SUMS`, an image archive for each of
   satelle-server, satelle-hub and satelle-site, and `release.json`: the
   commit, the version, the version of the schema that the images need, and each
   image's kind, archive and sha256. It needs go,
   docker, git and jq.
2. `scripts/release/publish.sh COMMIT` makes the GitHub release `vX.Y.Z` at the
   commit with `gh`. It is a draft until every file is there, so neither the
   release nor its tag is seen before. Run again, it finishes what is missing.
3. `scripts/release/live.sh COMMIT [SERVICE...]` waits for the run of the
   workflow and compares the commit in each service's `/healthz` with the one
   released. It fails when a service runs another commit or does not answer, so
   also when the workflow skipped it. A SERVICE, such as `satelle-2-site`, is
   one that is known not to exist yet: while it does not answer it is reported
   as not deployed yet and is not a failure. It needs `gh` and `curl`.

The tag starts `.github/workflows/deploy.yml`, the one workflow. For the hub,
then the server, then the site it runs `scripts/release/deploy.sh` in the GitHub
environment named after the app (`satelle-2-hub`, `satelle-2-server`,
`satelle-2-site`), which holds that app's `FLY_API_TOKEN`. An app without a
token or a machine is skipped, and `live.sh` then fails. A run that failed can be run again.
When the database is behind the schema of the release, nothing is swapped: see
[A release that changes the tables](HOSTING.md#the-two-services).

`make dist-release` builds the program's files locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform).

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
lowest value of each metric over several rounds.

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
