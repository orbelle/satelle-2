# 06 Give each agent session a credential scoped to its lease

**As** the factory owner,
**I want** the driver to hand each agent session a credential limited to its principal, item and epoch that expires with the lease,
**so that** an agent session never holds the machine's grant or a person's sign-in, and a leaked session credential is useless after the lease.

## Acceptance criteria

1. Given a driver holding a device grant for agent principal `claude` (its hubs.toml entry for (resource, `claude`)), when it dispatches item X at epoch E, then it exchanges the grant at `/oauth/token` (token exchange) for a lease credential bound to (`claude`, X, E), writes it to `runtime/credentials/X-E` with mode 0600 and passes it as `SATELLE_TOKEN_FILE`.
2. Given that credential, then commands on item X at epoch E succeed, and a command on another item, at another epoch, or as another principal is refused with 403.
3. Given the lease is fenced, released or expires, then the credential is refused at the next request; renewing the lease extends it.
4. Given a lease credential, then `answer`, `escape`, `policy.apply`, invitations and grant administration are refused (they need a person, SPEC 15.4). The full table of what a lease credential may send, and the test over every operation, is docs/stories-self-hosting/21 (SPEC 22.5).
5. Given a session started by the driver, then its environment holds no person sign-in and no device grant, and hubs.toml is not passed to it.
6. Given token-file mode, then today's `SATELLE_TOKEN_FILE` behaviour is unchanged.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (token exchange, lease grant checks), `hub/server.go` (scope check against item and epoch), `driver/` (exchange at dispatch, renewal, file lifecycle), `worker/`, `replica/sync.go`.

## Out of scope

OS isolation of the session from hubs.toml (Level 0, decision 11); forge tokens.
