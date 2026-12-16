# 14 Substrate never runs ahead of the binary or removes its own repair route

**As** the owner of a self-improving factory,
**I want** apply to refuse a process change the running driver cannot run, or one that leaves no way to change the process,
**so that** a process item can never break the driver or brick the factory.

SPEC 22.1 decisions 6 and 7.

## Acceptance criteria

1. Given `[driver] requires = "v2.9.0"` in a process item's revision and a primary driver running v2.8.3, when policy-validate runs, then it fails naming both versions and the item waits at apply with no round counted; once a v2.9.0 build records driver.upgraded, the same revision passes.
2. Given a revision the primary's build cannot load (an unknown key, a station action it lacks), then validate and apply refuse it naming the file and location.
3. Given an applied policy with a substrate workflow (a workflow with an apply station), when a process item's revision removes the last one, then validate errors `no-process-route` and apply refuses it.
4. Given no driver.upgraded yet on a ledger, then requires is checked against the build of the binary running validate.
5. Given a self-test against a hub whose /v1 protocol major differs, then it fails naming both versions, so the install holds until satelle-dev is deployed (13).
6. Given satelle-dev, then it accepts requests from the previous protocol version, with a test that runs the previous release's client against it.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`kernel/declarations.go` (requires), `kernel/diagnose.go` or `kernel/process_validate.go`, `factory/policy.go` (apply), `hub/protocol.go` (version negotiation), `cmd/satelle/validate.go`, `help/topics/kaikaku.md`.

## Out of scope

Deploying satelle-dev automatically (README question 8).
