# Story standard work

The generic kernel evaluates graph routes, field checks and independently
provisioned roles. The factory substrate interprets the delivery actions. The
normal route must contain intake, plan, code, unit, propose, approve and done,
in that order, with a failure route into a hold at each producing station.
Station labels and checks are configurable; an optional unreachable route is
not a production incident. Substrate validation rejects routes that skip gates.

`DefaultConfig(name, absoluteForgeDir)` registers `self` as the own publishing
repository. It does not create the forge, assign roles or infer permission.
An existing, real, absolute local directory is verified when a binding is
created or changed, and checked again before work or publication. Symlink
destinations and relative paths are refused. `Own` may be absent when creating a
factory: the first affected item is held at intake, with an explicit admin
configuration remedy, before assignment. Credentials, a worker's command
fields, and the existence of other registered repositories cannot supply that
declaration.

## Commands and proof

- `submit` checks intake immediately. A valid item enters the configured plan
  station; an invalid item records a durable source hold without implementing
  or publishing anything.
- `advance` must name the current station. Only code accepts the complete
  nonempty files map. Safe relative paths are required; the revision is the
  SHA-256 digest of the complete map, not a caller-supplied revision string.
- Unit requires an explicit `result=pass` in that command and nonempty exact
  evidence. A previously supplied field named `result` is not a result.
  Evidence is recorded verbatim and bound to the exact code revision.
- Propose publishes an immutable JSON record of the item, repository, revision,
  files, code performer, governing workflow scope and unit evidence under
  `<forge>/proposals/<item>/`. The publication uses `publishOnce`: retrying the
  same effect is harmless and conflicting bytes cannot be overwritten.
- Approve requires the exact proposed revision, an actor authorised for the
  configured review role, and an actor different from the code performer,
  even if that performer holds both roles. Approval cannot change fields or
  files. It proves workflow conformance, not code quality or release.
- `approved` rechecks the continuous completed route, exact revision and unit
  evidence, published proposal bytes, hold/cancel state, governing scope,
  independent reviewer and current reviewer authority. Status fields alone
  cannot make a revision eligible for a candidate.

Each completed gate also requires its recorded advance actor to remain
authorised for that gate. Changing a gate's required role returns recovery to
that gate for new performance; checking the fields is not a new authority grant.
Terminal done checks execute before crossing the final producing gate.

The workflow, selected own binding and item's destination are relevant scopes.
An unrelated decision policy or repository does not invalidate story approval.
Changing relevant configuration invalidates pending proof. A normal advance
then holds before doing work; resume rechecks prior and current field gates.
Changing an earlier checked input cannot silently waive that obligation.

## Recovery and concurrency

`fault` requires exact evidence and holds only the affected item before its next
operation. The event and hold retain source station, obligation, evidence,
responsible role and permitted recovery. An externally reported fault requires
correction/verification evidence on resume. Other items remain eligible.

`resume` merges corrected fields and rechecks obligations. Intake resumes by
performing intake; other stations become ready without performing their next
side effect. A failed unit returns to the configured code action so corrected
files receive a new revision and fresh tests. A changed workflow can preserve a
continuous prefix only after rechecking it; incompatible prefixes return to
intake. Changed governing policy discards unit/proposal/approval proof and
requires fresh unit evidence when that gate was already passed. Even a
previously completed item can resume for this explicit revalidation.

Proven candidate isolation uses `rewindStoryToCode` to clear proposal, unit and
approval proof and truncate progress before code. It never guesses a culprit.
Cancellation is admin-only and permanently prevents advance and inclusion.

Local and remote commands share the same transaction. The parent dispatcher
alone owns claims, lease epochs, expiry, fencing and lease clearing, including
fault/resume/cancel and successful or blocked station work. Story handlers do
not mutate leases. Durable atomic ledger replacement and immutable publication
allow restart after a hold or between publication and ledger commit without
losing the hold or duplicating the effect.

## Evidence and limits

`acceptance/stories_test.go` exercises G01, G03, G04, G08 and G09 through public
factory transactions, including restart, negative controls and concurrent
story delivery. Its workers materialise the recorded files in disposable Go
modules and execute `go test -count=1 ./...`, including a real failing assertion,
then attach the exact revision and command output. Unit tests challenge forged
fields, stale proof, modified published bytes, skipped gates, self-review,
renamed stations and source recovery.

The substrate validates evidence bindings; it does not pretend a worker's
arbitrary command output is independently reproduced code-quality evidence.
Execution isolation, trusted worker identity and candidate integration remain
the responsibility of their declared boundaries. Story approval neither
constructs a candidate nor publishes a release.
