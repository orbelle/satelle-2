# 10 Import a 1.x project's stories into a factory

**As** the owner moving from Satelle 1.x,
**I want** to import a 1.x project's stories, with their history, into my factory's ledger once,
**so that** the web UI shows the whole story history and 1.x can be parked.

## Acceptance criteria

1. Given `satelle story import-1x FILE --member M --dry-run` in the control checkout, where FILE is a JSON Lines export (one line per 1.x item: summary, events, attachments), then it prints what would be recorded per item (id, title, 1.x status, mapped state) and records nothing.
2. Given the import without --dry-run by the owner, then each item is recorded by one hub command, story.import: kind story, member M, origin v1, the 1.x id when the ledger lacks it (else a new id, with the 1.x id kept as a field), title, body and criteria; a principal other than the owner is refused.
3. Given 1.x status done, cancelled or anything else, then the story is recorded done, cancelled, or unplaced and parked, so the driver starts none of them.
4. Given each item's 1.x events, then their 1.x canonical hash chain is verified; an item that fails is refused and listed, unless --allow-unverified, which records it marked unverified.
5. Given the 1.x events and attachments, then they are stored as blobs cited by the story.import event, and the item page shows them as read-only 1.x history.
6. Given the import run twice, then the second run records nothing and says so.
7. Given a member M the applied policy does not declare, then the import refuses before recording anything.
8. Given a fixture of 700 items, then the import finishes, and the snapshot after it is within the store's size limit; the test reports the growth of state.json.
9. The import reads only FILE; it opens no connection to satelle-server.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`cmd/satelle/` (import-1x), `factory/` (story.import), `hub/protocol.go`, `frame/` (1.x history), `server/web/` (history section).

## Out of scope

Producing the export (open question 4 in README.md); 1.x identities and workspaces (stories-login 09); 1.x documents and packs.
