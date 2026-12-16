# 09 Raise a story through MCP into the factory's intake

**As** a person whose AI client is connected with write scope,
**I want** the client to raise a story in a factory,
**so that** work found in a conversation reaches the factory's backlog and its gates.

## Acceptance criteria

1. Given create_story(factory, title, intent, acceptance, member?, workflow?, tags?, category?, supersedes?) with scope satelle.write, then the server composes an A.2 story body and applies story.new as the principal the account is bound to, through the same entry as the web (06).
2. Given a principal without role intake, or a grant of scope satelle.read only, then the call is refused and nothing is written.
3. Given the member rules of SPEC 17.4.6 (one member is the default; otherwise required and declared), then an ambiguous or undeclared member is refused, listing the declared members.
4. Given an applied policy, then the story is placed and its start gate runs at the hub; the result names id, state, station and any shape findings; given none, it is recorded unplaced.
5. Given the event, then it names the principal, actor kind person, host "mcp", session the grant id, and the client's name in its evidence.
6. Given the same content twice, then the second is refused as already raised.
7. Given supersedes naming an existing story, then the new story records it; the old one is not changed (the owner cancels it with `satelle story cancel --superseded-by`).
8. Given tools/list, then no tool updates, moves, attaches to, cancels or answers anything.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/mcp/`, `hub/` (in-process command entry, from 06).

## Out of scope

Other kinds (goal, request); notes on items; answering requests.
