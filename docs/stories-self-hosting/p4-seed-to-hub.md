# P4 Move satelle-2-factory's ledger to https://v2.satelle.dev (owner's run)

**As** the factory owner,
**I want** the factory's local ledger seeded to the hosted hub and the driver driving from it,
**so that** the ledger of the factory that improves Satelle lives at the hub.

A person's run of the runbook from 15 (docs/HOSTING.md), after 09 to 15 and 17 to 23 land and satelle-dev is deployed with them, with Postgres and Tigris configured (i1).

## Acceptance criteria

1. Given `satelle hub seed https://v2.satelle.dev --check` on the factory host, then every precondition is met (blank or awaiting hub; serve drained; nothing in flight; principals for driver, claude and gemini with roles).
2. Given the seed (with `--replace-blank` if the check says the hub is blank), then the local writer is retired, the seeded events are in Postgres and the blobs in Tigris (nothing under /data/authority/), `.satelle/runtime.local.bak` exists, the checkout is joined with `auth = "login"`, and `satelle status` shows the same head and story count as before.
3. Given `satelle login https://v2.satelle.dev --device --as driver`, approved by the owner (agents get no device grant: the driver claims for them and mints their lease credentials, SPEC 22.5), then serve starts, holds the driver lease, and the next placed story is dispatched and presented through the hub.
4. Given a driven session after the seed, when it sends any transition-recording command (for example story.done, a gate result or train.step) with its lease credential, then the hub refuses it with 403 and the head is unchanged; satelle doctor on the factory host reports the transition verdict (enforced, or attributable only until 24 is in place).
5. Given the first landing after the seed, then the install station and driver.upgraded are recorded at the hub.

## Out of scope

A second machine (it follows once p3's land uses {scripts}).
