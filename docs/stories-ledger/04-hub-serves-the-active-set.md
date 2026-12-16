# 04 Serve replicas the active set and one finished item at a time (protocol 2)

**As** the factory owner,
**I want** the hub to send a replica the active set in full, a stub for every other item and the seal 2 manifest, and
to answer a request for one finished item,
**so that** a pull costs the work in flight, and a finished item crosses the wire only when a command needs it.

SPEC 7.1 decisions 1, 4 and 5, and appendix D (protocol 2). Facts: hub.Protocol is 1 and a mismatch is refused on both
sides (hub/protocol.go, hub/client.go); the last page of GET /v1/events with fold=1 carries the whole state without
events (hub/server.go), and the client always asks for fold=1 (hub/client.go Events); GET /v1/snapshot returns every
event and is used to join (replica/sync.go initial).

## Acceptance criteria

1. Given a protocol 2 client, when it asks GET /v1/events?after=N&fold=active and the page reaches the head, then the
   reply carries the active fold: the header, the active set's items in full, a stub per other item (ID, kind, station as
   SPEC 7.1 decision 1 defines it, title, done or cancelled), the manifest, Pinned(s) and the seal 2 integrity, and VerifyPartial (02) accepts it, each stub
   against its stub digest.
2. Given GET /v1/items/<id>?at=N, then the reply carries the item at the hub's head, its manifest digest, every event
   whose subject it is (envelope and hash, oldest first) and the blob digests its fields and events cite with their
   sizes; an unknown item is 404, and a principal that cannot pull is refused as for a pull.
3. Given a protocol 2 client, when it checks a fetched item, then a library function accepts it only if its digest is the
   manifest entry, every event hashes to the index hash at its sequence and names the item, and the sequences are
   exactly the index rows for the item; tests change each in turn and see it refused.
4. Given a protocol 1 client and a protocol 2 hub, when it pulls or snapshots, then it receives the full fold sealed with
   seal 1 computed for that reply, and VerifyReplica of today's client accepts it; a build flag or constant marks the
   release after which protocol 1 is refused with a message naming the upgrade.
5. Given a join by a protocol 2 client, then it streams GET /v1/events from 0 in pages and never calls GET /v1/snapshot,
   which stays for --hub reads.
6. Given the hub protocol, replica and integration tests, when they run, then they pass, with protocol 1 replicas still
   working against the new hub.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

02 (seal 2), 03 (Pinned and History), ledger-02 (one hub load per head, so serving the fold does not reload per request).

## Files likely touched

`hub/protocol.go`, `hub/server.go`, `hub/client.go`, a new `hub/items.go`, `factory/sync.go`, `hub/service_test.go`,
`docs/SPEC-APPENDIX.md` appendix D.

## Out of scope

The replica's own storage (05). satelle show using the fetch (06). Blob transfer (07).
