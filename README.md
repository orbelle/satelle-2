# Satelle 2

A fresh implementation of a Jidoka software factory. Detect abnormal work where
it originates, stop only what is affected, and correct the process that let it
happen. Operators supply missing judgement, authority or capability, not routine
supervision.

Satelle 2 is a standalone Go implementation. The kernel starts blank.
Workflows belong to a repository or company's substrate, not the kernel.
No hosted service, GitHub account or Satelle 1.x is required.

Satelle is licensed under the [MIT License](LICENSE). The Go module path
is `github.com/orbelle/satelle/v2`.

## One program, configuration per project

Read [What a factory is made of](docs/FACTORY.md) first. Then
[From nothing to the first finished story](docs/START.md) leads an agent through
the whole set-up of a factory with commands, up to a story that is done on a
remote machine. `satelle help start` prints it.

`make build` builds `bin/satelle`. From the root of a Git repository
that is to be the factory, run:

```sh
satelle init
satelle check
satelle apply
satelle story new story.toml
satelle serve
satelle status --json
```

`init` writes `.satelle/satelle.toml` and `.satelle/.gitignore`, and no
workflow: a factory writes its own under `.satelle/`, commits it and applies
it. It also installs the hooks of Satelle for each agent program, in files
that it names and that are committed too. `story new` raises a story
from a TOML file and `serve` does the work.
The ledger is in `.satelle/runtime/`, which Git ignores. `satelle help`
lists every command. `satelle` without a command, in a terminal, shows the
factory on one screen until `q` ends it, and changes nothing.

A workflow file can name a schedule, for work that recurs. `satelle status`
shows each one, and these act on it:

```sh
satelle schedule start tidy
satelle schedule hold tidy "the disk is replaced"
satelle schedule unhold tidy
```

[The files of a factory](docs/SUBSTRATE.md#schedules) says how one is written.

A factory needs no server. To see it from anywhere, and to work for it on several
machines, sign each machine in to one:
[Sign a machine in](docs/RUN.md#sign-a-machine-in).

## Start here

Read [What a factory is made of](docs/FACTORY.md) first. It is one short page on the files of a
factory, how work goes in it, and the smallest one that works. `satelle help factory` prints
the same page.

[What Satelle is](docs/PRINCIPLES.md) holds the principles that define it. What it
does in detail is what its tests show: `make behaviours` lists them by area, and runs
none.

The program runs on **Linux and macOS**, on amd64 and arm64. See
[platform instructions](docs/PLATFORMS.md) for builds without Make and local
ZIP packages. Use Go 1.25+ to build from source and Git for the integration
tests.

To install a published release on Linux or macOS instead (no checkout or
toolchain; a 1.x `satelle` on PATH is left alone and Satelle 2 installs beside
it as `satelle-2`), see [Install a release](docs/RUN.md#install-a-release):

```sh
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
```

`make build` and `make dist` produce only the CLI. `make build-server` builds
`satelle-server` and `satelle-hub`, and `make dist-server` packages the hub.
[Hosting](docs/HOSTING.md) describes the image contract. [Live rows](docs/LIVE.md)
says how the list of stories reads a factory, and how the other pages will. `images.toml` says what the images hold
(versioned from `.version`). A release is built and published on a
machine of your own with `scripts/release/build.sh` and `scripts/release/publish.sh`
([Publish a release](docs/RUN.md#publish-a-release)). `publish.sh` has
`.github/workflows/worker.yml` copy the image of the worker to
`ghcr.io/orbelle/satelle-2-worker`. A release changes no server that runs:
[Run the image](docs/HOSTING.md#run-the-image) says how to run and update one. The only other
GitHub workflow, `.github/workflows/swap.yml`, puts the images of a release on two apps at Fly.
It is started by hand or by a program, never by a release, and waits for a confirmation
([Put a release on Fly](docs/RUN.md#put-a-release-on-fly)). Tests run
in the factory's stations; GitHub runs no tests.

## Local checks

```sh
make test           # unit and integration tests
make check          # gofmt, go vet and the whole suite with Postgres
make test-postgres  # only the Postgres tests of internal/pgtest and cloud/
make shots          # screenshots of the story list, in shots/
make pictures       # makes the pictures anew that the pages are compared with
make behaviours     # what Satelle does, as its tests say it
make measure-pages  # what each page costs on a large ledger, under the calls of 120 machines
make measure-live   # what the live rows of docs/LIVE.md cost, for an event and for a load
sh scripts/real-size.sh  # whether the built server bears a factory of real size within its live limits
go test -count=1 ./...
```

Some tests need a real Postgres server, as `satelle-server` and `satelle-hub`
do. The machine decides which: it gives the address of one, or it has docker.

- `SATELLE_TEST_POSTGRES_URL` set: the tests use the server that it names and
  start no container for Postgres. Each test has its own database, removed
  afterwards. What a killed run left is removed by the next run on that server.
  **It is never the database of a server in use, nor any database on that
  server.** [docs/RUN.md](docs/RUN.md#prerequisites) says what the server needs.
- Unset: `make check` and `make test-postgres` start a throwaway
  `postgres:17-alpine` container with docker (rootless or rootful) on a free
  loopback port below the host's ephemeral range, export
  its URL as `SATELLE_TEST_POSTGRES_URL`, run the tests and remove the
  container (`cmd/with-postgres`; [docs/RUN.md](docs/RUN.md#prerequisites)
  says what it needs from Docker). A plain `go test` does the same once per
  test package that needs it.
- No Postgres can be reached in either way: `make check` and
  `make test-postgres` run no test. A line that begins
  `with-postgres: no Postgres for the tests: ` says what is missing. In a plain
  `go test` the Postgres tests fail and say how to provide Postgres. They never
  skip. Only the tests of the container itself are skipped, where an address is
  given.

For example, against a server that is there only for tests:

```sh
SATELLE_TEST_POSTGRES_URL=postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable make test-postgres
```

The tests of the story list open it in a real Chromium, and a test of
`./cmd/satelle` runs the extension for pi in one. They take the program that
`SATELLE_TEST_BROWSER` names, else `chromium`, `chromium-browser`,
`google-chrome`, `google-chrome-stable` or `chrome` on PATH. With none they fail
with a message that says so. They never skip.

Run from the repository root. Use `go test -count=1 ./...` for detailed failures.

A test package that runs Git calls `testutil.RunWithoutGitFsync` (or
`testutil.DisableGitFsync`) from its `TestMain`, which puts `core.fsync=none` in
the environment through `GIT_CONFIG_COUNT`, never in a Git configuration file.
A test package whose code reads the environment calls `testutil.WithoutWorker`
from its `TestMain`, so that it says the same on a started worker.
Put unit tests beside the code and integration tests under `integration/`.
An integration test is one of the paths of a user in [RUN](docs/RUN.md#the-paths-of-a-user).
The test of a detail belongs to its package.
An integration test starts a command with `commandEnv` (`integration/env_test.go`):
an environment built from nothing, with `HOME`, the XDG directories, `TMPDIR` and
`GOTMPDIR` under the test's root, plus the variables the test names. The host's
environment never reaches it, and a test fails any use of `os.Environ` there;
Go toolchain commands take `toolchainEnv`, the host's Go variables only.
