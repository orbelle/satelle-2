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
