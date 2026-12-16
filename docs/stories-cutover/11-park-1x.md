# 11 Park 1.x and write the parked record

## Description

As a factory owner, I want 1.x parked (no writer anywhere, its data kept with a retention I set) and that fact
recorded in the ledger by my own act, so that the apex move and every rename that waits for parking has one record
to read.

SPEC 23.11; step C16 of 23.2. A process item in satelle-2-factory; its done, by the owner, is the parked record that
infra-05 criterion 1 and 13 read.

## Acceptance criteria

1. Given 10 closed, when the owner stops the 1.x Fly machines of satelle-server and satelle-vault (through satelle-server-infra), then the item holds their stopped state and nothing in the 1.x apps, volumes, database or bucket is destroyed.
2. Given the 1.x Postgres database, when the machines are stopped, then a final backup exists and its check (a restore into a scratch database or the provider's verification) is in the item.
3. Given every 1.x host, when the record is written, then each host's evidence shows no 1.x unit, every 1.x project removed from ~/.satelle/config.toml (1.x `project remove`), the host archive's manifest, and $XDG_CONFIG_HOME/satelle/credentials.toml removed.
4. Given the repositories orbelle/satelle, satelle-server, satelle-server-infra, satelle-factory and each retired 1.x control repository, when the record is written, then each is archived on GitHub (read-only).
5. Given the owner's retention (recommended 180 days; repositories forever), when the record is written, then its end date is in the item.
6. Given criteria 1 to 5, when the owner runs `satelle story done` on the item, then that done event (a person with role owner) is the parked record.
7. Given a need to unpark before the retention end, when the owner unparks, then starting the 1.x machines and reinstalling 1.x's units returns 1.x, and the item records it.
8. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

10.

## Out of scope

Destroying 1.x's apps, data or secrets (after the retention end, by satelle-server-infra). The apex (13).
