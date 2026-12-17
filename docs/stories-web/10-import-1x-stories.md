# 10 Import a 1.x project's stories into a factory

**As** the owner moving from Satelle 1.x,
**I want** to import a 1.x project's stories, with their history, into my factory's ledger once,
**so that** the web UI shows the whole story history and 1.x can be parked.

## Acceptance criteria

1. Given `satelle story import-1x FILE --member M --dry-run` in the control checkout, where FILE is a JSON Lines export (one line per 1.x item: summary, events, attachments), then it prints what would be recorded per item (id, title, 1.x status, mapped state) and records nothing.
2. Given the import without --dry-run by the owner, then each item is recorded by one hub command, story.import: kind story, member M, origin v1, title, body and criteria; a principal other than the owner is refused.
3. Given a 1.x id, then it is kept only when it has this ledger's story id shape (ledger.CheckPrefix with the factory's story prefix) and the ledger lacks it; otherwise a new id is minted; either way the 1.x id is kept in the item's fields as v1-id. A test imports a 1.x id of another shape and `satelle validate` and a reopen of the store (validateState) accept the result.
4. Given 1.x status done or cancelled, then the story is recorded done or cancelled. Given any other status, then inside story.import the kernel places the story at its workflow's start (as story.new places) and parks it there (Hold.Station the start station, obligation parked, recovery `satelle unpark ID`), before any station work; tests show that a following policy.apply does not move it, that the driver starts none of them, and that `satelle unpark` leaves it queued at its start station.
5. Given each item's 1.x events, then their 1.x canonical hash chain is verified; an item that fails is refused and listed, unless --allow-unverified, which records it marked unverified.
6. Given the 1.x events and attachments, then they are stored as blobs cited by named fields of the story.import event (history, attachments), which frame.Cited (05) adds to its list, and the item page shows them as read-only 1.x history.
7. Given the import run twice, then the second run finds each item by its v1-id, records nothing and says so.
8. Given no applied policy, or a member M the applied policy does not declare, then the import refuses before recording anything.
9. Given a fixture of 700 items, then the import finishes, and state.json after it is under maxState (32 MiB, hub/seed.go) so the factory can still be seeded; the test reports the growth of state.json.
10. The import reads only FILE; it opens no connection to satelle-server.
11. `go test -race -count=1 ./...` and `go vet ./...` pass.

On the Postgres store (SPEC 22.4), AC 9's state.json is the sealed state in the factory's hub_heads row (22.4 decision 1); the bound applies to it.

## Files likely touched

`cmd/satelle/` (import-1x), `factory/` (story.import: place and park in one transaction), `hub/protocol.go`, `replica/store.go`, `frame/` (1.x history, Cited), `server/web/` (history section).

## Out of scope

Producing the export (open question 4 in README.md); 1.x identities and workspaces (stories-login 09); 1.x documents and packs.
