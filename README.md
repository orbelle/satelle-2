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

## One CLI, configuration per project

Install `satelle` once on the host's `PATH`. From the root of a new single
repository or multi-repository factory, run:

```sh
satelle init
satelle story new story.md
satelle status --json
```

`init` creates `.satelle/satelle.toml` (name, mode observe, member self with
the origin remote), `.satelle/.gitignore` and a schema 3 ledger under
`.satelle/runtime/` that records a hub ID and you, the person running it, as
principal owner (roles owner and operator). Track the ignore rules,
`satelle.toml` and your `.satelle/factory.json` in Git. No workflow is
generated. `story new` raises a story from a file with TOML front matter
(SPEC appendix A.2) and prints its `sto_` ID; `status --json` prints the
monitor frame. Every ledger event records actor, actor kind, session
(`SATELLE_SESSION`) and host, and is hash-chained. A schema 2 ledger is still
read and is upgraded to schema 3 at its first write. See [commissioning](docs/COMMISSION.md)
for the configuration format and clone behaviour. Subdirectories use the same
project up to the Git checkout boundary. For pooled work, point the CLI at
the shared authority with `-server`; never sync ledgers.

For a local agent project, `agent-hooks` prints opt-in Grok or Claude
registrations. `check-agent` verifies the files and `bind-agent` ties a
native session to a live lease. [Verify actual client interception](docs/COMMISSION.md#project-hooks-for-individual-file-tools)
before dispatch. A blank installation alone controls no client.

## Start here

The CLI, server and optional native hook target **Linux, macOS and Windows**
on amd64 and arm64; Linux is first, CI runs ubuntu only, and macOS and Windows return in a later platform story. See [platform instructions](docs/PLATFORMS.md) for
Windows PowerShell, builds without Make and local ZIP packages. Use Go 1.25+
to build from source and Git for the integration tests. To evaluate alongside
1.x, use the explicit binary and disposable state below without changing `PATH`.

To install a published release on Linux or macOS instead (no checkout or
toolchain; a 1.x `satelle` on PATH is left alone and Satelle 2 installs beside
it as `satelle-2`), see [Install a release](docs/RUN.md#install-a-release):

```sh
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
```

`make build` and `make dist` produce only the CLI. The [self-hosted
server](docs/SERVER.md) has independent build and packaging targets, and
`make build-site` builds `satelle-site`, the public site (landing, product and
docs pages; set `SATELLE_SITE_SERVER_URL` to the server's origin and run
`satelle-site serve`).
[Hosting](docs/HOSTING.md) describes the image contract. This repository keeps
the Dockerfiles (versioned from `.version`); each release builds the server
and site images at its commit and publishes them beside the release. It
deploys nothing: `satelle-2-infra` deploys every app.

Linux and macOS:

```sh
make build
root=$(mktemp -d)
root=$(cd "$root" && pwd -P)
bin/satelle -dir "$root/state" init
bin/satelle -dir "$root/state" report
```

Expect `{"Blank":true,"Sequence":0}`. No workflow, agent identity, role,
repository or tool permission is installed. With `-dir`, `init` creates only Satelle's
state and lock in the directory you chose. It does not touch agent settings,
instruction files or Git hooks. See [commissioning and optional agent
constraints](docs/COMMISSION.md) to supply your own workflows.

## Optional delivery example

To try the **disposable** [delivery pack](substrate/delivery/workflow.json)
instead, continue from the blank state above. This explicit example command
opts into sample principals, stories, proposals and shared delivery:

```sh
go build -o bin/labels ./examples/labels
mkdir "$root/forge"
bin/satelle -dir "$root/state" -forge "$root/forge" commission-example
bin/satelle -dir "$root/state" -actor worker do <<'JSON'
{"Op":"submit","ID":"en","Fields":{"intent":"English greeting","label":"Hello"}}
JSON
bin/satelle -dir "$root/state" -actor worker -adapter "$PWD/bin/labels" work
bin/satelle -dir "$root/state" report
```

The story should now be at `code`. See [running a factory](docs/RUN.md)
for the complete two-story example, pooled work and trusted adapter boundary.
`integration/cli_test.go` exercises the complete path in fresh processes.

## One authority, two workflows in the delivery example

* The [kernel](kernel/) checks declared routes, obligations and underlying
  authority. The [factory](factory/) provides configurable standard work.
  A factory owns its declarations, not new grants.
* Stories run in parallel. A proposal is the local forge's
  PR equivalent. An independent, authorised reviewer approves evidence that
  the workflow ran on that exact revision. This is not a code review or a release.
* Shared delivery builds a distinct candidate, runs
  integration and independently evaluates the original objective. A failed
  candidate is contained. Proven causes return to coding; an interaction or
  infrastructure problem is not assigned to an arbitrary story.
* Operator requests distinguish a decision, an approval
  and an action.
* [The optional service](docs/SERVER.md) hosts the same authority for multiple
  machines. Stories, goals, claims, evidence, approvals and reports are not
  asynchronously replicated. A disconnected worker cannot commit progress.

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
  schemas): the tests use it, each test in its own schema, dropped afterwards.
- Unset: `make check` and `make test-postgres` start a throwaway
  `postgres:17-alpine` container, from its mirror on ghcr.io/orbelle at a
  pinned digest ([docs/RUN.md](docs/RUN.md#container-images)), with docker (rootless or rootful) on a free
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
`AWS_SECRET_ACCESS_KEY`), or else a throwaway `seaweedfs` container when
docker holds its mirror (`docker pull` the `ghcr.io/orbelle/seaweedfs` line of
`scripts/mirrored-images.tsv`, with its digest); the tests never pull it.

For example, against a server you already run:

```sh
SATELLE_TEST_POSTGRES_URL=postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable make test-postgres
```

Run from the repository root. Use `go test -count=1 ./...` for detailed failures.

## When CI is down

The Release workflow builds and pushes the server image; that is the default
and the only path while GitHub Actions runs. When CI is down,
`scripts/push-image.sh` builds the server image on any machine with docker
and pushes `ghcr.io/orbelle/satelle-2-server:<commit>` for the commit checked
out. It refuses a tree with changes and a commit not on `origin/main`, and
signs in with `GITHUB_TOKEN` (or `gh auth token`), which must be allowed to
write orbelle's packages. It is the path for when CI is down, never the
default: it publishes no release, and the next Release run builds the same
commit's image again.

Tests write lightly, since their ledgers and repositories are thrown away. In
a test binary, and in the satelle the integration suite builds with the build
tag `satelle_testfixture`, writes are throwaway (`hostfs.Throwaway`): ledgers
open SQLite with `synchronous(OFF)` and `hostfs.Sync` and `hostfs.SyncDir`
skip fsync. A production build never takes that tag, opens with
`synchronous(FULL)` and fsyncs as before. A test package that runs Git calls
`testutil.RunWithoutGitFsync` (or `testutil.DisableGitFsync`) from its
`TestMain`, which puts `core.fsync=none` in the environment through
`GIT_CONFIG_COUNT`, never in a Git configuration file. The integration suite
gives each test its satelle as a reflink clone (`testutil.CloneFile`) where
the filesystem allows one.
A new command's help, hub op, hook session fact, doctor check, sweep step or
status frame section is a new file, not a line in a shared list
([CONTRIBUTING.md](CONTRIBUTING.md)).
Put unit tests beside the code and integration tests under `integration/`.
An integration test starts a command with `commandEnv` (`integration/env_test.go`):
an environment built from nothing, with `HOME`, the XDG directories, `TMPDIR` and
`GOTMPDIR` under the test's root, plus the variables the test names. The host's
environment never reaches it, and a test fails any use of `os.Environ` there;
Go toolchain commands take `toolchainEnv`, the host's Go variables only.
Each [original release outcome](docs/GOALS.md) has a top-level test in
`acceptance/`. Use real product interfaces with local fixtures
at external boundaries. No manual pass file, skipped scenarios or stubs.

The release check runs fresh Go tests and checks the results against the
contract. It detects missing tests, not meaningless assertions. Before release
an independent evaluator must check the evidence against the original intent,
including what the tests actually exercise.
