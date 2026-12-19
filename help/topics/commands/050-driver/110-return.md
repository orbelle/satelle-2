    satelle return ITEM --why REASON               least role orchestrator (or owner) moves an active, unleased, unheld item
                                                   back by its station's declared return (the kernel computes it; no
                                                   command names a station, SPEC 22.5): its wait and
                                                   presentation are cleared and item.return records from, to, why and
                                                   round 0 (no rework round spent). Refused (exit 2): a principal
                                                   with neither role, SATELLE_ITEM set, a live lease, an empty --why, --to, or a
                                                   station that declares no return earlier on the route
