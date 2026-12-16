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

## Start the first host of a factory whose substrate is tracked

A factory whose Satelle 2 substrate was written and reviewed before any
ledger existed (moved from Satelle 1.x, or authored on a branch and merged)
has no ledger anywhere. Plain `satelle init` in its clone changes nothing and
names both paths: join the existing hub (`satelle login`, `satelle factory
setup`, below) or, on the factory's first host, `satelle init --first-ledger`.
In the control checkout, in this order:

```bash
git clone ORIGIN FACTORY && cd FACTORY   # the control repository, substrate committed on main
satelle validate --rev HEAD             # the substrate is valid as committed
satelle init --first-ledger             # the ledger of the factory satelle.toml names, you as owner
# run each principal grant it prints: the roles its stations and approval gates need
satelle validate --rev HEAD --plan      # against those grants
satelle policy apply main               # the first apply
satelle factory setup --clone           # member checkouts and harness rules
satelle factory doctor                  # every check passes before this host claims a story
```

`satelle init --first-ledger` reads the substrate at HEAD, refuses one that
does not validate, writes only the ignored `.satelle/runtime/` and changes no
tracked file. It refuses (exit 2) and names what exists where the factory
already has a ledger or hub: a ledger in this checkout's or the main
worktree's `runtime/`, a joined hub (`.satelle/hub.local.toml`) or `hub =` in
`satelle.toml`, so one factory never gets two ledgers. This host is the
factory's hub until the owner seeds the ledger at a hub URL (`satelle hub
seed URL`).

## Move from a Satelle 1.x install

A Satelle 1.x `.satelle/` (its `satelle.toml` has `[workflows]`, `[hook]`,
`[board]` or `[repo]` and no `name`) is not a Satelle 2 install. `satelle
init` and `satelle factory setup` refuse it (exit 2) and `satelle factory
doctor` fails (exit 1); each changes nothing and lists the 1.x `.satelle/`
and the 1.x hook files it finds among `.claude/settings.json`, `.grok/`,
`.cursor/` and `.agents/`. Satelle never removes them for you. In this order:

```bash
satelle factory doctor                  # lists what to archive or remove
mv .satelle ../REPO-satelle-1x && git rm -r -q --cached .satelle   # archive outside the repository; history keeps it
git rm .grok/hooks/satelle.json .cursor/hooks.json .agents/hooks.json   # the 1.x hook files it listed
# edit the "satelle hook ... --harness" entries out of .claude/settings.json, then commit
# write the Satelle 2 substrate on a branch (satelle help start), validate it and merge it to main
satelle init --first-ledger             # then the commands it prints (above)
```

With no Satelle 2 substrate to bring, run plain `satelle init` after the
archive instead: a new factory. While `satelle` on PATH is still 1.x,
`satelle factory doctor`'s `binary` check warns which commands would reach
it (the harness hooks without a pin, check gates whose member command runs
`satelle`) and what pins them: `satelle install --harness claude --binary
PATH`, and Satelle 2 named by absolute path in those commands or first on
`satelle serve`'s PATH.

## Add a host to a factory

Use `satelle init` only to create a new factory: it starts a new ledger
owned by the person running it (`satelle init --first-ledger` starts the
first ledger of a factory whose substrate is already tracked, above). To run
an existing factory on another host (a remote machine such as nuc-agents,
set up over ssh), clone its control repository and use `satelle factory
setup`, which never creates a ledger, policy or principal. In such a clone
`satelle init` refuses and points here.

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
