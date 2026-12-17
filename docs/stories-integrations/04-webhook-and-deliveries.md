# 04 Receive GitHub deliveries safely, record them first and process them without a timer

## Description

As a workspace owner, I want every GitHub delivery checked, recorded once and answered at once, then processed by a
worker woken by the database rather than a timer, with deliveries the server missed recovered from GitHub, so that
no event is lost, none is processed twice, and an idle server costs nothing.

SPEC 24.6 steps 1 and 2, 24.9 and 24.12.

## Acceptance criteria

1. Given POST /github/webhook with a body whose X-Hub-Signature-256 is not the HMAC-SHA256 of the raw body under the webhook secret (or under the second secret during a rotation), when received, then it answers 401 before any byte is parsed and stores nothing; the comparison is constant time (hmac.Equal); a test feeds a body that would fail JSON parsing with a wrong signature and asserts 401, not 400.
2. Given a body over 25 MiB, a method other than POST, a Content-Type other than application/json or no X-GitHub-Delivery, when received, then it answers 413, 405, 415 or 400 and stores nothing.
3. Given a valid delivery, when received, then it is inserted into integration_deliveries keyed by its delivery id and answered 202 with nothing else done in the request; given the same delivery id again, then 202 and nothing is inserted.
4. Given a committed delivery, when the commit returns, then pg_notify on integration_work wakes a server instance, which claims the row with FOR UPDATE SKIP LOCKED; given two instances, then each row is processed once (a test runs two processors on one database).
5. Given a delivery from an installation linked to no workspace, for a repository that is not a linked member, for a suspended or removed integration, or an event or action 24.11 does not read, when processed, then it ends dropped with its reason shown on the integrations page, and no ledger event is written; given repository renamed, transferred, publicized or privatized for a linked repository, then it is processed, not dropped (a test asserts publicized reaches 05's handler).
6. Given a processing fault that is not a hub refusal (the database or hub unavailable), when it occurs, then the row's next_at doubles from 10 s, capped at 1 h with 20 per cent jitter, and after 12 attempts or 24 h the row fails and integration.failed is recorded; a hub refusal is final at once and never retried.
7. Given no pending row, when the processor waits, then it holds no timer, only its LISTEN connection; given pending rows, then it holds one timer, set to the earliest next_at; a test counts database queries over a minute with 50 workspaces and no event and finds none beyond the LISTEN.
8. Given satelle-dev starting, or the owner pressing "Recover missed deliveries", when it runs, then the server lists the App's deliveries since the last recorded one (GET /app/hook/deliveries) and asks GitHub to redeliver each that failed; a redelivery already recorded inserts nothing; this never runs on a timer.
9. Given deliveries older than SATELLE_DEV_GITHUB_EVENT_RETENTION (default 720h) and processed, when new ones arrive, then their raw bodies are dropped, keeping id, outcome and times.
10. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

03.

## Out of scope

Raising stories (05) and notes (06); the processor's routing of issues events is a stub that drops them until 05.
Outbound rows (07).
