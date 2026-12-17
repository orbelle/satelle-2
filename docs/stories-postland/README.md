# After a landing: stories

Delivery order for SPEC 25: the stations after a landing are commands or a person's act with a verify, a story is
done only when the last passes, a failure routes to a recovery station the workflow names, and the train starts new
work while one environment receives one candidate at a time. Each story is one coding session in satelle-2, one
behaviour, and leaves the driver working; each is shippable alone in this order. No story deploys anything, adds
promotion between environments or a schedule, or changes a factory's substrate.

Why this order: proof before done (01) is the change every later story builds on, and alone it already keeps a
failed deploy's stories from being done; a failure then needs somewhere to go, and decide (02) needs only the Andon
cord that exists; follow-up (03) and revert (04) are the other two routes and need 02's recovery station; the lock
passing at landing (05) is safe only once a failure has a route, and environments (06) order the deploys 05 lets
overlap; the person's act (07) needs a recovery for a decline, its verify (08) needs 07's answer, and the expiry (09)
needs both; story workflows that land their own change (10) reuse all of it on the story itself.

1. [01-landed-before-done.md](01-landed-before-done.md): stories wait at landed; done only when the candidate's last post-land station passes.
2. [02-recovery-station-decide.md](02-recovery-station-decide.md): a failure past rounds moves the candidate to its recovery station; route decide raises the decision.
3. [03-follow-up-and-proof.md](03-follow-up-and-proof.md): route follow-up raises one follow-up story; a later candidate passing the station proves the earlier one.
4. [04-revert-candidate.md](04-revert-candidate.md): route revert opens a revert candidate; once it has passed, the stories return to code.
5. [05-lock-passes-at-landing.md](05-lock-passes-at-landing.md): the train lock passes at the landing; unproven bounds the unfinished landed candidates.
6. [06-environments.md](06-environments.md): one candidate per member and environment, in landing order.
7. [07-post-land-request.md](07-post-land-request.md): action request raises a person-action request; done with a receipt, or a decline to recovery.
8. [08-verify-after-answer.md](08-verify-after-answer.md): verify runs after the answer; a failure asks again within rounds, then recovery.
9. [09-unanswered-request.md](09-unanswered-request.md): expires, and an expired request routes to recovery.
10. [10-story-workflow-post-land.md](10-story-workflow-post-land.md): post-land stations after a story workflow's own land or apply act on the story.

## Preconditions outside this set

- None in satelle-2: the post-land run action, the train, the Andon cord with person receipts and the decision mode
  are built (SPEC 25, Today).
- 01 makes validate refuse a train with post-land stations whose stories would be done before their proof, and 02
  makes it refuse a post-land station without recover. The release-train pack's publish station is changed in those
  stories; a factory with a run station (none in satelle-2-factory today) adds landed and recover as a process item
  before it applies a policy under the new build.

## After this set

Process items in satelle-2-factory, not stories here: satelle-2-infra's release workflow gains its deploy as a
post-land station with an environment and a recovery route, satelle-2's gains its install (22.1 decision 5), and the
constitution's "a person runs a member's declared deploy from the landed main" is withdrawn. The first business
factory declares its break-glass act as a request station.

## Open questions

SPEC 25.8 lists them with recommendations: which stories a revert returns, a follow-up that never lands, promotion
between environments, retry after an expiry, and unproven above 1.
