# 02 Declared backup agents stand in for a cooling agent

**As** the factory owner,
**I want** to name backup agents for an agent, several chained in one ordered list and tried in order when it is unavailable,
**so that** reviews and code keep moving overnight on another service, without ever losing a reviewer of another family.

SPEC 22.3 decisions 3 and 4.

## Acceptance criteria

1. Given `[agents.gemini] backup = ["gemini-grok"]` (the grok CLI running gemini-4-neon at high reasoning effort, family google), gemini cooling and gemini-grok installed with a principal holding the reviewer role, when the code-review roster `["gemini"]` is asked, then gemini-grok judges, and the verdict's evidence names gemini-grok with `fallback = true` and `instead_of = "gemini"`; a performer of family anthropic on the item keeps the review cross-family, since family is the model's, not the harness's.
2. Given a code station pinned to `claude` with `backup = ["claude-api"]` and claude cooling, when the driver dispatches, then it launches claude-api and records agent.selected with `fallback = true`, `instead_of = "claude"` and why (`claude unavailable until T (quota)`).
3. Given a backup that is not suited to the station's task, below its effective risk, not installed, without a principal with the station's role, at its own max_parallel or cooling, then it is dropped with that reason and the next backup is tried; given none eligible, the item waits as in 01.
4. Given a judge backup of the same family as any performer on the item, then it is dropped (SPEC 12.2).
5. Given an item whose performers so far are family anthropic, a workflow whose remaining review rosters hold only family google agents, and a performer backup of family google, then the backup is dropped as `would leave no reviewer of another family`; given a roster that also declares an xai agent, then it is eligible.
6. Given `backup` naming an agent not declared in agents.toml, or the agent itself, then `satelle validate` errors with the file and the agent. Two agents naming each other is allowed: backups of backups are not followed (AC 7), so it makes no loop.
7. Given `[agents.a] backup = ["b", "c"]` and `[agents.b] backup = ["d"]`, a cooling, then: with b eligible, b is chosen at position 1; with b cooling and c eligible, c is chosen at position 2 and agent.selected says why b was passed over; with b's launch proving unavailable, it is recorded and cools and the item is dispatched again at once to c; with b and c both ineligible, d is never tried (only a's declared list is followed) and the item waits as in 01.
8. Given `spend = "paid"` on a backup, then `satelle status --json` and `satelle tui` show the paid backup in use with the item it serves.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/process.go` (Agent.Backup, Spend), `kernel/declarations.go` and `kernel/pool.go` (validation; the remaining-roster family check), `driver/select.go`, `judge/panel.go` (backups in place in a roster), `frame/frame.go`, `tui/render.go`, `help/topics/workflows.md`, `help/topics/judges.md`.

## Out of scope

Returning to the primary (03); effective risk (04).
