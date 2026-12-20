    satelle status                                 the human monitor frame: the header satelle tui shows and
                                                   every field it leaves out (the member, the driver build line,
                                                   reload, backups, every agent, the deferred stories, velocity,
                                                   stale items, flakes and substrate bytes); lists
                                                   active and held release candidates below the stories. A primary
                                                   line names the driver lease's holder: host, epoch, principal and
                                                   build (--json: primary). A constraint line names the one place
                                                   that limits throughput: a host whose CPU or IO pressure is over
                                                   its [driver] pressure limit while work waits on it, else the station
                                                   or gate resource, and its host, with the longest median wait
                                                   whose capacity was in use in the last day, else none. A driver
                                                   line under the header shows the satelle serve of this factory
                                                   running on this host, from whichever checkout of the factory it
                                                   runs (version, commit, build kind release or dev, its pid and
                                                   role primary, joined or local, from that checkout's
                                                   .satelle/runtime/driver.json; a record whose pid is not a
                                                   running satelle serve is ignored, so with no serve there is no
                                                   driver line and a joined host is warned its serve is stopped,
                                                   with the command to start it), how many releases it is behind
                                                   the latest published release and which (latest release unknown
                                                   with no network), and whether the member's main is ahead of
                                                   it: [driver] member, else the member whose checkout
                                                   holds the build's commit (or the last landing's); main is the
                                                   most advanced of the last landed revision and the checkout's
                                                   origin/main and main (status never fetches). Build with make
                                                   build (-X main.Commit) or go build in the repository
                                                   (vcs.revision) to record the commit
