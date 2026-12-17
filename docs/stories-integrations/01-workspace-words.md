# 01 The hosted product says workspace

## Description

As a person who opens Satelle online, I want the server's pages, help and hosting documents to call the hosted face of
a factory a workspace, while the CLI and the kernel keep factory, so that one word names what I open online, the word
integrations are configured on, and the kernel's model is untouched.

SPEC 24.2 and 24.3; decision 25.

## Acceptance criteria

1. Given the server's signed-out page, when it is rendered, then it says "the hub of a Satelle workspace"; given /invite, when it is rendered, then its heading and title say "Join a workspace" and its signed-in text says "not yet a member of this workspace".
2. Given every page template under server/ and the help topics, when a test reads their user-visible text, then the hosted unit is called a workspace, and "factory" appears only in phrases the test lists as the kernel's (the factory's control repository, satelle factory doctor, satelle factory setup); a new user-visible "factory" outside that list fails the test naming the file and line.
3. Given docs/HOSTING.md, when the test reads it, then it calls the server's unit a workspace and names SATELLE_DEV_WORKSPACE (unused until web-02) as the slug's setting; "workspace" describing 1.x is allowed only in a paragraph that says 1.x.
4. Given the CLI's help (satelle help commands, satelle help sync), when read, then every command and flag keeps its name (satelle factory doctor, satelle hub invite, hub members, hub grants) and the text says that the hosted hub is a workspace's.
5. Given /v1, /invite, /device, /auth/login and /oauth/*, when requested, then they answer as before (the rename changes no path that exists today); given /f or /f/anything, when requested, then 404, since no /f route shipped.
6. Given the ledger, when the pages are rendered and the CLI runs, then no event, field or table name changes (a test compares a seeded ledger's bytes before and after).
7. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

login-03 (sto_170b9291, done).

## Out of scope

/w routes, list_workspaces and the workspace argument (web-02, web-08 and web-09 build them under these names once
their files are edited, SPEC 24.3). Renaming hub_factories or any kernel name. Editing unraised story files (done
before each is raised).
