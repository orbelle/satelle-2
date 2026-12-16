# 10 Move 1.x's integrations, freeze 1.x and run the final import

## Description

As a factory owner, I want 1.x's GitHub App and MCP clients moved off satelle.dev, every 1.x client stopped, and the
final export verified and imported before 1.x's server stops, so that no 1.x write is lost and nothing still points
at 1.x when the apex moves.

SPEC 23.8 (when the final import runs) and 23.10 (the order); steps C14 and C15 of 23.2. A process item in
satelle-2-factory.

## Acceptance criteria

1. Given workspace-01's decision on the 1.x GitHub App, when this item starts, then the App's webhook and callback no longer name satelle.dev (moved to the server, or the webhook turned off), the previous values are kept in the item, and the owner's own AI clients are reconnected to the server's /mcp; other 1.x MCP users are told.
2. Given every kept 1.x repository, when the freeze starts, then each has moved (05) or been archived, and the owner has told 1.x's other users the freeze time 14 days ahead.
3. Given every host the owner lists as running 1.x, when the freeze runs, then 1.x autosync is drained there and 1.x's `satelle service uninstall` has run, with each unit file copied to the host archive first, and `satelle factory doctor --json` (or `systemctl --user` where Satelle 2 is absent) shows no 1.x unit; the user-level 1.x lines (autoMode.environment, agy permissions) are removed by hand with only those keys copied to the host archive.
4. Given the freeze, when `satelle story export-1x` runs for each kept project, then its manifest is in the item, and `--verify MANIFEST` run immediately before 11 stops the 1.x machines exits 0 (else the export runs again).
5. Given the verified files, when `satelle story import-1x FILE --member M --dry-run` and then the import run into each factory (SPEC 23.8's table), then the counts equal the manifests, open items are placed and parked at their start, and a second run records nothing.
6. Given a failure before 11, when the owner rolls back, then 1.x's units are reinstalled (1.x `satelle service install`) and work carries on in 1.x; imported stories are cancelled by the owner with `satelle story cancel`.
7. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

05 for every kept repository, 06 (the trial passed), 08 deployed (C12), workspace-01.

## Out of scope

Stopping the 1.x machines (11). The apex (13).
