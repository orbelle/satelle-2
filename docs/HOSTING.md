# One factory, one hub

The hub is a mode of the **satelle** binary. It serves one existing schema 3
runtime. It never creates an empty replacement when a mount is missing. Git
objects move through the Git remote, not the hub. All registered principals
can see the entire ledger and blobs. Use separate factories for separate
trust domains.

## Local setup

In the control checkout, run `satelle init` once if not already initialized.
The owner grants roles and creates a different bearer for each principal on
**each** machine, on the hub host:

    satelle principal add builder --kind agent --roles developer,intake
    satelle hub token add builder
    satelle hub serve --addr 127.0.0.1:27652 --data .satelle/runtime

The token command prints the secret once. Transfer it privately. The server
stores only the principal in `tokens/<sha256 of token>` under the runtime,
not in the replicated state. Removing that file revokes the token. A person
needs their own token for interactive open and reset. Local owner identity
is OS attribution only. Do not run untrusted code as the hub's OS user.
Use `--tls-cert FILE --tls-key FILE` off loopback; use HTTPS with a trusted
certificate matching the host name. No redirect is followed.

From a fresh clone of the control repository (including its tracked
`.satelle/.gitignore`), for a local test:

    satelle hub join http://127.0.0.1:27652 --token TOKEN
    satelle sync
    satelle story list
    satelle status --json

Avoid command history and shared process listings when supplying the token.
Join writes private machine files `.satelle/hub.local.toml` and
`.satelle/runtime/hub.token`. Neither belongs in Git. The URL is pinned at
join. Fetch the applied policy commit and set member paths on each worker
before opening work. Use `satelle push` in a leased story worktree for a
fenced Git push. Story intake and other writes go directly to the hub. If a
reply is lost, sync and inspect the result before retrying. Only hook
observations are queued. Fresh reads use no HTTP; stale reads try a short
refresh and can use the last verified snapshot offline (see hub.age_ms).

A rollback, fork, wrong hub ID or local corruption quarantines the replica.
Inspect `runtime/replica/QUARANTINED` and verify which history is correct.
Do not delete the marker or rejoin. A person can run `satelle pull --reset`
with a valid person credential for the intended hub. It archives the old
replica and outbox in `runtime/replica-<time>-...` and records both heads,
archive path and outbox digest as replica.diverged. It never merges history.

## Wire protocol

Every HTTP request requires `Authorization: Bearer TOKEN`. Protocol version 1
is carried by Satelle-Protocol and JSON replies. See SPEC-APPENDIX D.

- GET /v1/snapshot: authenticated principal, hub, head and sealed state.
- GET /v1/events?after=N&wait=25: previous hash at N and up to 1,000 events.
  With fold=1 the last nonempty page also carries state without its events:
  story events contain digests, not enough data to reconstruct their fields.
- POST /v1/command: a typed command. A replica supplies its base hub and
  head as a precondition. The response names the committed head to pull.
- PUT or GET /v1/blobs/sha256:<64 lowercase hex>: raw content, verified
  against its name, maximum upload 16 MiB. PUT is idempotent.

## Proposed Fly.io layout — configuration only

`fly.toml` describes a **new** app, `satelle-2-hub`, in Sydney (syd).
Infrastructure must provision **exactly one** machine (HA disabled, no
horizontal scaling) and one hub_data volume at /data. A minimum of one in
Fly configuration is not a maximum. Use stop-before-start replacement.
Neither a deployment nor infrastructure credentials are part of this build.

- Seed the stopped volume with a consistent, offline copy of the initialized
  runtime (state.json, lock, tokens and blobs), writable by UID/GID 10001.
  Retire the original writer before starting a replacement. Keep matched
  backups; restore only while stopped. A restored older head requires review
  on each replica. Never start two writers on copies of the same history.
- Mount the TLS certificate chain and key as Fly file secrets HUB_TLS_CERT
  and HUB_TLS_KEY (base64 file contents), readable by the service user.
  TCP 443 passes through to 8443; the binary terminates TLS. Use a dedicated
  address appropriate for pass-through. The TCP check is liveness only;
  verify readiness with an authenticated snapshot and a known head.
- The minimal image is a ledger endpoint, without Git or a control checkout.
  A remote policy apply requires a hub checkout at the same merged tip.
  Grant principals on the authority host.
  A checkout-backed hub can run intake fields checks; the data-only image
  cannot execute gates. Do not place forge credentials in the image.
