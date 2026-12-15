# 02 Refresh, revoke and see who I am

**As** a person signed in to a hosted hub,
**I want** my sign-in to renew itself, to end when I log out, and to be listed and revocable,
**so that** I sign in once per machine and a lost laptop's access can be cut at once.

## Acceptance criteria

1. Given a completed sign-in, then `/oauth/token` returns an access token valid 1h and a refresh token; both are stored only as SHA-256 digests with their grant.
2. Given an expired access token, when the CLI gets 401 on any /v1 call (long poll included), then it takes an exclusive lock on the sibling file hubs.toml.lock (not hubs.toml, which the atomic rename replaces), re-reads its entry (using the pair if another process already rotated it), otherwise redeems the refresh token once, writes the rotated pair atomically, releases the lock and retries the call once; two processes that get 401 together end with one rotation and a live grant.
3. Given a refresh token that has been rotated, when it is presented again, then `/oauth/token` answers `invalid_grant` and every token of that grant is revoked.
4. Given a refresh token unused for 30 days, then it is refused and the CLI says to run `satelle login URL`.
5. Given `satelle logout URL`, then the CLI posts the refresh token to `/oauth/revoke` (RFC 7009), the grant's tokens are refused at the next request, and the local entry is deleted even if the hub is unreachable (the CLI says the revocation was not confirmed).
6. Given `satelle whoami` in a joined checkout, then it prints the hub URL, principal, kind and roles.
7. Given `satelle hub grants ls` by a person with role owner, then every grant on the factory is listed (id, principal, kind, host label, created, last used); a person without owner sees only their own and gets 403 removing another's; an agent or lease credential gets 403 for both; `satelle hub grants rm ID` revokes it, and the next request with any of its tokens gets 401.
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (refresh, revoke, grants), `hub/` (grants endpoints under /v1, owner check from the ledger), `cmd/satelle/login.go`, `cmd/satelle/hub.go`, `hub/client.go` (refresh-and-retry), `replica/sync.go`.

## Out of scope

Device and lease grants (05, 06), browser sessions beyond sign-in, idle-time policy configuration.
