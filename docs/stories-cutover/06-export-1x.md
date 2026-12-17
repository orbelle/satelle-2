# 06 Export a 1.x project's stories read-only, and try the import

## Description

As a factory owner moving from Satelle 1.x, I want a read-only exporter that writes a 1.x project's stories, events
and attachments as the JSON Lines file story import-1x reads, using only 1.x's MCP read tools, so that 1.x history is
exported without changing 1.x and the import is tried long before the freeze.

SPEC 23.8 (the exporter decides open question 4 of docs/stories-web/README.md as recommended); the trial import is
step C13 of 23.2, recorded as this item's process run.

## Acceptance criteria

1. Given `satelle story export-1x --server URL --token-file FILE --project P --out DIR`, when it runs against a fixture 1.x MCP server, then it calls only list_projects, list_items, get_item and get_attachment, and writes one JSON Lines file per (project, repository) in the shape web-10 reads (per item: summary, events, attachments), with items naming no repository in a file for self.
2. Given the export, when it finishes, then DIR holds a manifest: per file the item count and, per item, its 1.x id and ledger head hash; and per project the count list_projects reports. A list_items count short of that refuses the export, naming both counts.
3. Given FILE, when the exporter runs, then the token is read from FILE only, never printed or written to DIR or a log (a test searches the output, DIR and stderr), and the server URL must be https unless it is a loopback address.
4. Given `--verify MANIFEST`, when it runs, then it re-reads every item's head and exits 0 when all equal the manifest, else 2 listing each differing item.
5. Given the export of a fixture of 700 items with attachments, when `satelle story import-1x FILE --member M --dry-run` and then the import run into a scratch factory, then every item is recorded, each chain verified, and a second run records nothing.
6. Given the owner's trial (the process run): a read-only 1.x agent token created by the owner (1.x `satelle agent create --read-only`), when id4me-operations-factory's project is exported and imported into a scratch factory, then the evidence holds the manifest, the dry run, the import counts, and the second run recording nothing, and the scratch factory is then discarded.
7. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

web-10 (story import-1x), web-04 and web-05 (the item page and cited blobs) for the trial.

## Out of scope

Changing satelle-server. 1.x documents, queues, workspaces and identities (archived, SPEC 23.8). The final export
(10).
