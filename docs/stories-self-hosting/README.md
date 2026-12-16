# Self-hosting: stories

Delivery order for SPEC 22: the factory's ledger on the hosted hub with a driver that upgrades itself (22.1), the
constitution (22.2), and agent selection with backup agents (22.3). Each story is one coding session in satelle-2,
leaves the factory working, and is shippable alone in this order. Stories P1 to P4 are process items in
satelle-2-factory (its .satelle/, on the substrate workflow, SPEC 13), not satelle-2 code.

Why this order: the overnight review stall costs a night every day, so agent unavailability and backups come first;
the constitution is small and every later agent benefits; the ledger on the hub is the largest and depends on
lease credentials (docs/stories-login/06) and a hub image, so it comes last, ending with the seed.

## Agent selection and backups (22.3)

1. [01-agent-unavailable.md](01-agent-unavailable.md): a launch that cannot start or is out of quota is recorded as agent.unavailable and the agent cools; for a performer it is infrastructure, not abandonment.
2. [02-backup-agents.md](02-backup-agents.md): declared backups stand in for a cooling agent, legal by every selection rule, keeping a reviewer of another family.
3. [03-return-to-primary.md](03-return-to-primary.md): probes, agent.recovered, the primary tried first, availability in status and tui.
4. [04-effective-risk.md](04-effective-risk.md): story risk, [[selection.risk]] rules and escalation on rework choose the model.

## The constitution (22.2)

5. [05-constitution-files.md](05-constitution-files.md): the factory's and each member's constitution at the applied revision, validate diagnostics, satelle constitution.
6. [06-constitution-in-prompts.md](06-constitution-in-prompts.md): performer, judge, approver and screener prompts carry the composed constitution.
7. [07-constitution-at-session-start.md](07-constitution-at-session-start.md): hooks inject it at session start and after compaction in interactive sessions.
8. [08-constitution-change-is-weakening.md](08-constitution-change-is-weakening.md): a constitution change needs the weakening second approval. Needs 25.
- [25-weakening-builtin.md](25-weakening-builtin.md): the weakening builtin SPEC 13 describes (declared, not built) and its second approval; before 08.

## The factory's ledger on the hub (22.1)

9. [09-driver-commands-at-the-hub.md](09-driver-commands-at-the-hub.md): every driver act is a /v1 command behind one driver-ledger interface; the driver claims for an agent principal and carries preconditions as values.
10. [10-joined-serve-drives-stories.md](10-joined-serve-drives-stories.md): a serve joined to a remote hub dispatches agent stations.
11. [11-driver-lease.md](11-driver-lease.md): one primary driver per factory, fenced; standbys dispatch only.
12. [12-hub-unreachable.md](12-hub-unreachable.md): an unreachable hub stops new work, not running work.
13. [13-upgrade-self-test-and-rollback.md](13-upgrade-self-test-and-rollback.md): serve --self-test, an install step that settles on the health window, and a rollback by a guard outside the binary.
14. [14-substrate-never-ahead-of-binary.md](14-substrate-never-ahead-of-binary.md): [driver] requires, load and self-bricking guards at apply.
15. [15-seed-check-and-replace-blank.md](15-seed-check-and-replace-blank.md): satelle hub seed --check and --replace-blank.
16. [16-standby-follows-build.md](16-standby-follows-build.md): standby hosts install the build the primary upgraded to.

SPEC 22.6 (docs/stories-inbox/) amends this set for several hosts: the first host to claim a story is bound to it
and runs its gates, judges and release (amending 10 AC 6, 11 AC 1 to 3 and 5, 12 AC 4 and 16 AC 1 and 4 before they
are raised; see the table in 22.6), and the driver lease keeps only the factory-wide acts.

## The hosted hub's storage (22.4)

These touch the server's stores, not the driver, so they can be built in parallel with 09 to 16; P4 needs them, so the
factory's ledger moves once, straight into Postgres and Tigris.

17. [17-ledger-store-interface.md](17-ledger-store-interface.md): one factory transaction over a pluggable store that commits events and the sealed state together, with a stale-head retry, a contract suite and a parity suite.
18. [18-postgres-ledger.md](18-postgres-ledger.md): satelle-dev keeps each factory's chain and its state at head in Postgres, compare-and-append on its head, fanned out by LISTEN/NOTIFY.
19. [19-blobs-in-tigris.md](19-blobs-in-tigris.md): blob bodies in Tigris, indexed per factory, served only through satelle-dev.
20. [20-import-volume-ledger.md](20-import-volume-ledger.md): a volume's ledger and blobs imported once, verified; seeds go straight to Postgres and Tigris.
- [i1-tigris-bucket-and-secrets.md](i1-tigris-bucket-and-secrets.md) (satelle-2-infra): the Tigris bucket, and the database and bucket settings staged on satelle-2-server.

## Only the kernel moves a story (22.5)

The owner's rule: "The transition from eg. state/step 1 -> 2 via a gate, is controlled by the satelle kernel. The agent
does NOT, CANNOT change/move a story's status/stage." Today it is honoured but not enforced; these make it enforced at
the hub and tested. 21 needs 01, 03, 09, 11 and login-06; 22 needs 09; 23 needs 18; P4 needs 21 to 23, so the rule is
enforced against agent credentials from the moment the ledger is at the hub; 24 needs a hub over /v1, so it follows P4.

