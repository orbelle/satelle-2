# 04 Claim an empty hosted hub and seed it by signing in

**As** the person starting a new hosted factory,
**I want** the first sign-in with my configured email to make me its owner, and to seed or start it with that sign-in,
**so that** no seed token is generated, staged, delivered or unset.

## Acceptance criteria

1. Given satelle-server on an empty `/data` with `SATELLE_SERVER_OWNER_EMAIL` and `SATELLE_SERVER_OWNER_PRINCIPAL` set, then `/healthz` is 200, `SATELLE_SEED_TOKEN` is not read, and every `/v1` route except seed and init answers 503 `awaiting owner`. Given either setting empty, then satelle-server refuses to start on the empty volume.
2. Given that hub, when the configured email signs in verified, then that account is bound as the pending owner (`/data/auth/` now exists and the volume still counts as empty: the emptiness check ignores `/data/auth/` as it does `lost+found`), and a different account is refused. Seed and init answer 401 without a valid bearer and 403 to any account but the pending owner.
3. Given the pending owner, when they run `satelle hub seed URL` in a control checkout with a local ledger whose owner principal is the configured one, then the seed is uploaded with the sign-in credential and carries no `tokens/` directory (no `hub token add` first), the hub accepts it only if the configured principal is a person with role owner on the seeded ledger (and refuses a `tokens/` entry unless started with `--token-files`), the local writer is retired as today, `hub seed` then joins the checkout (`hub.local.toml` with `auth = "login"`, initial replica pulled), and the next `satelle sync` shows the same head. `satelle login URL` run first against the waiting hub stores the credential under (resource, configured principal), taken from the `principal` field of the token response since `/v1` still answers 503, and does not join.
4. Given the pending owner and no local ledger, when they run `satelle hub init URL`, then the hub starts a blank schema 3 ledger whose owner is the configured principal with roles owner, operator and intake, and `hub init` joins the checkout as `hub seed` does.
5. Given a seeded or initialised hub, then the owner settings are ignored for binding (changing them binds no one new) and seeding cannot reopen.
6. Given `satelle hub serve` (token-file mode), then the seed token behaves exactly as today.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`hub/seed.go` (credential source; no `tokens/` in sign-in mode), `hub/import.go` (`empty()` ignores `/data/auth`; owner check without token files), `replica/sync.go` (join after seed or init), `hub/` empty-volume handler, `server/auth/`, `cmd/satelle/hub.go` (`hub init URL`), `docs/HOSTING.md`.

## Out of scope

Many factories on one service (08); transferring ownership.
