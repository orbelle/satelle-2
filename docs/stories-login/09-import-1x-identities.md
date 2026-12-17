# 09 Import 1.x workspaces by verified email (optional)

**Superseded** by the factory rename (SPEC 17.4.1): the server has no workspaces, so there is nothing to import
them into. 1.x workspaces the owner keeps become factories by hand, people are invited (story 03), and 1.x stories are
imported by docs/stories-web/10. Kept for the record.

**As** the operator replacing satelle-server,
**I want** to import its workspaces and members from a read-only export and attach them to people when they first sign in with the same verified email,
**so that** people find their 1.x workspaces at Satelle 2's satelle-server without 1.x's satelle-server changing, although their 1.x identities do not carry over.

1.x signs in through WorkOS and satelle-server through Clerk (SPEC 17.3), so a 1.x (namespace, subject) never equals a satelle-server one: this story matches people by verified email instead of carrying identities over. The owner may drop it; nothing else depends on it. It needs workspaces (08).

## Acceptance criteria

1. Given an export of 1.x satelle-server's `users` (email, display name, whether the email is verified), `workspaces` and `workspace_members` tables, when `satelle-server import-1x FILE` runs, then the workspaces are created and each membership is held as pending under the member's lower-cased email, with roles mapped (admin to admin; contributor and viewer to member); no account is created and no 1.x namespace or subject is stored.
2. Given a pending membership for `ada@example.com`, when an account signs in whose ID token carries `Ada@Example.com` with `email_verified` true, then that account becomes a member of those workspaces and the pending entries are spent; given `email_verified` false, no email, or another email, then nothing attaches.
3. Given an export user whose email 1.x had not verified, then that user's memberships are skipped and listed in the import's report.
4. Given two export users with the same email (compared case-insensitively), then the import refuses, naming them, and creates nothing.
5. Given the import run twice, then the second run changes nothing.
6. Given an attached membership, then it grants no factory role and binds no principal: bindings are made only by owner email or invitation (SPEC 17.3).
7. The import reads only the export file; it opens no connection to satelle-server or its database.
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`cmd/satelle-server/` (import command), `server/store/`, `server/workspaces/`, `server/auth/` (attach on sign-in).

## Out of scope

1.x identities (WorkOS subjects), projects, items, documents and packs from 1.x; DNS cutover (infrastructure).
