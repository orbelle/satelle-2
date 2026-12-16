# 06 Fetch a finished item when a command needs it, and show its stub offline

**As** an operator on a machine joined to a hub,
**I want** satelle show, satelle story export and the done write-back to fetch a finished item from the hub, verified,
and satelle show to print what is held when offline,
**so that** finished work is one request away online and never silently missing offline.

SPEC 7.1 decision 5. Facts: satelle show (cmd/satelle/show.go buildShow, showTrain) reads the item's fields, its
gate.result events and the blob digests its events cite; storyDoneWriteBack (cmd/satelle/advisory.go) reads a closed
item's Source and SourceDigest; ledger-05 adds satelle story export, which renders a story file from the ledger. A
finished item here averages 6.7 KB of fields and 29 KB of events.

## Acceptance criteria

1. Given a finished item held as a stub, when satelle show ID runs online, then it fetches the item with GET
   /v1/items/<id>, verifies it (04 AC 3) against the replica's manifest and index, and prints what it prints today for
   that item, including a landed candidate's train steps; and a second show fetches again (no cache: the reply lives for
   the command only).
2. Given a fetched item that fails verification, when show runs, then it prints nothing from it, the replica is
   quarantined as a failed pull is, and the message says so.
3. Given the hub unreachable, when satelle show of a finished item runs, then it prints the ID, kind, title, station, done
   or cancelled, the item digest, its event count with first and last sequence and time and the count per operation from
   the index, the replica's head and age, and "finished: held at the hub; run online for fields, gates and evidence", and
   exits 0; --json carries "held": "stub".
4. Given satelle story export of a finished story (ledger-05, when landed) on a replica, then it renders from the fetched
   item; and given satelle story done, then the write-back reads the item from the command's result and fetches only
   when the result lacks it.
5. Given an active item, when show runs online or offline, then it reads only the replica and makes no fetch (a test
   counts requests).
6. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Depends on

05 (the SQLite replica and its index).

## Files likely touched

`cmd/satelle/show.go`, `cmd/satelle/advisory.go`, `cmd/satelle/stories.go`, `replica/store.go` (Fetch),
`help/topics/` (show), their tests.

## Out of scope

Caching finished items. Fetching blob bodies (07). Story files in the control repository (ledger-05).
