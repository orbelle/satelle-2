# The hub as inbox, and registered hosts: stories

Delivery order for SPEC 22.6: the hub as every story's inbox (drafted anywhere, submitted, revised in the inbox,
frozen at placement) and hosts that register with the hub, prove their setup and pull and execute its stories when
the hub's head moves, each driving the stories it takes to their terminal station, release included. Each story is
one coding session in satelle-2, leaves the factory working and is shippable alone in this order; 10 also has a
process item in satelle-2-factory (the owner's run with a second host). Linux first: every story before 11 is
specified and tested on Linux, and 11 (macOS) starts only after 10's proof. Windows needs its own design story after
s17-platforms-macos-windows-ci and is not written yet.

Why this order: registration (01) and health (02) come first because every later decision reads them; the inbox
(03) needs no host and helps a single-host factory at once; binding (04), driving to terminal (05), trains per host
(06) and takeover (07) build up the owner's decision that a machine drives a story to terminal; waking on the head
(08) removes the last timer once there is something per host to wake for; the web and MCP revise (09) follow the
inbox; the proof (10) closes Linux; macOS (11) follows.

1. [01-host-registration.md](01-host-registration.md): host ID, host.register, host.renew, host.leave, host.expired; the record outside the chain with change events; satelle hosts, status and tui.
2. [02-host-health-and-capability.md](02-host-health-and-capability.md): the required doctor checks with stable names; the hub refuses unavailable or incapable hosts; the host filters itself before a claim (carries factory-01's amendments).
3. [03-inbox-and-revise.md](03-inbox-and-revise.md): story.new submits to the inbox; story.revise; returned, held and parked inbox stories; placement when the start gates pass (carries improve-09's amendment).
4. [04-bind-on-first-claim.md](04-bind-on-first-claim.md): the first claim binds a story to its host; item.take; fair shares without hub assignment.
5. [05-host-drives-to-terminal.md](05-host-drives-to-terminal.md): only the bound host claims, gates and judges a story; the host stamp on every result; the primary's narrowed duties.
6. [06-trains-per-host.md](06-trains-per-host.md): candidates per host under the hub's queued train lock; extraction back to its host; post-land on that host.
7. [07-takeover-after-host-expiry.md](07-takeover-after-host-expiry.md): a gone host's stories taken over from the last recorded station after [driver] rehost.
8. [08-serve-wakes-on-head.md](08-serve-wakes-on-head.md): serve sweeps on waking events and deadlines, no timer; idle cost measured for N hosts and M factories.
9. [09-revise-from-web-and-mcp.md](09-revise-from-web-and-mcp.md): revise_story on MCP and the revise form on the web, inbox stories only; park at submission.
10. [10-second-linux-host-proof.md](10-second-linux-host-proof.md): a two-host Linux integration test, the "Add a host" runbook, [hosts] platforms, and the owner's run with nuc-agents as the proof.
11. [11-macos-hosts.md](11-macos-hosts.md): [hosts] platforms admits darwin after service-05 and the Linux proof.

## Preconditions outside this set

- docs/stories-self-hosting/09 to 12 and 16 (driver commands at the hub, a joined serve that drives stories, the
  driver lease, the unreachable hub, standbys following the build) before 01, 04 and 05. Before those are raised,
  edit 10 AC 6, 11 AC 1 to 3 and 5, 12 AC 4 and 16 AC 1 and 4 as SPEC 22.6's relation table says; if they are raised
  first, 05 and 07 carry the change.
- factory-01 (sto_ca6ecd82) before 01 and 02; agents-01 (sto_48779534) before 01.
- ledger-02 and ledger-03 before 08 (edit ledger-03 AC 1 as the relation table says before it is raised).
- improve-09 (sto_a87bea94) before 03.
- docs/stories-web/06 and 09 before 09 (edit 06 AC 5 and 10 and 09 AC 4 and 9 as the relation table says before they
  are raised).
- service-01 (sto_b391e5b3) and service-03 (sto_d93bc230) before 10; docs/stories-self-hosting/p4 (the factory's
  ledger at a hub over /v1) before 10's owner's run.
- service-05 and s17 before 11 (edit service-05's Depends on and add its darwin criterion as the relation table says).

Story files in satelle-2-factory's .satelle/stories/ for these are raised after the design merges (out of scope of
the design story, sto_9a4e48e7). The design supersedes sto_0e79cc49 (inbox-01), which the ledger shows cancelled.

The cut-over from 1.x (SPEC 23.5) adds v1.origin and v1.hooks to the checks a host must pass before it takes work
(02 carries them, from docs/stories-cutover/01), and 10's owner's run shows nuc-agents passing every v1 check.

Integrations (SPEC 24, docs/stories-integrations/) submit stories into this inbox as a non-person integration
principal, parked by default, and record source notes; before 03 and 09 are raised, edit hub-03b AC 5 and hub-09
AC 1 and 3 as SPEC 24.14 says.

## Open questions

SPEC 22.6 lists them with recommendations: what "factory" names in the owner's sentence, one registration per factory
or per host, the takeover bound, the service check before service-01, pinning stories to hosts, an accept step, the
fair-share constants, release batch size, tool versions in the stamp, revising member and workflow, and Windows.
