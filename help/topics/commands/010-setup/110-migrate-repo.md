    satelle migrate repo [--plan] [--json] [--v1-state DIR] [DIR]
                                                   carry a Satelle 1.x factory's items into Satelle 2: input tooling
                                                   only. It writes and removes no process file; an agent ports the
                                                   factory's workflows, gates, skills and principles by reviewing
                                                   the 1.x .satelle against the Satelle 2 substrate. It reads the
                                                   factory's 1.x ledger (the project whose repo.path is DIR) from
                                                   --v1-state, ~/.satelle, or the state archive the newest satelle
                                                   migrate host record names. --plan lists each open 1.x story (id,
                                                   status, member, title) and changes nothing (--json: one object).
                                                   With a Satelle 2 policy applied it raises each open 1.x story into
                                                   the inbox unconfirmed (story.import), carrying its 1.x id, status,
                                                   history summary and verified 1.x events; one already carried is
                                                   not raised again and its Satelle 2 id is named. satelle story
                                                   confirm ID queues it. With no policy applied it writes a draft per
                                                   story under .satelle/runtime/migrate/1x-stories/ and says the
                                                   process must be ported and applied before they are raised.
                                                   Refused under an item's lease
