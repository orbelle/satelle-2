# 14 Record Satelle 2 validated, then swap the names

## Description

As a factory owner, I want "Satelle 2 is validated" recorded from written evidence before any -2 name is dropped,
and then the satelle binary on PATH and the repository satelle-2 renamed in an order that never runs a session on
the wrong build, so that the names change once, after the reason for the 2 is gone.

SPEC 23.11 (validated) and 23.12 (the swap); steps C18 and C19 of 23.2. A process item in satelle-2-factory.

## Acceptance criteria

1. Given SPEC 23.11's six points, when the owner records the item's first part, then each has its evidence (every host's factory doctor --json passing every v1 check but v1.binary; 14 days at the hosted hub for both factories with no rollback, unseed or unrecovered infrastructure fault; every 17.4.9 Designed row landed and deployed; the import manifests verified; 13's check; the owner's word).
2. Given every host, when the swap starts, then each hook pin, each satelle-serve unit's ExecStart and the driver's SATELLE_BIN name the absolute path of the Satelle 2 build, shown by doctor, before anything is renamed.
3. Given each host, when the binary is swapped, then ~/.local/bin/satelle and satelled (1.x) are renamed satelle-1 and satelled-1, ~/.local/bin/satelle links to the Satelle 2 build, and factory doctor shows v1.binary passing with satelle on PATH being Satelle 2; a session started during the swap runs the pinned build.
4. Given GitHub, when the owner renames orbelle/satelle to orbelle/satelle-1 and orbelle/satelle-2 to orbelle/satelle, then `go install github.com/orbelle/satelle/v2/cmd/satelle@<latest v2 tag>` installs Satelle 2, a process item updates [members.satelle-2] origin in satelle-2-factory's policy (the member name stays), and each host runs `git remote set-url` until factory doctor's control and member checks pass.
5. Given the hosted apps, satelle-2-factory and satelle-2-infra, when the swap is done, then their names are unchanged (SPEC 23.12) and the item says so.
6. Given a failure in criterion 3 or 4, when the owner rolls back, then the renames are reversed and no session changed build (the pins and units name absolute paths).
7. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

13; infra-06 (Infisical keeps SATELLE_DEV_OIDC_CLIENT_SECRET until criterion 1, then the owner may delete it).

## Out of scope

infra-05 (not run, SPEC 23.16 open question 2). Removing satelle-1 and 1.x's data (after the retention end).
