# Sign-in to a hosted hub: stories

Delivery order for SPEC 17.3. Each story is independently deliverable and
leaves the factory working; token-file mode keeps working throughout.

1. [01-sign-in-and-sync.md](01-sign-in-and-sync.md): satelle-server with sign-in, a landing page and one factory's hub; the owner runs `satelle login` then `satelle sync` with no token file.
   - [01c-clerk-compatibility.md](01c-clerk-compatibility.md): satelle-server signs in through Clerk, the hosted provider (no `auth_time`, `prompt=login`, the callback's `iss`), tested against a fake issuer that behaves as Clerk does.
2. [02-refresh-revoke-whoami.md](02-refresh-revoke-whoami.md): refresh rotation, server-side logout, `whoami`, `hub grants`.
3. [03-invitations.md](03-invitations.md): an owner invites a person with a one-time code; the person joins with `satelle login --invite`.
4. [04-claim-and-seed-without-seed-token.md](04-claim-and-seed-without-seed-token.md): an empty volume is claimed by sign-in and seeded with it; no seed token.
5. [05-device-login.md](05-device-login.md): headless machines sign in with a device code a person approves.
6. [06-lease-credentials.md](06-lease-credentials.md): the driver gives each agent session a credential scoped to its lease.
7. [07-token-file-mode-boundary.md](07-token-file-mode-boundary.md): token files become an explicit mode of `satelle hub serve` and a transition flag of satelle-server.
8. [08-many-factories-postgres.md](08-many-factories-postgres.md): one satelle-server serves many factories; accounts, bindings and grants in Postgres; workspaces.
9. [09-import-1x-identities.md](09-import-1x-identities.md) (optional): import satelle-server's workspaces and members from a read-only export and attach them by verified email; 1.x identities (WorkOS) do not carry over to Clerk.

No story changes the live satelle-server (version 1) or the kernel.

The cut-over from 1.x (SPEC 23, docs/stories-cutover/) needs 08, which has no factory story yet: it is raised as
login-08 (step C10) before a second factory moves to the hosted server (cutover 09), and 03 before anyone but the
owner works in it. CLI sign-ins and device grants survive the server's move to app.satelle.dev through the hub moved
notice (cutover 07).

**Workspaces** (SPEC 24.2, decision 25): the hosted face of one factory is now called a workspace, and 08 is edited
before it is raised as SPEC 24.3 and 24.14 say (title "Serve many workspaces", /w/<workspace>/v1). 1.x's workspace,
a grouping above the factory, stays retired (SPEC 17.4.1, owner decision 16): read 1.x's "workspace" in stories 08
and 09 as below. Story
08 serves many factories with no workspace above them; the server operator creates a factory and names its owner
email. Story 09's import of 1.x workspaces and memberships is superseded: 1.x workspaces the owner keeps become
factories by hand, people are invited to them (story 03), and 1.x stories are imported by docs/stories-web/10.
