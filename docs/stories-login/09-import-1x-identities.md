# 09 Import 1.x identities and workspaces

**As** the operator replacing satelle-server,
**I want** to import its users, identities, workspaces and members from a read-only export,
**so that** people keep their accounts and workspaces when satelle.dev moves to satelle-dev, without satelle-server changing.

## Acceptance criteria

1. Given an export of satelle-server's `users`, `user_identities`, `workspaces` and `workspace_members` tables, when `satelle-dev import-1x FILE` runs, then accounts are created keyed on (namespace, subject), with email and display name, and workspaces and memberships are created with roles mapped (admin to admin; contributor and viewer to member).
2. Given an account already present with the same (namespace, subject), then it is matched, not duplicated.
3. Given the import run twice, then the second run changes nothing.
4. Given a person who signed in to satelle.dev, when they first sign in to satelle-dev through the same provider environment, then they arrive as the imported account.
5. The import reads only the export file; it opens no connection to satelle-server or its database.
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`cmd/satelle-dev/` (import command), `server/store/`, `server/workspaces/`.

## Out of scope

Projects, items, documents and packs from 1.x; DNS cutover (infrastructure).
