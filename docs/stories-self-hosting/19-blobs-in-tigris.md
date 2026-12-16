# 19 Blob bodies in Tigris, indexed per factory in Postgres

**As** the factory owner,
**I want** evidence, prompts and attachments stored in Tigris by content address, served only to the factory that recorded them,
**so that** the server keeps no bytes on its volume and never stores bodies in Postgres.

SPEC 22.4 decision 5. Needs 18.

## Acceptance criteria

1. Given a blob store interface with a filesystem and an S3-compatible implementation (keys sha256/<sha[:2]>/<sha>, as 1.x's internal/blob), then both pass one contract suite: put returns the digest and size, a second put of the same bytes stores one object, open returns them, has reports presence, and a transport error reads as absent.
2. Given SATELLE_DEV_BLOB_BUCKET set, when PUT /v1/blobs/<sha256> arrives, then the body streams to the bucket, its digest is checked (a mismatch is refused with 400 and nothing is recorded), and (factory, sha256, size) is recorded in hub_blobs.
3. Given a command naming a blob its factory has not recorded, then it is refused naming the blob.
4. Given GET /v1/blobs/<sha256>, then satelle-dev streams it from the bucket only when the requesting factory recorded it; a digest recorded only by another factory answers 404; no response carries a bucket URL.
5. Given the blob size limit, then a larger body is refused before any byte reaches the bucket.
6. Given SATELLE_DEV_BLOB_BUCKET unset, then blobs stay under /data/authority/blobs/ as today; satelle serve's local hub is unchanged.
7. Tests use a fake S3 client for the store's logic and run the contract suite against an S3-compatible container when one is available; `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

A new `blobstore/` package (FS and S3), `server/server.go`, `hub/server.go` (blob routes), `factory/blob.go` (the filesystem store behind the interface), `go.mod` (the S3 client), `docs/HOSTING.md`.

## Out of scope

Blob retention and deletion.
