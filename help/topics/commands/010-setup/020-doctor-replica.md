    satelle doctor --replica                       a joined machine's replica.db: re-hashes every held event body
                                                   against its chain index row, compares the index row at the hub's
                                                   head with the hub, and reports the database size, items held in
                                                   full, stubs, index rows and held bodies; exits 1 on a body that
                                                   does not hash or a hub that disagrees
