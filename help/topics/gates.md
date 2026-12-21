Gates are the obligations a station presents to: check, judge, assess, approval, word.

MECHANISM

When a station presents, the driver runs its gates against the exact revision. Evidence is bound to revision,
policy and gate digest; an agent's own report of a pass is never evidence.

    check      a named command (exit 0 passes) or a builtin, run on a clean detached checkout of the revision
    judge      a read-only panel from a roster, of a family other than every performer's (satelle help judges)
    assess     at the start station only: a cold judge rates the story's risk before it is placed (satelle help judges)
    approval   a principal holding role, distinct from every performer; by default a reviewer agent
    word       a person principal holding role; never an agent

Builtins: fields (predicates on item fields: present, equal, matches, in; with shape = true also the item kind's
shape from .satelle/kinds/, satelle help stories), scope (git diff base..revision within the station's scope),
policy-validate, migration-preview, weakening, coverage. A fields gate reads the item's fields, its category, its
tags (one per line) and each acceptance criterion under its ID (AC1, AC2, ...).

TRANSITIONS

Only the kernel moves an item, and it computes every move from recorded facts (SPEC 22.5); no command, the
driver's included, names a target station or state. satelle done records the presentation (revision, base,
policy, epoch) and ends the lease; the item stays at its station. The driver submits the results of a station in
one submission holding a result for every gate the station declares, for the item's current presentation and
the station it is at: an incomplete set, a stale presentation, another station or an undeclared gate is refused
and the item is unchanged. When all pass, the item moves to the station's next in the same transaction; a
rejection within rounds returns it by the station's declared return; with rounds spent it holds. A verdict is
recorded only when every reviewer's family, as the applied pool declares it, differs from every performer's and
an approval's reviewer holds the gate's role. satelle ask on a leased item records the request, sets the item
waiting on it and ends the lease in one transaction: no claim takes it and the sweep skips it until the request
is answered. satelle fault in enforce holds the item at its station and ends the lease in one transaction (satelle
resume releases it); in observe it is recorded and the lease stays. A body that names a target on ask, fault,
present, return or resume is refused as malformed (400). satelle return and satelle resume --return go back by the
station's declared return; a reconciliation after a policy apply carries the earlier policy, which the hub checks
against the apply it recorded, and the hub computes the route-back. A local file hub applies the same commands
through the same transactions.

A check command that names {scripts} or SATELLE_SCRIPTS gets the applied policy revision's .satelle/scripts in a
private directory, read from the control repository's Git objects and removed afterwards: {scripts} is replaced
(shell-quoted) and SATELLE_SCRIPTS set, so the member checkout under test needs no .satelle/ of its own.

FORMAT (.satelle/gates.toml)

    kind, command | builtin, fields, shape, skill, roster, panel, combine, role, timeout, mode, resource, capacity, rerun

    report = "whole" on a command check gives its whole output, not only its last 4096 bytes, to every judge and
    approval prompt built for the same revision: at its own station and at the later stations of the item's route.
    It is for a short report the reviewers must read in full, such as riskelle's (satelle help jidoka). The
    report is evidence only: its content sets no item level and opens no request.

    [needs]   GATE = ["PROGRAM", ...]: the programs a gate's command or script calls that a host must have on PATH.
              satelle factory doctor checks each one (check program) and fails naming the program and the gates
              that need it; satelle factory setup stops on the same finding before it prepares a driver.

EXAMPLE: a story-shape check at intake, a unit check, and an approval by a reviewer agent.

~~~toml
# .satelle/satelle.toml
name = "service"

[members.self]
origin = "git@github.com:me/service.git"

[members.self.commands]
test = "go test ./..."
test-rerun = 'go test -count=1 -run "$SATELLE_TEST_RUN" "$SATELLE_TEST_PACKAGE"'
~~~

~~~toml
# .satelle/gates.toml
[gates]
story-shape = { kind = "check", builtin = "fields", shape = true, fields = [
  { field = "title", op = "matches", value = "^.{1,80}$" } ] }
unit = { kind = "check", command = "test", timeout = "15m", mode = "enforce", resource = "go-test", capacity = 4, rerun = "test-rerun" }
approve = { kind = "approval", role = "reviewer" }
~~~

DIAGNOSTICS

