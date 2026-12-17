# 01 The hosted product says workspace

## Description

As a person who opens Satelle online, I want the server's pages, help and hosting documents to call the hosted face of
a factory a workspace, while the CLI and the kernel keep factory, so that one word names what I open online, the word
integrations are configured on, and the kernel's model is untouched.

SPEC 24.2 and 24.3; decision 25.

## Acceptance criteria

1. Given the server's signed-out page, when it is rendered, then it says "the hub of a Satelle workspace"; given /invite, when it is rendered, then its heading and title say "Join a workspace" and its signed-in text says "not yet a member of this workspace"; given an invitation redeemed on /invite, when the result is rendered, then it says "You joined this workspace as <principal>.", and given an account already bound to another principal, then the rendered refusal says "this account is already bound to another principal of the workspace" (ErrAccountBound in server/auth/invite.go).
2. Given /device approved by an account bound to no principal, when answered, then the 403 body says "not a member of this workspace" (SPEC 17.4 rule 4); given the device flow's ledger refusals (server/auth/device.go), when they reach the response, then they say "the workspace's ledger is not available" and "principal <name> is not on the workspace's ledger".
3. Given every page template under server/, every string a handler under server/ writes to a response (http.Error bodies, rendered messages, and error values whose text is rendered or returned to a browser or client), and the help topics, when a test reads their user-visible text, then the hosted unit is called a workspace, and "factory" appears only in phrases the test lists as the kernel's (the factory's control repository, satelle factory doctor, satelle factory setup); a new user-visible "factory" outside that list fails the test naming the file and line; operator log lines (logger.Printf) are not user-visible and keep factory, as they name the kernel's ledger.
4. Given docs/HOSTING.md, when the test reads it, then it calls the server's unit a workspace and names SATELLE_DEV_WORKSPACE (unused until web-02) as the slug's setting; "workspace" describing 1.x is allowed only in a paragraph that says 1.x.
5. Given the CLI's help (satelle help commands, satelle help sync), when read, then every command and flag keeps its name (satelle factory doctor, satelle hub invite, hub members, hub grants) and the text says that the hosted hub is a workspace's.
6. Given /v1, /invite, /device, /auth/login and /oauth/*, when requested, then they answer as before (the rename changes no path that exists today); given /f or /f/anything, when requested, then 404, since no /f route shipped.
7. Given the ledger, when the pages are rendered and the CLI runs, then no event, field or table name changes (a test compares a seeded ledger's bytes before and after).
8. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

login-03 (sto_170b9291, done).

## Out of scope

/w routes, list_workspaces and the workspace argument (web-02, web-08 and web-09 build them under these names once
their files are edited, SPEC 24.3). Renaming hub_factories or any kernel name. Editing unraised story files (done
before each is raised).
