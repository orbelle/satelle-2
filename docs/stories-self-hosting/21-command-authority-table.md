# 21 The hub authorises every command by credential kind, default deny

**As** the factory owner, whose rule is "The transition from eg. state/step 1 -> 2 via a gate, is controlled by the satelle kernel. The agent does NOT, CANNOT change/move a story's status/stage.",
**I want** the hub to refuse every transition-recording command to an agent's credential, and every person act to anything but a person's sign-in,
**so that** the rule is enforced at the hub, not merely honoured.

SPEC 22.5 decisions 2, 4 and 5. Needs login-06 (lease credentials) and 09 (driver commands at the hub).

## Acceptance criteria

1. Given the hub, then one table maps each /v1 operation to the credential kinds (lease, driver, person) and roles allowed and to its scope, and it is applied before Command.Apply; an operation missing from the table is refused with 403 naming it.
2. Given a lease credential for (claude, X, E), then for every operation in the table that records a transition or is the driver's or a person's (claim, release, worktree, session.launch, session.state, agent.selected, agent.unavailable, agent.recovered, lease.lapse, driver.wait, driver.hold, gate result, verdict, rebase records, run adoption, driver.claim, driver.renew, driver.release, train.open, train.claim, train.step, item.land, story.new, story.done, story.close, story.cancel, request.answer, resume, escape, park, unpark, classify, advisory.accept, policy.apply, principal.add, invitations, grants), the hub answers 403 and the ledger's head is unchanged. The test walks the table, so an operation added later is covered.
3. Given the same lease credential, then lease.check, renew, bind, renew.bound, push, pushed, push.diverged, present, attach, observe, request.ask, fault.record and msg.send succeed for X at E, and each is refused with 403 for another item or another epoch.
4. Given the principal claude holding roles reviewer and intake, then a lease credential of claude is still refused story.new and every person act: the credential's kind limits it, not the principal's roles.
5. Given an agent principal's device grant presented as a bearer at /v1, then every operation is refused with 403; it is accepted only at /oauth/token for the token exchange that mints a lease credential.
6. Given the driver principal's credential, then story.done, story.close, story.cancel, request.answer, resume, escape, park, unpark, advisory.accept, policy.apply, principal.add, invitations and grants are refused with 403.
7. Given a person's sign-in with role owner, then those person acts succeed; given a person without the role each needs, they are refused naming it.
8. Given `satelle help hub`, then it prints the table.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`hub/protocol.go`, `hub/server.go`, `hub/auth.go`, `server/auth/` (credential kinds), `help/topics/sync.md` or a new `help/topics/hub.md`.

## Out of scope

Computing transitions from results (22); local file hubs (23).
