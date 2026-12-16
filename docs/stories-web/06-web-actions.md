# 06 Raise a story and answer a request from the web

**As** a person with role intake, or with a request's role,
**I want** to raise a story or answer a forwarded request in the browser,
**so that** I can act without a terminal, under the same rules as the CLI.

The web only calls existing hub commands (story.new, request.answer) as the signed-in principal. It never records a
station change: placement at the start is the kernel's, inside story.new (SPEC 17.4, the owner's rule).

## Acceptance criteria

1. Given a person with role intake, when they open the new-story form, then it shows title, member, optional workflow, tags and category, and one text area per section of the applied policy's story shape in declared order (required ones marked, the shape's template as placeholder; with the jidoka-delivery pack: Description, Acceptance criteria, Out of scope), or intent and acceptance when no shape applies (SPEC 17.4.6). On submit, the server fills a factory.StoryFile's fields directly (Title, Member, Workflow, Tags, Category, Source "-"; ID, Origin, State and Revision left empty; no +++ front matter composed or parsed), composes StoryFile.Body as "## Heading" and the trimmed text for each section in declared order (Intent and Acceptance when no shape applies), and applies story.new through the hub's command handler as that principal, which runs DeriveSections on that Body; the result page names the id, state, station and any shape findings. A test submits a title holding `+++` and `state = "done"` and the story is recorded as ordinary text, not done.
2. Given an applied policy with more than one member and no member chosen, or a member the policy does not declare, then the story is refused, listing the declared members; given one declared member, it is the default. Given no applied policy, then an omitted member is "self" (as factory.NewStory defaults it) and a named one is recorded as given, to be placed or listed unplaced at the next apply.
3. Given a section text holding a line "## Acceptance criteria" (or any "## " heading) outside a fence, or an unclosed ``` or ~~~ fence, then the server's round-trip check (DeriveSections on the composed Body must give exactly the sections submitted, each equal to its trimmed text) fails and the form is refused naming the section, with nothing sent; a heading the shape does not declare is refused naming the declared headings. Given the stored item, then its body field holds the composed Body and the item page renders it (story 04).
4. Given the same content raised twice, then the second is refused as already raised (A.2 digest rule); given two stories with the same title, member, workflow, tags and category whose sections differ, then both are raised (the digest covers Body, which holds the sections).
5. Given an applied policy, then the kernel places the new story and its fields-only start gate runs at the hub (intake.Run) on the sections derived from Body, exactly as for `satelle story new`: a story with every required section passes it, and one with a required section left empty is held (in observe, flagged) with that finding shown; given none, it is recorded unplaced.
6. Given a forwarded request and a person holding its role, then the form matches its mode: decision, choose one of its options; approval, a free-text answer; person, an answer and a required receipt of the action taken. On confirm, request.answer is applied as that principal. A person-mode answer without a receipt, or a decision answer that is not an option, is refused by the hub with its reason shown. Given a principal without the role, or an agent, then the form is not shown and a direct POST is refused by the hub.
7. Given any action, then it acts only on POST after a confirmation page, with the session's CSRF token and Origin equal to <base>; a GET never writes; a missing or wrong token or Origin is refused with 403.
8. Given a write, then the in-process command entry re-checks, inside the store's guard under its lock (as hub/server.go does for bearer tokens), that the browser session is live and unrevoked and its account still bound to the actor; a session revoked between the confirmation page and the POST writes nothing.
9. Given each write, then its ledger event names the principal, actor kind person, host "web" and the browser session's id digest as session.
10. Given the item page, then it offers no control that moves a station, passes or waives a gate, approves, edits acceptance, parks, cancels or escapes.
11. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/web/` (forms), `hub/` (in-process command entry with the bound principal and the guard re-check), `factory/` (read only: StoryFile, DeriveSections), `kernel/` (read only: the story Shape), `intake/` (read only).

## Out of scope

Park, unpark and cancel from the web: they are hub commands already (park and unpark by any person principal,
story.cancel by a person with role owner; SPEC 17.4.6), and a later web-only story adds their forms. story.close
stays CLI-only. MCP (07 to 09).
