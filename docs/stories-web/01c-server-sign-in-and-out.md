# 01c The server's signed-out page, sign-in return and sign-out

**As** a person using the hosted server,
**I want** a clear signed-out page, sign-in that returns me where I was, a way to sign out, and one place to see and
revoke my connections,
**so that** I control my sessions and grants while the public pages live on the site (SPEC 17.4.2).

## Acceptance criteria

1. Given GET / on the server without a session, then it shows one line on what the server is, a link to the site (SATELLE_DEV_SITE_URL) and Sign in; with a session, it redirects to /f once story 02 adds /f, and until then shows the signed-in principal. The server's former landing content is removed (it lives on the site).
2. Given GET /sign-in?next=/f/x, then it redirects to /auth/login carrying that return path, and the callback returns there. A next that does not start with exactly one /, or starts with // or /\, or has a scheme, a host, a backslash or a control character, is replaced by the default (/ until story 02, then /f). Today server/auth/signin.go accepts only / and /device; it keeps /device working and its tests pass.
3. Given POST /sign-out with the session's CSRF token and Origin = <base>, then the browser session is revoked in the store (a later request with the old cookie is not signed in), satelle_session is cleared, and the browser is sent to /; given GET /sign-out, then a confirmation form is shown and nothing changes; a missing or wrong token or Origin is refused with 403.
4. Given GET /account/connections with a session, then it lists the account's CLI and device grants (host label, created, last used) with Revoke for each, a POST with CSRF and Origin checks after a confirmation page; revoking takes effect at the grant's next call. MCP grants join this page in story 07.
5. Given no session, then /account/connections redirects to sign in and back.
6. Given every page, then the header shows Connections and Sign out to a signed-in browser, and the pages use the web/assets layout from story 01.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (signin.go return path, sign-out, session revocation, grant listing), `server/web/` (signed-out page, connections page), `server/server.go` (routes).

## Out of scope

The site (01); /f and factory pages (02); MCP grants (07).
