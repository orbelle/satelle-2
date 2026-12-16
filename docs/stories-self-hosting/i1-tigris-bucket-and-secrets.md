# I1 Provide the Tigris bucket and stage the database and bucket settings (satelle-2-infra)

**As** the factory owner,
**I want** satelle-2-server given its Postgres URL and a Tigris bucket,
**so that** stories 18 to 20 run against the hosted stores.

An infra story on member satelle-2-infra (workflow infra), after 18 to 20 are pinned in an image. Creating the bucket and placing credentials are Level 0 acts of the owner (SPEC 21).

## Acceptance criteria

1. Given organisation satelle-2, then a Tigris bucket for satelle-2-server exists (created by the owner with fly storage), and its access key pair is in Infisical (satelle-2-infra, prod) beside SATELLE_DEV_DATABASE_URL; README records the bucket name and that the keys live only there.
2. Given fly/apps/satelle-2-server/fly.toml, then [env] sets SATELLE_DEV_BLOB_BUCKET and SATELLE_DEV_BLOB_ENDPOINT, and scripts/deploy.sh stages SATELLE_DEV_DATABASE_URL, AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY from Infisical as Fly secrets without printing them or putting them on argv.
3. Given the first deploy with these settings on a volume that holds a ledger, then the deploy passes --import-ledger once (20) and verifies that the head equals the one before.
4. Given the offline check (scripts/check.sh), then it checks that the settings are present and the secrets are never in fly.toml.
5. README states that the volume holds only the imported files as evidence and is removed by the owner 30 days after the import.

## Out of scope

Kernel and server code (18 to 20).
