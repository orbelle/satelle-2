    satelle init                                   blank install: satelle.toml, .gitignore, ledger; you are owner.
                                                   init creates a new factory (a new ledger); in a clone of an
                                                   existing factory (tracked satelle.toml, no runtime/) it refuses
                                                   and points to satelle factory setup (it joins the hub satelle.toml
                                                   names, or creates the first ledger), or init --first-ledger.
                                                   In a Satelle 1.x install it refuses (exit 2) and lists the 1.x
                                                   .satelle/ and hook files to archive or remove
