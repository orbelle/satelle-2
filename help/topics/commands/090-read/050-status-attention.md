    satelle status --attention [--json]            what waits on an orchestrator or the owner, one line each with
                                                   id, kind, age, cause and the command that releases it: first a
                                                   primary with no live driver lease or a hub silent for 2 minutes,
                                                   then held release candidates, held stories (parked ones are not
                                                   listed), open requests, unstarted stories past [flow]
                                                   stale_after (with the request to answer, keep|archive), stories
                                                   past [flow] stale_age, failed
                                                   GitHub check runs (members.<m>.checks) with the run URL, commit
                                                   and failing tests until a later run of that workflow on that
                                                   branch passes, and unconfirmed inbox stories. Exits 1 while anything waits, else
                                                   prints nothing and exits 0; --json prints the same items as a
                                                   JSON array (id, kind, since, age, cause, command)
