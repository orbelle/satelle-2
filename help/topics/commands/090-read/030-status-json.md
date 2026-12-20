    satelle status --json                          the monitor frame as JSON (driver: version, commit, build,
                                                   running, latest, releases_behind, latest_why, member, main,
                                                   ahead, state current|behind|unknown, why); flow:
                                                   open (stories not yet started) against [flow] open_limit,
                                                   awaiting_person (stories an agent raised over it), the
                                                   oldest item in progress and in backlog, velocity over [flow]
                                                   window (done and raised per day, median raise to done) with
                                                   complexity per done story (rework rounds, stations revisited,
                                                   files and lines), stale items past [flow] stale_age with their
                                                   recovery, and the substrate bytes every session receives;
                                                   each story's sessions and usage totals as satelle show lists them;
                                                   hosts: each joined host's pressure (cpu and io, PSI some avg60,
                                                   as it last reported them), pressure_limit and reported; queues:
                                                   each station and gate resource per host (host empty: any host)
                                                   with waiting, longest_wait and median_wait of the work waiting
                                                   now and in_use_last_day (the share of the last day its capacity
                                                   was in use); constraint: kind host (resource cpu or io, the
                                                   pressure and its limit), station, gate resource or none (why)
