# 02 Only an available, capable host takes work

## Description

As a factory owner, I want the hub to refuse the driver lease and every claim from a host that is not registered,
has expired, fails a required doctor check or lacks the item's member or the agent's CLI, and each host to filter
itself before it claims, so that no host claims work it cannot do and no gate runs in an unproven environment.

SPEC 22.6 decisions 3 and 9. Carries factory-01's amendments (SPEC 22.6, relation table), since that story is raised.

## Acceptance criteria

1. Given `satelle factory doctor --json`, when it runs, then each check carries one of the stable names control.origin, control.applied, member.<name>, validate, programs, hub.signin, build and service (and other names for advisory checks), and `satelle help commands` lists which are required to take work.
2. Given a member gate command whose program is an absolute path that does not exist on the host, or a bare name exec.LookPath does not find, when doctor runs, then the check programs fails naming the key and the program (factory-01 AC 3 warned only on absolute paths).
3. Given a hub whose driver lease records build B, when doctor runs on a host whose build is older than B, then the check build fails naming both builds; and given no driver lease, when doctor runs, then build passes.
4. Given a host whose last registered doctor result fails any required check, or whose registration is missing or expired, when it sends driver.claim or a claim, then the hub refuses with 409 naming the failing checks, and `satelle hosts`, `satelle status` and `satelle tui` show the host unavailable with those checks.
5. Given a host whose record lacks the item's member, or the harness of the agent the claim is for, when it claims that item, then the hub refuses with 409 naming the member or harness.
6. Given a host without a member's checkout (memberPlace fails) or without an agent's CLI (Installed is false), when its serve sweeps, then it does not claim items of that member or select that agent, and no claim is sent; a test shows the claim-then-abandon of driver/driver.go ("the worktree cannot be prepared") no longer happens for a missing member.
7. Given a host registered and passing, when a doctor run after it fails a required check, then a gate result the host sends for a story it already holds is accepted and records the host's record digest, and its next claim is refused.
8. Given the service check, when the factory's hub is over /v1 and service-01 has landed, then an inactive or absent unit fails it; before service-01 lands, it warns.
9. Given a local file hub, when a required check fails, then status and tui show it and nothing is refused.
10. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01 (registration); factory-01 (sto_ca6ecd82); service-01 (sto_b391e5b3) for the service check; docs/stories-self-hosting/16
for the primary's build in the driver lease.

## Out of scope

Binding and fair shares (04). Running doctor on a timer (never). Fixing a host's setup (factory-01's setup).
