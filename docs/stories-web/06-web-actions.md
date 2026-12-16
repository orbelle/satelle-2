# 06 Raise a story and answer a request from the web

**As** a person with role intake, or with a request's role,
**I want** to raise a story or answer a forwarded request in the browser,
**so that** I can act without a terminal, under the same rules as the CLI.

## Acceptance criteria

1. Given a person with role intake, when they submit the new-story form (title, intent, acceptance criteria, member, optional workflow, tags, category), then the server composes an A.2 story body and applies story.new through the hub's command handler as that principal; the result page names the id, state, station and any shape findings.
2. Given a factory with more than one member and no member chosen, or a member the applied policy does not declare, then the story is refused, listing the declared members; given one member, it is the default.
3. Given the same content raised twice, then the second is refused as already raised (A.2 digest rule).
4. Given an applied policy, then the new story is placed and its fields-only start gate runs at the hub (intake.Run) exactly as for `satelle story new`; given none, it is recorded unplaced.
5. Given a forwarded request and a person holding its role, when they choose an option and confirm, then request.answer is applied as that principal; given a principal without the role, or an agent, then the form is not shown and a direct POST is refused by the hub.
6. Given any action, then it acts only on POST after a confirmation page, with the session's CSRF token and Origin equal to <base>; a GET never writes; a missing or wrong token or Origin is refused with 403.
7. Given each write, then its ledger event names the principal, actor kind person, host "web" and the browser session's id digest as session.
8. Given the item page, then it offers no control that moves a station, passes or waives a gate, approves, edits acceptance, parks, cancels or escapes.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/web/` (forms), `hub/` (in-process command entry with the bound principal), `intake/` (read only).

## Out of scope

Park, unpark and cancel (each needs a hub command first); MCP (07 to 09).
