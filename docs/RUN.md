# Running a disposable factory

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

`make check` runs gofmt, `go vet`, the whole test suite under the race
detector (`go test -race -count=1 -timeout 15m -json ./...`) and
`check-goals` on that run. The train may use `make check` as is: it no
longer needs to drop `-race` to stay inside its time limit.

On a 16-thread host the race run took 96 seconds, against 291 seconds before
the integration suite ran its tests in parallel, both measured back to back
while other factory work kept the load average between 10 and 16;
[SUITE-TIMING.md](SUITE-TIMING.md) records the totals and the ten slowest
tests before and after. The 15 minute timeout leaves room for a host that
is busier still. The integration package is the longest: its tests run in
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
