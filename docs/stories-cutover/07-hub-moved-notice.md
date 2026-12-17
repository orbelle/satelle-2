# 07 Follow a hosted hub to its new base without signing in again

## Description

As a person or a headless driver host joined to the hosted hub at v2.satelle.dev, I want the server to announce its
new base and my CLI to follow it after checking it is the same hub, so that the move to app.satelle.dev keeps every
CLI sign-in and device grant working without a new sign-in or device approval.

SPEC 23.9; needed before step C17 of 23.2.

## Acceptance criteria

1. Given the server started with SATELLE_SERVER_FORMER_BASE_URL (checked by the same origin rule as its base) and serving the single path and at least two factories at /f/<slug>/v1 (login-08), when a request reaches the former host at /v1/..., at /f/<slug>/v1/... for any factory it serves, at their protected-resource metadata (/.well-known/oauth-protected-resource/v1 and /.well-known/oauth-protected-resource/f/<slug>/v1) or at /oauth/token, then it is served as at the base and the response carries a header naming the new base; a token, lease or refresh request naming a resource under the former base is treated as the same path under the base; every other path at the former host answers 308 to the same path at the new base, except /mcp, which answers 410 with a message naming <base>/mcp. A table test covers /v1 and two /f/<slug>/v1 factories.
2. Given a CLI whose hub.local.toml names a resource under the former base (<former>/v1 or <former>/f/<slug>/v1), when a response carries the header, then the CLI maps the resource by replacing the former base prefix with the new base and keeping the path, fetches the mapped resource's head over HTTPS, and only when it serves the same hub ID at a head at or past the replica's does it rewrite hub.local.toml's URL and re-key that hubs.toml entry from <former>/<path> to <base>/<path> under hubs.toml.lock, printing one line saying so; otherwise it changes nothing and prints why. Entries for other resources in hubs.toml are untouched until their own checkout follows. A test follows a /v1 checkout and a /f/<slug>/v1 checkout sharing one hubs.toml and shows both entries re-keyed to their own paths.
3. Given a header naming an http URL (not loopback), a different hub ID, or a lower head, when the CLI receives it, then it refuses to follow, and a test shows the entry and URL unchanged.
4. Given a driver (serve) of a factory at /f/<slug>/v1 holding a device grant and lease credentials it minted, when it follows the move, then its next claim and the sessions' next commands succeed at the new base with no new grant (a test with two server instances sharing one fixture store).
5. Given a token issued under the former base, when it is presented at the new base, then it authenticates as before (grants bind account, kind, principal and factory, not the host).
6. Given a browser session cookie issued for the former host, when the person opens the new base, then they are signed out there (cookies are host-only) and sign in once.
7. Given /account/connections, when a person has MCP grants issued under the former base, then each is listed marked with that base until revoked or lapsed.
8. Given docs/HOSTING.md, when read, then it documents SATELLE_SERVER_FORMER_BASE_URL, the 90-day window and what people do (satelle login at the new base after the window; reconnect AI clients at <base>/mcp).
9. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

docs/stories-login/02 (refresh), docs/stories-login/08 (login-08: the /f/<slug>/v1 paths criteria 1, 2 and 4 serve and
test), web-01c (/account/connections), web-07 (MCP grants), rename-satelle-dev-to-satelle-server (the SATELLE_SERVER_
prefix; before it, the setting is SATELLE_DEV_FORMER_BASE_URL).

## Out of scope

DNS and certificates (12, 13). Carrying MCP grants across the move. Many former bases.
