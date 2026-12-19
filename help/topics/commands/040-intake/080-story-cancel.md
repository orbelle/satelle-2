    satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT]
                                                   least role orchestrator with --superseded-by or --landed-at (on
                                                   a story it did not perform or review); without either, a person
                                                   with role owner. Cancels the story, naming the one that
                                                   supersedes it or the commit on its member's main where its
                                                   work landed (COMMIT must be an ancestor of main or origin/main
                                                   in the member's checkout); serve leaves it alone
