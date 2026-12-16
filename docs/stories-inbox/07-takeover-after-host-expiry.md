# 07 Another host takes over a gone host's stories from their last recorded station

## Description

As a factory owner, I want the stories of a host that has gone away to wait a bounded time for it and then be taken
over by another capable host from their last recorded station, so that a dead machine never wedges its stories and a
reboot never costs a rerun.

SPEC 22.6 decision 2c. Carries the amendment to docs/stories-self-hosting/10 AC 6 if it is already raised.

## Acceptance criteria

1. Given `[driver] rehost` in satelle.toml, when validate runs, then a value that is not a duration is an error, and an absent value means 15m.
2. Given host A expired (host.expired recorded) with stories bound to it, when less than rehost has passed, then no other host claims or takes them, and status shows them waiting for A with the time left.
3. "takeover": given host A expired for longer than rehost, when available host B claims or takes a story bound to A, then the hub records the new binding with from A, to B, the station and reason host-expired, and the story resumes at that station: a presented story's gates run on B on the same presented revision, an agent station is redispatched on B with orphan rules; a test with two fixture hosts kills A mid-gate and checks B records one result.
4. Given results recorded on A for finished stations, when B takes the story over, then they stand with A's stamps; results of A for the unfinished station are discarded.
5. Given a candidate bound to A before land, when A expires past rehost, then the primary holds it as infrastructure with cause host-gone, the train lock is released, and its stories, still approved, are taken over with the rest and released by their new host's own candidate.
6. Given a candidate bound to A past land, when it is taken over, then it resumes at its post-land station on the new host.
7. Given A returning after a takeover, when its serve sweeps, then its renewals and results for those stories are refused as fenced or rebound, it stops their sessions through its launchers, keeps unpushed commits as orphan/<id>-<epoch> and does not reuse those worktrees.
8. Given host A back before rehost has passed, when it registers again, then its stories stay bound to it and its own expired leases are redispatched by it.
9. Given the implementation in satelle-2, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

05 and 06; docs/stories-self-hosting/10 (orphans and superseded runs per host).

## Out of scope

Moving a live story between two healthy hosts (no such command). Pinning stories to hosts (open question 5).
