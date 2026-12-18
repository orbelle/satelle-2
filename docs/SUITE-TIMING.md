# Test suite timing under the race detector

Story sto_b1a7c304 made `go test -race -count=1 ./...` finish well under 10
minutes so the train can run `make check` with `-race` again
([RUN.md](RUN.md#checking-a-revision-with-make-check)). This is its record of
the suite before and after.

## How it was measured

Both runs were taken on 2026-12-16, back to back on the same 16-thread host,
with the same Go build cache, one after the other (never at once):

    env XDG_CACHE_HOME=/var/tmp/satelle-2/xdg-cache go test -race -count=1 -json ./... > t.json

"Before" is main at f5ae3a3 (the story's base, from `git archive`), "after"
is the story branch. The total is the wall clock of the whole run; the
slowest tests are ranked by the `Elapsed` of each top-level test's `pass`
event in `t.json`.

The host was not idle: other factory work kept its load average between 10
and 16 during both runs (`uptime` before and after each). The totals are
therefore upper bounds for an unloaded host, and the two runs saw comparable
load. After the change a test's own `Elapsed` is longer than before for some
tests, because the integration tests now run in parallel and share the CPU;
the total is what shrank.

## Totals

| | before (f5ae3a3) | after (this story) |
|---|---|---|
| wall clock, `go test -race -count=1 ./...` | 291 s | 96 s |
| integration package | 284.9 s | 92.5 s |
| load average at start / end | 12.6 / 16.1 | 10.0 / 14.9 |
| top-level tests, failed | 605, 0 | 610, 0 |

The other packages already ran in parallel with each other; the integration
package, which ran its tests one at a time, set the total.

## Ten slowest tests before

| Elapsed | Test |
|---|---|
| 25.16 s | integration.TestShimIsOneProcessAndNeverTrustsAFailingHook |
| 14.63 s | integration.TestReviewersTakeNoPerformerSlot |
| 13.99 s | integration.TestJudgeRefusesReviewedHarnessWiringBeforeLaunch |
| 8.78 s | integration.TestServeKeepsOneSessionWhenTheManagerFailsAfterStarting |
| 8.38 s | integration.TestRestartedDriverSettlesTheDeadAndLeavesAloneWhatItCannotAdopt |
| 7.40 s | integration.TestAFastAgentUnderASlowManagerAcknowledgement |
| 6.82 s | integration.TestRestartedDriverAdoptsLiveSessions |
| 6.18 s | integration.TestDeviceLoginCLIFromASignedOutBrowserAC2 |
| 6.05 s | integration.TestARestartedDriverStopsASurvivingWorker |
| 5.89 s | server.TestClerkFreshness |

## Ten slowest tests after

| Elapsed | Test |
|---|---|
| 23.50 s | integration.TestReviewersTakeNoPerformerSlot |
| 14.19 s | integration.TestRestartedDriverSettlesTheDeadAndLeavesAloneWhatItCannotAdopt |
| 12.46 s | integration.TestTwoReplicasRaceForTheTrain |
| 12.34 s | integration.TestMaxReviewersBoundsReviewsAcrossTheDriver |
| 11.79 s | integration.TestALingeringSessionBlocksOnlyTheReuseOfItsTree |
| 11.56 s | integration.TestASecondMachineLandsACandidateTheFirstTested |
| 10.77 s | integration.TestALingeringPerformerYieldsItsSlotToTheReview |
| 10.69 s | integration.TestAFastAgentUnderASlowManagerAcknowledgement |
| 10.24 s | integration.TestShimIsOneProcessAndNeverTrustsAFailingHook |
| 9.27 s | acceptance.TestG12 |

Of the slowest before, TestShimIsOneProcessAndNeverTrustsAFailingHook fell
from 25.16 s to 10.24 s and TestJudgeRefusesReviewedHarnessWiringBeforeLaunch
from 13.99 s to 5.38 s. Both run satelle repeatedly, and a race-built
satelle no longer pauses a second at each exit.

## After merging main at 3e47889

On 2026-12-17 the story was brought up to main at 3e47889, which added
about 270 top-level tests (among them the Postgres ledger and a factory
observation log). The run `make check` makes, under the race detector with
Postgres (`go run ./cmd/with-postgres go test -race -count=1 -timeout 15m
-json ./...`), took 217 s on the same host (load average 10.9 to 14.9): 879
top-level tests passed, none failed or was skipped, the race detector
reported nothing and `check-goals` passed every required result. The
integration package took 188.1 s and the factory package 130.8 s.

| Elapsed | Test |
|---|---|
| 35.07 s | integration.TestReviewersTakeNoPerformerSlot |
| 28.07 s | factory.TestCommandsAnchorTheObservationLog |
| 22.56 s | integration.TestMaxReviewersBoundsReviewsAcrossTheDriver |
| 20.56 s | integration.TestTwoReplicasRaceForTheTrain |
| 16.04 s | integration.TestASecondMachineLandsACandidateTheFirstTested |
| 14.74 s | integration.TestServeDrivesAStoryThroughReviewAndReworkToDone |
| 14.64 s | integration.TestRestartedDriverAdoptsLiveSessions |
| 14.31 s | integration.TestALingeringSessionBlocksOnlyTheReuseOfItsTree |
| 13.94 s | integration.TestDisposableFactoryCLI |
| 12.81 s | integration.TestRestartedDriverSettlesTheDeadAndLeavesAloneWhatItCannotAdopt |

## What made it faster

- Integration tests run in parallel (`t.Parallel()`), each in its own
  temporary directories with its own ports and its own gate slots: the
  satelle commands a test runs carry its slot directory in
  `SATELLE_GATE_LOCK`, and the drivers, trains and gate runs it holds in
  process take their check and review slots there too
  (`driver.Driver.SlotDir`, `gate.WithSlotDir`), never in the process's
  shared scope, so no two tests queue on one another's reviews.
- The satelle binary is built once per run (`TestMain`) and copied to
  each test.
- Fixed sleeps that waited for a condition poll for it instead; the few
  fixed windows left assert that something does *not* happen and say so.
- The race-built satelle exits without the race detector's one-second
  exit pause (`GORACE=atexit_sleep_ms=0`); a race still fails the command.

## Flakes found on the way

- Under parallel tests a freshly written executable (a fake agent, hook or
  copied satelle) could fail to run with "text file busy": a process forked
  by another test meanwhile inherited the write descriptor until it exec'd
  (golang.org/issue/22315). Tests now write files holding
  `syscall.ForkLock` (`writeLocked`).
- In-process drivers shared the process's review slots, so parallel review
  tests could starve one another; each now uses its test's own slots
  (TestAnInProcessDriverReviewsInItsOwnSlots).
- After merging main, a `-count=3` run at load average 25 failed
  TestNoNetworkOnFreshRead once: the replica must have been checked within
  2 s for a refresh to skip the hub, and the gap between the test's sync and
  its refresh grew past that. The test now syncs until the replica's age is
  under a second before it refreshes.

## Repeated runs

After both fixes, `go test -race -count=3 -json ./...` on the same host
(load average 11 to 14) passed in 259 s: no test failed or was skipped in
any of the three runs, the race detector reported nothing, and
`check-goals` passed every required result on it and on the single run
above.

After merging main at 3e47889 and the TestNoNetworkOnFreshRead fix, the
same three runs with Postgres (`go run ./cmd/with-postgres go test -race
-count=3 -json ./...`) passed in 496 s at load average 12 to 34: no test
failed or was skipped, the race detector reported nothing, and
`check-goals` passed every required result.
