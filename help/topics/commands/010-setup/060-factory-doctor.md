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
                                                   member program (for each joined host, each program a member's
                                                   needs declares: found on that host's satelle serve PATH, a warn
                                                   when missing there, a fail when no joined host has it);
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
