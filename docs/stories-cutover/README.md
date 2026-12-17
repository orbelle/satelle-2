# Cut-over from Satelle 1.x: stories

Delivery order for SPEC 23: a second factory beside 1.x, each repository moved off 1.x one at a time, 1.x history
imported once, the hosted service and the public site, then 1.x parked and the names swapped. The plan's steps are
C1 to C19 (SPEC 23.2); each story below names the steps it delivers. Code stories are one coding session in satelle-2
(12 is one in satelle-2-infra) and leave the factory working. Process items are the owner's runs, recorded in
satelle-2-factory's ledger (or the second factory's), each closed with its evidence attached. Linux only.

Why this order: the guards and the proof that the two versions can share a host (01, 02) come before anything moves;
the migration command (03) before the second factory (04) takes its first repository (05); the hosted steps of
docs/stories-self-hosting/, docs/stories-web/ and docs/stories-login/ run beside 01 to 05 and are not repeated
here; the exporter (06) is tried long before the freeze; the hub moved notice (07) and the site's 1.x paths (08) are
built before they are needed; the second factory reaches the hosted hub (09) once many factories are served; then
the freeze and final import (10), the parked record (11), the apex (12, 13), and last the validated record and the
names (14).

1. [01-v1-leftovers-check.md](01-v1-leftovers-check.md): the v1.* checks in `satelle factory doctor` and `satelle doctor`, init's 1.x message, every hook argv exits 0 (code; C1).
2. [02-coexistence-proof.md](02-coexistence-proof.md): a fixture-host test and the owner's recorded run showing that driven and interactive v2 sessions run only Satelle 2 hooks beside 1.x (code and process; C2).
3. [03-migrate-1x.md](03-migrate-1x.md): `satelle migrate-1x member|self|control|restore|list|parked` with its record, refusals, the host's parked marker and dry run (code; C3).
4. [04-second-factory-local-hub.md](04-second-factory-local-hub.md): id4me-operations-2-factory on a local hub beside 1.x, and the readiness bar (process; C4).
5. [05-move-repository-off-1x.md](05-move-repository-off-1x.md): one company repository moved into the second factory; raised once per repository (process; C5).
6. [06-export-1x.md](06-export-1x.md): `satelle story export-1x` through 1.x's MCP read tools, and the trial import into a scratch factory (code, then C13's run).
7. [07-hub-moved-notice.md](07-hub-moved-notice.md): the server's former base and the CLI following a moved hub without a new sign-in (code; before C17).
8. [08-site-1x-paths.md](08-site-1x-paths.md): every 1.x public path answered by satelle-site (code; C12).
9. [09-second-factory-to-hosted-hub.md](09-second-factory-to-hosted-hub.md): the second factory seeded to the hosted hub at /f/<slug>/v1 (process; C11).
10. [10-freeze-and-final-import.md](10-freeze-and-final-import.md): 1.x integrations moved, 1.x frozen, the final export verified, the 1.x machines stopped, then the import (process; C14, C15).
11. [11-park-1x.md](11-park-1x.md): 1.x parked: the backup, each host's parked marker, archived repositories and the parked record (process; C16).
12. [12-apex-dns-scripts.md](12-apex-dns-scripts.md): satelle-2-infra's DNS and certificate scripts admit the apex, www, api and app hosts only after the parked record (infra code; before C17).
13. [13-apex-move.md](13-apex-move.md): web-01b AC 3's plan run, with v2.satelle.dev as the former base (process; C17).
14. [14-validate-and-swap-names.md](14-validate-and-swap-names.md): the validated record, then the binary on PATH and the repository renames (process; C18, C19).

Also to raise: `docs/stories-login/08-many-factories-postgres.md` as a factory story (login-08; C10), which has none.

## Preconditions outside this set

- factory-01 (sto_ca6ecd82, done) and agents-01 (sto_48779534, done) before 01.
- service-01 (sto_660b918e), service-02 (done), service-03 (done) and improve-06 (done) before 04; harness-05
  (sto_f73d337c) before 02's run if it has landed by then (its orchestrator settings are then the interactive
  session's intended text).
- docs/stories-self-hosting/17 to 20, i1, 15 and p4 (C7, C8) and docs/stories-login/08 (C10) before 09; login-03
  before 09 if anyone but the owner works in the second factory.
- docs/stories-login/08 (login-08), docs/stories-login/02, web-01c, web-07 and rename-satelle-dev-to-satelle-server
  before 07.
- web-04, web-05 and web-10 before 06's trial import.
- web-01 (sto_de0f854e) and web-01b AC 1, 2, 4 and 5 before 08 is deployed.
- workspace-01's decision on the 1.x GitHub App before 10.
- Before they are raised, edit infra-05, infra-06, rename-satelle-dev-to-satelle-server, web-01b, hub-10 and
  workspace-01 as SPEC 23.14 says.

Story files in satelle-2-factory's .satelle/stories/ for these are raised after the design merges (out of scope of
the design story, sto_7625b4ab).

## Owner's acts

SPEC 23.13 lists them: Level 0 infrastructure, DNS, Clerk, secrets, device grants, lingering, the seed, invitations,
running migrate-1x and its restore, the freeze notice and final import, archiving and renaming repositories, the
parked and validated records and the retention end.

## Open questions, with recommendations

SPEC 23.16 lists them: the second factory's name (id4me-operations-2-factory), whether infra-05 ever runs (no),
which other 1.x projects become factories and when (after C11, one at a time), retention (180 days; repositories
forever), the former base's window (90 days), the 1.x blog (a notice now), the 1.x GitHub App (workspace-01
decides; it leaves satelle.dev at C14 either way), 1.x autoMode text while 1.x projects remain (accept with the
check, remove by hand after the host's last 1.x project), the freeze notice (14 days, by email) and 1.x hosts other
than the workstation (listed by the owner before C15).

## Rejected

SPEC 23.15 gives the reasons for each:

- A cut-over of every factory at once.
- Both versions driving one repository, even for a trial period.
- A sync or merge of 1.x and v2 ledgers.
- 1.x left writable after the apex moves.
- Converting each 1.x control repository in place by default.
- Deleting 1.x at parking.
- Adding a read-only mode to satelle-server.
- Reusing 1.x's `satelle upgrade --archive`.
- Taking the Fly app name satelle-server at parking.
- Exporting from a host's ~/.satelle/ runtime.
- (SPEC 23.4) Hiding user-level settings from v2 sessions with CLAUDE_CONFIG_DIR, and editing them from Satelle 2.
