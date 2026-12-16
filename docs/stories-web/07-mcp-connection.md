# 07 Connect an AI client to MCP with the server's own OAuth

**As** a person using an AI client (Claude, Grok and others),
**I want** to add `<base>/mcp` as a connector and sign in through my browser,
**so that** the client reaches only the factories I choose, with no token to paste.

## Acceptance criteria

1. Given POST /mcp without a bearer, then 401 with `WWW-Authenticate: Bearer resource_metadata="<base>/.well-known/oauth-protected-resource/mcp"`; that document (RFC 9728) names resource `<base>/mcp`, authorization_servers `[<base>]` and scopes satelle.read and satelle.write.
2. Given the authorization-server metadata, then it adds client_id_metadata_document_supported and a registration_endpoint; a client registers by an HTTPS client-id metadata document or by RFC 7591 registration, as a public client whose redirect URIs are exact HTTPS URLs or loopback (127.0.0.1 or localhost, any port); other redirect URIs, client secrets and grant types are refused; registrations are rate-limited per source and expire after 30 days unused.
3. Given /oauth/authorize for an MCP client, then PKCE S256 and resource = `<base>/mcp` are required; after the upstream sign-in a consent page names the client and its redirect host (marked unverified), lists the factories the account is bound in, and the scope; it acts only on POST with CSRF and Origin checks.
4. Given consent, then the token endpoint issues an opaque access token (1 h) and rotating refresh token (lapses after 30 days unused) of grant kind mcp, naming the account, the chosen factories and the scope; the satelle-cli flow and its tests are unchanged.
5. Given an MCP token at /v1, or a /v1 token at /mcp, then 401.
6. Given an initialize call with a valid token over streamable HTTP, then the server answers with its name, version and the tools; GET /mcp answers 405; a request whose Origin header is present and not an allowed origin is refused with 403.
7. Given `satelle hub grants ls`, then MCP grants are listed with client name, factories and scope (an owner sees all for the factory, a person their own), and `satelle hub grants rm` revokes one; the next call with it gets 401.
8. Given an agent principal's account (none can be bound to a browser sign-in), then no MCP grant can be made for it.
9. A test runs the whole flow with the fake issuer (oidctest) and a scripted client: register, authorize, consent, token, initialize, refresh, revoke.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (client registration, metadata documents, consent, grant kind mcp), `server/mcp/` (new: transport), `server/server.go`, `hub/` (grants listing), `docs/HOSTING.md`.

## Out of scope

The tools beyond initialize and get_guide (08, 09).
