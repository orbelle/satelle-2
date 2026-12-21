    satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT]
                                                   least role orchestrator (on a story it did not perform or review),
                                                   or a person with role operator or owner. Cancels an unconfirmed,
                                                   parked, waiting or held story under no live lease with the reason,
                                                   naming who cancelled it and, when given, the one that supersedes it
                                                   or the commit on its member's main where its work landed (COMMIT
                                                   must be an ancestor of main or origin/main in the member's
                                                   checkout); serve leaves it alone
