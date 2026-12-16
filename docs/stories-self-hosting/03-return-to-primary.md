# 03 Return to the primary agent when it recovers

**As** the factory owner,
**I want** the driver to go back to the primary agent as soon as its service is back, and to show me each agent's state,
**so that** a paid or weaker backup runs only while it must.

SPEC 22.3 decision 5.

## Acceptance criteria

1. Given gemini cooling until T with `probe = ["agy", "-p", "Answer ok."]`, when T passes and a station wants gemini, then the driver runs the probe once; on exit 0 it records `agent.recovered` and selects gemini; on any other exit it records `agent.unavailable` (cause from the probe's output, 01) and cools it again with the doubled cooldown.
2. Given an agent without a probe whose cooling passed, then its next real launch is the test, and success records `agent.recovered`.
3. Given a station whose primary has recovered while a backup's session is still running there, then that session is not stopped; the next station or round selects the primary first.
4. Given probes, then each probe's output is stored as a blob and named by the event; a probe runs no more than once per cooling period per agent.
5. Given `satelle status --json` and `satelle tui`, then each agent shows as available, cooling until T with its cause, or in use as a backup for another agent with the items it serves.
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/process.go` (Agent.Probe), `driver/select.go`, `driver/launch.go`, `factory/driver.go` (OpRecovered), `frame/frame.go`, `tui/render.go`, `cmd/satelle/doctor.go` (doctor --agents --live runs probes), `help/topics/workflows.md`.

## Out of scope

Spend accounting beyond the paid marker.
