    satelle breakglass open --why REASON --for DURATION
                                                   least role owner (a person), from a terminal: never an agent session
                                                   (refused when an agent marker or SATELLE_ITEM is set). Records a
                                                   break-glass on the hub (breakglass.open: who, why, since, until;
                                                   one at a time, at most [breakglass] max_duration when the policy
                                                   declares it). While it is open, satelle status and
                                                   the factory page show it, and hooks allow the out-of-scope acts
                                                   enforce refuses, recording each would_refuse naming it
    satelle breakglass close                       the owner ends the open break-glass (breakglass.close); hooks refuse again
    satelle breakglass show                        prints the open break-glass, or that none is open
