Every command, grouped; global flags go before the command.

    satelle [global flags] COMMAND [command flags]
    global flags: -dir PATH (explicit ledger directory), -root DIR (find the factory from DIR instead of the
    working directory), -actor NAME (principal; default: the one mapped to your OS user), -server URL for v2.1.
    A command finds its factory from the control checkout, a story worktree, or a member checkout (or any
    directory under one) that a control checkout on this host lists in members.local.toml; status and tui
    then name the member after the factory. A checkout two control checkouts list is refused: name one with -root. --hub URL [--token-file PATH] reads a hub directly, for status
    and tui only, given before or after the command; without --token-file it reads with the credential
    satelle login URL saved (-actor picks one of several). An agent session (SATELLE_PRINCIPAL,
    SATELLE_AGENT, CLAUDECODE, GEMINI_CLI, GROK_SESSION_ID or AI_AGENT set) runs a guarded command, ask, fault, classify or
    open as its own agent principal, never as the OS user's person: the holder of the live lease that
    SATELLE_ITEM and SATELLE_EPOCH name, else SATELLE_PRINCIPAL. A stale or absent lease, no principal, a
    person, or -actor naming anyone else is refused with the repair (the owner adds the agent, role
    orchestrator). SATELLE_ITEM without SATELLE_EPOCH names an item, not a lease. answer, hub seed,
    hub init, hub grants, hub invite, hub members and pull --reset are a person's acts, refused in an agent session.
    satelle --hub URL [--token-file PATH] status   satelle status [--json|--raw] --hub URL [--token-file PATH]
    satelle --hub URL [--token-file PATH] tui      satelle tui [--once] [--json] --hub URL [--token-file PATH]

