# 01 Hosts register with the factory's hub

## Description

As a factory owner adding hosts to a factory, I want each satelle serve to register its host with the factory's hub,
renew that registration and leave or expire cleanly, so that the hub and every person can see which hosts serve the
factory, with what build, members, agent CLIs and slots, before any host takes work.

SPEC 22.6 decisions 1, 8 and 12; appendix D (hosts and the inbox).

## Acceptance criteria

1. Given a host with no `$XDG_CONFIG_HOME/satelle/host.toml`, when `satelle serve` starts, then it mints a host ID of the form `host_` and 16 lowercase hex characters, writes it to that file with mode 0600, and every later serve of any factory run by that OS user on that host uses the same ID.
2. Given a serve joined to a hub, when it starts and its doctor run (factory-01's checks, as a function) has finished, then it sends host.register with the record of SPEC 22.6 decision 8: host ID, OS and architecture, the build version and commit, each member by name with its state, the agent CLIs with versions, each program the member commands run with digest and version line, performer slots for this factory, gate and review slots marked host-wide with the number of factories registered from this host, the service state, the doctor result and the separation verdict; and when the record is read back with `satelle hosts --json`, then it holds no filesystem path (a test walks every string).
3. Given host.register, when the hub applies it, then the principal, grant and label come from the credential and never from the body, and given a host ID already bound to another grant, when a second grant registers it, then the hub refuses with 409 naming the host ID until the first grant is revoked.
4. Given a registered host, when it renews every 100 s with host.renew, then the hub updates the record's renewal time outside the chain and the ledger's head does not move (a test counts events over ten renewals).
5. Given a registered host, when a cited field of its record changes (build, OS, members or their state, CLIs or versions, service state, or the doctor result passing or failing), then the next host.register records one host.registered event naming the changed fields; and given a host.register with no cited change, when applied, then no event is recorded.
6. Given a host that stops renewing, when 300 s pass, then the primary records host.expired for it with its driver epoch, and given a host.expired from a serve that does not hold the driver lease, when sent, then the hub refuses it with 409 fenced.
7. Given `satelle host leave` run in a control checkout, or `satelle service uninstall`, when it runs, then host.leave records host.left and the record is removed; and given serve stopped with SIGTERM or for a reload, when it stops, then no host.left is recorded.
8. Given a local file hub, when serve starts, then it registers its host in a hosts file beside the store (outside the chain) with the same record and events, so `satelle hosts` works the same way.
9. Given `satelle hosts`, `satelle status` and `satelle tui`, when run, then they list each registered host with label, host ID, OS and architecture, build, members, renewal age and the factories it reports on the same host ID; `satelle help commands` documents `satelle hosts` and `satelle host leave`.
10. Given a lease credential or a person's sign-in, when it sends host.register, host.renew or host.leave, then the hub refuses it with 403 (the default-deny table of SPEC 22.5).
11. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

docs/stories-self-hosting/09 (driver commands at the hub) and 11 (the driver lease, for host.expired); factory-01
(sto_ca6ecd82, the doctor checks as a function and its --json shape); agents-01 (sto_48779534, the CLI registry and
version identification).

## Out of scope

Refusing work from an unhealthy host (02). Binding stories to hosts (04). macOS and Windows behaviour beyond recording
OS and architecture (11).
