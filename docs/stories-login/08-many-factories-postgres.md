# 08 Serve many factories from one satelle-server

**As** the operator of satelle.dev,
**I want** one satelle-server service to host many factories, with accounts, bindings and grants in Postgres,
**so that** one account reaches every factory it is bound to (one `satelle login` per factory per machine) and a new factory needs no new app, volume or provider client.

## Acceptance criteria

1. Given satelle-server with a Postgres URL, then accounts, bindings, invitations, grants and token digests live in Postgres, and the file records of earlier stories migrate on start.
2. Given factories F and G, then each is served at `<base>/f/<factory>/v1` with its own protected-resource metadata at `<base>/.well-known/oauth-protected-resource/f/<factory>/v1` (RFC 9728), the authorization server is shared, and a token issued for F's resource is refused at G.
3. Given one account bound to principals in F and G, then `satelle login` in a checkout joined to F obtains a grant for F's resource only; reaching G takes its own `satelle login` (a fresh sign-in at the provider, which satelle-server asks for with `max_age=0` and `prompt=login`), both entries coexist in hubs.toml, and `satelle hub grants rm` of the F grant leaves G working.
4. Given each factory's ledger, then it remains a single-writer store with its own lock; a write to F never waits on G.
5. Given the server operator (Level 0), then they create a factory with its slug and owner email, and the owner binds by sign-in as in story 04; there is no workspace, and no server role grants a factory role (SPEC 17.4.1).
6. Given the single-factory path `<base>/v1` of earlier stories, then it keeps working for that factory.
7. `go test -race -count=1 ./...` (with a Postgres test container where available) and `go vet ./...` pass.

## Files likely touched

`server/store/` (Postgres), `server/auth/`, `server/factories/`, `cmd/satelle-server/`, `hub/` (factory routing), `docs/HOSTING.md`.

## Out of scope

Moving ledgers into Postgres; web UI and MCP (17.1); billing.
