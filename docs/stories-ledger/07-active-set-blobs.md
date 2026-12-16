# 07 Hold the active set's blobs on a replica, fetched on read or by a driver at pull

**As** the factory owner running a driver on a machine joined to a hub,
**I want** a replica to fetch the blobs its active items cite, a driver's replica at pull and any other on first read,
and to drop them when their items leave the active set,
**so that** gates, judges, prompts and satelle show work on a joined machine, and finished items' evidence stays at
the hub.

SPEC 7.1 decision 1. Facts: a replica never downloads a blob today (hub.Client.Blob has no caller), and readers that
need blob text read the local runtime/blobs (driver/prompt.go, driver/review.go, judge/panel.go, cmd/satelle/show.go),
so on a joined machine they find none. Here the hub holds 931 blobs (63.6 MB): 268 cited by active items' events
(14.1 MB) and 657 only by finished items' (40.0 MB).

## Acceptance criteria

1. Given a replica, when a reader asks for a blob an active item cites and it is not local, then the replica fetches it
   with GET /v1/blobs/<digest>, checks its digest, stores it under runtime/blobs and returns it; offline it reports the
   blob as at the hub.
2. Given a replica that runs a driver (satelle serve or satelle work, joined), when a pull adds events citing blobs, then
   it fetches those blobs before the sweep that reads them, and a test shows a judge prompt and a gate's evidence read
   on a joined machine with the hub stopped after the pull.
3. Given an item compacted to its stub (05), then blobs cited only by items outside the active set are deleted from
   runtime/blobs at the same publish, and blobs not yet uploaded (PUT pending) are never deleted.
4. Given a blob whose bytes do not match its digest, then it is refused and not stored, and the replica is not
   quarantined (a blob is content-addressed, not part of the chain).
5. Given satelle doctor --replica, then it reports blobs held and their size.
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

05 (compaction), self-19 for the hosted hub's blob store (GET /v1/blobs exists on every hub today).

## Files likely touched

`replica/store.go`, a new `replica/blobs.go`, `driver/prompt.go`, `driver/review.go`, `judge/panel.go`,
`cmd/satelle/show.go`, their tests.

## Out of scope

Blobs of finished items on replicas. Blob retention at the hub.
