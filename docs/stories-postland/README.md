# After a landing: stories

Delivery order for SPEC 26: the stations after a landing are commands or a person's act with a verify, a story is
done only when the last passes, a failure routes to a recovery station the workflow names, and the train starts new
work while one environment receives one candidate at a time. Each story is one coding session in satelle-2, one
behaviour, and leaves the driver working; each is shippable alone in this order. No story deploys anything, adds
promotion between environments or a schedule, or changes a factory's substrate.

Why this order: proof before done (01) is the change every later story builds on, and alone it already keeps a
failed deploy's stories from being done (a failure past its rounds still holds the candidate, as today). The lock
passing at landing (02) comes next because every recovery route needs a second candidate while the failed one is
still unfinished; it is safe alone because a held candidate counts toward unproven, so nothing lands over it. The
recovery station with the follow-up route (03) then gives a failure somewhere to go, and a later candidate's finish
proves the earlier one. Revert (04) needs 03's recovery station and 02's lock, and bars every other landing until it
has landed. Decide (05) comes after both because its options are retry, follow-up and revert, each already built.
Environments (06) order the deploys 02 lets overlap and need every route's rule for keeping, releasing or handing over
an environment. The person's act (07) needs a recovery for a decline, its verify (08) needs 07's answer, and the
expiry (09) needs both, environments and decide's retry; until 09, validate refuses a complete request station as not
built. Story workflows that land their own change (10) reuse all of it on the story itself. Each story's Depends on
names every story its acceptance uses.

1. [01-landed-before-done.md](01-landed-before-done.md): stories wait at landed; done only when the candidate's last post-land station passes.
2. [02-lock-passes-at-landing.md](02-lock-passes-at-landing.md): the train lock passes at the landing; unproven bounds the unfinished landed candidates, held ones included.
3. [03-recovery-and-follow-up.md](03-recovery-and-follow-up.md): a failure past rounds moves the candidate to its recovery station; route follow-up raises one story; a later candidate reaching its terminal proves the earlier one.
4. [04-revert-candidate.md](04-revert-candidate.md): route revert opens a revert candidate that lands before any other; once it has passed, the stories return to code.
5. [05-recovery-decide.md](05-recovery-decide.md): route decide asks a person to retry, follow up or revert; a failed revert asks retry or hold.
6. [06-environments.md](06-environments.md): one candidate per member and environment, in landing order; a revert takes over the failed candidate's environments.
7. [07-post-land-request.md](07-post-land-request.md): action request raises a person-action request; done with a receipt, or a decline to recovery.
8. [08-verify-after-answer.md](08-verify-after-answer.md): verify runs after the answer; a failure asks again within rounds, then recovery.
9. [09-unanswered-request.md](09-unanswered-request.md): expires, and an expired request routes to recovery; validate accepts request stations.
10. [10-story-workflow-post-land.md](10-story-workflow-post-land.md): post-land stations after a story workflow's own land or apply act on the story.

## Preconditions outside this set

- None in satelle-2: the post-land run action, the train, the Andon cord with person receipts and the decision mode
  are built (SPEC 26, Today).
- 01 makes validate refuse a train with post-land stations whose stories would be done before their proof, and 03
  makes it refuse a post-land station without recover. The release-train pack's publish station is changed in those
  stories; a factory with a run station (none in satelle-2-factory today) adds landed and recover as a process item
  before it applies a policy under the new build.

## After this set

Process items in satelle-2-factory, not stories here: satelle-2-infra's release workflow gains its deploy as a
post-land station with an environment and a recovery route, satelle-2's gains its install (22.1 decision 5), and the
constitution's "a person runs a member's declared deploy from the landed main" is withdrawn. The first business
factory declares its break-glass act as a request station.

## Open questions

SPEC 26.8 lists them with recommendations: which stories a revert returns, a follow-up that never lands, promotion
between environments, retry after an expiry, and unproven above 1.
