# Satelle 2

A fresh implementation of a Jidoka software factory. Detect abnormal work where
it originates, stop only what is affected, and correct the process that let it
happen. Operators supply missing judgement, authority or capability, not routine
supervision.

Satelle 2 is a standalone Go implementation. The kernel starts blank.
Workflows belong to a repository or company's substrate, not the kernel.
No hosted service, GitHub account, Satelle 1.x or satelle.dev is required.

Satelle is licensed under the [MIT License](LICENSE). The Go module path
is `github.com/orbelle/satelle/v2`.

## One program, configuration per project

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
it. `story new` raises a story from a TOML file and `serve` does the work.
The ledger is in `.satelle/runtime/`, which Git ignores. `satelle help`
lists every command.

A factory needs no server. To see it from anywhere, sign the machine in to one
with `satelle login URL` and run `satelle join` in the factory: from then on
`serve` sends each event of the ledger there.

A second machine joins the same factory from its own checkout, with
`satelle login URL` and `satelle join`. The hub names one machine prime. It
hands the steps and gates out, and `serve` does some of them on each machine: a
machine gets only what its agents, secrets and repositories allow. When the
prime stops, another takes over. Commands that change the factory work on the
prime. `satelle login --device URL` signs a machine in only
for work: it is prime only when no machine of a person can be. `satelle
hand-back` gives the role up until `satelle join` is run again. `satelle status`
shows what each machine does and why an item waits. Commits go from machine to
machine through the git remote of the repository (the remote of its branch, else
`origin`), on branches `satelle/ITEM.COMMIT` that go when the item has ended. A
repository without a remote, and an item without a repository, are worked on by
the prime only.

To set up a machine with nobody there, make a key once on a machine that is
signed in: `satelle key new NAME --to COMMAND`. You confirm it in the browser,
and COMMAND, such as the program of a store of secrets, takes the private half
on its standard input. `satelle login URL --key` then signs any machine in with
it, from `SATELLE_AGENT_SIGNIN_KEY` or from what `--key-from COMMAND` prints.

## Start here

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
`satelle-hub` and `satelle-server`, `make dist-server` packages the hub, and
`make build-site` builds `satelle-site`, the public site (landing, product and
docs pages; set `SATELLE_SITE_SERVER_URL` to the server's origin and run
`satelle-site serve`).
[Hosting](docs/HOSTING.md) describes the image contract. This repository keeps
the Dockerfiles (versioned from `.version`). satelle-2 builds and publishes
its release on the factory's machine with `scripts/release/`: `build.sh`,
`publish.sh` and `live.sh`
([Publish a release](docs/RUN.md#publish-a-release)). The release's tag starts
`.github/workflows/deploy.yml`, the one GitHub workflow, which only swaps the
images in: the server first, which sets up its database when it starts, then the
hub, then the site. satelle-2-infra owns apps, settings, secrets and tokens. Tests run
in the factory's stations; GitHub runs no tests.

## Local checks

```sh
make test           # unit, integration and acceptance tests
make release-check  # mandatory; reruns fresh tests and checks the baseline
make check          # the forge's check in one command: gofmt, go vet, JSON test run, check-goals
                    # (a package with no tests fails it: check-goals blocks on any skip)
make test-postgres  # only the Postgres tests (internal/pgtest, server/...)
go test -count=1 ./...
```

Some tests need a real Postgres server: the satelle-server sign-in store runs
one contract suite against its files and against Postgres. They get one this
way:

- `SATELLE_TEST_POSTGRES_URL` set (a `postgres://` URL whose user may create
  schemas, databases and roles): the tests use it, each test in its own schema
  or its own database, dropped afterwards.
- Unset: `make check` and `make test-postgres` start a throwaway
  `postgres:17-alpine` container with docker (rootless or rootful) on a free
  loopback port below the host's ephemeral range, export
  its URL as `SATELLE_TEST_POSTGRES_URL`, run the tests and remove the
  container (`cmd/with-postgres`; [docs/RUN.md](docs/RUN.md#prerequisites)
  says what it needs from Docker). A plain `go test` does the same once per
  test package that needs it.
- Neither docker nor the variable: the Postgres tests fail with a message
  saying how to provide Postgres. They never skip, since check-goals refuses
  skips.

The blob store's contract suite runs against a fake S3 client always, and
against a real S3-compatible store when one is available:
`SATELLE_TEST_S3_ENDPOINT` (with `AWS_ACCESS_KEY_ID` and
`AWS_SECRET_ACCESS_KEY`), or else a throwaway `chrislusf/seaweedfs` container
when docker holds that image (`docker pull chrislusf/seaweedfs`); the tests
never pull it.

For example, against a server you already run:

```sh
SATELLE_TEST_POSTGRES_URL=postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable make test-postgres
```

Run from the repository root. Use `go test -count=1 ./...` for detailed failures.

Tests write lightly, since their ledgers and repositories are thrown away. In
a test binary, and in a program built with the build
tag `satelle_testfixture`, writes are throwaway (`hostfs.Throwaway`): ledgers
open SQLite with `synchronous(OFF)` and `hostfs.Sync` and `hostfs.SyncDir`
skip fsync. A production build never takes that tag, opens with
`synchronous(FULL)` and fsyncs as before. A test package that runs Git calls
`testutil.RunWithoutGitFsync` (or `testutil.DisableGitFsync`) from its
`TestMain`, which puts `core.fsync=none` in the environment through
`GIT_CONFIG_COUNT`, never in a Git configuration file.
A new help topic entry, hub op or
status frame section is a new file, not a line in a shared list
([CONTRIBUTING.md](CONTRIBUTING.md)).
Put unit tests beside the code and integration tests under `integration/`.
An integration test starts a command with `commandEnv` (`integration/env_test.go`):
an environment built from nothing, with `HOME`, the XDG directories, `TMPDIR` and
`GOTMPDIR` under the test's root, plus the variables the test names. The host's
environment never reaches it, and a test fails any use of `os.Environ` there;
Go toolchain commands take `toolchainEnv`, the host's Go variables only.
Each [original release outcome](docs/GOALS.md) needs a top-level test in
`acceptance/`. Only G02 has one: the others ran on the first workflow engine,
which is gone, and `check-goals` reports them missing until the current
engine has its own. Use real product interfaces with local fixtures
at external boundaries. No manual pass file, skipped scenarios or stubs.

The release check runs fresh Go tests and checks the results against the
contract. It detects missing tests, not meaningless assertions. Before release
an independent evaluator must check the evidence against the original intent,
including what the tests actually exercise.
