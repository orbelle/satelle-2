# 11 Park 1.x and write the parked record

## Description

As a factory owner, I want 1.x parked (no writer anywhere, its data kept with a retention I set, each host marked) and that fact
recorded in the ledger by my own act, so that the apex move and every rename that waits for parking has one record
to read.

SPEC 23.11; step C16 of 23.2. A process item in satelle-2-factory; its done, by the owner, is the parked record that
infra-05 criterion 1 and 13 read.

## Acceptance criteria

1. Given 10 closed (which stopped the 1.x Fly machines of satelle-server and satelle-vault before its import), when this item starts, then it holds their state read again showing them still stopped, and nothing in the 1.x apps, volumes, database or bucket is destroyed; a machine found running is stopped and the 1.x heads compared with 10's manifests before anything else here (SPEC 23.8).
2. Given the 1.x Postgres database with its machines stopped, when the backup is taken, then a final backup exists and its check (a restore into a scratch database or the provider's verification) is in the item.
3. Given every 1.x host, when the record is written, then each host's evidence shows no 1.x unit, every 1.x project removed from ~/.satelle/config.toml (1.x `project remove`), the host archive's manifest, $XDG_CONFIG_HOME/satelle/credentials.toml removed, and the parked marker written by `satelle migrate-1x parked --record ITEM` (03), after which `satelle migrate-1x restore` refuses on that host.
4. Given the repositories orbelle/satelle, satelle-server, satelle-server-infra, satelle-factory and each retired 1.x control repository, when the record is written, then each is archived on GitHub (read-only).
5. Given the owner's retention (recommended 180 days; repositories forever), when the record is written, then its end date is in the item.
6. Given criteria 1 to 5, when the owner runs `satelle story done` on the item, then that done event (a person with role owner) is the parked record.
7. Given a need to unpark before the retention end, when the owner unparks, then starting the 1.x machines, reinstalling 1.x's units and `satelle migrate-1x parked --clear` on each host returns 1.x (and restore), and the item records it.
8. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

10.

## Out of scope

Destroying 1.x's apps, data or secrets (after the retention end, by satelle-server-infra). The apex (13).
