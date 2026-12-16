# 01 Treat an agent that cannot start or is out of quota as unavailable

**As** the factory owner whose agents' services expire or run out overnight,
**I want** a launch that fails for quota, expiry, rate limit or a missing program recorded as the agent being unavailable, for performers as for judges,
**so that** a story is not held as abandoned because a service was down, and the driver knows which agents to avoid until when.

SPEC 22.3 decision 2.

## Acceptance criteria

1. Given a performer station and an agent whose launch exits 75 printing the first line `SATELLE-WAIT quota 2026-12-17T07:00:00Z`, when the driver supervises the session, then it records `agent.unavailable` with agent, cause `quota`, reset `2026-12-17T07:00:00Z` and the output as a blob, settles the lease with lapse cause `unavailable`, and the item's abandonment count and rounds are unchanged.
2. Given `[agents.gemini.unavailable] output = ["(?i)session (has )?expired"]` and a session that exits 1 before its session binds, printing `Your session has expired`, then cause `expired` is recorded and the agent cools for 30m (the default cooldown); a second consecutive unavailable launch of that agent cools it 60m, doubling up to 4h; its next successful launch resets the doubling.
3. Given a session that exits 1 before binding with output matching no pattern and no SATELLE-WAIT line, then it is an ordinary lapse as today (dispatched once more, then held as abandoned).
4. Given a session that bound, committed and then exited 75, then the lapse has cause `unavailable`, the worktree is kept, and the next dispatch's context has situation `resume`.
5. Given an agent cooling until T, when the driver selects for a station the agent suits, then agent.selected lists it dropped as `unavailable until T (quota)`; after T it is eligible again.
6. Given a judge whose launch is unavailable, then the driver records `agent.unavailable` (a ledger's earlier `judge.unavailable` events are still read as the same state) and the roster moves to the next legal entry as SPEC 12.2 says; a performer station selecting that agent sees it cooling too.
7. Given a launch whose program is not found, then cause `launch` is recorded and the agent cools; the item waits (driver.wait cause quota) when no other agent is eligible.
8. Given 6 unavailable lapses of one item within 24h, then the item waits until the earliest reset of the agents that suit it, and after 6h with none available it holds as infrastructure naming them.
9. Given an `[agents.X.unavailable]` output pattern that is not a valid regular expression, or a cooldown that is not a duration, then `satelle validate` errors with the file, the agent and the repair.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/process.go` and `kernel/pool.go` (Agent.Unavailable: output, cooldown), `kernel/declarations.go` (validation), `driver/driver.go` (supervise, abandoner), `driver/launch.go` (first-line and pattern classification), `driver/select.go` (cooling), `factory/driver.go` (OpUnavailable, lapse cause unavailable, the bound), `judge/panel.go` and `judge/run.go` (one availability state), `help/topics/workflows.md`, `help/topics/judges.md`.

## Out of scope

Backups (02), probes and recovery (03).
