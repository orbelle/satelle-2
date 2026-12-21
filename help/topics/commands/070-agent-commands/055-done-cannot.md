    satelle done --cannot REASON                   end a session that cannot do its story's work on this host (a program,
                                                   credential or access it lacks): the lease ends and the story goes
                                                   back to its station's queue, not held, with REASON and the host
                                                   recorded. That host is not offered the story at that station again;
                                                   another host may claim it. When every joined host has returned it,
                                                   it waits at its station naming each host and its reason; satelle
                                                   retry ITEM --why REASON offers it to every host again
