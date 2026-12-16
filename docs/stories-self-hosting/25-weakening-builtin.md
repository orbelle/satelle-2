# 25 The weakening builtin and its second approval

**As** the factory owner,
**I want** the weakening builtin that SPEC 13 describes to exist, and its finding to require a second approval from another family,
**so that** a process item that removes, weakens or demotes a gate cannot pass on one reviewer's word.

SPEC 13. kernel/declarations.go already accepts `builtin = "weakening"`, but gate/check.go runs only `fields` and `scope` and refuses any other builtin; the kaikaku pack declares no weakening gate (its substrate skill's rubric names unreviewed-weakening), and judge/panel.go has no second approval triggered by a finding. Precondition of 08.

## Acceptance criteria

1. Given `builtin = "weakening"` on a gate of the validate station (the kaikaku pack's stations are propose, validate, review, land and apply; SPEC 13's "change station" is propose and its checks run at validate), when it runs on a process item's revision, then it compares, per station of every workflow, the gate sets and modes of the applied policy with the revision's, and reports each gate removed, weakened (a narrower command or scope, a lower threshold) or demoted (enforce to observe) with workflow, station and gate; it passes with the report as evidence, since weakening is a review matter, not a rejection.
2. Given a revision that changes no gate, then it reports nothing.
3. Given the kaikaku pack, then its validate station declares the weakening gate beside scope and validate (`gates = ["scope", "validate", "weakening"]`), at a new workflow version.
4. Given a weakening report with findings, when the item reaches review, then the station requires a second approval by a different reviewer, also of a family other than the author's, and the item does not advance on one approval; with no findings one approval suffices as today.
5. Given `satelle validate --plan`, then the review station lists the conditional second approval.
6. `go test -race -count=1 ./...` and `go vet ./...` pass, with an integration test that weakens a gate and sees two approvals required.

## Files likely touched

`gate/check.go` (the builtin), `gate/weakening.go` (new), `judge/panel.go` (the conditional second approval), `factory/review.go`, `policy/packs/kaikaku/workflows/`, `policy/packs/kaikaku/gates.toml`, `help/topics/kaikaku.md`, `integration/kaikaku_test.go`.

## Out of scope

Constitution files as weakening (08).
