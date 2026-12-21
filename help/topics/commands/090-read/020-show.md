    satelle show ITEM [--json]                     one item in full: kind, title, member, workflow, state, station,
                                                   route, the story it supersedes (--json superseding, empty for
                                                   none), hold (obligation, reason, recovery), answers (each
                                                   satelle resume --why reason, who gave it and when, with the hold
                                                   it answered; --json answers), gate results (gate,
                                                   kind, mode, result, findings) and evidence blob digests; for a
                                                   release candidate also its stories with approved revisions,
                                                   extracted stories, base and candidate revision, refs, passed
                                                   stations and land status with the land output (its text when
                                                   the blob is on this machine); sessions: each driver-launched
                                                   session with its station, epoch, agent, duration, and the input,
                                                   output and cached tokens and cost its harness reported (claude
                                                   stream-json; none recorded for a harness that reports none), with
                                                   a total per station and for the story; time at stations: per
                                                   station the time the story waited apart from the time it was
                                                   worked (--json station_times). An unknown ITEM exits 1
    satelle show ITEM --log EPOCH [--raw]          the log of the item's ended session at EPOCH, from its stored blob,
                                                   read on this machine or fetched from the hub on a joined host: a
                                                   claude stream-json log rendered in order as the assistant's text,
                                                   each tool call and its result (or error) and the final result or
                                                   error; --raw prints the stored bytes. An epoch with no stored log
                                                   is refused naming the epochs that have one
