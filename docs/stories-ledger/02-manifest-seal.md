# 02 Seal the state over its header and a per-item digest manifest (seal 2)

**As** the factory owner,
**I want** the store's seal to bind the head hash to the state's header and a manifest of item digests rather than to
one document of every item,
**so that** a replica can verify the items it holds, and any finished item it fetches later, without holding the rest.

SPEC 7.1 decision 4. Facts: integrityOf and snapshotDigest hash the head hash with the JSON of the whole state without
its events (factory/store.go), and factory.VerifyReplica checks it (factory/sync.go), so a partial state cannot be
verified. store.seal (factory/lease.go OpSeal) is recorded once, the first time a ledger is sealed. A transaction
already marshals the whole state to detect a no-op (factory/ledgerstore.go attempt, sealedBytes).

## Acceptance criteria

1. Given a state, then its item digest for each item is "sha256:" + hex(sha256(JSON of the Item as stored)), its stub
   digest is "sha256:" + hex(sha256(JSON of {id, kind, station, title, finished})) with station and finished as SPEC 7.1
   decision 1 defines them (a done item's route's final station or empty; finished done, cancelled or empty), State.Manifest
   maps every item ID to both digests, and seal 2 is "sha256:" + hex(sha256("seal 2\n" || head hash || "\n" || JSON of
   the header || "\n" || "<id> <item digest> <stub digest>\n" per item sorted by ID)), where the header is the state
   without Items, Events, Integrity and Manifest; a test fixes the bytes for a small state.
2. Given a ledger sealed with seal 1, when a binary with this change first commits to it, then the same transaction
   records store.seal with {"seal": 2}, sets State.Seal to 2 and seals the new state with seal 2; and given a ledger never
   written since, when it is read, then seal 1 is checked as today.
3. Given a sealed state, when an item's fields, the header or the manifest are changed outside Satelle, then
   checkIntegrity refuses it as tampering for either seal, naming the item whose digest no longer matches when it is one.
4. Given a state's header, manifest and seal and a subset of its items, when VerifyPartial runs, then it accepts the
   subset, and refuses an item whose digest is not its manifest entry, a stub whose stub digest is not, or a header that
   does not match the seal.
5. Given the parity suite of self-17, when it runs against every store that exists (file, and SQLite and Postgres when
   landed), then seal 2 and the manifest are byte-identical after every command, and the contract suite's integrity
   cases pass for seal 2.
6. Given this factory's ledger copied as a fixture, when a benchmark commits one renewal, then the time is reported against
   seal 1 in the test log, and the stored state grows only by the manifest.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

self-17 (landed).

## Files likely touched

`factory/store.go` (integrityOf, checkIntegrity, seal), `factory/types.go` (Seal, Manifest), `factory/ledgerstore.go`
(CheckCommit), `factory/sync.go` (VerifyReplica, VerifyPartial), `factory/storetest/`, `factory/store_test.go`.

## Out of scope

Serving a partial state (04). Hashing only the items a transaction changed (an optimisation behind the parity suite).

## Measured (AC6)

`TestSealCostOnThisFactory` (factory/seal_test.go) copies the ledger named by `SATELLE_LEDGER_FIXTURE` (a factory's
`.satelle/runtime/state.json`; the copy is written, never the original), rewrites the copy as seal 1 wrote it, and
commits renewals of one live lease under seal 1 and under seal 2. Without the variable it builds a ledger of the same
shape (148 stories, one leased) and measures that, so the release check never sees it skip. Run on this factory's
ledger on 2026-12-17 (148 items, 9,321 events):

| | seal 1 | seal 2 |
|---|---|---|
| state without events, after the renewal | 1,221,957 bytes | 1,248,471 bytes: 26,514 more, of which the manifest 26,493 and `"Seal":2` the rest |
| first renewal (seal 2: with the store.seal upgrade) | 285 ms | 162 ms |
| second renewal | 177 ms | 137 ms |
| the seal alone over the same state (mean of 5) | 1.64 ms | 1.73 ms |

A renewal's time is dominated by loading and verifying the chain, not the seal; the test asserts that the seal 2 state
differs from the seal 1 state only by its seal version, manifest and digest.
