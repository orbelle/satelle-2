# 12 An unreachable hub stops new work, not running work

**As** the factory owner whose hub is across the internet,
**I want** the driver to ride out short outages without losing sessions and to recover cleanly from long ones,
**so that** a network blip never costs work and a long outage never forks the ledger.

SPEC 22.1 decision 4, SPEC 7.

## Acceptance criteria

1. Given a fixture hub that stops answering, then the driver claims nothing, starts no gate run, logs "hub unreachable since T" once, retries with backoff from 5s doubling to 60s, and `satelle status` shows the hub unreachable with T.
2. Given a running session and an outage of 150s on a 300s lease renewed every 100s, then the session keeps running, the next renewal succeeds, and no lapse is recorded.
3. Given an outage beyond the session's cached lease expiry, then the driver stops the session through its launcher at that expiry, keeps the worktree, and at reconnection the item's unpushed commits are kept as orphan/<id>-<epoch> and named in the next dispatch's context.
4. Given a gate run in flight when the hub became unreachable, then its result is sent at reconnection and accepted if the driver epoch and the item's presentation are unchanged; otherwise it is discarded with a log line and the gate runs again.
5. Given 401, then the client refreshes once and retries (SPEC 17.3); given 403, the driver stops and says the role or grant was revoked; given 409 fenced on a driver-lease command, the driver becomes a standby (11); given 503 awaiting owner, it is treated as unreachable.
6. Given an outage, then no state-changing command is queued; observations go to the outbox and are flushed by the next command, recorded as late.
7. `go test -race -count=1 ./...` and `go vet ./...` pass with fault-injecting fixture hubs.

## Files likely touched

`hub/client.go` (error classes), `replica/sync.go`, `replica/outbox.go`, `replica/orphan.go`, `driver/driver.go` (backoff, cached expiry), `frame/frame.go`, `tui/render.go`.

## Out of scope

Changing the 300s lease (README question 3).
