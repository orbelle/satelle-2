    satelle service status                         anywhere: every satelle-serve-*.service with factory, checkout,
                                                   executable, whether the unit carries the upgrade guard and the
                                                   watchdog, state, main PID and whether /proc/<pid>/exe is the
                                                   unit's file; and lingering: without it the factories stop at
                                                   logout and do not start at boot (prints loginctl enable-linger
                                                   USER, never runs it)
