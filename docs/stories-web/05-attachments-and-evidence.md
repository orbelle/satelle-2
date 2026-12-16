# 05 Serve evidence and attachments safely

**As** a person reading a story's gate results,
**I want** to open the evidence and the story body,
**so that** I can see what a gate saw without opening a terminal.

## Acceptance criteria

1. Given GET /f/<slug>/blobs/<sha256> for a blob cited by an event of the factory, then the body is served; given a digest no event of the factory cites, then 404, even if the blob exists on the volume.
2. Given frame.Cited, then a blob is cited only by a named field of a known operation whose whole value is sha256:<64 hex> (SPEC 17.4.4: gate.result output and judge review digests, train.step evidence and output and each of its results' output and judge review digests, policy.apply tree, story.import history and attachments); a test writes a blob, then records its digest inside free text (a park reason, a story.cancel why, a request question and an answer), and the blob route and the item's evidence list still refuse it; `satelle show --json` uses frame.Cited instead of the blobRef regular expression.
3. Given a UTF-8 body, then it is served as text/plain; charset=utf-8; any other body as application/octet-stream with Content-Disposition: attachment; every blob response carries nosniff and a CSP of `default-src 'none'; sandbox`, and none is served as HTML.
4. Given the item page, then the story body and intent are rendered from Markdown with raw HTML, scripts and event handlers removed, links kept only for http, https and mailto (javascript:, data: and vbscript: dropped), and the page's CSP has img-src 'self', so a Markdown image from another host does not load (a test feeds each and checks the output and the header).
5. Given a body over 256 KiB, then the item page links the download and does not render it inline.
6. Given named attachments recorded by `satelle attach` (when that verb exists), then the item page lists them by name with every version's sha256, size and author; until then it lists the evidence blobs the item's events cite, labelled by gate and station.
7. Given an account not bound in the factory, then every blob route answers 403.
8. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/web/` (blob route, Markdown rendering), `frame/` (Cited), `cmd/satelle/show.go` (evidence list from frame.Cited).

## Out of scope

Uploading from the web; notes by persons (open question 3 in README.md).
