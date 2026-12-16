# 19 Blob bodies in Tigris, indexed per factory in Postgres

**As** the factory owner,
**I want** evidence, prompts and attachments stored in Tigris by content address, written only once verified, and served only to the factory that uploaded them,
**so that** the server keeps no bytes on its volume, never stores bodies in Postgres, and no factory can corrupt or read another's evidence.

SPEC 22.4 decision 5. Needs 18.

## Acceptance criteria

1. Given a blob store interface with a filesystem and an S3-compatible implementation (keys sha256/<sha[:2]>/<sha>, as 1.x's internal/blob), then both pass one contract suite: put returns the digest and size, a second put of the same bytes stores one object, open returns them, and has returns presence or an error, where not found is absent and a transport error is an error.
2. Given SATELLE_DEV_BLOB_BUCKET set, when PUT /v1/blobs/<sha256> arrives, then the body is read up to the size limit and hashed while it spools (a temporary object or a server-side file); only on a match is it put at the final key with If-None-Match: * (an object already there is accepted as the same bytes), and then (factory, sha256, size) is recorded in hub_blobs. A mismatch is refused with 400, and nothing reaches the final key or the index.
3. Given factory B sending other bytes under factory A's digest, then A's object is unchanged and B records nothing; given B naming A's digest with no body or a short one, then B records nothing and B's GET of that digest answers 404.
4. Given a command naming a blob its factory has not recorded, then it is refused naming the blob.
5. Given GET /v1/blobs/<sha256>, then satelle-dev streams it from the bucket only when the requesting factory recorded it; a digest recorded only by another factory answers 404; no response carries a bucket URL.
6. Given the blob size limit, then a larger body is refused before any byte reaches the final key.
7. Given the store unreachable, then PUT, GET and a command whose blob check needs the store answer 503, which clients treat as unreachable (12), never as absent.
8. Given SATELLE_DEV_BLOB_BUCKET unset, then blobs stay under /data/authority/blobs/ as today; satelle serve's local hub is unchanged.
9. Tests use a fake S3 client for the store's logic and run the contract suite against an S3-compatible container when one is available; `make check` and `go test -race -count=1 ./...` pass.

## Files likely touched

A new `blobstore/` package (FS and S3), `server/server.go`, `hub/server.go` (blob routes), `factory/blob.go` (the filesystem store behind the interface), `go.mod` (the S3 client), `docs/HOSTING.md`.

## Out of scope

Blob retention and deletion.
