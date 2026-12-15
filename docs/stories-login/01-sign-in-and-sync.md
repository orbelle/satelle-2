# 01 Sign in to a hosted hub and sync with no token file

**As** the owner of a factory whose hub is hosted,
**I want** to run `satelle login URL` and then `satelle sync`,
**so that** I reach my hub through the account I already use at satelle.dev, without minting, carrying or storing a hub token file.

The smallest slice of SPEC 17.3: a new binary, `cmd/satelle-dev`, that does only three things: a landing page, sign-in (its own OAuth authorization server for the CLI, and an OIDC relying party of the upstream provider with its own client there), and the /v1 hub of one factory, using today's volume layout. Access tokens last 12h and are not refreshed in this slice (story 02). The only binding is the owner's, by configured verified email.

## Acceptance criteria

Tests use a fixture OIDC issuer (discovery document, JWKS, /authorize, /token; like satelle-server's `internal/auth/identitytest`), never a real provider.

1. Given satelle-dev serving `<base>`, when a client GETs `/.well-known/oauth-protected-resource/v1`, then it receives `resource` = `<base>/v1`, `authorization_servers` = [`<base>`] and `satelle_client_id` = `satelle-cli`; and `/.well-known/oauth-authorization-server` returns `issuer` = `<base>`, the authorization and token endpoints, and `code_challenge_methods_supported` = [`S256`].
2. Given `GET /oauth/authorize` with no S256 challenge, a `redirect_uri` that is not `http://127.0.0.1:<port>/callback`, a `client_id` other than `satelle-cli` or a `resource` other than `<base>/v1`, then it answers 400 and does not redirect to the provider.
3. Given a factory whose owner principal is `bob`, `SATELLE_DEV_OWNER_PRINCIPAL=bob` and `SATELLE_DEV_OWNER_EMAIL=bob@example.com`, when `satelle login URL --no-browser` completes with the fixture issuer signing in `bob@example.com` with `email_verified` true, then `$XDG_CONFIG_HOME/satelle/hubs.toml` exists with mode 0600 holding a credential for URL, and the CLI prints `Signed in to URL as bob`.
4. Given the same hub, when a different account, or `bob@example.com` with `email_verified` false, signs in, then no binding is made and `/v1/snapshot` with that account's token answers 403 `not a member of this factory` with no ledger data.
5. Given an ID token from the fixture issuer with the wrong issuer, wrong audience, a bad signature, an `alg` other than RS256 or ES256, an expiry in the past or an `auth_time` before the sign-in started, when the callback runs, then sign-in fails and no CLI code is issued.
6. Given a CLI authorization code, when it is redeemed twice, with a wrong `code_verifier`, with a different `redirect_uri`, or after 60 seconds, then `/oauth/token` answers `invalid_grant`.
7. Given a control checkout not yet joined, when the owner runs `satelle login URL` in it, then `.satelle/hub.local.toml` records the URL with `auth = "login"` and no `token_file`, no file under `.satelle/` contains the bearer, and `satelle sync` then prints the hub's head.
8. Given a checkout already joined with a token file, when the owner runs `satelle login URL`, then later commands use the sign-in credential and the token file is left in place untouched.
9. Given `satelle logout URL`, then the hubs.toml entry is gone and the next `satelle sync` fails naming `satelle login URL`.
10. Given satelle-dev started on an existing token-file volume with `--token-files`, then existing token files still authenticate; without the flag a token-file bearer gets 401.
11. Given satelle-dev, then `GET /` returns an HTML landing page with a sign-in link and `GET /healthz` returns an empty 200, both without authentication; the access token never appears in a log line.
12. Given the module, when the import test runs, then `cmd/satelle-dev` imports nothing under `driver/`, `gate/`, `hook/`, `gitx/` or `tui/` (the fields-only intake check moves to a package both binaries may import).
13. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

- `cmd/satelle-dev/main.go` (serve: flags as `satelle hub serve`, config from `SATELLE_DEV_*`)
- `server/auth/` (OIDC relying party, authorization server endpoints, token and binding records under `/data/auth/`), `server/auth/oidctest/` (fixture issuer)
- `server/web/` (landing page)
- `hub/server.go`, new `hub/auth.go` (an `Authenticator` from bearer to principal: sign-in records, then token files when enabled)
- `hub/client.go`, `replica/sync.go`, `policy` (`HubSettings.Auth`; credential from hubs.toml)
- `cmd/satelle/login.go` (login, logout; discovery, PKCE and loopback as 1.x `internal/hosted/oauth.go`), `cmd/satelle/hub.go`
- `gate/` intake check moved for the import rule; `Dockerfile`, `.github/workflows/image.yml`, `.version` (satelle-dev build and stamp)
- `docs/HOSTING.md`

## Out of scope

Refresh and server-side revocation (02), invitations (03), claiming an empty volume and seeding with sign-in (04), device login (05), lease credentials (06), many factories and Postgres (08), any web UI beyond the landing page, registering the provider client or deploying (infrastructure), and any change to satelle-server.
