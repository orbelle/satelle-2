# 08 Keep the observation log in every store and read it from any machine

**As** the factory owner,
**I want** the hook observation log in the SQLite and Postgres stores as well as the file store, its report readable and
its would-refuses classifiable from a machine that is not the hub host,
**so that** promotion evidence survives the move off the file store, and an operator on a replica sees the observe
report without holding the log.

SPEC 7.1 decision 6 and 22.4 (hub_observations). Facts: ledger-07 (sto_dc54c163) puts the log under
.satelle/runtime/observations/ for the file store and leaves the SQLite and Postgres stores and reads from another
machine out of scope; SPEC 7.1 adopts it with three revisions: observe.anchor also carries the running total per
operation, a late refused under a lease goes to the chain on that item, and the frame's per-story would-refuse count
reads the chain only. satelle status --observe
(observe/report.go), State.Evidence and CheckHookPromotion (factory/promotion.go, behind satelle validate and policy
apply) and satelle classify read hook observations today.

## Acceptance criteria

1. Given the SQLite hub store (ledger-01), then the log is an observations table (line, observation ID, hash, prev, at,
   host, session, operation, subject, epoch, evidence; UNIQUE observation ID; a trigger refuses UPDATE and DELETE), and
   ledger-07's tests run against it.
2. Given the Postgres store (self-18), then the log is hub_observations as SPEC 22.4 lists it, append-only by trigger,
   an append sends no notice, and the contract and parity suites show the same lines and anchors as the file store.
3. Given observe.anchor, then it names the last line and its hash, the count per operation since the previous anchor and
   the running total per operation; and on a replica the SessionStart context's "sessions recorded" count is the
   session.seen index rows chained before ledger-07 plus the latest anchor's (a pinned event's) running total of
   session.seen, equal to the hub host's count at that anchor; no other replica reader reads the totals.
4. Given a late refused from a replica's outbox under a lease, when the hub records it, then it is a refused event in the
   chain on that item, late, and stale if the epoch is fenced; other late observations go to the log.
5. Given a machine joined to a hub, when satelle status --observe [ID] runs, then it prints the report GET
   /v1/observations returns, computed at the hub over the chain and the log, identical to the report on the hub host;
   and satelle validate's promotion check uses that reply's evidence per harness, saying it is unavailable when offline.
6. Given a joined machine, when satelle classify OBSERVATION_ID tp|fp runs as a person or screener, then the hub records
   the classify event naming the observation ID and its line hash, and the report shows the class.
7. Given a replica, then it never stores a log line: a test runs hooks on a joined machine and finds observations only at
   the hub.
8. If ledger-07 landed without revisions (a) and (b), this story makes them (criteria 3 and 4); revision (c), the
   frame's chain-only count, is story 03's AC 5.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

ledger-07, ledger-01, self-18, 04 (protocol 2 for GET /v1/observations).

## Files likely touched

A new `server/ledgerpg/observations.go`, `factory/sqlitestore.go`, `factory/obslog.go`, `hub/server.go`,
`hub/protocol.go`, `cmd/satelle/observe.go`, `cmd/satelle/validate.go`, `hook/claude.go`, `observe/report.go`, their
tests.

## Out of scope

Retention of the log. Promotion thresholds and classifying by group (an owner's question). Building SPEC 9.5's holds.
