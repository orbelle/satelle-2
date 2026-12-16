# 20 Move a volume's ledger and blobs into Postgres and Tigris once

**As** the factory owner of a hosted factory whose ledger is on the server's volume,
**I want** satelle-dev to copy it into Postgres and Tigris once, verified and retryable, and to seed straight into them,
**so that** no factory ledger is left behind on a volume or moved twice.

SPEC 22.4 decisions 6 and 7. Needs 18 and 19.

## Acceptance criteria

1. Given SATELLE_DEV_DATABASE_URL and SATELLE_DEV_BLOB_BUCKET set and /data/authority/state.json present with no factory in the database, when satelle-dev starts without --import-ledger, then it refuses to start and says to pass the flag.
2. Given --import-ledger, then every blob is uploaded to the bucket first (verified as in 19), and then one Postgres transaction inserts the factory row, the events in order, the blob index and the head row holding state.json's sealed state, after checking that the imported head's sequence and hash equal the file's; counts and the head are logged and the files are left in place.
3. Given a crash injected after the blob uploads or inside the transaction, then Postgres holds no row for that factory and the next start with --import-ledger completes, storing no object twice.
4. Given a later start, then it finds the factory row and checks that the volume's chain is a prefix of the factory's: the same hub ID, a Postgres head at or past the volume's, and the event at the volume's head sequence carrying the volume's head hash. Holding, it imports nothing and starts; a different hub ID, a shorter chain or a different hash at that sequence refuses to start naming both heads. A test imports at seq 100, commits five commands and restarts: it starts.
5. Given a file chain that does not verify, then the import writes nothing and says which sequence breaks.
6. Given a Postgres-backed hub awaiting its owner, when the owner runs satelle hub seed URL (or seed --replace-blank, 15), then the seed's blobs go into Tigris first and its events and state into Postgres in one transaction, and nothing is written under /data/authority/.
7. Given an imported or seeded factory, then satelle status from a joined machine shows the same head and story count as before.
8. Given the change, then docs/HOSTING.md says what each store holds, that the volume keeps only the imported files as evidence until the owner removes it, and the order: sign-in records (sto_55ac0cc2), then ledger and blobs.
9. `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

`server/server.go`, `server/ledgerpg/import.go` (new), `hub/seed.go`, `hub/server.go`, `docs/HOSTING.md`.

## Out of scope

Removing the volume (a Level 0 act, i1).
