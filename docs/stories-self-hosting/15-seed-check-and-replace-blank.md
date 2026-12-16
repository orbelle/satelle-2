# 15 Check a seed before it happens, and seed over a blank hosted ledger

**As** the owner moving satelle-2-factory's ledger to https://v2.satelle.dev,
**I want** satelle hub seed to tell me what stands in the way before it changes anything, and to accept a hub I claimed blank,
**so that** the migration happens once, completely, with nothing in flight lost.

SPEC 22.1, migration.

## Acceptance criteria

1. Given `satelle hub seed URL --check`, then it reports each precondition of SPEC 22.1 as met or not, with the repair: the hub's protocol version and the commands it serves; whether it keeps ledgers in Postgres and blobs in Tigris (22.4) or on its volume; whether it awaits its owner, holds a blank ledger or holds work; serve stopped and drained; no live lease; no candidate between merge and land; no queued gate run; an empty outbox; chain and store integrity; the owner principal; a driver principal and a principal for every declared agent, with roles; the applied revision on origin; the blob total against the seed limit; and host paths in substrate as an advisory. It exits 0 only when all are met, and changes nothing locally or at the hub.
2. Given a hub whose ledger holds only its init events (the owner principal, no item, session, blob or applied policy), when the bound owner runs `satelle hub seed URL --replace-blank`, then the hub archives the blank ledger (with Postgres, 18: it marks the blank factory's hub_factories row archived and inserts a row for the seeded hub ID, changing no event or head, so the append-only triggers stand; on a volume it moves the blank authority aside), accepts the seed, and records `hub.seeded` naming the archived head; given any other event on the hub's ledger, it is refused with 409 naming the first such event.
3. Given `--replace-blank` from a principal other than the bound owner, or a lease or device credential, then it is refused with 403.
4. Given a seed, then the local runtime is copied to `.satelle/runtime.local.bak` before the upload, and the copy's head is printed.
5. Given a seed and a hub that has recorded nothing after the seeded head, when the owner runs `satelle hub unseed --restore`, then the CLI first asks the hub to retire the factory (it records hub.retired naming the restoring host and refuses every later command for that factory), and only after that answer restores the local writer from the backup and removes hub.local.toml; given any later event at the hub, the retire is refused and nothing local changes; given no answer, nothing local changes and the command can be run again. At no point do the hub and the local store both accept writes for one hub ID.
6. Given the change, then docs/HOSTING.md has the migration runbook: check, drain, login, seed, device logins, serve, verify.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`hub/seed.go`, `hub/server.go`, `server/` (replace-blank at satelle-dev), `factory/retire.go`, `cmd/satelle/hub.go`, `docs/HOSTING.md`, `help/topics/sync.md`.

## Out of scope

Merging ledgers (a non-goal).
