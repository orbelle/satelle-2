# 08 A constitution change needs the weakening approval

**As** the factory owner,
**I want** any change to a constitution file reviewed as a weakening is,
**so that** the text that frames every agent never changes on one reviewer's word.

SPEC 22.2 decision 5, SPEC 13. Needs 25: the weakening builtin and its second approval are declared (kernel/declarations.go) but not built (gate/check.go runs only fields and scope).

## Acceptance criteria

1. Given a process item whose diff changes `.satelle/constitution.md` or `.satelle/members/*/constitution.md`, when the weakening builtin runs, then it reports `constitution-changed` with the files, and the review station requires the second approval by a reviewer of another family than the author's, as for a weakened gate.
2. Given a process item that changes no constitution file, then weakening reports nothing new for it.
3. Given the constitution-review skill of the kaikaku pack, then its rubric keeps `contradicts-constitution` and the judge's prompt holds the constitution in force (the applied one), never the one in the diff.
4. Given `satelle validate --plan`, then the review station lists the constitution rule.
5. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`gate/weakening.go` (from 25), `policy/packs/kaikaku/skills/constitution-review.md`, `help/topics/kaikaku.md`, `integration/kaikaku_test.go`.

## Out of scope

The text of any constitution (p1).
