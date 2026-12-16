# 04 Show an item, its ledger events and the verified chain

**As** a person reviewing how a story went,
**I want** its detail, every event and proof that the ledger is unbroken,
**so that** I can trust what the web shows is what happened.

## Acceptance criteria

1. Given frame.Item, a model shared with `satelle show --json`, then GET /f/<slug>/stories/<id> shows: id, title, kind, member, workflow and version, state, station, the route with the current station marked, the lease holder and expiry, intent, acceptance criteria AC1..ACn, the hold (station, obligation, reason, recovery role) and waits with cause and reset time.
2. Given gate results on the item, then the page lists each presentation in order with revision, base and round, and each gate's kind, mode, result, cause, findings (id, text, scope), queue and run time, and for a judge the prompt and context digests; each cites its evidence blob.
3. Given requests raised on the item, then the page shows each with question, options, screening verdict, answer and who answered.
4. Given the item's member origin, then the branch and revision link to the forge only when the origin parses to an allowlisted host (github.com, gitlab.com, dev.azure.com, bitbucket.org) with an owner/repository path, built as an https:// URL from those parts; any other origin, or none recorded, shows them as plain text (a test feeds a javascript: origin, an http origin, and one with userinfo).
5. Given GET /f/<slug>/stories/<id>/events and GET /f/<slug>/ledger, then each event shows sequence, time, actor, actor kind, host, session, op, item, station, epoch, evidence digest, previous hash and hash; pages hold 100 events by sequence and filter by op, actor and item.
6. Given the server starting, then it checks the whole chain before serving pages; given the ledger page, then it shows "chain verified from 1 to N, head H" with the time of the last full check, and Verify now (a GET, at most once a minute per session; more answers 429) recomputes every hash and reports either that all match or the first sequence that does not.
7. Given a fixture ledger with one event's evidence altered on disk, then Verify now names that sequence.
8. Given GET /f/<slug>/ledger.jsonl?after=N, then it returns the canonical events after N in the /v1/events envelope (Appendix D), and a test recomputes the head from them and matches the page's head and the head `satelle status --json` reports on a replica pulled to the same sequence.
9. Given an id the ledger lacks, then 404; given an account not bound in the factory, then 403.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`frame/` (Item model), `cmd/satelle/show.go` (show --json from frame.Item), `server/web/`, `ledger/` (verify range).

## Out of scope

Blob bodies (05); actions (06).
