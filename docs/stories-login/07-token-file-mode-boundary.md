# 07 Make token files an explicit mode

**As** an operator of a local or self-hosted hub without an identity provider,
**I want** token files to remain a supported, clearly named mode, and satelle-server to refuse them unless I opt in,
**so that** hosted factories cannot quietly fall back to hand-carried bearers while self-hosted ones keep working.

## Acceptance criteria

1. Given `satelle hub serve`, then `hub token add|rm|ls`, `hub join --token-file` and the seed token work as today, and `satelle doctor` reports the hub's mode as token-file.
2. Given satelle-server without `--token-files`, then `hub token add` against it is refused naming `satelle hub invite` and `satelle login --device`, and token-file bearers get 401.
3. Given satelle-server with `--token-files`, then token files work and `satelle doctor` advises that the hub still accepts token files, listing principals that have no sign-in or device grant.
4. Given `satelle hub join URL` against a hub that publishes protected-resource metadata, without `--token-file`, then it runs `satelle login` instead.
5. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`cmd/satelle/hub.go`, `cmd/satelle/doctor*.go`, `hub/auth.go`, `docs/HOSTING.md`.

## Out of scope

Removing token-file mode.
