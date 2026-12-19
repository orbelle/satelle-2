    satelle migrate host [--plan] [--json] [--v1-bin PATH]
                                                   move this host off Satelle 1.x. --plan lists every 1.x binary
                                                   (satelle, satelled), user service (satelle.service,
                                                   satelle-sync.service, satelle-sync.timer, satelle-follow.service),
                                                   global hook entry and autoMode line, cache and state directory,
                                                   each 1.x ledger grouped by sync state (synced; ahead or behind
                                                   its store, with the 1.x command that syncs it from the archive;
                                                   unreadable, with the reason; a Satelle 2 factory, left as it is;
                                                   orphaned, as a count) and each checkout with 1.x hook files, and changes
                                                   nothing (--json: one object). Without --plan, whatever the
                                                   ledgers' sync state, it stops and removes the services, removes only the
                                                   1.x entries from the global agent settings (backup in the
                                                   archive), deletes the caches, moves the 1.x binaries to the archive
                                                   and installs this binary as satelle in their place, stubs each
                                                   checkout's 1.x hooks (allow, and print satelle migrate repo) and
                                                   moves ~/.satelle to $XDG_DATA_HOME/satelle/1x-archive/STAMP/ with
                                                   record.json, which lists every ledger with its group and path and
                                                   names each ledger whose unsynced 1.x changes are kept only in the
                                                   archive (--json prints the record on stdout, progress on stderr).
                                                   Never deletes the state. Refused under an item's lease
