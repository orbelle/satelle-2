# 09 Revise an inbox story from the web and MCP, and submit one parked

## Description

As a person working in the browser or through an AI client, I want to revise a story still in the inbox and to
submit a story parked, under the same rules as the CLI, so that a returned story can be corrected where it was
raised.

SPEC 22.6 decisions 5 to 7; 17.4.5 (revise_story) and 17.4.6. Carries the amendments to docs/stories-web/06 AC 5 and
10 and 09 AC 4 and 9.

## Acceptance criteria

1. Given an inbox story and a person with role intake or operator, when they open its item page, then it shows the state (parked, returned with its findings and their revision, or held), the revision history, and a revise form with the story's sections, filled from the current revision.
2. Given the revise form submitted with a reason, when it is confirmed (POST with the session's CSRF token and Origin, after a confirmation page), then the server composes the body as for story new (docs/stories-web/06 AC 1 and 3, round trip included) and applies story.revise as that principal; the result page names the revision, the state and any findings.
3. Given revise_story(factory, id, title, sections, member?, workflow?, tags?, category?, why) with scope satelle.write, when called for an inbox story, then it applies story.revise as the bound principal through the same entry; given a placed story, then it returns a tool error with the superseding route and writes nothing.
4. Given the new-story form or create_story with park = true, when submitted, then the story is raised parked in the inbox.
5. Given a principal without role intake or operator, or a read-only grant, when it revises, then the web form is not shown and a POST is refused by the hub, and MCP answers as for create_story (tool error, or 403 insufficient_scope).
6. Given a placed story's item page, when viewed, then it offers no control that edits it.
7. Given each revision, when recorded, then its event names the principal, actor kind person, host web or mcp and the session as for story new.
8. Given tools/list, when read, then create_story and revise_story are the only writing tools, and get_guide describes the inbox and the freeze.
9. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

03 (the inbox and story.revise), docs/stories-web/06 and 09.

## Out of scope

Park and unpark of placed stories from the web (a web-only story already planned). Answering requests from MCP.
