# 05 The bound host runs every station of its story, and says where each result ran

## Description

As a factory owner, I want the host a story is bound to to run its agent stations, check gates, judges and agent
approvals, and every result to record where and with what it ran, so that one story's evidence comes from one
environment and a reviewer can see which.

SPEC 22.6 decision 2 and 2a; it amends 22.1 decision 3 and 21 decision 9. Carries the amendments to
docs/stories-self-hosting/11 AC 1 to 3 and 5 and 12 AC 4 if those are already raised.

## Acceptance criteria

1. Given a presented story bound to host A and the primary on host B, when both sweep, then A runs the story's check gates, judges and agent approvals and B runs none of them.
2. Given a gate result, verdict, rebase record, driver.wait or driver.hold for a story bound to host A, when host B sends it, then the hub refuses it with 409 "bound to host A".
3. "stamp": given any gate result, verdict, rebase record or train step, when it is recorded, then its evidence holds the host stamp (host ID and label, OS and architecture, satelle build version and commit, and the digest of the registration record the host last sent), and `satelle show ID` prints, per result, the host and build it ran on; a test records results from two fixture hosts and reads each stamp back.
4. Given a gate run on host A whose doctor result has since failed, when A sends the result for the story it holds, then the hub accepts it and the stamp names the digest of the record A had sent when the run started.
5. Given the driver lease, when held, then its holder records host.expired and the lapses of leases whose dispatching host has expired, and nothing else that other hosts record for their own stories; status and tui show the primary's host and epoch and, per host, the stories bound to it.
6. Given an item lease dispatched by a live host, when it lapses, then that host records the lapse; given one dispatched by an expired host, then the primary records it.
7. Given a result sent at reconnection after an outage (docs/stories-self-hosting/12), when the story is still bound to the sending host and its presentation is unchanged, then it is accepted; otherwise it is discarded with a log line and the bound host runs the gate again.
8. Given a single host with a local hub, when it runs, then behaviour is unchanged apart from the stamps.
9. Given the change, when `satelle help commands` is read, then it says every host drives the stories bound to it and the primary keeps only the factory-wide acts; SPEC 21 decision 9 and 22.1 decision 3 read as amended by 22.6.
10. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

04 (binding), docs/stories-self-hosting/11 (the driver lease) and 12 (unreachable hub).

## Out of scope

The release train (06). Takeover (07).
