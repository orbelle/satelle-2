# 09 Raise a story through MCP into the factory's intake

**As** a person whose AI client is connected with write scope,
**I want** the client to raise a story in a factory,
**so that** work found in a conversation reaches the factory's backlog and its gates.

## Acceptance criteria

1. Given story_template(factory) with scope satelle.read, then it returns the applied policy's story shape (SPEC 17.4.6): each section's heading, whether it is required, its template, and which section holds the criteria; or intent and acceptance when no shape applies. Given create_story(factory, title, sections, member?, workflow?, tags?, category?) with scope satelle.write, where sections maps each heading to its text, then the server fills a factory.StoryFile's fields directly (as in 06: Source "-"; ID, Origin, State and Revision empty; no front matter composed or parsed), composes Body from the sections in declared order, checks the round trip, and applies story.new as the principal the account is bound to, through the same entry as the web (06), so the hub's DeriveSections derives the sections from that Body. There is no supersedes argument (A.2 and factory.StoryFile have none); an unknown argument, or a heading the shape does not declare, is refused naming what is allowed; a section text that would add, split or hide a section (a "## " heading line outside a fence, or an unclosed fence) is refused as in 06 with nothing written.
2. Given a principal without role intake, then the call is refused with a tool error and nothing is written; given a grant of scope satelle.read only, then HTTP 403 insufficient_scope (07b) and nothing is written.
3. Given the member rules of SPEC 17.4.6 (with an applied policy, one member is the default and otherwise a declared member is required; with none, an omitted member is "self"), then an ambiguous or undeclared member is refused, listing the declared members.
4. Given an applied policy, then the story is placed and its start gate runs at the hub on the sections derived from Body, so a story with every required section passes it; the result names id, state, station and any shape findings (a required section left empty is held with that finding); given none, it is recorded unplaced.
5. Given the event, then it names the principal, actor kind person, host "mcp" and session the grant id (factory.Origin); the client's name is not written to the ledger, and `satelle hub grants ls` resolves the session to the client from the kept grant record.
6. Given a grant revoked, narrowed to drop the factory, or the account unbound between the call's start and the write, then the guard re-check under the store lock refuses and nothing is written.
7. Given the same content twice, then the second is refused as already raised; given two stories alike except for their sections, then both are raised (the digest covers Body).
8. Given a story that replaces another, then nothing in create_story links them; the owner links them by cancelling the old one with `satelle story cancel OLD --superseded-by NEW`, and get_guide says so.
9. Given tools/list, then apart from create_story no tool writes: none updates, moves, attaches to, cancels or answers anything.
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/mcp/` (create_story, story_template), `hub/` (in-process command entry and guard re-check, from 06), `factory/` and `kernel/` (read only: StoryFile, Shape).

## Out of scope

Other kinds (goal, request); notes on items; answering requests.
