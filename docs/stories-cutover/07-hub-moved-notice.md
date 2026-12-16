# 07 Follow a hosted hub to its new base without signing in again

## Description

As a person or a headless driver host joined to the hosted hub at v2.satelle.dev, I want the server to announce its
new base and my CLI to follow it after checking it is the same hub, so that the move to app.satelle.dev keeps every
CLI sign-in and device grant working without a new sign-in or device approval.

SPEC 23.9; needed before step C17 of 23.2.

## Acceptance criteria

1. Given the server started with SATELLE_SERVER_FORMER_BASE_URL (checked by the same origin rule as its base), when a request reaches the former host at /v1/... or /oauth/token, then it is served as at the base and the response carries a header naming the new base; every other path at the former host answers 308 to the same path at the new base, except /mcp, which answers 410 with a message naming <base>/mcp.
2. Given a CLI whose hub.local.toml names the former base, when a response carries the header, then the CLI fetches the new base's /v1 head over HTTPS, and only when it serves the same hub ID at a head at or past the replica's does it rewrite hub.local.toml's URL and re-key its hubs.toml entry from <former>/v1 to <base>/v1 under hubs.toml.lock, printing one line saying so; otherwise it changes nothing and prints why.
3. Given a header naming an http URL (not loopback), a different hub ID, or a lower head, when the CLI receives it, then it refuses to follow, and a test shows the entry and URL unchanged.
4. Given a driver (serve) holding a device grant and lease credentials it minted, when it follows the move, then its next claim and the sessions' next commands succeed at the new base with no new grant (a test with two server instances sharing one fixture store).
5. Given a token issued under the former base, when it is presented at the new base, then it authenticates as before (grants bind account, kind, principal and factory, not the host).
6. Given a browser session cookie issued for the former host, when the person opens the new base, then they are signed out there (cookies are host-only) and sign in once.
7. Given /account/connections, when a person has MCP grants issued under the former base, then each is listed marked with that base until revoked or lapsed.
8. Given docs/HOSTING.md, when read, then it documents SATELLE_SERVER_FORMER_BASE_URL, the 90-day window and what people do (satelle login at the new base after the window; reconnect AI clients at <base>/mcp).
9. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

docs/stories-login/02 (refresh), web-01c (/account/connections), web-07 (MCP grants), rename-satelle-dev-to-satelle-server
(the SATELLE_SERVER_ prefix; before it, the setting is SATELLE_DEV_FORMER_BASE_URL).

## Out of scope

DNS and certificates (12, 13). Carrying MCP grants across the move. Many former bases.
