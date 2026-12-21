    satelle candidate close CANDIDATE --why REASON
                                                   least role orchestrator (or a person with role operator or owner)
                                                   ends the hold of a landed release candidate held at a post-land
                                                   station whose command need not run again: candidate.closed records
                                                   the reason, the candidate is finished and leaves status --attention,
                                                   its post-land command does not run again, and the landing and its
                                                   stories stand. Refused (exit 2): a candidate that has not landed
                                                   (satelle candidate abandon ends it), one that is not held, a live
                                                   lease, an empty --why, SATELLE_ITEM set, or neither role
