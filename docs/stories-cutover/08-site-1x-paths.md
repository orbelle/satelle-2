# 08 Answer every 1.x public path from satelle-site

## Description

As someone following an old satelle.dev link or running a leftover 1.x client, I want every 1.x public path to be
served, redirected to the server or answered with a clear notice once the site holds the apex, so that no 1.x link
or client fails without a reason after the cut-over.

SPEC 23.10; step C12 of 23.2.

## Acceptance criteria

1. Given satelle-site, when each path of SPEC 23.10's table is requested (/, /install, /docs, /blog, /blog/{slug}, /app and each /app/* path, /app/github/installed, /github/webhook, /d/{token}, /mcp, /.well-known/oauth-protected-resource and its /mcp and /api forms, /login, /logout, /auth/callback, /invites/{ref}, a 1.x connect RPC path, /static/<1.x asset>, /healthz), then it answers the status and Location or notice the table gives (a table test with every row).
2. Given a redirect to the server, when it is built, then its target is formed from SATELLE_SITE_SERVER_URL only (no request header is reflected), so it is https://app.satelle.dev/... after the move and the v2 host before it.
3. Given a request with Host www.satelle.dev, when it reaches the site, then it answers 301 to the same path on the apex; given Host api.satelle.dev, then 410 with the text "Satelle 1.x is parked".
4. Given a 410 notice page, when rendered, then it uses web/assets' layout, works without JavaScript, links the site's / and the server's sign-in, and passes the site's render and link checks.
5. Given POST, PUT or DELETE on any 1.x path, when it reaches the site, then the site answers 405 or 410 as the table gives and reads no body beyond 1 KiB.
6. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

web-01 (sto_de0f854e).

## Out of scope

DNS (12, 13). The 1.x blog's posts (SPEC 23.16 open question 6). Any change to satelle-server.
