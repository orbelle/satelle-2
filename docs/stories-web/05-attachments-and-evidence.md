# 05 Serve evidence and attachments safely

**As** a person reading a story's gate results,
**I want** to open the evidence and the story body,
**so that** I can see what a gate saw without opening a terminal.

## Acceptance criteria

1. Given GET /f/<slug>/blobs/<sha256> for a blob cited by an event of the factory, then the body is served; given a digest no event of the factory cites, then 404, even if the blob exists on the volume.
2. Given a UTF-8 body, then it is served as text/plain; charset=utf-8; any other body as application/octet-stream with Content-Disposition: attachment; every blob response carries nosniff and a CSP of `default-src 'none'; sandbox`, and none is served as HTML.
3. Given the item page, then the story body and intent are rendered from Markdown with raw HTML, scripts, event handlers and javascript: links removed (a test feeds each and checks the output).
4. Given a body over 256 KiB, then the item page links the download and does not render it inline.
5. Given named attachments recorded by `satelle attach` (when that verb exists), then the item page lists them by name with every version's sha256, size and author; until then it lists the evidence blobs the item's events cite, labelled by gate and station.
6. Given an account not bound in the factory, then every blob route answers 403.
7. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/web/` (blob route, Markdown rendering), `frame/` (cited blobs per item).

## Out of scope

Uploading from the web; notes by persons (open question 3 in README.md).
