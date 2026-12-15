# Hosted server release handoff

Target: a **new** `satelle-server-2` app in the
[satelle-server Fly organisation](https://fly.io/dashboard/satelle-server).
This is a proposed target, not an allocated app or a cutover. Do not use
the live `satelle-server` app, its domains, data, credentials or machines.

## Release authority

| Workflow | Output and permissions |
|---|---|
| Open-source Satelle | CLI and optional self-hosted [server](SERVER.md) have distinct archives and checksum manifests. Tests need only read access to source. No Fly, infrastructure or hosted image publishing credentials. |
| Hosted app | A separately permissioned app repository pins the server source revision and build inputs. Its release produces a tested image by digest. After first deployment its release identity may request an image-only swap for this app, never change infrastructure. |
| Infrastructure | `satelle-server-infra` owns app creation, `fly.toml`, runtime settings, secret provisioning, storage, ingress, health checks and first deployment of an approved digest. Changes go through its own workflow. |

Separate build targets do **not** isolate permissions. Keep the three
identities separate. No shared organisation token, inherited deployment
credentials or automatic deployment on upstream tags. If an app-scoped
credential permits more than image swaps, keep it behind an infrastructure-
controlled action accepting only approved digests, not in an agent workspace.

## Conditions for the first deployment

1. Validate the clean source candidate against the [original goals](GOALS.md),
   including independent outcome checks and the supported native platforms.
   Hand the app workflow the exact revision, build inputs, server artifact
   digest, protocol (`/v1`), ledger schema (2) and test evidence. A CLI
   release is not approval of a hosted image.
2. In the app workflow, test the actual image against a disposable commissioned
   factory. Run two clients, exercise a conflicting claim and an independent
   claim, replace the server and prove continuity and stale-lease refusal.
   Test backup and restore. Record the image digest and independent verdict.
3. Infra must provide **one writer** with durable storage for the authority
   and every forge. This is not the stateless Postgres service. Do not scale
   out, clone a live volume or point the app at an existing factory. Keep
   one trust domain per authority: registered clients see the full snapshot.
4. Use TLS through to the non-loopback listener, e.g. TCP pass-through to
   the server with an infra-provisioned certificate. Do not forward plaintext
   to it. Mount credentials outside the image. Do not run untrusted candidate
   code alongside authority data or credentials; isolate execution before
   enabling shared delivery checks.
5. Infra applies the first configuration with the approved image digest.
   Verify [service checks](SERVER.md#service-checks-and-replacement) and
   authenticated worker behaviour on the isolated app. Record the resulting
   configuration and release identity before opening it to the pool.

For later releases drain work, preserve matched offline backups, swap only
the approved image and check for configuration drift. Stop on failed checks.
Roll back to the previous digest only with compatible state. If the schema
changed, restore the matched backup before reopening, accounting for any
new work first. Never fall back to the 1.x service.
