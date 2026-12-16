# 22 Transitions are computed by the kernel from recorded facts

**As** the factory owner,
**I want** no command, the driver's included, to name where an item goes, and an agent's commands to change no station or state except as the kernel computes from what they record,
**so that** a story moves from one station to the next only because its gates passed, as the kernel computes it.

SPEC 22.5 decisions 1 to 3.

## Acceptance criteria

1. Given a leased item at code, when its session presents (satelle done), then the ledger records the presentation (revision, base, policy, epoch) and ends the lease, and the item's station is still code; it is at its next station only after the driver records passing results for every gate of code on that presentation.
2. Given an agent's request.ask on its leased item, then one transaction records the request, sets the item waiting on it (CheckWait andon, as factory.Ask does) and ends the lease; given fault.record in enforce, then one transaction records the fault, holds the item at its station and ends the lease; in observe it records the fault and leaves the lease. A test with a standby sweeping concurrently never finds the item claimable in between. While the andon wait stands, factory claimable refuses the item (today it does not look at CheckWait), Claim clears only a driver wait (no gate named; today it clears any CheckWait, factory/lease.go), and the driver's sweep skips the item (today it dispatches it again, driver/driver.go Sweep); a test asks, sweeps twice and finds no claim, then answers and finds the item dispatched. The command carries no target state, and a body naming one is refused as malformed.
3. Given a station of two gates, then a result submission must hold both gates' results for the same presentation (factory.RecordChecks's rule, kept); one naming a single gate is refused as incomplete and the item does not move; when both pass, it moves to the station's declared next in the same transaction.
4. Given a rejecting result within rounds, then the item returns by the station's declared return; given rounds spent, it holds; in neither case does the command name the target.
5. Given a gate result for a presentation that is not the item's current one, for a station the item is not at, or for a gate the station does not declare, then the hub refuses it and the item is unchanged.
6. Given the hub's protocol, then no operation takes a target station or state for an item, and a test asserts it over every operation's request type. It names the fields that are not transitions and allows them: StoryFile.State = "done" in story.new for a bootstrap story recorded done by the owner (factory/intake.go, a person's act, SPEC 4.4), Command.Station as a claim filter (it selects, it moves nothing), and session.state (a process's lifecycle, not the item's state).
7. Given a verdict, then the hub records it only if the reviewer's family differs from the author's and the reviewer holds the role the station names, checked in factory.recordReview (today only judge/panel.go checks it), so a stale or defective remote driver cannot record a same-family approval.
8. Given a local file hub, then the same rules hold for every command the CLI sends (the factory transaction is the same code).
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`factory/andon.go` (ask settles the item), `factory/jidoka.go` (fault holds in enforce), `factory/lease.go`, `factory/driver.go` and `factory/checks.go` (results and the computed move), `factory/review.go` (family and role), `hub/protocol.go`, `driver/driver.go`, `help/topics/gates.md`.

## Out of scope

Credential kinds (21).
