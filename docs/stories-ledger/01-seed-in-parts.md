# 01 Seed a hub in parts, so a factory's history never meets the 32 MiB state limit

**As** the factory owner,
**I want** satelle hub seed to send the sealed state, the chain and the observation log as separate parts, each
verified as it streams,
**so that** a factory whose history is larger than 32 MiB can still be seeded to the hosted hub, and the limit bounds
only what is bounded by items.

SPEC 7.1 decision 8. Facts (2026-12-16): hub/seed.go limits state.json in the seed archive to 32 MiB (maxState) and the
whole archive to 1 GiB (maxSeed); state.json holds every event, and this factory's was 6.69 MB at head 7,568, growing
about 4 MB a day with hook observations in the chain (2.5 MB without), so it reaches the limit within days. The archive
carries state.json, blobs/ and, in token-file mode, tokens/ (hub/seed.go export; hub/import.go).

## Acceptance criteria

1. Given a factory, when satelle hub seed writes the archive, then it is format 2: seed.json ({"format": 2}), state.json
   holding the sealed state without events (still limited by maxState), events.jsonl (one canonical event with its hash
   per line, oldest first), observations.jsonl when the factory has an observation log (ledger-07), blobs/ and tokens/
   as today, and the whole archive limited by maxSeed only.
2. Given a format 2 archive, when the hub imports it, then it reads events.jsonl line by line, verifying each event onto
   the chain from sequence 1, checks that the last event is the head state.json is sealed to and that the seal holds,
   verifies observations.jsonl's chain of line hashes and that each line an observe.anchor names has the hash it records, and commits nothing if any check
   fails, naming the first bad line.
3. Given a fixture whose events.jsonl is 40 MiB (generated, not this factory's ledger), when it is seeded to a test hub,
   then the import succeeds and the hub's head and state equal the source's.
4. Given a format 1 archive (state.json with its events, no seed.json), when the hub imports it, then it is accepted as
   today, and the existing seed tests pass unchanged.
5. Given a SQLite-backed local hub (ledger-01, when landed), when it seeds, then the parts are rendered from ledger.db,
   and the seed tests run against every store that exists.
6. Given satelle hub seed --check (self-15), when it runs, then it reports the archive's format, part sizes and head.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

self-17 (landed). It runs with or without ledger-07's log; when the log exists, its part is carried.

## Files likely touched

`hub/seed.go`, `hub/import.go`, `hub/seed_test.go`, `cmd/satelle/hub.go`, `docs/SPEC-APPENDIX.md` appendix D.

## Out of scope

Seeding straight into Postgres and Tigris (self-20). Changing maxSeed. Deleting history.
