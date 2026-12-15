# Sign-in to a hosted hub: stories

Delivery order for SPEC 17.3. Each story is independently deliverable and
leaves the factory working; token-file mode keeps working throughout.

1. [01-sign-in-and-sync.md](01-sign-in-and-sync.md): satelle-dev with sign-in, a landing page and one factory's hub; the owner runs `satelle login` then `satelle sync` with no token file.
2. [02-refresh-revoke-whoami.md](02-refresh-revoke-whoami.md): refresh rotation, server-side logout, `whoami`, `hub grants`.
3. [03-invitations.md](03-invitations.md): an owner invites a person with a one-time code; the person joins with `satelle login --invite`.
4. [04-claim-and-seed-without-seed-token.md](04-claim-and-seed-without-seed-token.md): an empty volume is claimed by sign-in and seeded with it; no seed token.
5. [05-device-login.md](05-device-login.md): headless machines sign in with a device code a person approves.
6. [06-lease-credentials.md](06-lease-credentials.md): the driver gives each agent session a credential scoped to its lease.
7. [07-token-file-mode-boundary.md](07-token-file-mode-boundary.md): token files become an explicit mode of `satelle hub serve` and a transition flag of satelle-dev.
8. [08-many-factories-postgres.md](08-many-factories-postgres.md): one satelle-dev serves many factories; accounts, bindings and grants in Postgres; workspaces.
9. [09-import-1x-identities.md](09-import-1x-identities.md): import satelle-server's users, identities and workspaces from a read-only export.

No story changes the live satelle-server (version 1) or the kernel.
