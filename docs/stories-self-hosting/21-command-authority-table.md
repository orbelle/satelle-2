# 21 The hub authorises every command by credential kind, default deny

**As** the factory owner, whose rule is "The transition from eg. state/step 1 -> 2 via a gate, is controlled by the satelle kernel. The agent does NOT, CANNOT change/move a story's status/stage.",
**I want** the hub to refuse every transition-recording command to an agent's credential, the driver's commands to anything but the driver's credential on leases it dispatched, and every person act to anything but a person's sign-in,
**so that** the rule is enforced at the hub, not merely honoured.

SPEC 22.5 decisions 2 to 5. Needs login-06 (lease credentials), 09 (driver commands and claim for an agent principal), 01 and 03 (agent.unavailable, agent.recovered) and 11 (the driver lease commands), since the table walks their operations.

## Acceptance criteria

1. Given the hub, then one table maps each /v1 operation to the credential kinds (lease, driver, person) and roles allowed and to its scope, and it is applied before Command.Apply; an operation missing from the table is refused with 403 naming it. The table covers every operation of hub/protocol.go, those of 01, 03, 09 and 11, and today's principal.add, token.add, token.rm, token.ls, lease.orphan, replica.diverged and item.land, and hub.retire (15); attach, msg.send, resume and escape get rows in the stories that add them.
2. Given a lease credential for (claude, X, E), then every operation the table refuses to a lease credential answers 403 and the ledger's head is unchanged. The test walks the table and the protocol's operation list, so an operation added later without a row fails it.
3. Given the same lease credential, then lease.check, renew, bind, push, pushed, push.diverged, present, observe, request.ask and fault.record succeed for X at E (fault.record now carries the epoch), and each is refused with 403 for another item or another epoch; renew.bound (interactive leases only, factory.RenewBound) and replica.diverged (a person's satelle pull --reset, factory.RecordDivergence) are refused with 403 and nothing is recorded.
4. Given the principal claude holding roles reviewer and intake, then a lease credential of claude is still refused story.new and every person act: the credential's kind limits it, not the principal's roles.
5. Given the driver principal's device grant, then a claim for an agent principal holding the station's role succeeds and one for a principal lacking it, or naming none, is refused; renew, worktree, session.launch, session.state, lease.orphan and release succeed only for leases it dispatched and the train leases it holds; and the token exchange mints a lease credential only for a live lease it dispatched.
6. Given a device approval asked for an agent principal without role driver, then it is refused at approval (login-05): agents hold no device grants.
7. Given the driver principal's credential, then story.done, story.close, story.cancel, request.answer, park, unpark, advisory.accept, policy.apply naming no item (the first apply), principal.add, token.add, token.rm, token.ls, replica.diverged, hub.retire, invitations and grants are refused with 403; item.land and policy.apply naming an item are refused unless the driver holds a live lease on that item at its land or apply station (no driver performs them today, driver/driver.go waits at apply), and renew.bound is refused.
8. Given a person's sign-in with role owner, then those person acts succeed; given a person without the role each needs, they are refused naming it. A Kaikaku regression test runs a substrate item through review at the hub, then lands it with satelle land (item.land) and applies it with satelle policy apply under SATELLE_ITEM (policy.apply naming the item) under the owner's sign-in, and both succeed as today, the kernel moving the item land to apply to done. Given the owner's interactive lease bound to a session (satelle open), renew.bound from that session succeeds; for a dispatched lease it is refused.
9. Given `jidoka.repeat = 2` and a lease credential sending fault.record three times with a crafted gate and findings, then a gate the station does not declare is refused with 400, the faults it records count toward no repeat signature until a person classifies one true positive, and no correction story opens. Given a lease at a station with no gates (plan, or Kaikaku's propose), then fault.record naming no gate and a cause (for example `satelle fault ITEM --cause satelle --evidence E`, SPEC 8.3) is accepted, holds the item in enforce, and is signed by (workflow, station, source, cause); `satelle fault` no longer requires --gate, and factory.RecordFault no longer refuses a fault without one.
10. Given `satelle help hub`, then it prints the table.
11. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`hub/protocol.go`, `hub/server.go`, `hub/auth.go`, `server/auth/` (credential kinds, device approval rule, exchange check), `factory/jidoka.go` (fault epoch, optional gate, counting), `cmd/satelle/cord.go` (fault without --gate), `help/topics/sync.md` or a new `help/topics/hub.md`.

## Out of scope

Computing transitions from results (22); local file hubs (23).
