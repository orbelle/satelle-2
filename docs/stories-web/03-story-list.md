# 03 List thousands of stories with filters and paging

**As** a person working in a factory with hundreds or thousands of stories,
**I want** a story list I can filter, sort and page,
**so that** I can find any story and its history online, which the tui does not show.

## Acceptance criteria

1. Given frame.List, a new model in the frame package, then `satelle story list --json` and GET /f/<slug>/stories?format=json return the same rows for the same filters.
2. Given filters state, station, member, kind, tag, category, raised_by, mine, q (text in the title) and id (prefix), then the list shows only matching stories; filters combine with AND, live in the query string, and a filtered list is a shareable link.
3. Given frame.States (queued, unplaced, running, gates, waiting, held, parked, done, cancelled; SPEC 17.4.3), then every story has exactly one, frame.List, `satelle story list --state`, `satelle show --json` and the web use that one list, and an unknown state (including the approval and escaped values cmd/satelle/stories.go accepts today) is refused naming the states.
4. Given a filter, then counts per state for that filter are shown as chips, and choosing a chip sets the state filter.
5. Given sort=activity (default, newest first), id or raised, then rows are in that order, ties broken by id.
6. Given more rows than the page size (50 by default, limit up to 200; above 200 is refused with 400), then the page links the next page by an opaque cursor; given stories added between page loads, then paging on shows no row twice and skips none of the rows that existed when the first page loaded.
7. Each row shows id (linking to the item page), title, member, state, station, progress through its route, round and rejections, who holds it, and last activity.
8. Given the server running, then it keeps one cached verified snapshot (SPEC 17.4.3): verified in full at start; after each write its own hub applies, only the newly appended events are verified against the cached head and the identity and modification time of the state.json it wrote are recorded, so a steady-state read does not re-read the file; web, MCP and /v1 reads use it instead of calling Factory.Snapshot per request. Given state.json changed by anything else (identity or time differing from the server's last write), then the server re-reads it and runs the full store-open check (ledger.Verify over every event and checkIntegrity) before replacing the cache. Tests: another process appends a valid event and the next read sees it; another process edits an historical event's evidence on disk leaving its stored hash, and the next read does not serve it as verified (the cache keeps the last verified snapshot, marked stale with the fault).
9. Given a fixture ledger of 10,000 stories and 100,000 events, then the first page and a filtered page each take under 200 ms of server time on the CI runner, and the snapshot and index are built at start in under 5 s; the test reports both times and the snapshot's memory.
10. Given an event appended at the hub, then the next list request reflects it without a full refold (the index updates from the appended event).
11. `go test -race -count=1 ./...` and `go vet ./...` pass.

On the Postgres store (SPEC 22.4), AC 8's state.json identity and time check is the volume store's: the cache is the in-memory State of 22.4 decisions 2 and 3, refreshed from hub_heads and hub_events on LISTEN/NOTIFY, and its external-change test is an event committed by another machine.

## Files likely touched

`frame/` (List model, States and index), `server/web/` (list page), `cmd/satelle/stories.go` and `cmd/satelle/show.go` (frame.States), `hub/server.go` (cached verified snapshot, append notification).

## Out of scope

Item detail (04); cross-factory lists (Postgres); full-text search of bodies.
