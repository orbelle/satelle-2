# 05 Sign in a headless machine with a device code

**As** an owner running a driver on a build box with no browser,
**I want** to run `satelle login URL --device` there and approve it from my own browser,
**so that** the machine gets its own revocable credential and no token file is copied to it.

## Acceptance criteria

1. Given `satelle login URL --device --as worker` on a machine, then the hub's device authorization endpoint (RFC 8628) returns a user code and `<base>/device`, which the CLI prints with the host label, and the CLI polls at the returned interval.
2. Given a signed-in person at `<base>/device` who enters the code, then the page shows the host label and the principal asked for, and Approve or Deny; approval and denial act only on `POST` with a valid CSRF token and `Origin` equal to `<base>`, never on `GET`.
3. Given approval by a person with role owner for `worker`, a principal of kind agent holding role driver, then the machine's poll receives a refresh grant of kind device for `worker`, stored in hubs.toml (mode 0600) as the entry for (resource, `worker`), and `satelle sync` and `satelle work` act as `worker` (with no acting principal the CLI uses the resource's only entry; SPEC 17.3 CLI); a person's sign-in entry there is untouched. Agents that perform stations (claude, gemini) get no device grant: the driver claims for them and mints their lease credentials with its own grant (06, SPEC 22.5).
4. Given a person without role owner, then they may approve a device only for their own principal; given any person, an owner included, then approving a device for another person principal is refused at approval; only an owner approves one for a `kind = agent` principal, and only for one holding role driver; approval for an agent principal without it is refused, naming the rule.
5. Given denial, then the machine's poll ends with `access_denied`; given no decision within 10 minutes, it ends with `expired_token`; in both cases nothing is stored. Given 5 wrong or unknown user codes entered at `/device` by one browser session or account, then further submissions from it get 429 for a lock-out period; no pending request is affected.
6. Given `satelle hub grants rm` of that device grant, then the machine's next request is refused and the CLI says to sign in again.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (device authorization and polling, browser session for approval), `server/web/` (device page), `cmd/satelle/login.go`.

## Out of scope

Lease credentials for sessions (06); machine attestation.
