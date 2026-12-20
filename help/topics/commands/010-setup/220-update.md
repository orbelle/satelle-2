    satelle update [--to VERSION]                  least role orchestrator, on an installed release build only: download the latest (or that) release for this
                                                   host, verify it against SHA256SUMS, run its self-test, replace the installed
                                                   file keeping the old one as NAME.prev, install the release's verified
                                                   satelle-upgrade-guard beside it (the old one kept as .prev), print
                                                   both versions; any failure
                                                   changes nothing and exits non-zero naming the cause. Then
                                                   names each satelle serve running on this host and what moves
                                                   it onto the updated binary: its binary reload when it runs
                                                   that file, else satelle service restart, satelle service
                                                   install, or satelle serve --drain and a start from the
                                                   updated binary (satelle help release)
