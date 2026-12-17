# 01 Sign in to a hosted hub and sync with no token file

**As** the owner of a factory whose hub is hosted,
**I want** to run `satelle login URL` and then `satelle sync`,
**so that** I reach my hub through my account at the hosted server's identity provider (Clerk for the hosted deployment; not shared with satelle.dev), without minting, carrying or storing a hub token file.

The smallest slice of SPEC 17.3: a new binary, `cmd/satelle-server`, that does only three things: a landing page, sign-in (its own OAuth authorization server for the CLI, and an OIDC relying party of the upstream provider with its own client there), and the /v1 hub of one factory, using today's volume layout. Access tokens last 12h and are not refreshed in this slice (story 02). The only binding is the owner's, by configured verified email.

## Acceptance criteria

Tests use a fixture OIDC issuer (discovery document, JWKS, /authorize, /token; like satelle-server's `internal/auth/identitytest`), never a real provider.

1. Given satelle-server serving `<base>` (an origin, no path), when a client GETs `/.well-known/oauth-protected-resource/v1` (the RFC 9728 well-known URI of resource `<base>/v1`, which the CLI computes from the hub URL by inserting `/.well-known/oauth-protected-resource` between origin and path), then it receives `resource` = `<base>/v1`, `authorization_servers` = [`<base>`] and `satelle_client_id` = `satelle-cli`; and `/.well-known/oauth-authorization-server` returns `issuer` = `<base>`, the authorization and token endpoints, and `code_challenge_methods_supported` = [`S256`].
2. Given `GET /oauth/authorize` with a `response_type` other than `code`, no or empty `state`, no S256 challenge, a `client_id` other than `satelle-cli`, a `resource` other than `<base>/v1`, or a `redirect_uri` that does not parse as scheme `http`, host the literal IP `127.0.0.1`, a numeric port and path exactly `/callback` with no userinfo, query or fragment (cases include `http://127.0.0.1@evil.example/callback`, `http://localhost:5000/callback`, `http://127.0.0.1:5000/callback?x=1`, `http://127.0.0.1:5000/callback#f` and `http://127.0.0.1:5000/other`), then it answers 400 and does not redirect to the provider. Given a valid request, the hub returns `state` unchanged to the loopback callback, and the CLI's listener rejects a callback whose `state` is missing or differs from the one it sent and makes no token request.
3. Given a factory whose ledger holds `bob` as a person with role owner, `SATELLE_SERVER_OWNER_PRINCIPAL=bob` and `SATELLE_SERVER_OWNER_EMAIL=bob@example.com`, when `satelle login URL --no-browser` completes with the fixture issuer signing in `Bob@Example.com` (email compared case-insensitively) with `email_verified` true, then `$XDG_CONFIG_HOME/satelle/hubs.toml` exists with mode 0600 holding a person entry for (`<base>/v1`, `bob`), and the CLI prints `Signed in to URL as bob` (the principal from the hub's reply). Given either owner setting empty while no owner is bound, then satelle-server refuses to start; given `SATELLE_SERVER_OWNER_PRINCIPAL` naming a principal that is not a person with role owner on the ledger, then no binding is made; once `bob` is bound, changing the settings binds no one.
4. Given the same hub, when a different account, or `bob@example.com` with `email_verified` false, signs in, then no binding is made and `/v1/snapshot` with that account's token answers 403 `not a member of this factory` with no ledger data.
5. Given an ID token from the fixture issuer with the wrong issuer, wrong audience, a bad signature, an `alg` other than RS256 or ES256, an expiry in the past or an `auth_time` before the sign-in started (story 01c sets the rule for a provider, such as Clerk, that issues no `auth_time`), or a callback whose `state` is missing, differs from the flow cookie's (cookie `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/auth/callback`), has expired or was already used, when the callback runs, then sign-in fails and no CLI code is issued.
6. Given a CLI authorization code, when it is redeemed twice, with a wrong `code_verifier`, with a different `redirect_uri`, `client_id` or `resource` than its authorization request, or after 60 seconds, then `/oauth/token` answers `invalid_grant`.
7. Given a control checkout not yet joined, when the owner runs `satelle login URL` in it, then `.satelle/hub.local.toml` records the URL with `auth = "login"` and no `token_file`, no file under `.satelle/` contains the bearer, and `satelle sync` then prints the hub's head.
8. Given a checkout already joined with a token file, when the owner runs `satelle login URL`, then later commands use the sign-in credential and the token file is left in place untouched.
9. Given `satelle logout URL`, then the hubs.toml entry is gone and the next `satelle sync` fails naming `satelle login URL`. Given `satelle login http://host...` for a host other than loopback, then it refuses naming HTTPS; `--ca FILE` is accepted as by `hub join`.
10. Given satelle-server started on an existing token-file volume with `--token-files`, then existing token files still authenticate; without the flag a token-file bearer gets 401.
11. Given satelle-server, then `GET /` returns an HTML landing page with a sign-in link and `GET /healthz` returns an empty 200, both without authentication; the access token never appears in a log line.
12. Given the module, when the import test runs, then `cmd/satelle-server` imports nothing under `driver/`, `gate/`, `hook/`, `gitx/` or `tui/` (the fields-only intake check moves to a package both binaries may import), and `cmd/satelle` imports nothing under `server/`.
13. Given the repository, then the root `Dockerfile`, `ghcr.io/orbelle/satelle-hub` and its `HUB_FLY_APP` image swap are unchanged (`TestNoFlyConfigInRepo` passes as is); satelle-server builds from its own `satelle-server.Dockerfile` into `ghcr.io/orbelle/satelle-2-server`, a `scratch` image that copies the builder's `/etc/ssl/certs/ca-certificates.crt` (for TLS to the provider), runs as `10001:10001` with `ENTRYPOINT ["/satelle-server", "serve"]`, and is stamped from `satelle-server.version` in `.version`; a contract test pins those lines, and the workflow builds and pushes the image with no automated swap. `TestHostingContractHasNoFlyCLI` (updated with this design, PR 27) accepts exactly `ghcr.io/orbelle/satelle-hub` and `ghcr.io/orbelle/satelle-2-server` in `docs/HOSTING.md`, still requires `satelle-hub` and still bans Fly CLI commands; `README.md` stays pinned to `satelle-hub` alone until this story ships the image. (History note: this swap, the `hub-production` environment and both GHCR pushes are retired with `.github/workflows/image.yml` by story sto_b1a7c305; satelle-2-infra builds and deploys the server image, see `docs/HOSTING.md`.)
14. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

- `cmd/satelle-server/main.go` (serve: flags as `satelle hub serve`, config from `SATELLE_SERVER_*`)
- `server/auth/` (OIDC relying party, authorization server endpoints, token and binding records under `/data/auth/`), `server/auth/oidctest/` (fixture issuer)
- `server/web/` (landing page)
- `hub/server.go`, new `hub/auth.go` (an `Authenticator` from bearer to principal: sign-in records, then token files when enabled)
- `hub/client.go`, `replica/sync.go`, `policy` (`HubSettings.Auth`; credential from hubs.toml)
- `cmd/satelle/login.go` (login, logout; discovery, PKCE and loopback as 1.x `internal/hosted/oauth.go`), `cmd/satelle/hub.go`
- `gate/` intake check moved for the import rule; new `satelle-server.Dockerfile`, `.github/workflows/image.yml` (a second build and push, no swap), `.version` (`satelle-server.version`), `integration/` (its contract test); the root `Dockerfile` is not touched
- `docs/HOSTING.md`

## Out of scope

Refresh and server-side revocation (02), invitations (03), claiming an empty volume and seeding with sign-in (04), device login (05), lease credentials (06), many factories and Postgres (08), any web UI beyond the landing page, registering the provider client or deploying (infrastructure), and any change to satelle-server.