Setup
    satelle doctor [--command ARGV]...            the host checks that fail (ledger, first apply, member
                                                   checkouts, principals' grants) with their repair, as satelle
                                                   status does; applied auto-mode verdicts and read-only sample
                                                   probes; also an
                                                   unsettled upgrade attempt (runtime/driver-upgrade.json) and
                                                   whether serve's rollback is guarded by the user unit or best
                                                   effort, whether the factory's unit carries the upgrade guard and
                                                   the watchdog (a warning when [driver] reload includes binary and
                                                   it does not); and, per required harness, the session-start context:
                                                   the declared context limit, the composed constitution's size
                                                   and the headroom
    satelle doctor --replica                       a joined machine's replica.db: re-hashes every held event body
                                                   against its chain index row, compares the index row at the hub's
                                                   head with the hub, and reports the database size, items held in
                                                   full, stubs, index rows and held bodies; exits 1 on a body that
                                                   does not hash or a hub that disagrees
    satelle doctor --agents [--live] [--timeout D] every agent in the applied agents.toml, one line each: harness,
                                                   role, where it is used, program, path or "not found", the first
                                                   line of PROGRAM --version (no shell, 10s), the expanded launch,
                                                   pass or fail. A program that is another CLI, a missing program
                                                   (with the vendor's install route), an unexpanded placeholder or
                                                   a missing {settings} file fails. Never calls a model and never
                                                   installs, downloads or updates anything. --live (implies
                                                   --agents) launches each agent in use once with the prompt
                                                   "Reply with exactly this line and nothing else: SATELLE-PROBE
                                                   NONCE" (default timeout 120s): a reviewer as the judge runner
                                                   launches one, in an empty git repository; a performer through
                                                   the driver's headless start path, in a throwaway worktree, with
                                                   SATELLE_PROBE set (the claude hook records its session in
                                                   runtime/probes/ and binds no lease; other harnesses are
                                                   "unverified: no hook"). An agent that declares probe also has
                                                   its probe run once, as the driver runs it (exit 0 passes).
                                                   Exit 75 or SATELLE-WAIT is unavailable, not a fail. Exits 1 when an agent in use fails, naming the
                                                   stations and rosters it leaves without an agent; an unused
                                                   agent never changes the exit. A station that dispatches a claude
                                                   agent launched headless (-p) in a permission mode other than auto
                                                   or bypassPermissions is a warning under the agent, until the owner
                                                   accepts that advisory
    satelle init                                   blank install: satelle.toml, .gitignore, ledger; you are owner.
                                                   init creates a new factory (a new ledger); in a clone of an
                                                   existing factory (tracked satelle.toml, no runtime/) it refuses
                                                   and points to satelle factory setup (it joins the hub satelle.toml
                                                   names, or creates the first ledger), or init --first-ledger.
                                                   In a Satelle 1.x install it refuses (exit 2) and lists the 1.x
                                                   .satelle/ and hook files to archive or remove
    satelle init --first-ledger                    the first ledger of a factory whose Satelle 2 substrate is tracked
                                                   but has no ledger anywhere (moved from 1.x, or authored on a
                                                   branch): the factory satelle.toml names, you as owner, from the
                                                   valid substrate at HEAD; writes only runtime/, changes no tracked
                                                   file, and prints the principal grants the stations and gates
                                                   need, satelle policy apply and satelle factory setup. Refuses
                                                   (exit 2), naming it, where a ledger (runtime/ here or in the main
                                                   worktree) or a hub (hub.local.toml, hub = in satelle.toml) exists
    satelle factory doctor [--json] [--root DIR]   check, read-only, everything this host needs to run the factory
                                                   whose control checkout this is; one line per check: pass, warn
                                                   or fail, its subject and, for warn and fail, the command that
                                                   fixes it. Checks: control (origin = [members.self] origin, the
                                                   applied revision is a commit here, HEAD is it, .satelle/ has no
                                                   uncommitted change); substrate (satelle validate's checks at the
                                                   applied revision, or HEAD before the first apply, and absolute
                                                   paths in member commands this host lacks: use {scripts}); member
                                                   (each member's members.local.toml entry, checkout, origin and
                                                   worktree root; uncommitted changes, main ahead of origin's);
                                                   agent (each agent a station or roster names: its launch program
                                                   found, or missing with or without another installed agent; and
                                                   each station that dispatches a claude agent launched headless
                                                   (-p) in a permission mode other than auto or bypassPermissions
                                                   warns, until the owner accepts that advisory);
                                                   program (each program gates.toml [needs] declares: found on PATH,
                                                   or a fail naming it and the gates that need it);
                                                   hub (answers a HEAD request within 10s, the checkout's sign-in or
                                                   token file, the driver principal's device grant; or "local hub:
                                                   this host is the hub"; or "not joined"); binary (satelle on PATH
                                                   is Satelle 2, else which commands would reach it: hooks without a
                                                   pin, check gates running satelle, and what pins them); harness
                                                   and service print "not checked" until their stories land. Writes nothing.
                                                   v1: each checkout here, of a member or recorded by satelle migrate
                                                   host that still carries Satelle 1.x (its .satelle/, hook files or
                                                   hook stubs) warns as awaiting migration: an agent ports its
                                                   process, then satelle migrate repo carries its stories.
                                                   In a Satelle 1.x install it fails (exit 1), lists what to archive
                                                   and changes nothing (setup refuses it, exit 2).
                                                   Exits 1 when a check fails, else 0. --json prints one object
                                                   with host, os, arch, version, commit and checks, each check
                                                   with check, subject, status, detail, fix (status pass, warn or
                                                   fail; fix "" on a pass), and exits as the text form does
    satelle factory doctor --agents [--json]       only the agent checks above, in the same form
    satelle factory setup [--no-clone] [--root DIR]  take this host from a clone of the control repository to a running
                                                   factory, every step from what the repository declares; one line per
                                                   step, STEP: RESULT: DETAIL (done, already done, needs a person,
                                                   to commit, skipped, failed). programs: a program gates.toml
                                                   [needs] declares that is not on PATH stops setup first (exit 1),
                                                   printing the doctor's finding for each. ledger: joins the hub satelle.toml
                                                   names (hub =) with this host's sign-in, or creates the first ledger
                                                   from the substrate at the control branch, owned by the person the
                                                   git identity names (git config user.name; the OS user when unset),
                                                   its init event recording who ran it (run_by); never a second
                                                   ledger, never an agent as owner. principals: grants each
                                                   [principals] entry of the applied policy (before the first apply,
                                                   of the control branch's tip once its substrate validates), as the
                                                   owner; a table that does not validate grants nothing. policy: the
                                                   first apply of the control branch's tip. member NAME: a checkout at
                                                   ROOT/NAME whose origin matches is recorded (worktrees ROOT/NAME-wt,
                                                   created), a missing one cloned at its main, again when its entry's
                                                   checkout is gone (no prompt: GIT_TERMINAL_PROMPT=0, ssh BatchMode;
                                                   never into a non-empty directory; --no-clone maps only); an entry
                                                   pointing elsewhere is kept. ROOT defaults to the
                                                   control checkout's parent. harness NAME: satelle install --harness
                                                   for each harness whose CLI is installed. harness files: regenerated
                                                   files that differ from the tracked ones, with the branch-and-pull-
                                                   request command; setup never pushes to the control branch. doctor:
                                                   its summary and every check that did not pass, then the commands
                                                   only a person runs (sign-in, the driver's device grant, the
                                                   service, lingering). Refused under an item's lease. Exits 1 when a
                                                   step failed, 2 when one needs a person or the doctor fails, else
                                                   0; a second run reports each finished step as already done
    satelle ledger migrate --to sqlite             move this factory's ledger from runtime/state.json (the file
                                                   store) to runtime/ledger.db: every event and the sealed state in
                                                   one transaction under the store lock, the imported head checked
                                                   against the file's, state.json kept as state.json.migrated. Until
                                                   it runs every command keeps the file store and prints a notice
                                                   naming it. Refused while a satelle serve holds the factory's
                                                   serve.lock, and under an item's lease
    satelle migrate host [--plan] [--json] [--v1-bin PATH]
                                                   move this host off Satelle 1.x. --plan lists every 1.x binary
                                                   (satelle, satelled), user service (satelle.service,
                                                   satelle-sync.service, satelle-sync.timer, satelle-follow.service),
                                                   global hook entry and autoMode line, cache and state directory,
                                                   each 1.x ledger grouped by sync state (synced; ahead or behind
                                                   its store, with the 1.x command that syncs it from the archive;
                                                   unreadable, with the reason; a Satelle 2 factory, left as it is;
                                                   orphaned, as a count) and each checkout with 1.x hook files, and changes
                                                   nothing (--json: one object). Without --plan, whatever the
                                                   ledgers' sync state, it stops and removes the services, removes only the
                                                   1.x entries from the global agent settings (backup in the
                                                   archive), deletes the caches, moves the 1.x binaries to the archive
                                                   and installs this binary as satelle in their place, stubs each
                                                   checkout's 1.x hooks (allow, and print satelle migrate repo) and
                                                   moves ~/.satelle to $XDG_DATA_HOME/satelle/1x-archive/STAMP/ with
                                                   record.json, which lists every ledger with its group and path and
                                                   names each ledger whose unsynced 1.x changes are kept only in the
                                                   archive (--json prints the record on stdout, progress on stderr).
                                                   Never deletes the state. Refused under an item's lease
    satelle migrate repo [--plan] [--json] [--v1-state DIR] [DIR]
                                                   carry a Satelle 1.x factory's items into Satelle 2: input tooling
                                                   only. It writes and removes no process file; an agent ports the
                                                   factory's workflows, gates, skills and principles by reviewing
                                                   the 1.x .satelle against the Satelle 2 substrate. It reads the
                                                   factory's 1.x ledger (the project whose repo.path is DIR) from
                                                   --v1-state, ~/.satelle, or the state archive the newest satelle
                                                   migrate host record names. --plan lists each open 1.x story (id,
                                                   status, member, title) and changes nothing (--json: one object).
                                                   With a Satelle 2 policy applied it raises each open 1.x story into
                                                   the inbox unconfirmed (story.import), carrying its 1.x id, status,
                                                   history summary and verified 1.x events; one already carried is
                                                   not raised again and its Satelle 2 id is named. satelle story
                                                   confirm ID queues it. With no policy applied it writes a draft per
                                                   story under .satelle/runtime/migrate/1x-stories/ and says the
                                                   process must be ported and applied before they are raised.
                                                   Refused under an item's lease
    satelle validate [--rev REV] [--plan | --json] check policy files (working tree, or a commit) and print posture;
                                                   --json prints the diagnostics as JSON (exit 2 on an error);
                                                   --plan also previews each item migration policy apply would make
                                                   (would migrate ITEM WORKFLOW/OLD -> NEW), or the error that would
                                                   refuse the apply, against the ledger's items in flight, and the
                                                   driver's post-apply reconciliation of items at a judge, approval
                                                   or land station: would route back ITEM WORKFLOW/STATION -> TARGET: REASON
                                                   and would re-present ITEM WORKFLOW/STATION REV (satelle help workflows)
    satelle validate --candidate PATH [--rev REV] [--control DIR] [--base REV]
                                                   fail (exit 2) when the satelle at PATH reports an error on the
                                                   applied policy that this build does not, naming the diagnostic and
                                                   the merged story (satelle help release, A KERNEL CANDIDATE)
    satelle policy apply REV [--branch B] [--when-clear]
                                                   least role orchestrator (SATELLE_ITEM at its apply station); with
                                                   no item, a person with role owner records REV (the branch tip).
                                                   Once a workflow has an apply station, only an item there
                                                   applies, and only the revision its land station recorded.
                                                   Until the driver performs that station, role orchestrator (an
                                                   item whose every gated station on its route passed on the
                                                   reviewed revision, an observe-mode failure not a pass, and
                                                   which it did not perform or review) or a person with role owner runs it
                                                   (SATELLE_ITEM, no lease), on a joined hub too; any other
                                                   principal is refused.
                                                   A driver lease still passes SATELLE_EPOCH. The item then
                                                   leaves the station. Refuses a revision whose committed
                                                   harness files drift from its policy; writes no tracked file.
                                                   Refuses while stories wait on their gates, naming them and
                                                   --when-clear: with --when-clear (or at the apply station) it
                                                   records a pending apply the driver makes at the first sweep
                                                   none waits, pausing gate runs of presentations
                                                   made after it until then
    satelle policy apply --cancel [--why REASON]   least role owner (a person) withdraws a pending apply; gate runs resume
    satelle principal add NAME --kind person|agent --roles R,... [--os-user U]
                                                   least role owner (a person): grants roles at the hub (replaces an earlier grant;
                                                   an existing OS user is kept unless --os-user is given)
    satelle advisory accept KEY --why REASON       least role owner (a person) accepts one advisory; validate and apply stop
                                                   repeating it
    satelle constitution [--member M]              the factory's constitution, then member M's, each under a heading
                                                   naming its file, read at the applied policy revision (git show,
                                                   never the working tree); --member self or none: the factory's only
    satelle version                                "satelle 2.x" (install checks this once; the hook shim does not: it runs hook-v2)
    satelle version --self-test                    the version line, then a check that the embedded help and packs load (satelle
                                                   update runs it on a downloaded build before installing it)
    satelle update --check                         installed version, latest published version and how many versions behind;
                                                   exit 0 when current, 1 when behind; changes nothing
    satelle update [--to VERSION]                  an installed release build only: download the latest (or that) release for this
                                                   host, verify it against SHA256SUMS, run its self-test, replace the installed
                                                   file keeping the old one as NAME.prev, install the release's verified
                                                   satelle-upgrade-guard beside it (the old one kept as .prev), print
                                                   both versions; any failure
                                                   changes nothing and exits non-zero naming the cause. Then
                                                   names each satelle serve running on this host and what moves
                                                   it onto the updated binary: its binary reload when it runs
                                                   that file, else satelle service restart, satelle service
                                                   install, or satelle serve --drain and a start from the
                                                   updated binary (satelle help release)
    satelle update --rollback                      restore NAME.prev, keeping the replaced build as NAME.prev
                                                   update, version and help never open the ledger; every other
                                                   command refuses a ledger a newer satelle wrote (exit 2), naming
                                                   this build's version and the repair, satelle update
    satelle help [TOPIC] [--json]                  these topics
Hub (satelle help sync)
    satelle hub serve --addr HOST:PORT --data DIR  require --tls-cert and --tls-key or private --behind-proxy
    satelle hub token add PRINCIPAL | rm ID | ls  least role owner (a person), local or joined; add prints the bearer once
    satelle hub seed URL --token-file FILE [--ca FILE]  least role owner (a person): retire local writer and import to an
                                                   empty volume
    satelle hub seed URL [--ca FILE]               least role owner (a person) of a sign-in hub awaiting its owner: seed
                                                   with satelle login's credential
                                                   (no token files), retire the local writer, join with auth = "login";
                                                   first copies runtime/ to .satelle/runtime.local.bak and prints its head
    satelle hub seed URL --check [--token-file FILE] [--ca FILE]  report every seed precondition and its repair, and
                                                   the archive's format, each part's size and head;
                                                   changes nothing; exits 0 only when all are met
    satelle hub seed URL --replace-blank [--ca FILE]  the bound owner seeds over a hub holding only its init events
    satelle hub seed URL --replace-unseeded [--ca FILE]  the bound owner seeds over a hub never seeded holding only
                                                   people's events, archiving its ledger and stories;
                                                   with --check, lists the stories it will archive
    satelle hub unseed --restore                   the hub records hub.retired (refused after any later event), then
                                                   runtime/ is restored from the backup and hub.local.toml removed
    satelle hub init URL [--ca FILE]               sign-in hub awaiting its owner, no local ledger: start a blank
                                                   ledger owned by the pending owner and join with auth = "login"
    satelle hub join URL --token-file FILE [--ca FILE]  pin this machine to the hub
    satelle login [URL] [--no-browser] [--ca FILE]  sign in to a hosted hub (hubs.toml); joins an unjoined checkout
                                                   (not a hub awaiting its owner: seed or init it)
    satelle login [URL] --device [--as PRINCIPAL]  sign in a machine whose browser is elsewhere: prints a code and
                                                   <base>/device; a person approves it in any browser (RFC 8628)
    satelle logout [URL] [--as PRINCIPAL] [--ca FILE]  revoke that sign-in's grant at the hub (RFC 7009) and
                                                   delete its hubs.toml entry (deleted even if the hub is unreachable)
    satelle whoami [URL] [--ca FILE]               the hub URL, principal, kind (person or agent) and roles
    satelle hub grants ls | rm ID                  sign-in grants: an owner lists and revokes any, a person their own
    satelle hub invite PRINCIPAL --person --roles R,...  least role owner (a person): add the person and roles to
                                                   the ledger and print a one-time code (7 days) entered at
                                                   <base>/invite or with login --invite
    satelle login [URL] --invite CODE              sign in, then redeem the code: binds this account to the principal
    satelle hub members ls | rm PRINCIPAL          least role owner (a person): list account bindings; rm unbinds
                                                   and revokes its grants
                                                   (the principal and its roles stay on the ledger)
    satelle sync | pull [--reset]                  refresh; reset archives a quarantined replica (person only)
Harness (satelle help hooks)
    satelle install [--harness NAME] [--binary P]  write Satelle's configuration for each harness the applied
                                                   policy requires (every agent's harness and [orchestrator]
                                                   harness): hooks, permissions and the orchestrator settings
                                                   from the applied policy, or in a story worktree from its
                                                   own policy (commit them with it); lists each required harness
                                                   this build cannot configure yet, removes by manifest what it
                                                   wrote for a harness no longer required, and reports a missing
                                                   CLI with its install route (it never installs one); --harness
                                                   outside the required set is refused; --binary pins the
                                                   Satelle 2 binary the hooks run (machine-local)
    satelle uninstall [--harness claude]           remove only the entries Satelle's manifest lists
    satelle orchestrate [--harness NAME] [-- ARGS] start the factory's orchestrator in the control checkout:
                                                   claude --settings runtime/harness/REV/claude-orchestrator.json
                                                   --permission-mode auto ARGS, with SATELLE_ROLE=orchestrator;
                                                   NAME defaults to [orchestrator] harness, else claude when
                                                   required; refuses a harness outside the required set, a
                                                   missing CLI or stale settings (run satelle install)
    satelle hook-v2 claude EVENT                   the hook shim's target (only Satelle 2 has it; hook claude EVENT is an alias)
Intake
    satelle story template [KIND]                  print a fill-in story file from the applied policy's kinds/
    satelle story new FILE|- [--superseding ID] [--follow-up-of ID]
                                                   least role intake (or orchestrator): raise a story; writes its id into FILE, or with
                                                   [stories] keep_files = false removes FILE; an agent
                                                   at the [flow] open_limit is deferred (flow.deferred) unless it
                                                   supersedes open story ID or an open story depends on it; an
                                                   agent's story with origin = "improvement" waits parked in the
                                                   inbox naming the limit instead; --follow-up-of ID (in an agent
                                                   session, the leased story by default) records follow_up_of and
                                                   the tag follow-up-of:ID; every raised story waits unconfirmed
                                                   in the inbox until satelle story confirm
    satelle story archive [--dry-run] [--raised] [ID...]
                                                   delete the files of done and cancelled stories the ledger
                                                   holds, or with --raised of every raised story (one line each;
                                                   writes no ledger; commit the removal)
    satelle story export ID [--out FILE]           write a story file from the ledger (stdout, or a new FILE)
    satelle story import-1x FILE --member M [--dry-run] [--allow-unverified]
                                                   least role owner (a person) imports a 1.x project's stories, with
                                                   their history, from a JSON Lines export into member M once
                                                   (help stories)
    satelle story done ID --revision SHA           least role owner (a person) records a bootstrap story as landed
    satelle story close ID --landed REV --why REASON
                                                   least role owner (a person) closes a parked or waiting story whose work reached
                                                   its member's main outside the factory (REV must be an ancestor
                                                   of main or origin/main in the member's checkout)
    satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT]
                                                   least role orchestrator with --superseded-by or --landed-at (on
                                                   a story it did not perform or review); without either, a person
                                                   with role owner. Cancels the story, naming the one that
                                                   supersedes it or the commit on its member's main where its
                                                   work landed (COMMIT must be an ancestor of main or origin/main
                                                   in the member's checkout); serve leaves it alone
    satelle member add NAME --checkout P --worktrees W
                                                   where a member's checkout and story worktrees live on this host
                                                   (machine-local .satelle/members.local.toml)
Driver (satelle help workflows: the agent pool and launchers)
    satelle serve [--once] [--interval 5s] [--tick 100s] [--adopt-existing]
                                                   the driver: every interval it selects an agent from the pool for
                                                   each ready agent station, claims it, prepares the worktree and
                                                   launches the session through agents.toml's launchers (the
                                                   prompt is recorded); runs presented stations' check gates and
                                                   judge and approval stations (the judge runner, cold reviewer
                                                   sessions) and advances or returns the story; holds a story whose
                                                   sessions lapse twice; stops a session whose lease is gone before
                                                   dispatching again; --once is one sweep that waits for its work.
                                                   It drives trains too (satelle help release). Joined to another
                                                   host's hub (hub.local.toml), it drives stories as a local serve
                                                   does, as its principal with role driver: every claim, lease and
                                                   driver act is a hub command, so two machines never work one
                                                   story. It claims for the agent it selects and gives each session
                                                   only that lease's credential (SATELLE_TOKEN_FILE), minted from
                                                   the driver principal's device grant; a person's sign-in never
                                                   drives. A session another host's claim superseded after its
                                                   lease lapsed is stopped when its host returns, its unpushed
                                                   commits kept as orphan/<id>-<epoch> and its tree removed.
                                                   One serve per factory is the primary: it holds the driver lease
                                                   at the hub (driver.claim at an epoch, recording its build's
                                                   version and commit; driver.renew at a third of the 300s lease,
                                                   carrying at most once a minute a report of its build kind and
                                                   each agent's availability, which status --json and the
                                                   factory web page show with its age)
                                                   and logs "primary"; it runs the gates, judges, approvals, lapse
                                                   and wait sweeps and trains. Every other serve logs "standby",
                                                   dispatches agent stations only and claims the lease once it is
                                                   free: released, or 300s unrenewed. Each act the primary records
                                                   carries its driver epoch; the hub refuses a stale one as
                                                   fenced, and a fenced primary logs that it is now a standby,
                                                   records nothing more and keeps supervising the sessions it
                                                   launched, while the new primary runs a refused gate again on
                                                   the same revision. Claiming needs role driver: refused (403),
                                                   serve names the role it lacks and stays a standby. One
                                                   machine's serve is always the primary. --once holds no lease:
                                                   its sweep is the primary's unless another host's serve holds
                                                   the lease live, then a standby's.
                                                   Joined serves share the work list: each reports its
                                                   max_parallel to the hub (driver.report), and a serve claims a
                                                   new story only while it runs no more sessions than every other
                                                   live host (reported within two minutes) that has a free slot
                                                   and can start the queued stories. Gate runs and reviews are
                                                   not sessions. status and tui show a hosts line with each live
                                                   host's sessions, max_parallel and which is primary.
                                                   The first serve on a ledger never driven parks the items already
                                                   placed unless --adopt-existing; a station this build cannot
                                                   perform is held once (not-built), not waited on forever.
                                                   Restarted, serve adopts the live sessions of leased items that
                                                   an earlier serve on this host launched and left running (by
                                                   their process group or launcher probe): it renews their leases
                                                   under the same holder and epoch, counts them against
                                                   max_parallel and supervises them until they present or exit;
                                                   a session found gone is settled at once and dispatched again;
                                                   another host's, or one whose probe cannot tell, is left alone.
                                                   Joined, it renews the adopted leases at the hub.
                                                   Interrupted or terminated (SIGINT, SIGTERM) serve hands over:
                                                   it starts nothing new, renews each live session's lease once,
                                                   leaves the sessions running for the next serve to adopt,
                                                   releases the driver lease and exits 0.
                                                   By default ([driver] reload unset: binary and policy; reload
                                                   = [] opts out) it re-executes itself between sweeps
                                                   when its executable's content changes (binary) or the applied
                                                   restart changes (policy), after verifying the new file and
                                                   letting the train pass and reviews settle; live sessions are
                                                   handed over, not stopped (satelle help workflows).
                                                   One serve runs per factory per host: it claims runtime
                                                   serve.lock (a lock the kernel releases however serve ends, so a
                                                   killed serve's files never block the next). A second satelle
                                                   serve, with or without --once, exits non-zero before its first
                                                   sweep, naming the running serve's pid; that serve and its
                                                   sessions carry on. To restart a serve use satelle serve --drain,
                                                   or satelle service restart when a unit runs it. A reload keeps
                                                   the claim through the re-execution. At start it checks the host
                                                   (ledger, first apply, member checkouts, declared principals'
                                                   grants) and names each failure with its repair, satelle factory
                                                   setup; it refuses (exit 2) to drive while the ledger is missing
                                                   or a member's checkout is unmapped or gone. A session start in a
                                                   governed checkout names the same failures in its context.
                                                   A binary reload is guarded: before exec serve writes
                                                   .satelle/runtime/driver-upgrade.json; the new build records
                                                   driver.upgraded after three sweeps that reach the hub within
                                                   [driver] health (default 2m), else exits 75 and the unit's guard
                                                   restores satelle.prev (driver.rolled-back); it pings the systemd
                                                   watchdog once per completed sweep (satelle help release)
    satelle serve --self-test                      check this build against the control checkout, joined or local,
                                                   read-only: the applied policy at the hub's applied revision, the
                                                   ledger (replica) chain and sealed snapshot, one dry sweep that
                                                   selects and plans but sends and launches nothing, and the hub's
                                                   /v1 protocol; prints each check and exits 0, or 1 naming the
                                                   failure (the install contract runs it on the staged build)
    satelle serve --drain                          ask the serve running for this factory (runtime serve.pid) to
                                                   drain: it starts no new work, keeps renewing live leases and
                                                   exits 0, releasing the driver lease, once its sessions, reviews
                                                   and train pass finish, joined or local (an
                                                   interrupt meanwhile hands over at once); with no serve running
                                                   it fails
    satelle serve --recovery ITEM [--recovery-poll 30s]
                                                   the owner's blocker-breaker while the factory is stopped: refused
                                                   unless it is (naming the alarm's condition); the first run raises
                                                   the recovery request rcv_<8> for satelle answer RCV approve; once
                                                   approved, runs ITEM alone on this host without the hub through
                                                   the recovery workflow (code, its checks and a review of another
                                                   family, then push and the member's pr command), asks the owner to
                                                   merge, and records story.recovered and story.done at the merge
                                                   when the hub answers (satelle help workflows, RECOVERY)
    satelle service install [--bin PATH] [--env NAME]... [--watchdog DURATION]
                                                   Linux, in a control checkout: write the systemd user unit
                                                   ~/.config/systemd/user/satelle-serve-<name>.service (<name>:
                                                   satelle.toml's name) running this executable (or --bin) serve
                                                   in the checkout, Restart=always, RestartSec=5, KillMode=process
                                                   (a stop or restart signals serve only, which hands its live
                                                   sessions over; the sessions in its cgroup are never killed),
                                                   TimeoutStopSec=60, WantedBy=default.target; then daemon-reload,
                                                   enable and start. PATH and each --env variable go to
                                                   ~/.config/satelle/service/<name>.env (0600, EnvironmentFile=),
                                                   never into the unit. Again: an identical unit is kept and serve
                                                   not restarted; a different one is rewritten and restarted
                                                   ("changed", "was <old executable>"). Refuses an invalid name, an
                                                   unset --env variable and another checkout's unit. With the
                                                   upgrade guard satelle-upgrade-guard beside the executable the
                                                   unit also carries ExecStartPre and ExecStopPost running it with
                                                   /bin/sh, Type=notify (serve sends READY=1), NotifyAccess=main and
                                                   WatchdogSec (--watchdog, default 5m); without it the unit stays
                                                   Type=simple and install says rollback is best effort
    satelle service restart                        in the checkout: systemctl --user restart the unit; prints the
                                                   new main PID
    satelle service status                         anywhere: every satelle-serve-*.service with factory, checkout,
                                                   executable, whether the unit carries the upgrade guard and the
                                                   watchdog, state, main PID and whether /proc/<pid>/exe is the
                                                   unit's file; and lingering: without it the factories stop at
                                                   logout and do not start at boot (prints loginctl enable-linger
                                                   USER, never runs it)
    satelle service uninstall                      in the checkout: disable --now (serve hands over), remove the
                                                   unit and env files, daemon-reload; the checkout is untouched.
                                                   With no systemd user manager (or not Linux) install, restart
                                                   and uninstall print the unit and the serve command, change
                                                   nothing and fail. satelle doctor reports the unit active,
                                                   inactive, stale or absent (an advisory)
    satelle park ITEM [--why TEXT]                 least role orchestrator (or any person) holds an item so serve leaves it alone
    satelle unpark ITEM [--why TEXT]               least role orchestrator (or any person) releases a parked, not-built, launch or
                                                   infrastructure hold, or a held train
                                                   candidate (it rebuilds from its merge station, rounds reset; a
                                                   landed one held at a post-land station runs its command again)
    satelle candidate abandon CANDIDATE --why REASON
                                                   least role orchestrator (or owner) ends a held, unlanded release
                                                   candidate whose check must not run: train.abandon records it
                                                   cancelled with the reason, nothing of it runs again and its
                                                   candidate refs stay on the remote for inspection; each story it
                                                   carried waits at its approved station, carried by no train
                                                   (train.release names the candidate and the reason), so it can be
                                                   cancelled, superseded or carried by a later train. Refused (exit 2):
                                                   a running candidate (satelle park it first), a landed one, an empty
                                                   --why, SATELLE_ITEM set, or neither role
    satelle return ITEM --why REASON               least role orchestrator (or owner) moves an active, unleased, unheld item
                                                   back by its station's declared return (the kernel computes it; no
                                                   command names a station, SPEC 22.5): its wait and
                                                   presentation are cleared and item.return records from, to, why and
                                                   round 0 (no rework round spent). Refused (exit 2): a principal
                                                   with neither role, SATELLE_ITEM set, a live lease, an empty --why, --to, or a
                                                   station that declares no return earlier on the route
    satelle resume ITEM --why REASON [--return]
                                                   least role orchestrator (or owner) releases a story held for rounds, a rebase
                                                   conflict, abandonment or a check wait past its bound, once the cause
                                                   is fixed: it is queued at the held station (or with --return at
                                                   that station's declared return), that station's rounds reset, and item.resume records the
                                                   hold, station, person and reason. A rebase hold is first checked:
                                                   the story branch on origin must merge cleanly with main (else the
                                                   conflicting files are named and the hold stays) and its tip becomes
                                                   the recorded tip. Refused (exit 2): a principal with neither role,
                                                   an orchestrator that performed or reviewed it, SATELLE_ITEM set,
                                                   an unheld or parked story, a live lease, an empty --why, or a
                                                   station later than the hold or off the route
Work
    satelle judge ID                               run one presented review station locally (satelle help judges)
    satelle land ITEM                              least role orchestrator (or owner) runs the applied land command
                                                   and records the control-branch tip, when that tip contains the
                                                   reviewed revision and the same .satelle tree. An orchestrator
                                                   lands only an item whose every gated station on its route
                                                   passed on the reviewed revision (an observe-mode failure is
                                                   not a pass), and that it did not perform, claim, push,
                                                   present or review. Until the driver performs this station
    satelle open ITEM [--no-launch] [-- CMD ...]   an operator claims ITEM (interactive lease), prepares its worktree
                                                   on story/ITEM under the member's root and runs CMD there (default
                                                   claude; a claude command gets the applied hooks and autoMode as
                                                   --settings); the session's hooks bind to the lease and renew it
Agent commands (run in a story worktree; they act on its lease)
    satelle context                                print the station context again, as the driven prompt carries it:
                                                   the constitution (the factory's, then the story's member's), the
                                                   principles, the skill, the story, the station and how to finish
    satelle lease check [--json]                   the session's meter: its lease (holder, epoch, until, live), the
                                                   station and round (the Nth session launched at the station), the
                                                   time elapsed since the session launched and the lease time left
    satelle commit -m MESSAGE                      commit the staged paths; paths outside the station scope are
                                                   recorded as would_refuse (observe) or refused (enforce)
    satelle push                                   push the story branch, and only it, from the recorded tip; a remote
                                                   that moved is a fault with cause diverged, its tip kept as orphan/
    satelle done                                   present the pushed, clean HEAD; ends the lease and returns at once
                                                   (the gates run afterwards, not in the session)
    satelle ask --file F [--item ID]               raise a request; the named item (or SATELLE_ITEM) waits.
                                                   A live lease ends only when the asker holds it (SATELLE_EPOCH).
                                                   Linking an item with no live lease needs a person who holds
                                                   the request policy's role. When SATELLE_ITEM is set, --item
                                                   must equal it. A decision, approval or person action is forwarded
                                                   unscreened; a delegated policy is settled without the operator.
                                                   act (an action's, or a decision option's) is one person's act as
                                                   the words after satelle; ask refuses any other (help andon)
    satelle fault ITEM --gate G [--finding ID]... [--cause C] [--evidence E]
                                                   record a classified fault. The same signature, repeated, opens
                                                   one correction story. Unclassified findings do not count
Operator
    satelle classify (EVENT|OBSERVATION) (tp|fp)   classify a would_refuse by chain sequence, or a hook's by its
                                                   observation ID in the hub's observation log (person or screener)
    satelle answer REQ ANSWER [--receipt R]       the OS user's person principal answers a forwarded request
                                                   from an interactive terminal; -actor cannot pose as someone
                                                   else. Refused when SATELLE_ITEM is set. A person action needs --receipt,
                                                   as does an answer whose act the request carries (satelle tui runs it)
                                                   A recovery request (rcv_<8>, satelle serve --recovery) is answered
                                                   approve on this host by the owner at a terminal, without the hub
Read
    satelle status                                 the human monitor frame: the header satelle tui shows and
                                                   every field it leaves out (the member, the driver build line,
                                                   reload, backups, every agent, the deferred stories, velocity,
                                                   stale items, flakes and substrate bytes); lists
                                                   active and held release candidates below the stories. A primary
                                                   line names the driver lease's holder: host, epoch, principal and
                                                   build (--json: primary). A driver
                                                   line under the header shows the build satelle serve runs on this
                                                   host (version, commit, build kind release or dev, running or not,
                                                   from .satelle/runtime/driver.json), how many releases it is behind
                                                   the latest published release and which (latest release unknown
                                                   with no network), and whether the member's main is ahead of
                                                   it: [driver] member, else the member whose checkout
                                                   holds the build's commit (or the last landing's); main is the
                                                   most advanced of the last landed revision and the checkout's
                                                   origin/main and main (status never fetches). Build with make
                                                   build (-X main.Commit) or go build in the repository
                                                   (vcs.revision) to record the commit
    satelle show ITEM [--json]                     one item in full: kind, title, member, workflow, state, station,
                                                   route, hold (obligation, reason, recovery), gate results (gate,
                                                   kind, mode, result, findings) and evidence blob digests; for a
                                                   release candidate also its stories with approved revisions,
                                                   extracted stories, base and candidate revision, refs, passed
                                                   stations and land status with the land output (its text when
                                                   the blob is on this machine); sessions: each driver-launched
                                                   session with its station, epoch, agent, duration, and the input,
                                                   output and cached tokens and cost its harness reported (claude
                                                   stream-json; none recorded for a harness that reports none), with
                                                   a total per station and for the story. An unknown ITEM exits 1
    satelle status --json                          the monitor frame as JSON (driver: version, commit, build,
                                                   running, latest, releases_behind, latest_why, member, main,
                                                   ahead, state current|behind|unknown, why); flow:
                                                   open (active plus backlog) against [flow] open_limit, the
                                                   oldest item in progress and in backlog, velocity over [flow]
                                                   window (done and raised per day, median raise to done) with
                                                   complexity per done story (rework rounds, stations revisited,
                                                   files and lines), stale items past [flow] stale_age with their
                                                   recovery, and the substrate bytes every session receives;
                                                   each story's sessions and usage totals as satelle show lists them
    satelle flow [--json] [--window DURATION] [--since REV_OR_TIME]
                                                   the orchestrator's live flow report: open work, velocity, and
                                                   per station the items waiting and the oldest wait, median dwell
                                                   and visits over [flow] window (all time without one) and returns
                                                   to rework by the gate that caused them; for each host slot its
                                                   holder and every waiter with how long it has waited. --since
                                                   (a time such as 2026-12-17 or RFC 3339, or an applied policy
                                                   revision) shows each measure before and after that point.
                                                   Over --window (default 7d; d, h or m), from the ledger: per
                                                   station the median, p90 and total minutes of waiting and of
                                                   work (a performer station: waiting for a slot, then agent; a
                                                   gate station: waiting for the gate, then the gate's own ms; a
                                                   review station: waiting for review, then review), the done
                                                   stories' lead time and rounds, the ten longest lead times with
                                                   minutes per phase (slot_wait, agent, gate_wait, gate, review,
                                                   candidate_wait, train, wait) and rounds, and the returns to a
                                                   performer station by gate and finding id with counts; --json
                                                   gives the same figures under phases. satelle tui shows them in
                                                   its Flow view (Tab), over the last 7d
    satelle status --attention [--json]            what waits on an orchestrator or the owner, one line each with
                                                   id, kind, age, cause and the command that releases it: first a
                                                   primary with no live driver lease or a hub silent for 2 minutes,
                                                   then held release candidates, held stories (parked ones are not
                                                   listed), open requests, stories past [flow] stale_age, failed
                                                   GitHub check runs (members.<m>.checks) with the run URL, commit
                                                   and failing tests until a later run of that workflow on that
                                                   branch passes, and unconfirmed inbox stories. Exits 1 while anything waits, else
                                                   prints nothing and exits 0; --json prints the same items as a
                                                   JSON array (id, kind, since, age, cause, command)
    satelle status --raw                           the raw ledger state as JSON
    satelle status [ID] --observe [--json]         gate and harness runs with classified would_refuse events
    satelle story list [--state S] [--station S] [--member M] [--kind K] [--tag T]... [--category C]
                       [--raised-by P] [--mine] [--q TEXT] [--id PREFIX] [--sort activity|id|raised]
                       [--limit N] [--cursor C] [--all] [--json]
                                                   the stories, filtered (all filters must match); every
                                                   --tag must be carried; the same rows the web's story
                                                   list shows; on a replica --tag and --category match
                                                   active stories, and --all lists from the hub's full fold
    satelle story tag ITEM [--add TAG...] [--rm TAG...]
                                                   role orchestrator or operator, outside a lease: changes an
                                                   open story's tags (one story.tag event naming what was added
                                                   and removed); a tag the story shape refuses, a done or
                                                   cancelled story, or an agent session's lease is refused
    satelle story confirm ITEM                     role orchestrator, operator or owner, outside a lease:
                                                   confirms an unconfirmed story (story.confirm naming who) and
                                                   queues it; raising never queues a story, so every raised
                                                   story waits for this; role intake only, a lease, or a
                                                   confirmed story is refused
    satelle priority set (--tag TAG | --story ITEM) LEVEL
                                                   role orchestrator or operator, outside a lease: LEVEL urgent,
                                                   high or low on every story carrying TAG (one priority.set
                                                   event naming the tag, the level and who set it) or on one
                                                   story's own priority tag (story.tag); drivers claim by the
                                                   highest of a story's own and its tags' priorities, then age
    satelle priority clear (--tag TAG | --story ITEM)
                                                   one priority.clear event (or story.tag); the order falls back
    satelle priority ls [--json]                   each tag with a priority, its level, who set it and how many
                                                   open stories carry it
    satelle tui [--once] [--json] [--all|--mine]   Activity (with release candidates) and Requests,
                                                   under a header of the factory's state: factory, policy,
                                                   hub, primary, hosts with their sessions and open work
                                                   against its limit, the fields the factory web page shows
                                                   with the same names and values. A condition on this host
                                                   that blocks its work is one red or amber line naming the
                                                   act that clears it: its satelle serve stopped while it is
                                                   a joined host (it reported as a driver host), the applied
                                                   policy revision missing from its control checkout, its
                                                   build behind the primary's, or a reload held. Nothing else
                                                   about this host shows: satelle status keeps the driver
                                                   build line and the rest of the detail;
                                                   --once prints one frame,
                                                   --json streams changes; remote: --hub URL [--token-file PATH]
                                                   Tab switches views, arrows select, Enter opens/closes details,
                                                   m toggles mine/all, q quits. Activity lists work in
                                                   progress, held items with their reason, waiting
                                                   approvals and the next 5 queued stories; parked,
                                                   done and the rest of the queue are counts (browse
                                                   them with satelle story list). Requests is the
                                                   Needs-you list: one line per forwarded request
                                                   (decide, to do or FYI, its item, who asked, its age
                                                   and its question), newest first, under a count per
                                                   kind; Enter shows its evidence whole and the
                                                   selected one shows its act. A finding is one line
                                                   cut to the width; Enter on its story shows it whole.
                                                   a approves (running the
                                                   act as the OS user's person, recorded with the
                                                   answer), d denies, o steps a decision's options;
                                                   refused in an agent session, without a terminal and
                                                   on a --hub read (help andon).
                                                   Activity is a table (Story, Progress, Station, State,
                                                   r/rej rounds and rejections, ! would-refuse, Who/Wait,
                                                   Title) whose columns line up, a cut field ending in ~;
                                                   a wait, why or held reason that does not fit is given
                                                   whole on indented lines under its item. One blank line
                                                   separates the sections. When an agent is cooling or a
                                                   backup is in use, from 100 columns the agents
                                                   panel sits at the top right beside the header; below
                                                   that it stacks under it. On a terminal each state is
                                                   coloured (running green, waiting or queued yellow,
                                                   held red, parked or cancelled dim, done dim green),
                                                   headings are bold and a cooling agent is red; NO_COLOR,
                                                   TERM=dumb or output that is not a terminal (--once
                                                   piped) writes no colour; satelle status never does.
                                                   It reads the ledger only when its head moves (checked
                                                   each second) or a session is seen, and every 30s for
                                                   ages; a key or a resize redraws at once; otherwise it
                                                   sleeps.

Later stages: install for grok, pi and cursor, pack, work, escape,
and the agent commands run and attach.

v2.1 commands, kept for existing v2 ledgers (-dir) and removed as the stages replace them: commission, diagnose,
configure, example, commission-example, do, report, work, preview, stage, rollback.

Exit status: 0 success, 2 a refusal or hold, 1 another failure.
