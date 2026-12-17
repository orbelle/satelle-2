# 01 The public site as its own binary

**As** someone who has heard of Satelle,
**I want** satelle.dev's landing, product and docs pages to say what Satelle 2 is and how to start,
**so that** I can install it, connect an AI client or find sign-in without reading the repository, and public
pages change without touching the hub (SPEC decision 17).

## Acceptance criteria

1. Given cmd/satelle-site, then it builds one binary that serves /, /product, /docs, /docs/<topic> and GET /healthz (200, for Fly's health check) from its own standard-library listener (net/http, not hub/'s), and a test over `go list -deps` shows it imports only site/, web/assets/ and the standard library: no ledger, hub, server, session or secret package.
2. Given GET /, then the page states what Satelle does (gates and the ledger), shows the install command with a copy button and the MCP URL `<server>/mcp`, and links Product, Docs, GitHub and Sign in (`<server>/sign-in`), where <server> is SATELLE_SITE_SERVER_URL. It is checked at start by server.Base's rule (server/server.go): an origin only (scheme, host, optional port), https unless the host is a loopback IP (http://127.0.0.1 for tests), a trailing / stripped; a missing value, or one with userinfo, a path, a query or a fragment, stops the site naming the setting (a test for each), so <server>/sign-in and <server>/mcp are never malformed.
3. Given GET /product, then it describes members, workflows, stations and gates, the ledger, the Andon cord, and that satelle tui is the local activity view while the web holds lists and history.
4. Given the build, then /docs lists the satelle help topics and /docs/<topic> renders each from the same embedded text `satelle help TOPIC` prints (one source, embedded with go:embed or imported from the help package, with no generated copy checked in), a test asserts each page equals the help text of this build, and a change to a help topic by any other story needs no regeneration and cannot fail this package; the pages link the repository's RUN.md, HOSTING.md and SPEC.md.
5. Given any request, then no response sets a cookie or reads one, and no page differs by who asks.
6. Given any page, then it loads no third-party resource, sends nosniff, a frame-ancestors 'none' CSP that allows only same-origin scripts, styles, fonts and images, and is fully readable with JavaScript off.
7. Given the 1.x design tokens (fonts, colours, light and dark), then they, the CSS and the layout partials (header, footer) live in web/assets, embedded by both satelle-site and satelle-dev, served from /static/ with long cache lifetimes and content-hashed names; the server's existing pages (/device, /invite) render with the same partials and their tests pass unchanged.
8. Given a link check over every page (a test that crawls the site in process), then no internal link is broken.
9. Given the release, then satelle-site has its own release identity (satelle-site/vX.Y.Z, version stamp, digest) and container image.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`cmd/satelle-site/` (new), `site/` (new: handlers, generated help pages), `web/assets/` (new, shared; moved from `server/web/`), `server/web/` (uses web/assets), `help/` (read only, generation), import-rule test (Appendix J).

## Out of scope

The Fly app, DNS and deploy (01b); the server's signed-out page, sign-in return and sign-out (01c); the site's own
factory workflow (a process item, section 13 of the SPEC); the 1.x blog.
