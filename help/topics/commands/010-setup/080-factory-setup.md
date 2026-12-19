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
