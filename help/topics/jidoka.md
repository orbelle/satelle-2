Jidoka: stop abnormal work at its source, hold only the affected item, correct the process on repeats.

MECHANISM

- Rounds: a station's rounds is the number of rejected presentations before a fault. A rejection within rounds is
  normal rework and raises nothing.
- Faults: rounds exceeded, an infrastructure wait past its bound, refusals past the limit, a control-checkout
  tripwire hit, a silent hook, abandonment, divergence, or satelle fault --cause C --evidence E from the agent.
  In enforce mode the item is held before its next side effect; everything else continues.
- Signatures: sha256(workflow, station, gate, sorted finding ids). When one repeats jidoka.repeat times within
  jidoka.window, one correction item opens on the jidoka.correction workflow, linking every faulted item. Its
  acceptance requires a change at the responsible station and a regression check replaying the original input.
- Stop at source: put the cheapest deterministic check (scope, tests) right after the writing station, before any
  judge or approval, so failures are found where they are made.

RISK BY DEFAULT (the jidoka-delivery and kaikaku packs)

The packs lean towards Jidoka: a story that cannot complete as one small, revertible story is redone or split, and
a person is asked only when the workflow was not followed. They ship, on by default:

- The raise assessment: the start station (backlog in delivery, intake in substrate) holds gate risk (kind assess,
  skill riskelle, roster risk, mode enforce). A cold judge of another family rates the story normal or high. A
  high story waits in the inbox returned with findings that say what makes it high and how to split it; no Andon
  request is opened and no person is asked. A normal story is placed.
- riskelle's report: the pr station (delivery) and the validate station (substrate) hold gate riskelle (a command
  check, mode enforce, report = "whole") running the member's riskelle command, sh {scripts}/riskelle-score.sh,
  which runs riskelle score --base BASE --head REVISION from PATH. Its whole report reaches the cold-review and
  approval prompts. riskelle's Low and High are its own words: they set no item level and open no request.
- The approver's assessment: the approve and process-approve gates use skill approve. A change whose workflow was
  followed and whose testing is proportionate to riskelle's triggers is RISK normal and advances on the agent's
  approval; untested triggers are changes requested (untested-path, rework). RISK high names a process failure
  (missing, stale or failed gate results, the riskelle check's included; a skipped station; a garbled rating; an
  untraceable change), and its level opens an Andon request under risk-approval (the andon pack).
- Two levels only: [risk.levels.normal] at_raise = "proceed", at_approval = "proceed"; [risk.levels.high]
  at_raise = "return", at_approval = "andon", request = "risk-approval".

Removing them is a process item like any other policy change (satelle help kaikaku), at a new workflow version
whose [migrate.from.N] maps every station it keeps and sends a removed one's items on. A station left with no
gates, action, wait, command or worktree is never run and strands its items, so a station whose only gate goes
goes with it. To drop the riskelle check from delivery, remove the pr station, set update's next = "approval" and
map pr = "approval"; in substrate, remove riskelle from validate's gates (scope, validate and weakening stay).
Then remove the gate from gates.toml; the riskelle command is needed by nothing and may go too. To drop the
assessment from delivery, remove risk from backlog's gates (story-shape stays); from substrate, remove the intake
station, set start = "propose" and map intake = "propose" (satelle help kaikaku). To drop the levels, remove
[risk.levels]: an approval with a process failure is then refused, naming the cause. The kernel requires none of
them.

FORMAT (.satelle/satelle.toml)

~~~toml
# .satelle/satelle.toml
name = "my-repo"

[jidoka]
repeat = 2
window = "14d"
refusals = 3
correction = "substrate"
~~~

DIAGNOSTICS

Error: a gated return without rounds. Advisories: no-return-path (a rejection can only hold; acceptable at intake,
where a malformed story is superseded), no-stop-at-source, no-process-route (jidoka.correction names no workflow,
or nothing may change .satelle/ through policy-validate and apply).

STATUS IN THIS BUILD: satelle fault ITEM --gate G --finding ID records a classified fault. The same signature
(workflow, station, gate, sorted finding ids) jidoka.repeat times within jidoka.window opens one correction
story on jidoka.correction, citing the faulted items. Ordinary rejections and unclassified findings do not
count. A signature that already has an open correction does not open another. Enforce-mode holds on check,
judge and approval gates (rounds or infrastructure wait bound exceeded) and abandoned leases are built;
role orchestrator, or a person with role owner, releases such a hold with satelle resume ITEM --why REASON (satelle help andon).
Enforce-mode harness hooks and recovery sessions are a later stage.
