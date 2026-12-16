# 07 Authorise an AI client with the server's own OAuth (MCP clients, consent, grants)

**As** a person using an AI client (Claude, Grok and others),
**I want** the client to register, send me through sign-in and consent, and get a token for only the factories I tick,
**so that** it reaches only what I chose, with no token to paste, and I can see and revoke it.

This story issues MCP grants and tokens; the /mcp endpoint that accepts them is story 07b.

## Acceptance criteria

1. Given the authorization-server metadata, then it adds client_id_metadata_document_supported and a registration_endpoint, and the protected-resource metadata (RFC 9728) at `<base>/.well-known/oauth-protected-resource/mcp` names resource `<base>/mcp`, authorization_servers `[<base>]` and scopes satelle.read and satelle.write.
2. Given RFC 7591 registration, then only public clients are made (token_endpoint_auth_method none), grant types only authorization_code and refresh_token, and redirect URIs only exact HTTPS URLs or loopback (`http://127.0.0.1`, `http://[::1]` or `http://localhost`, any port); other redirect URIs, client secrets and grant types are refused; registrations are rate-limited per source, capped in number, and expire after 30 days unused.
3. Given a client id that is a URL, then it is refused before any fetch unless it is https with a non-empty path other than /, no userinfo, fragment, query or dot segments, and a host name rather than an IP literal; the fetch dials only global unicast addresses (a dialer Control check refuses loopback, RFC 1918, 100.64.0.0/10, link-local, fc00::/7 including fdaa::/16, multicast and unspecified), follows no redirect, times out after 5 s and reads at most 64 KiB. The check unmaps an IPv4-mapped IPv6 address (netip.Addr.Unmap) before testing the ranges. Tests: a client id resolving to 127.0.0.1, to ::1, to ::ffff:127.0.0.1, to ::ffff:169.254.169.254, to an fdaa:: address, one answering a redirect, one answering slowly and one answering 1 MiB are each refused.
4. Given a fetched metadata document, then it is refused unless its client_id equals the fetched URL character for character, token_endpoint_auth_method is none, grant_types is within authorization_code and refresh_token, and every redirect_uri meets the rule of AC 2.
5. Given /oauth/authorize for an MCP client, then PKCE S256 and resource = `<base>/mcp` are required; an unknown or invalid client_id, or a redirect_uri the client does not declare exactly, gets 400 and an error page, never a redirect.
6. Given the upstream sign-in, then a consent page names the client and its redirect host (marked unverified), lists the factories the account is bound in, and the scope; the pending consent is bound to that browser session, single use and expires after 10 minutes; consent acts only on POST with CSRF and Origin checks, and a POST that ticks no factory or one the account is not bound in issues nothing.
7. Given consent, then the token endpoint issues an opaque access token (1 h) and a rotating refresh token (lapses after 30 days unused) of grant kind mcp, naming the account, the chosen factories and the scope; both the authorization_code and the refresh_token grants require resource = `<base>/mcp`, and a refresh never widens the scope or the factories; the satelle-cli flow and its tests are unchanged.
8. Given `satelle hub grants ls`, then MCP grants are listed with client name, factories and scope (an owner sees all for the factory, a person their own); a person's `satelle hub grants rm` on their own grant ends it whole; an owner of F removing a grant that also names G removes only F from it, and the grant keeps G. /account/connections (story 01c) lists the account's MCP grants and revokes them by POST with CSRF and Origin checks. A revoked grant's record (account, client id and name, factories, scope, created, revoked) is kept.
9. Given an agent principal's account (none can be bound to a browser sign-in), then no MCP grant can be made for it.
10. A test runs register (both ways), authorize, consent, token and refresh with the fake issuer (oidctest) and a scripted client.
11. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (client registration, metadata document fetcher with its dialer, consent, grant kind mcp, grant records), `server/web/` (consent page, connections page), `hub/` (grants listing), `docs/HOSTING.md`.

## Out of scope

The /mcp endpoint (07b); the tools (08, 09).
