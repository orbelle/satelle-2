    satelle ledger migrate --to sqlite             move this factory's ledger from runtime/state.json (the file
                                                   store) to runtime/ledger.db: every event and the sealed state in
                                                   one transaction under the store lock, the imported head checked
                                                   against the file's, state.json kept as state.json.migrated. Until
                                                   it runs every command keeps the file store and prints a notice
                                                   naming it. Refused while a satelle serve holds the factory's
                                                   serve.lock, and under an item's lease
