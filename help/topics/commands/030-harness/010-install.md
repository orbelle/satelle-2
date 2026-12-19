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