Errors: an unknown kind or builtin; a check with neither or both of command and builtin; fields on anything but
the fields builtin; an empty fields list without shape = true, a bad regular expression or an in list with no
values; shape = true on a station whose kind declares no shape in .satelle/kinds/; a command no member declares;
a station command rejected by the harness-rule generator; a judge with no skill or an empty roster; an assess gate
with no skill, an empty roster, a panel above 1, away from the start station, or whose roster has no entry of a
family other than every performer family the workflow can dispatch (naming the gate and the roster); a
[risk.levels.LEVEL] with an unknown at_raise or at_approval, an andon level whose request is not a requests policy of
mode approval, or an unknown selection risk; an approval or
word with no role; an invalid timeout or mode; resource on a builtin check, judge, approval or word, or a
resource name that is blank or contains a path separator (at gates.<name>.resource); capacity on a gate that is
not a command check, capacity without resource, a capacity outside 1 to 16, or two gates naming one resource
with different capacities, naming both gates (at gates.<name>.capacity); rerun on anything but a command check,
or naming a command no member declares (at gates.<name>.rerun); report on anything but a command check, or a
report other than whole (at gates.<name>.report); a [needs] entry naming a gate [gates] does not
declare, an empty needs list, or a program that is blank or more than one word (at needs.<gate>).
With hub grants: an approval role no non-performer holds, or an approval gate lacking an independent reviewer
agent in the roster (error, cannot be accepted away).
Advisory no-stop-at-source: a tree-writing station's output reaches a judge or approval before any named-command
check; put the test check first, so a reviewer is never the first to find a failing test.

STATUS IN THIS BUILD: satelle serve runs a presented station's checks. Implemented check builtins are fields,
scope and weakening (policy-validate, migration-preview and coverage are not implemented as kernel builtins yet;
kaikaku runs a named validate command). Weakening passes with a report of each gate removed, weakened or demoted;
with findings, the approval of the review station after it needs a second reviewer (satelle help kaikaku). In observe mode a failed check is recorded as would_refuse (with the
resolved mode and applied_mode) and the story follows next; in enforce mode it returns along return within rounds,
else it is held. A fields-only start station runs at story new, without waiting for the host suite slot. Policy
apply places existing stories without running gates. satelle serve runs judge and approval stations through the
judge runner (satelle judge ID runs one by hand; satelle help judges). Word gates come later.

SLOTS

Gate processes (a check's command and its children, and a train station's command) run at nice 10 and the
lowest best-effort IO level on Linux, below satelle serve, so a host's gates never starve its own hub client;
elsewhere they run at serve's priority. A check that exceeds its timeout while its host was over a [driver]
pressure limit for most of the run waits (cause pressure) and runs again instead of rejecting the work, twice
on a revision at most: the third such timeout rejects as a timeout naming the pressure. A new gate run also waits
while its host is over a pressure limit: a station with gate_hosts goes to the first live named host under
its limit (a host already running the item's gates keeps them), and a run no other host can take waits until
its host is under the limit, or ten minutes at most; satelle status shows the wait on the item.

Only command checks queue for a host slot. A command check with resource = "NAME" queues on that resource's
slot (gate-NAME.lock); one without resource shares the default host check slot (gate.lock). Checks sharing a
resource serialise; checks on distinct resources (say go-test and pr) run side by side. A resource admits one
run at a time unless its gates declare capacity = N (1 to 16, beside resource): then the first N waiters run at
once, each on one of the resource's N slot files (gate-NAME.lock, gate-NAME.lock.1 ...), and the next waits until
one ends. Every gate naming a resource declares the same capacity (none counts as 1). A slot is a lock held by the
running process, so a run that ends or whose process dies frees its slot for the next sweep. Builtin checks (fields,
fields with shape = true, scope) are quick and read-only and take no slot. Judge and approval runs take no check
slot either: each holds one of [driver] max_reviewers review slots (satelle help workflows). Slot files live in
os.UserCacheDir()/satelle, or SATELLE_GATE_LOCK when set. Waiters for a check slot are served in arrival order,
a release train's gates ahead of queued story checks; a cancelled or exited waiter's place is skipped. A slot
still busy after a minute records a queue wait (no round spent), naming the resource and how many of its slots
are busy (satelle status and satelle show print it, as unit: queue on go-test, 4 of 4 slots busy, and the serve
log as unit=wait (queue on go-test, 4 of 4 slots busy)); the suite keeps its place for the next sweep
(five minutes), and an unchanged wait is recorded once. A kept place is skipped by waiters of its own class, but
a story check waits behind a train's kept place, so story checks cannot starve a release train between sweeps.
[driver] gate_hosts names, per resource, the hosts whose serve runs a station's suite when it has a command check on
that resource; the slots are then that host's (satelle help workflows). validate errors on a resource no command
check declares, an empty host list or a malformed host name.

A named check runs via sh -c in a fresh detached checkout (default timeout 15m; queue time excluded).
The checkout is $TMPDIR/satelle-check-*/tree, and the command runs with TMPDIR set to that satelle-check-* directory,
so what it leaves in TMPDIR (go-build*, Test*) is removed with the checkout when the check ends. The command leads a
process group of its own; every process in the group is ended when the check ends or times out. The driver holds
check.lock in the directory while the check runs; each sweep removes a satelle-check-* directory under its TMPDIR
that no driver holds and that is older than the policy's longest gate timeout (one with no check.lock, from an
older build, after 24h), ending first any process still working in it. A command that sets TMPDIR itself opts out.
Exit 0 passes. A failed check can print SATELLE-FINDING ID TEXT lines, or SATELLE-FINDING ID AC2[,AC3] TEXT to cite
the acceptance criteria the finding concerns (criteria the item lacks are dropped). Once the shell starts, nonzero
exits, signals and timeouts reject. Output cannot declare an infrastructure wait. Only host-observed
problems (queue, checkout, launch or cancellation) wait without spending a round. Output is captured
up to 16 MiB; the result flags truncation.

