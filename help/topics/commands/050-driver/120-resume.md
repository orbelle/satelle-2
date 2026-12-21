    satelle resume ITEM --why REASON [--return]
                                                   least role orchestrator (or a person with role operator or owner) releases a story held for rounds, a rebase
                                                   conflict, abandonment or a check wait past its bound, once the cause
                                                   is fixed: it is queued at the held station (or with --return at
                                                   that station's declared return), that station's rounds reset, and item.resume records the
                                                   hold, station, person and reason. The reason is the story's answer
                                                   to that hold: satelle show ITEM lists it, and every judge's
                                                   next prompt on the story carries it. A rebase hold is first checked:
                                                   the story branch on origin must merge cleanly with main (else the
                                                   conflicting files are named and the hold stays) and its tip becomes
                                                   the recorded tip. Refused (exit 2): a principal with neither role,
                                                   an orchestrator that performed or reviewed it, SATELLE_ITEM set,
                                                   an unheld or parked story, a live lease, an empty --why, or a
                                                   station later than the hold or off the route