21. [21-command-authority-table.md](21-command-authority-table.md): every /v1 command authorised by credential kind, default deny; an agent's lease credential is refused every transition-recording command.
22. [22-transitions-only-from-gate-results.md](22-transitions-only-from-gate-results.md): no command names a target; the kernel moves an item from recorded gate results.
23. [23-no-direct-ledger-writes.md](23-no-direct-ledger-writes.md): a tampered replica changes nothing at the hub; a local file ledger's limit is reported and tested.
24. [24-sessions-as-separate-os-user.md](24-sessions-as-separate-os-user.md): sessions run as a user that cannot read the driver's credentials, each with its own session directory and replica; the user is machine-local (Level 1). After P4.

## Process items in satelle-2-factory

- [p1-factory-constitution.md](p1-factory-constitution.md): write the factory's, satelle-2's and satelle-2-infra's constitutions. Can start now: the driver's prompt already carries .satelle/constitution.md.
- [p2-agents-backups-and-risk.md](p2-agents-backups-and-risk.md): agents.toml backups, unavailability patterns and risk rules; the code station selects by task and risk. After 01 to 04.
- [p3-self-upgrade-substrate.md](p3-self-upgrade-substrate.md): the post-land install station, install.sh and [driver] reload. After 13 and 14; it closes sto_b1e83108's remaining substrate.
- [p4-seed-to-hub.md](p4-seed-to-hub.md): the owner's run of the migration to https://v2.satelle.dev. After 09 to 15, 17 to 23, i1 and a hub image carrying them.

Preconditions outside this set: docs/stories-login/06 (lease credentials) before 09; docs/stories-login/02 (refresh) before 10; infra-11
(device login pinned) before p4; sto_55ac0cc2 (sign-in records in Postgres, its connection and migrations) before 18.

The cut-over from 1.x (SPEC 23, docs/stories-cutover/) places 17 to 20 and i1 at its step C7 and 15 and P4 at C8;
a second factory moves to the hosted hub only after P4 has run for 14 days with no rollback (cutover 09).

## Open questions, with recommendations

1. **Is the hosted hub at v2.satelle.dev blank or awaiting its owner?** It was claimed on 2026-12-16; if by satelle
   hub init it holds a blank ledger and a plain seed is refused. Recommendation: check with satelle hub seed --check
   (story 15); if blank, use --replace-blank rather than destroying the Fly volume (a Level 0 act needing deploy
   credentials).
2. **Which backups does the owner declare?** Answered for gemini (owner, 2026-12-16): agy's quota and session expiry
   are a present risk, so gemini's backup is gemini-grok, the grok CLI running gemini-4-neon at high reasoning effort
   (family google; the "no gpt or grok models" rule is about models, not the harness; SPEC 22.3). A Claude Code quota
   is per account, so another model on the same subscription is no backup, and an Anthropic API key costs money.
   Recommendation: leave claude without a backup until 01's records show how often performers hit quota, then decide
   on claude-api with a monthly cap; further entries can be chained in either backup list.
3. **Lease length on a hosted hub.** 300s means an outage over about 200s stops sessions. Recommendation: keep 300s,
   record outages (12), and raise it by a process item only if the records show outages between 200s and 15m.
4. **May a performer fall back to another family?** Recommendation: yes, under 22.3 decision 4; in this factory it
   never applies (two families), so performers fall back within Anthropic.
5. **Where do member constitutions live?** Recommendation: in the control repository (22.2 decision 3), not the
   member, so they change only through Kaikaku.
6. **Blue/green upgrades.** Recommendation: not now; the in-place re-execution with handover is built and the health
   window with rollback covers a bad build. Revisit if a rollback ever loses a session.
7. **Do standby hosts upgrade without a person?** Recommendation: yes (16), but only after 13 has run on the primary
   for a week with no rollback.
8. **Who deploys satelle-dev when a client needs a newer protocol?** Today a person runs the infra deploy.
   Recommendation: keep it a person's act until the infra workflow has a post-land deploy station of its own; 22.1
   decision 7 makes the client wait at install meanwhile, so nothing breaks.
9. **May a story lower its risk?** Recommendation: no (22.3 decision 1).
10. **Seed before or after the Postgres ledger?** Seeding now would put the factory's ledger on the volume and move it
    again with 20. Recommendation: seed after 17 to 20 and i1, so it moves once; until then the factory host stays the
    hub, which loses nothing.
11. **One Tigris bucket for all factories, or one each?** Recommendation: one bucket per deployment with a per-factory
    index in Postgres (22.4 decision 5); content addressing deduplicates and the index keeps factories apart.
12. **Separate OS user for agent sessions on the factory host (24)?** Without it an agent running as the owner's user
    can read the driver's grant, so the rule is enforced against agent credentials but a borrowed grant is only
    recorded, not refused. Recommendation: yes, right after P4 (it needs the hub over /v1: on a local file hub the
    sessions would have to write serve's ledger); it is a Level 1 change the owner makes once (a user, a group, a
    sudoers rule for run_as, a forge credential for story branches, and .satelle/serve.local.toml).
13. **Which credential does the driver use for its agents?** Recommendation: its own device grant as the driver
    principal; the hub checks the agent's station role at claim and mints the agent's lease credential only for a
    lease that driver dispatched (SPEC 22.5). Agents get no device grants.
14. **Is an unavailable agent unavailable everywhere?** With several machines, a launch failure or a host's expired
    sign-in (agy is logged in per host) is that host's, while a shared account's quota or rate limit is everyone's.
    Recommendation: record the host on agent.unavailable and cool factory-wide only for causes quota and rate-limit;
    decide in 01 before a second machine drives. **Decided in 01 (sto_8fa51eb5):** as recommended. agent.unavailable
    records the host and a scope: quota, busy and rate-limit cool the agent on every host (scope factory); expired,
    auth and launch cool it only on the host that recorded it (scope host).
