# 11 One primary driver per factory

**As** the factory owner with more than one machine,
**I want** one driver, the holder of a fenced driver lease at the hub, to run gates, judges, sweeps and trains, and the others to dispatch only,
**so that** evidence comes from one environment and no act is recorded twice.

SPEC 22.1 decision 3.

## Acceptance criteria

1. Given two serves joined to one hub, then exactly one holds the driver lease (driver.claim at epoch N, recording its build's version and commit, which driver.renew refreshes; 14 reads them) and logs "primary"; the other logs "standby" and dispatches agent stations only.
2. Given a presented story, then only the primary runs its gates and judges; the standby runs none.
3. Given the primary stopped without release, then after 300s the standby claims the driver lease at epoch N+1 and runs the gates waiting.
4. Given the old primary returns and sends a gate result or verdict at driver epoch N, then the hub refuses it as fenced, the old primary logs that it is now a standby, records nothing more, and keeps supervising and renewing the sessions it launched.
5. Given a gate run whose result was refused as fenced, then the new primary runs the gate again on the same revision and records one result.
6. Given serve stopped with SIGTERM or --drain, then it releases the driver lease, and a standby takes it at its next sweep.
7. Given a principal without role driver, then driver.claim is refused with 403 and serve says which role it lacks.
8. Given a single machine with a local hub, then behaviour is unchanged: its serve holds the lease.
9. `satelle status --json` and `satelle tui` show the primary's host and epoch; `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`factory/lease.go` (driver lease), `hub/protocol.go`, `hub/server.go`, `driver/driver.go` (primary and standby roles), `driver/train.go`, `judge/run.go`, `frame/frame.go`, `tui/render.go`, `help/topics/commands.md`.

## Out of scope

A driver lease per member.
