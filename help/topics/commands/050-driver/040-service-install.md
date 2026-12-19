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
