# 10 Prove a second Linux host end to end

## Description

As the factory owner, I want a second Linux host set up from a fresh clone, registered and running stories to
approved through its service across a reload, proven by a test and by a recorded run with nuc-agents, so that
macOS and Windows hosts start only after hosts are proven to install and operate on Linux.

SPEC 22.6 decision 11. This story is code (the test and the runbook) and a process item in the control repository
(the owner's run).

## Acceptance criteria

1. Given two Linux hosts simulated in one integration test (separate HOME, XDG directories and checkouts, a fixture hub, fake systemctl as in service-01's tests), when each runs `satelle factory setup --clone`, `satelle factory doctor --json`, `satelle service install` and serve, then both register, both pass doctor, and five stories placed one at a time reach approved, each bound to one host, with every result stamped by that host.
2. Given that test, when the second host's serve is replaced by a new build mid-run (the reload of docs/stories-self-hosting/13 with fixture binaries), then its stories continue to approved with no person action, and its registration shows the new build.
3. Given that test, when a macOS record (os darwin) registers, then it is listed with "platform darwin is not in [hosts] platforms" and the hub refuses its claims.
4. Given `[hosts] platforms` in satelle.toml, when validate runs, then values other than linux, darwin and windows are errors and an absent value means ["linux"].
5. Given docs/RUN.md, when read, then its "Add a host to a factory" runbook adds registration, `satelle hosts` and the proof steps after factory-01's (clone, login, setup --clone, device login as the driver principal, service install, doctor).
6. Given the owner's run (the process item in satelle-2-factory): when nuc-agents is set up by the runbook and runs at least five of the factory's stories from placement to approved through its service, one of them across a reload, while the workstation drives its own, then the owner records `satelle hosts`, the stories and their stamps as the item's evidence, and only then may service-05 or a Windows story start.
7. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass (the two-host test runs in the normal suite with fixtures).

## Depends on

01 to 08; service-01 (sto_b391e5b3) and service-03 (sto_d93bc230); factory-01 (sto_ca6ecd82); docs/stories-self-hosting/p4
(the factory's ledger at a hub over /v1) for the owner's run.

## Out of scope

macOS and Windows services (service-05, s17). Hardware differences between hosts.
