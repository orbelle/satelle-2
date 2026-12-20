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
                                                   which updates the lease's expiry at the hub in place and records
                                                   no event, carrying at most once a minute a report of its build kind and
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
                                                   and can start the queued stories. A story it defers so waits
                                                   one sweep: if no host has started it by the serve's next
                                                   sweep, the serve starts it in its free slot and logs that the
                                                   deferral lapsed. A serve claims a story only when every
                                                   program its member's needs declares is on the serve's PATH,
                                                   and reports which it has; a story no live host can run
                                                   waits, naming the missing program and each host. Gate runs and reviews are
                                                   not sessions. status and tui show a hosts line with each live
                                                   host's sessions, max_parallel and which is primary.
                                                   A host above a [driver] pressure limit, or whose route to a
                                                   resource has reached its [driver] buffer, starts no new
                                                   session there and reports it, so the other hosts do not wait
                                                   for it (satelle help workflows).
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
