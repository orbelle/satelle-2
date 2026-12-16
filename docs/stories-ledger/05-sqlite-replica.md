# 05 Keep a replica in SQLite holding the active set and a verified chain index

**As** the factory owner running replicas on several machines,
**I want** each replica to hold the active set in full, a stub for every finished item and an index row for every event
it has verified, in a SQLite database it appends to and compacts,
**so that** a replica of this factory is about 2.3 MB instead of 6.7 MB, loads from its checkpoint instead of
re-verifying every event, and grows with the work in flight.

SPEC 7.1 decisions 3 and 7, and 8 (migration). Facts: replica/disk.go publish rewrites events.jsonl with every event on
each pull that moves the head, and load re-parses and re-verifies every event on every read (factory.VerifyReplica).
Measured on a copy of this factory's ledger at head 7,568 with SPEC 7.1's schema: 2,310,144 bytes with hook observations
in the log (items 540,672; held bodies 1,204,224; index 544,768 for 5,218 rows), against about 6.69 MB today.

## Acceptance criteria

1. Given a join, when a protocol 2 replica pulls from 0, then it verifies every event's link with its body as it arrives,
   writes runtime/replica/replica.db (meta; head with header, manifest, pinned sequences and seal; chain index rows of
   sequence, hash, operation, item, actor and time; held event bodies; items in full or as stubs) through ledger-01's
   driver and pragmas, keeps bodies only for the active set and pinned events, and builds with CGO_ENABLED=0.
2. Given a pull of k events, when the replica publishes it, then one transaction adds k index rows, the held bodies, the
   changed items and the head row, and compacts every item that left the active set to its stub (deleting its fields and
   event bodies); and given a crash at each step (a test stops at each), then the replica loads at the old head or the
   new one.
3. Given an item re-entering the active set, when the fold names it in full, then the replica fetches its events with
   GET /v1/items/<id> and verifies them against its index before publishing.
4. Given UPDATE or DELETE on the chain index through SQL, then a trigger refuses it.
5. Given a replica at rest, when a command reads it, then it checks the seal over header and manifest, that the last index
   row is the head, and each held item against the manifest as it is read, without hashing any event (a test counts
   HashOf calls); and given a held item, header or index tail changed in the file, then the load quarantines the replica
   as today.
6. Given a replica's head and a hub that diverged (another hub ID, or another hash at the replica's sequence), then the
   index detects it and the replica is quarantined; pull --reset, the outbox flush and orphan preservation pass their
   existing tests.
7. Given a runtime holding a protocol 1 replica (events.jsonl and snapshot.json) of a fixture ledger, when the new binary
   first opens it, then it verifies the old files fully, writes replica.db, pulls the active fold, and only then removes
   the old files; a crash before that leaves the old replica and the migration starts over.
8. Given satelle doctor --replica, then it re-hashes every held body against the index and compares the index row at the
   hub's head with the hub, and reports the database size, held items, stubs and index rows.
9. Given the readers of 03, when they run on the SQLite replica, then their tests from 03 pass against it.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

03 (History), 04 (protocol 2), ledger-01 (SQLite driver and schema code), ledger-03 (pulls that apply the long poll's
reply and append).

## Files likely touched

A new `replica/db.go` (schema, publish, compaction, checkpoint load, migration), `replica/disk.go`, `replica/sync.go`,
`replica/store.go`, `replica/sync_test.go`, `cmd/satelle/doctor.go`, `docs/SPEC-APPENDIX.md` appendix D.

## Out of scope

satelle show of a finished item (06). Blobs (07). Pruning the chain index below a checkpoint (a later design).
