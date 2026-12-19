    satelle serve --self-test                      check this build against the control checkout, joined or local,
                                                   read-only: the applied policy at the hub's applied revision, the
                                                   ledger (replica) chain and sealed snapshot, one dry sweep that
                                                   selects and plans but sends and launches nothing, and the hub's
                                                   /v1 protocol; prints each check and exits 0, or 1 naming the
                                                   failure (the install contract runs it on the staged build)
