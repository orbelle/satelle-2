# 04 Choose the agent and model by effective risk

**As** the factory owner,
**I want** a story's own risk, rules over its member, category, kind and tags, and rejected rounds to raise the risk an agent must be allowed,
**so that** routine stories go to a cheaper model and kernel, hub, auth and infra stories, and reworks, go to the most capable one.

SPEC 22.3 decision 1.

## Acceptance criteria

1. Given agents claude-sonnet (max_risk medium, cost medium) and claude-opus (max_risk high, cost high), both suited to code, and a code station with risk medium, when a story without risk is dispatched, then claude-sonnet is selected and agent.selected records effective risk medium from the station.
2. Given the same story with `risk = "high"` in its front matter, then claude-opus is selected and the record names the story as the source.
3. Given `[[selection.risk]] when = { member = "satelle-2-infra" } risk = "high"`, then every satelle-2-infra story's effective risk is high, and the record names the rule by its index.
4. Given `when = { tags_any = ["surface:kernel"] }` and a story tagged `surface:kernel`, then its effective risk is high; a story without the tag is unaffected.
5. Given a story with `risk = "low"` at a station of risk medium, then the effective risk is medium: nothing lowers it below the station's.
6. Given `[selection] escalate_on_rework = true` and a story returned once from approval to code, then the next dispatch at code has effective risk one level higher than before, up to high; a story never rejected is unaffected.
7. Given a story file with `risk` other than low, medium or high, then `satelle story new` refuses it; given a rule with an unknown `when` key or risk, then `satelle validate` errors with the file and the rule.
8. Given a station that pins an agent, then the pin stands and the effective risk is recorded; the pinned agent's max_risk below it is a wait with that reason, as today.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/process.go` (Selection rules), `kernel/declarations.go`, `kernel/pool.go` (Suits with effective risk), `factory/story.go` (risk key, SPEC A.2), `driver/select.go`, `help/topics/workflows.md`, `help/topics/stories.md`, `docs/SPEC-APPENDIX.md` (A.2 keys).

## Out of scope

Learning rules from outcomes; per-path risk (paths are not known at dispatch).
