# 07 An outbox written with the event it reports, retried by deadline

## Description

As a workspace owner, I want every outbound post owed by a ledger event written in that event's transaction and
retried by its own deadline with backoff, rate limits honoured and failures shown, so that a committed fact is always
reported, a rolled-back one never is, and the server does no work while nothing is owed.

SPEC 24.8 (derived from recorded events) and 24.9.

## Acceptance criteria

1. Given a ledger command whose event owes a post (a gate result on a linked member's story, or a submission, placement, approval, done or cancellation of a story with a GitHub source and status posting on), when it commits, then an integration_outbox row carrying the event's sequence is inserted in the same transaction; given the command rolled back, then no row exists (a test fails the append after the row is staged).
2. Given a committed row, when the commit returns, then pg_notify on integration_work wakes a processor, which claims it with FOR UPDATE SKIP LOCKED and composes the post only from the event and the item folded at that sequence.
3. Given a failed attempt, when it fails, then next_at doubles from 10 s capped at 1 h with 20 per cent jitter; after 12 attempts or 24 h the row fails, integration.failed is recorded with the row's kind, item, event sequence, attempts and the error's class, and the row shows on the integrations page, in status and in list_integrations.
4. Given a 429, or a 403 with Retry-After or x-ratelimit-remaining 0, when received, then next_at is the later of the backoff and Retry-After or x-ratelimit-reset, the attempt is not counted, the installation's other rows wait until then, and other installations' rows proceed; at most one call per installation is in flight per instance.
5. Given a pending status comment for an issue, when a newer one for the same issue is written, then the older is dropped; given a pending check run whose presentation is superseded, then it is dropped.
6. Given integration.retry by an owner or operator on a failed row, when applied, then the row's attempts reset and it is retried; by anyone else, then refused.
7. Given 50 workspaces and no pending row, when a minute passes, then the processor makes no database query beyond its LISTEN and no request to GitHub, and holds no timer.
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

04.

## Out of scope

What each post says (08). Any ticker or periodic pass.