FAILED TESTS AND FLAKES

When a rejected check's output is go test's (plain or -json), each failed test becomes a finding (ID gate:test)
naming the test and its package with the last 40 lines of its failure; a parent failing only through its subtests
is not listed, its failing subtests are. A check with rerun = "NAME" runs each failed test again, once, alone,
with the member command NAME, in the same checkout and slot: SATELLE_TEST is the test, SATELLE_TEST_PACKAGE its
package and SATELLE_TEST_RUN the go test -run pattern selecting exactly it. If every test passes alone the check
passes, each test recorded as a flake finding (gate:flake, flake = true), and no round is spent; if any fails
again the check rejects with those tests as its findings, as before. Nothing runs again when the output names no
test, a package failed without one (a build failure, a package timeout), a data race was reported, more than
10 tests failed, or the check printed a SATELLE-FINDING. The rerun command may name {scripts} or SATELLE_SCRIPTS
like the check command. A test that fails again alone, in a package outside the change (go list -deps -test of
its package names no directory, testdata or embedded file the story changed, nor go.mod or go.sum), runs once
more with the rerun command in a detached checkout of the story's base, in the same slot (SATELLE-BASE in the
output). Passing there, it rejects the story as before. A base run that fails without reporting that test
failing (a build or setup failure, a failing rerun command) quarantines nothing and the story is rejected.
Failing there too, it is quarantined: the check passes with a gate:quarantine finding (quarantined = true)
holding the last lines of both failures, no round is spent, and the ledger raises one fix story for the test
(origin quarantine, on the story's member and workflow, event test.quarantined). Only a story's own check and
review stations quarantine; a release train never does. While that fix story is open, the member's command
checks, at story stations and on the train, add -skip=PATH to GOFLAGS, PATH matching only that test or subtest
(^TestX$/^sub$), when no other directory of the module declares a function of its top-level name; otherwise the
test runs. A quarantined test that fails anyway in its own package is a gate:quarantined finding naming its fix
story, never charged and never raising another. The fix story itself, and a train carrying it, run the test and
are charged for it: that test, or a test or subtest containing it, failing there is never run on the base nor
quarantined again, whatever the fix changed. Once the fix story is done or cancelled the test runs and counts again. Adding a rerun, or changing it or the member command it names, is a weakening. Build, vet and lint checks are never run again. satelle status lists each test's flakes over the
[jidoka] window (7d when none), most frequent first (status --json: flow.flakes). The Nth rejection with rounds=N would hold; earlier ones would
return. In observe both follow next. Use satelle status --observe and satelle classify EVENT tp or fp.
