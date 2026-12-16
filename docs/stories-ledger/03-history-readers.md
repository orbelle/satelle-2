# 03 Read history through a History view, so no reader on a replica needs every event

**As** the factory owner,
**I want** every reader that runs on a replica, the driver or in a session to read events and finished items through
one History view instead of State.Events,
**so that** a replica can hold only the active set, and each reader is shown, against the full chain, to need no more.

SPEC 7.1 decisions 1 and 2 (the reader table). Facts: today a replica must hold the whole chain to load
(validateState refuses a state whose event count differs from its sequence), and frame.Build, State.Stories, the hook
context, State.Escaped, satelle status --raw, satelle report, satelle show, lastLanded and cachedDriverBuild,
storyDoneWriteBack, the driver's lastSelected and State.Cooling, Train.Sweep and Train.cleanup and the judge read
State.Events or finished items (file and line in SPEC 7.1 decision 2). Train.cleanup runs once per landed candidate per
driver process and records nothing (driver/train.go).

## Acceptance criteria

1. Given the factory package, then a History interface offers an item's events, an item's index rows (sequence, hash,
   operation, item, actor, time), the index by operation, the pinned events and the latest observe.anchor, and a full
   State implements it; no reader listed in SPEC 7.1 decision 2 reads State.Events or a finished item's fields except
   through History or a stub (ID, kind, station, title, done or cancelled, digests), the stub's station being the one
   the item finished at as the frame shows it (a done item's route's final station or empty, a cancelled item's
   station).
2. Given a state, then Pinned(s) returns the sequences SPEC 7.1 decision 1 pins: events whose subject is not an item, the
   latest observe.anchor, escape events whose window is open, the latest agent.selected per agent and every unavailable
   record still cooling; and given the driver's selection and cooling (driver/select.go, State.Cooling) run on a History
   holding only the active set and the pinned events, then they choose exactly what they choose on the full chain.
3. Given a landed candidate, when the driver's train cleanup finishes its refs and worktrees, then it records
   train.cleaned on the candidate (a driver command over /v1 and locally), and the candidate is in the active set until
   then; a candidate already cleaned is not cleaned again by a new driver process; and given candidates that landed
   before train.cleaned existed, when the first driver sweep after the upgrade runs, then it cleans each once (as a
   driver start does today) and records train.cleaned for it.
4. Given each reader in SPEC 7.1 decision 2, when it runs on a History reduced to the active set, stubs, pinned events and
   index rows, built from a fixture with done, cancelled, landed, leased and active items, then its output equals its
   output on the full chain except for the differences decision 2 names, and a test per reader shows it. The named
   differences are: a finished frame row has no Member, Tags, Category, Criteria count, Round, Rejections, Route or
   events (zero or empty), while its ID, kind, title, State, Station and Progress are equal; the report marks stubs; show
   of a finished item needs the fetch of 06. A leased row's Who (host, session, person or agent) is equal, read from the
   leased item's held claim events, and --mine is equal, read from index rows.
5. Given a fixture with a would_refuse event in the chain naming an item and observations in the log (ledger-07) naming
   the same item, when frame.Build runs on the full State at the hub and on the reduced History, then both rows count
   only the chain event: the frame's count never reads the log (SPEC 7.1 decision 6, ledger-07 revision c, made here
   if ledger-07 landed without it).
6. Given satelle story list on a replica, when it runs with a new --all flag, then it builds the rows from the hub's
   full fold (GET /v1/snapshot) and prints and filters (--tag, --category, --state) finished stories exactly as today;
   without --all, --tag and --category match active rows only and the listing says finished stories are filtered with
   --all; offline, --all says the hub is unreachable and exits 1.
7. Given the frame, then each member's last landed candidate is in the active set and the driver build reads it; the
   build cache is keyed by the head sequence, not len(Events).
8. Given the hub, the local store and the existing replica, when the integration tests run, then status, tui, show,
   hooks, serve and judge behave as before (full replicas still hold every event).
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

ledger-07 (hook observation readers move to the log first), self-17 (landed).

## Files likely touched

A new `factory/history.go`, `cmd/satelle/stories.go` (--all), `factory/intake.go` (Stories), `factory/promotion.go` (Escaped), `factory/unavailable.go`
(Cooling), `frame/frame.go`, `hook/claude.go`, `cmd/satelle/show.go`, `cmd/satelle/views.go`,
`cmd/satelle/driverbuild.go`, `cmd/satelle/advisory.go`, `driver/select.go`, `driver/train.go`, `judge/run.go`,
`judge/panel.go`, `hub/protocol.go` (train.cleaned), their tests.

## Out of scope

Holding less on the replica (05). The fetch (06). Kernel transactions, which run at the hub on the full chain.
