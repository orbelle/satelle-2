# 03 Invite a person to a factory

**As** a factory owner,
**I want** to invite a colleague with `satelle hub invite` and have them join by signing in,
**so that** people join a factory with their own account and roles, and no credential passes between us except a one-time link.

## Acceptance criteria

1. Given a person with role owner, when they run `satelle hub invite ada --person --roles operator,intake`, then the principal `ada` and its roles are recorded on the ledger as `principal add` records them, and the CLI prints a link `<base>/invite/<code>` valid 7 days, stored only as a digest.
2. Given that link, when ada runs `satelle login URL --invite CODE` (or opens the link and signs in) with any account, then that account is bound to `ada`, the invitation is spent, and ada's `satelle sync` succeeds.
3. Given a spent, expired or unknown invitation code, then sign-in completes but no binding is made and the CLI says the invitation is not valid.
4. Given an account already bound to another principal of the factory, when it redeems an invitation, then it is refused (one principal per person per factory).
5. Given a person without role owner, or an agent principal, when they run `satelle hub invite`, then the hub refuses it; an invitation for an agent principal (`--agent`) is refused with a pointer to device approval (05).
6. Given `satelle hub members ls` and `satelle hub members rm ada` by an owner, then bindings are listed and removed, and ada's grants on that factory are revoked; the principal and its roles stay on the ledger.
7. No account identifier or email appears in a ledger event or a replica.
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (invitations, bindings), `server/web/` (invite page), `hub/` (invite and members endpoints), `cmd/satelle/hub.go`, `cmd/satelle/login.go`.

## Out of scope

Invitation email delivery, workspace invitations (08), invitation by email match.
