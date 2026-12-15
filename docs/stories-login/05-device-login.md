# 05 Sign in a headless machine with a device code

**As** an owner running a driver on a build box with no browser,
**I want** to run `satelle login URL --device` there and approve it from my own browser,
**so that** the machine gets its own revocable credential and no token file is copied to it.

## Acceptance criteria

1. Given `satelle login URL --device --as worker` on a machine, then the hub's device authorization endpoint (RFC 8628) returns a user code and `<base>/device`, which the CLI prints with the host label, and the CLI polls at the returned interval.
2. Given a signed-in person at `<base>/device` who enters the code, then the page shows the host label and the principal asked for, and Approve or Deny.
3. Given approval by a person with role owner for an agent principal `worker`, then the machine's poll receives a refresh grant of kind device for `worker`, stored in hubs.toml with mode 0600, and `satelle sync` and `satelle work` act as `worker`.
4. Given a person without role owner, then they may approve a device only for themselves; asking for another principal is refused at approval.
5. Given denial, expiry (10 minutes) or a wrong code entered 5 times, then the machine's poll ends with `access_denied` or `expired_token` and nothing is stored.
6. Given `satelle hub grants rm` of that device grant, then the machine's next request is refused and the CLI says to sign in again.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/` (device authorization and polling, browser session for approval), `server/web/` (device page), `cmd/satelle/login.go`.

## Out of scope

Lease credentials for sessions (06); machine attestation.
