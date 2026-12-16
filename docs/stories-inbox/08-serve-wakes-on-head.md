# 08 A host sweeps when the hub's head brings it work, never on a timer

## Description

As a factory owner running several factories on several hosts, I want each serve to sweep only when the long poll on
its hub returns an event that brings it work or when a deadline it holds falls due, so that an idle factory costs a
few requests a minute and nothing at the hub, unlike satelle 1.x's 30 s pass.

SPEC 22.6 decision 10. Carries the amendment to ledger-03 AC 1 if it is already raised.

## Acceptance criteria

1. Given a joined serve, when it runs, then it holds one long poll (wait=25) on its hub, applies the reply without a second request, and sweeps (dispatch, gates, trains) only when the reply holds item.place, a present of a story bound to it, lease.lapse, release, driver.release, host.expired, a train lock passed to it, or a request answered on its story; its interval loop is gone.
2. Given a reply holding only story.new or story.revise events that place nothing, or events of stories bound to other hosts, when it arrives, then the serve updates its replica and does not sweep.
3. Given the deadlines a serve holds (its item lease renewals, host.renew, the driver lease's expiry for a standby, a gate's time limit, a typed wait's reset, the health window), when one falls due, then the serve acts on it without waiting for an event.
4. Given an idle hub with N = 3 hosts each serving M = 3 factories (fixture hubs and serves in one test process), when they run for 60 s, then each serve sends at most 3 long polls and 1 host.renew a minute, the primary of each factory at most 1 driver.renew, the hub makes no store read while the head stands still, no replica file is written, and the test reports requests per minute per factory against M(3.0N + 0.6).
5. Given one placement at a hub, when the serves wait, then every host of that factory wakes within 500 ms and the hosts of other factories do not.
6. Given the measured numbers, when `help/topics/sync.md` is read, then it gives the idle cost per serve and per factory and the formula of SPEC 22.6 decision 10.
7. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

ledger-02 and ledger-03 (one read per head, the replica applying the long poll's reply), 01 (host.renew).

## Out of scope

The hub host's own local sweep timer for a local file hub (it keeps --interval). A sync pass of any kind.
