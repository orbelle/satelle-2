# 03 List thousands of stories with filters and paging

**As** a person working in a factory with hundreds or thousands of stories,
**I want** a story list I can filter, sort and page,
**so that** I can find any story and its history online, which the tui does not show.

## Acceptance criteria

1. Given frame.List, a new model in the frame package, then `satelle story list --json` and GET /f/<slug>/stories?format=json return the same rows for the same filters.
2. Given filters state, station, member, kind, tag, category, raised_by, mine, q (text in the title) and id (prefix), then the list shows only matching stories; filters combine with AND, live in the query string, and a filtered list is a shareable link.
3. Given a filter, then counts per state for that filter are shown as chips, and choosing a chip sets the state filter.
4. Given sort=activity (default, newest first), id or raised, then rows are in that order, ties broken by id.
5. Given more rows than the page size (50 by default, limit up to 200; above 200 is refused with 400), then the page links the next page by an opaque cursor; given stories added between page loads, then paging on shows no row twice and skips none of the rows that existed when the first page loaded.
6. Each row shows id (linking to the item page), title, member, state, station, progress through its route, round and rejections, who holds it, and last activity.
7. Given a fixture ledger of 10,000 stories and 100,000 events, then the first page and a filtered page each take under 200 ms of server time on the CI runner, and the index is rebuilt at start in under 5 s; the test reports both times and the snapshot's memory.
8. Given an event appended at the hub, then the next list request reflects it without a full refold (the index updates from the appended event).
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`frame/` (List model and index), `server/web/` (list page), `cmd/satelle/stories.go` (story list --json from frame.List), `hub/` (append notification).

## Out of scope

Item detail (04); cross-factory lists (Postgres); full-text search of bodies.
