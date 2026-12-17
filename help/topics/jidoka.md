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
