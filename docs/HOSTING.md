# One hosted writer, many replicas

Use one Fly Machine and one encrypted volume per factory. The image has no
shell, checkout or Git. Git carries code; the hub carries the ledger, grants
and blobs. **All principals can read all ledger data and blobs.** Keep owner
credentials off agent accounts. Use the same Satelle build on all machines.

## 1. Create and deploy

For a new app, choose an available region (`fly platform regions`) and set
`primary_region` in fly.toml accordingly. The checked-in `syd` is for the
existing trial volume; if unavailable for new volumes try `sin` or `nrt`.
Use a unique app name. From the source directory, with shell tracing off:

    APP=my-unique-hub
    REGION=sin
    URL=https://$APP.fly.dev
    umask 077
    KEYS="$HOME/private-$APP"
    mkdir -m 700 "$KEYS"
    fly apps create "$APP"
    fly volumes create hub_data --size 1 --region "$REGION" -a "$APP"
    openssl rand -hex 32 > "$KEYS/seed"
    sed 's/^/SATELLE_SEED_TOKEN=/' "$KEYS/seed" | fly secrets import --stage -a "$APP"
    fly deploy --ha=false --local-only -a "$APP"
    fly machines list -a "$APP"
    fly ips list -a "$APP"
    curl -fsS "$URL/healthz"

Keep the private directory outside Git. Use Fly's shared IPv4 (if absent:
`fly ips allocate-v4 --shared -a "$APP"`), not a dedicated IP. Verify exactly
one machine with /data mounted writable by UID 10001. Never scale out; use
immediate replacements. Health is empty HTTP 200 even before seeding.
Fly terminates HTTPS with its fly.dev certificate and forwards to the guest's
private IPv4 on 8080. Restrict listener access to the trusted proxy; it must
overwrite X-Forwarded-Proto with https. The header is not authentication.

**Existing hosted volume:** back up first. Skip creation and seeding. Redeploy
against its app and region; both old flat /data and new /data/authority layouts
work. For a changed public URL use fresh clones and the existing tokens after
syncing any pending observations and comparing heads. Do not edit pinned URLs.

## 2. Move the local ledger once

In the control checkout stop drivers and the old listener, finish live leases,
back up .satelle/runtime, and note the hub ID and head from `satelle status --json`.
For a new factory run `satelle init` first and commit the tracked .satelle files
including .gitignore. As the local owner (replace ME with the principal):

    satelle hub token add ME > "$KEYS/owner"
    satelle status --json
    satelle hub seed "$URL" --token-file "$KEYS/seed"
    satelle hub join "$URL" --token-file "$KEYS/owner"
    satelle sync
    satelle status --json
    fly secrets unset SATELLE_SEED_TOKEN -a "$APP"

Compare the seed result and synced head to the head **after** issuing the token.
The seed token is a deployment secret, not a login. Discard it after success.
Seed validates the destination, prepares a locked copy (32 MiB state, 16 MiB
per blob, 1 GiB archive), then writes RETIRED before uploading. Only a complete
verified store becomes live. If interrupted, try joining with the owner token:
it checks the retired prefix. If still empty, retry seed at the **same URL**.
Never undo retirement or start a second copy after an ambiguous result.

## 3. Add machines and administer

From a joined owner checkout, now or later:

    satelle principal add worker --kind agent --roles developer,intake
    satelle hub token add worker > "$KEYS/worker"
    satelle hub token ls

Transfer the new token privately. In a fresh control clone on that machine:

    satelle hub join https://my-unique-hub.fly.dev --token-file /private/worker
    satelle sync
    satelle story list
    satelle member add self --checkout "$PWD" --worktrees "$PWD-wt"

Join pins the URL, private token path and optional CA path in ignored
.satelle/hub.local.toml. For self-terminated TLS use `hub serve --addr HOST:PORT
--data DIR --tls-cert CERT --tls-key KEY` and add `--ca /absolute/ca.pem` to
join and seed for a private CA. Keep that file available. A stale read is
marked; sync explicitly for the latest state. Only observations queue offline.

- Repeating principal add replaces roles. Revoke all its tokens before changing
  kind. Interactive open requires a person with operator role.
- Rotate by noting the old ID (SHA-256 of the bearer without its newline),
  issuing another token for the same principal, replacing the target's
  .satelle/runtime/hub.token atomically (mode 0600), testing sync, then running
  `satelle hub token rm OLD_ID` with the full ID from ls. Never revoke the
  only usable owner credential. The active caller cannot revoke its own token.
- After merging and fetching the control branch, run `satelle policy apply main`
  as owner (use the recorded branch). The client checks the local or origin tip;
  the hub validates the uploaded TOML declarations and records the commit and
  manifest hash. It cannot attest Git history. Manual apply stops once an apply
  workflow governs. Workers must fetch that commit separately. Hosted intake
  runs fields-only start gates; other stations need a driver, not the hub.
  Snapshots applied before this feature lack gate definitions. Apply a new
  merged revision before relying on hosted intake in those factories.

## 4. Back up, restore, tear down

Record a synced head. Quiesce writers and snapshot the **whole volume**
(`fly volumes snapshots create VOLUME_ID -a "$APP"`); verify snapshots and
retention. Keep an independent copy before destroying an app. A replica lacks
token records and may lack blobs. Restore only with the original writer stopped.
An older or different head quarantines replicas: inspect both histories before
a person runs `satelle pull --reset` on each affected machine. This archives the
replica and outbox and records divergence; it does not merge lost work.

To retire, stop clients, save and verify the final backup outside the app,
then `fly apps destroy "$APP"`. Remove local credentials when no longer needed.
Never revive the pre-seed writer as a current copy.
