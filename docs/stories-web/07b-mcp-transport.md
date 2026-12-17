# 07b Serve MCP over streamable HTTP at /mcp

**As** a person whose AI client holds an MCP token (story 07),
**I want** the client to connect to `<base>/mcp`,
**so that** it can list the tools and call them under my grant.

## Acceptance criteria

1. Given POST /mcp without a bearer, then 401 with `WWW-Authenticate: Bearer resource_metadata="<base>/.well-known/oauth-protected-resource/mcp"` and the scope.
2. Given POST /mcp with only a browser session cookie, then 401: /mcp reads only an Authorization: Bearer token of grant kind mcp and ignores cookies.
3. Given an MCP token at /v1, or a /v1 token at /mcp, then 401.
4. Given an initialize call with a valid token over streamable HTTP, then the server answers with its name, version and the tools; tools/list and get_guide work; GET /mcp answers 405; a request whose MCP-Protocol-Version is unsupported is refused with 400.
5. Given an Origin header, then it must equal `<base>` or one listed in SATELLE_DEV_MCP_ORIGINS; any other is refused with 403; no Origin (a non-browser client) is allowed.
6. Given a satelle.read token calling a tool that needs satelle.write, then HTTP 403 with `WWW-Authenticate: Bearer error="insufficient_scope", scope="satelle.read satelle.write", resource_metadata="<base>/.well-known/oauth-protected-resource/mcp"`; a refusal by role stays a tool result with isError.
7. Given a grant revoked or narrowed with `satelle hub grants rm`, then the next call with its token gets 401, or a tool error for the factory removed.
8. A test runs the whole flow with the fake issuer (oidctest) and a scripted client: register, authorize, consent, token, initialize, tools/list, refresh, revoke.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/mcp/` (new: transport, get_guide), `server/server.go`, `docs/HOSTING.md`.

## Out of scope

The tools beyond get_guide (08, 09).
