    satelle init --first-ledger                    the first ledger of a factory whose Satelle 2 substrate is tracked
                                                   but has no ledger anywhere (moved from 1.x, or authored on a
                                                   branch): the factory satelle.toml names, you as owner, from the
                                                   valid substrate at HEAD; writes only runtime/, changes no tracked
                                                   file, and prints the principal grants the stations and gates
                                                   need, satelle policy apply and satelle factory setup. Refuses
                                                   (exit 2), naming it, where a ledger (runtime/ here or in the main
                                                   worktree) or a hub (hub.local.toml, hub = in satelle.toml) exists
