# Satelle 2

A fresh implementation of a Jidoka software factory. Detect abnormal work where
it originates, stop only what is affected, and correct the process that let it
happen. Operators supply missing judgement, authority or capability, not routine
supervision.

Satelle 2 is a standalone Go implementation. It does not connect to Satelle
1.x, satelle.dev, live repositories or production infrastructure. The initial
substrate is for disposable factories, with a local directory forge and
release destination. It has no hosted-service or GitHub dependency.

## Start here

Build on Linux with Go 1.25+ and Make. `make build` produces `bin/satelle`
and `bin/satelle-server-2` without installing either. Use the explicit paths;
do not replace a machine's existing `satelle` executable.

```sh
make build
go build -o bin/labels ./examples/labels
root=$(mktemp -d)
mkdir "$root/forge"
bin/satelle -dir "$root/state" -forge "$root/forge" init
bin/satelle -dir "$root/state" -actor worker do <<'JSON'
{"Op":"submit","ID":"en","Fields":{"intent":"English greeting","label":"Hello"}}
JSON
bin/satelle -dir "$root/state" -actor worker -adapter "$PWD/bin/labels" work
bin/satelle -dir "$root/state" report
```

The story should now be at `code`. See [running a factory](docs/RUN.md)
for the complete two-story example, pooled work and trusted adapter boundary.
`integration/cli_test.go` exercises the complete path in fresh processes.

## One authority, two workflows

* The [kernel](kernel/) checks declared routes, obligations and underlying
  authority. The [factory](factory/) provides configurable standard work.
  A factory owns its declarations, not new grants.
* [Stories](docs/STORIES.md) run in parallel. A proposal is the local forge's
  PR equivalent. An independent, authorised reviewer approves evidence that
  the workflow ran on that exact revision. This is not a code review or a release.
* [Shared delivery](docs/DELIVERY.md) builds a distinct candidate, runs
  integration and independently evaluates the original objective. A failed
  candidate is contained. Proven causes return to coding; an interaction or
  infrastructure problem is not assigned to an arbitrary story.
* [Operator requests](docs/DECISIONS.md) distinguish a decision, an approval
  and an action. [Staged adoption](docs/ADOPTION.md) operates on a disposable
  predecessor, not a live 1.x installation.
* [The optional service](docs/SERVER.md) hosts the same authority for multiple
  machines. Stories, goals, claims, evidence, approvals and reports are not
  asynchronously replicated. A disconnected worker cannot commit progress.

## Local checks

```sh
make test           # unit, integration and acceptance tests
make release-check  # mandatory; reruns fresh tests and checks the baseline
go test -race -count=1 ./...
```

Run from the repository root. Use `go test -count=1 ./...` for detailed failures.
Put unit tests beside the code and integration tests under `integration/`.
Each [original release outcome](docs/GOALS.md) has a top-level test in
`acceptance/`. Use real product interfaces with local fixtures
at external boundaries. No manual pass file, skipped scenarios or stubs.

The release check runs fresh Go tests and checks the results against the
contract. It detects missing tests, not meaningless assertions. Before release
an independent evaluator must check the evidence against the original intent,
including what the tests actually exercise. See [release procedure](docs/BRIEF.md#initial-release).
