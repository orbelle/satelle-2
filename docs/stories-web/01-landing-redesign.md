# 01 Redesign the public pages

**As** someone who has heard of Satelle,
**I want** satelle.dev's landing, product and docs pages to say what Satelle 2 is and how to start,
**so that** I can install it, connect an AI client or sign in without reading the repository.

## Acceptance criteria

1. Given GET /, then the page states what Satelle does (gates and the ledger), shows the install command with a copy button and the MCP URL `<base>/mcp`, and links Product, Docs, GitHub and Sign in; a signed-in browser sees its principal and a link to /f instead of Sign in.
2. Given GET /product, then it describes members, workflows, stations and gates, the ledger, the Andon cord, and that satelle tui is the local activity view while the web holds lists and history.
3. Given GET /docs, then it lists the satelle help topics and renders each from the same text `satelle help TOPIC` prints (one source, imported from help/), with links to the repository's RUN.md, HOSTING.md and SPEC.md.
4. Given GET /sign-in?next=/f/x, then it redirects to the sign-in with that return path; a next that is not a path on this origin (another host, `//`, a scheme) is replaced by /f.
5. Given any public page, then it loads no third-party resource, sends the headers of web/headers with a CSP that allows only same-origin scripts, styles and fonts, and is fully readable with JavaScript off.
6. Given the 1.x design tokens (fonts, colours, light and dark), then the pages use them, served from /static/ with long cache lifetimes and content-hashed names.
7. The /device and /invite pages use the same layout and keep their behaviour (their tests pass unchanged).
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/web/` (templates, static assets, layout), `server/server.go` (routes), `help/` (read only, rendering).

## Out of scope

The 1.x blog; the factory pages (02); DNS for satelle.dev (infrastructure).
