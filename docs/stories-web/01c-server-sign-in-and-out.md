# 01c The server's signed-out page, sign-in return and sign-out

**As** a person using the hosted server,
**I want** a clear signed-out page, sign-in that returns me where I was, a way to sign out, and one place to see and
revoke my connections,
**so that** I control my sessions and grants while the public pages live on the site (SPEC 17.4.2).

## Acceptance criteria

1. Given GET / on the server, then the server reads the browser session with Store.Session (not SignIn.Principal, which returns "" for a signed-in account that is not bound): without a session it shows one line on what the server is, a link to the site and Sign in; with a session it redirects to /f once story 02 adds /f, and until then shows the signed-in principal, or, for an account bound to no principal, says so and offers Sign out. The site link is SATELLE_DEV_SITE_URL, which is optional: unset, no site link is shown (no empty href); set, it is checked at start by server.Base's origin rule (https unless loopback; no userinfo, path, query or fragment) and a malformed value stops the server naming the setting (a test for each). The server's former landing content is removed (it lives on the site).
2. Given GET /sign-in?next=/f/x, then it redirects to /auth/login carrying that return path, and the callback returns there. One validator in server/auth/signin.go checks next on /sign-in, on /auth/login and again before Callback redirects (SPEC 17.4.2): a next is kept only when it starts with exactly one /, has no //, /\, scheme, host, backslash or control character, and its path is /, /f, /f/..., /device, /invite or /account/... (a query kept, a fragment dropped); anything else becomes the default (/ until story 02, then /f). Tests: /auth/login?next=//evil.example and /auth/login?next=https://evil.example called directly return to the default; /sign-in?next=/auth/login, /sign-in?next=/sign-in, /sign-in?next=/sign-out and /sign-in?next=/oauth/authorize?client_id=x each return to the default; /device keeps working and today's signin.go tests pass.
3. Given POST /sign-out with the session's CSRF token and Origin = <base>, then the browser session found by Store.Session is revoked in the store (a later request with the old cookie is not signed in), satelle_session is cleared, and the browser is sent to /; this works for an account bound to no principal too (a test signs in an unbound account and signs it out). Given GET /sign-out, then a confirmation form is shown and nothing changes; a missing or wrong token or Origin is refused with 403.
4. Given GET /account/connections with a session, then it lists the account's CLI and device grants (host label, created, last used) with Revoke for each, a POST with CSRF and Origin checks after a confirmation page; revoking takes effect at the grant's next call. A POST naming a grant of another account is refused with 404 and changes nothing (a test). MCP grants join this page in story 07.
5. Given no session, then /account/connections redirects to sign in and back.
6. Given every page, then the header shows Connections and Sign out to a signed-in browser, and the pages use the web/assets layout from story 01.
7. Given any Set-Cookie the server sends (satelle_session, satelle_flow), then it has no Domain attribute (host-only, never .satelle.dev), Secure, HttpOnly and SameSite=Lax; a test asserts it. Given a POST to /sign-out or /account/connections carrying a valid session cookie but Origin https://satelle.dev (the same-site public site), then it is refused with 403 and nothing changes (SPEC 17.4.2: the two hosts are same-site, so SameSite=Lax alone does not stop it).
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (signin.go return path, sign-out, session revocation, grant listing), `server/web/` (signed-out page, connections page), `server/server.go` (routes).

## Out of scope

The site (01); /f and factory pages (02); MCP grants (07).
