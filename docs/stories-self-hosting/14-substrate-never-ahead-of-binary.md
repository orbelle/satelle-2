# 14 Substrate never runs ahead of the binary or removes its own repair route

**As** the owner of a self-improving factory,
**I want** a process change the running driver cannot run to wait, not fail, and one that leaves no way to change the process refused,
**so that** a process item can never break the driver or brick the factory.

SPEC 22.1 decisions 6 and 7. Needs 11 (the driver lease carries the primary's build).

## Acceptance criteria

1. Given a process item whose revision sets `[driver] requires = "v2.9.0"` and adds keys v2.8.3 does not know, and a primary whose driver lease records v2.8.3, when the gate running policy-validate runs, then requires is read by a lenient parse of that one key before the strict load, the gate records a driver wait naming both versions with no round counted (factory.DriverWait, no gate named, so the 6h WaitBound on gate waits, factory/checks.go, does not hold it: a release may take days, and status shows the wait), and the item waits at that station; once the driver lease records v2.9.0 or later, the gate runs the strict validate.
2. Given the primary's version, then it comes from the driver lease (driver.claim and driver.renew carry the build's version and commit), so a binary replaced by hand is seen at its next renewal; with no driver lease on the ledger (a local serve before 11), the version of the binary running validate is used.
3. Given a revision the primary's build cannot load (an unknown key, a station action it lacks), then validate and apply refuse it naming the file and location, and apply checks requires again.
4. Given validate, then it receives the applied policy (policy.Validate gains it; today it takes only the authority), and given an applied policy with a substrate workflow (a workflow with an apply station), a revision that removes the last one errors `no-process-route` and apply refuses it; with no applied policy it stays an advisory.
5. Given a self-test against a hub whose /v1 protocol major differs, then it fails naming both versions, so the install holds until satelle-dev is deployed (13).
6. Given satelle-dev, then it accepts requests from the previous protocol version, with a test that runs the previous release's client against it.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/declarations.go` (requires), `policy/load.go` (lenient requires read, Validate with the applied policy), `kernel/diagnose.go` or `kernel/process_validate.go`, `gate/check.go` (policy-validate waits), `factory/policy.go` (apply), `hub/protocol.go` (version negotiation), `cmd/satelle/validate.go`, `help/topics/kaikaku.md`.

## Out of scope

Deploying satelle-dev automatically (README question 8).
