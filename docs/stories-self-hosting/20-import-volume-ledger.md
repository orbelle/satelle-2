# 20 Move a volume's ledger and blobs into Postgres and Tigris once

**As** the factory owner of a hosted factory whose ledger is on the server's volume,
**I want** satelle-dev to copy it into Postgres and Tigris once, verified, and to seed straight into them,
**so that** no factory ledger is left behind on a volume or moved twice.

SPEC 22.4 decisions 6 and 7. Needs 18 and 19.

## Acceptance criteria

1. Given SATELLE_DEV_DATABASE_URL and SATELLE_DEV_BLOB_BUCKET set and /data/authority/state.json present with no factory in the database, when satelle-dev starts without --import-ledger, then it refuses to start and says to pass the flag.
2. Given --import-ledger, then the events are copied in order in one transaction, every blob is uploaded and recorded, the imported head's sequence and hash equal the file's, the first snapshot is written, counts and the head are logged, and the files are left in place; a second start imports nothing.
3. Given a file chain that does not verify, then the import writes nothing and says which sequence breaks.
4. Given a Postgres-backed hub awaiting its owner, when the owner runs satelle hub seed URL (or seed --replace-blank, 15), then the seed's events go into Postgres and its blobs into Tigris, and nothing is written under /data/authority/.
5. Given an imported or seeded factory, then satelle status from a joined machine shows the same head and story count as before.
6. Given the change, then docs/HOSTING.md says what each store holds, that the volume keeps only the imported files as evidence until the owner removes it, and the order: sign-in records (sto_55ac0cc2), then ledger and blobs.
7. `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

`server/server.go`, `server/ledgerpg/import.go` (new), `hub/seed.go`, `hub/server.go`, `docs/HOSTING.md`.

## Out of scope

Removing the volume (a Level 0 act, i1).
