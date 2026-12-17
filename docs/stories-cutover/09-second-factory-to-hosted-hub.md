# 09 Move the second factory from its local hub to the hosted hub

## Description

As a factory owner, I want id4me-operations-2-factory's ledger seeded to the hosted server as its own factory at
/f/<slug>/v1 and driven from there, so that its stories are online beside satelle-2-factory's and its inbox is the
hub.

SPEC 23.3 (what moves it); step C11 of 23.2. A process item in id4me-operations-2-factory.

## Acceptance criteria

1. Given the hosted server, when this item starts, then login-08 is deployed, satelle-2-factory has run from the hosted hub for 14 days with no rollback or unseed (its ledger shows it), and the factory has at least one member moved by 05.
2. Given the owner (server operator, Level 0), when the factory is created at the server with its slug and owner email, then the owner binds by sign-in and `satelle hub seed URL --check` passes on the factory host (serve drained, nothing in flight, principals for the driver and every agent).
3. Given the seed, when it runs, then the local writer is retired, `.satelle/runtime.local.bak` exists, the checkout is joined in sign-in mode, and `satelle status` shows the same head and story count as before.
4. Given `satelle login URL --device --as driver` approved by the owner, when the service restarts, then it holds the driver lease and the next placed story is dispatched and presented through the hub.
5. Given each other person who works in the factory, when the owner runs `satelle hub invite`, then they join with `satelle login --invite` (login-03).
6. Given a failure before any event is recorded after the seeded head, when the owner rolls back, then `satelle hub unseed --restore` returns the factory to its local hub, and the item records it.
7. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

04, 05 (one member at least); docs/stories-login/08 (login-08); self-p4 (proven 14 days); self-15; login-03 when
anyone but the owner works in the factory.

## Out of scope

A second host (hub-10). Integrations (workspace-01).
