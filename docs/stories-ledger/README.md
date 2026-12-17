# Ledger: stories

Delivery order for SPEC 7.1: replicas, the driver and agent sessions hold the active set (active and backlog items) in
full, finished items stay at the hub and are fetched when a command needs one, and hook observations live in a
hub-side observation log outside the chain. Each story is one coding session in satelle-2, leaves the factory working,
and is shippable alone in this order. The design is SPEC 7.1 (written by sto_e5082044, superseding sto_0b926efd); read
it first.

Raised before these, in satelle-2-factory's .satelle/stories, and read by them:

- self-17-ledger-store-interface.md (sto_d6e84f5d, landed): one factory transaction over a pluggable store, with the
  contract and parity suites every story here extends.
- ledger-01-sqlite-local-hub-store.md (sto_9e787a27): the local hub in SQLite; story 05 reuses its driver and schema
  code.
- ledger-02-hub-wakes-waiters-once.md and ledger-03-replica-pulls-on-trigger.md: one hub read per head, and replicas
  that pull only when the head moves, appending what is new.
- ledger-07-hook-observations-outside-the-chain.md (sto_dc54c163): the observation log at the hub, adopted by SPEC 7.1
  decision 6 with three revisions: observe.anchor also carries the running total per operation, a late refused under
  a lease goes to the chain on that item, and the frame's per-story would-refuse count reads the chain only. Make them
  in the story before it is picked; if it lands as written, story 03 carries the third and story 08 the first two.
- self-18-postgres-ledger.md: the Postgres store; story 08 adds the observation log to it.

Why this order: the seed (01) is on a clock, since this factory's state.json reaches the 32 MiB seed limit within days
of growth and P4 seeds it to the hosted hub. The seal (02) is what every later step verifies against. Readers move onto
the History view (03) while replicas are still full copies, so each move is tested against the full chain before
anything is dropped. The hub then serves the active fold and the fetch (04), the replica store changes (05), and the
commands that need a finished item fetch it (06). Blobs (07) and the observation log in the other stores (08) come
last because nothing before them depends on them.

1. [01-seed-in-parts.md](01-seed-in-parts.md): seed format 2, state without events plus streamed events and observations, so history never meets maxState.
2. [02-manifest-seal.md](02-manifest-seal.md): seal 2 over the header and a per-item digest manifest, recorded by store.seal, in every store that exists.
3. [03-history-readers.md](03-history-readers.md): the History view, every reader on a replica moved onto it, Pinned(s), and train.cleaned.
4. [04-hub-serves-the-active-set.md](04-hub-serves-the-active-set.md): protocol 2: the active fold, GET /v1/items/<id>, and protocol 1 served for one release.
5. [05-sqlite-replica.md](05-sqlite-replica.md): replica.db with the active set, stubs, pinned events and the verified chain index; checkpoint load; migration of full replicas.
6. [06-fetch-finished-items.md](06-fetch-finished-items.md): satelle show, story export and the done write-back fetch a finished item; offline show prints the stub.
7. [07-active-set-blobs.md](07-active-set-blobs.md): replicas fetch the active set's blobs, drivers at pull, and drop them at compaction.
8. [08-observation-log-in-every-store.md](08-observation-log-in-every-store.md): the log in SQLite and Postgres, GET /v1/observations, classify by observation ID off the hub, and ledger-07's revisions if it landed without them.

## Open questions, with recommendations

1. **Classifying would-refuse events by group.** Promotion needs every would-refuse classified; 1,519 of this
   factory's are one rule on operator sessions. Classifying by group (rule, harness, path pattern) is the owner's
   decision and out of scope here (sto_e5082044). Recommendation: decide it before the first hook promotion, since the
   log keeps every event either way.
2. **Pruning the chain index.** A replica keeps about 104 bytes per chain event forever. Recommendation: leave it until
   a factory's index passes 10 MB, then design a checkpoint the hub attests below which the index is dropped.
