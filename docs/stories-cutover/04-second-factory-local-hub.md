# 04 Start id4me-operations-2-factory on a local hub beside 1.x and prove it ready

## Description

As a factory owner, I want a second factory on Satelle 2, id4me-operations-2-factory, started on a local hub on my
workstation beside its 1.x factory and proven against a written readiness bar, so that company repositories move to
Satelle 2 only onto a factory shown to install, drive, reload and apply policy correctly.

SPEC 23.3; step C4 of 23.2. A process item in the new factory's control repository (recorded in its own ledger, and
noted on satelle-2-factory's cut-over item).

## Acceptance criteria

1. Given the owner's new repository github.com/id4me-operations/id4me-operations-2-factory, when `satelle init` runs in its checkout on the workstation, then the factory is named id4me-operations-2-factory, its hub is local, and its substrate (written from id4me-operations-factory's content by SPEC Appendix F, with a fast-forward land of the tested revision) declares only member self; no company repository is declared yet.
2. Given the factory, when `satelle service install` runs and `loginctl enable-linger` is set, then satelle-serve-<name>.service is active and no 1.x unit is changed (`systemctl --user` before and after in the evidence).
3. Given the workstation with 1.x installed and serving other projects, when `satelle factory doctor --json` runs in the control checkout, then no check fails; every check passes except v1.units (1.x units active), v1.binary (1.x first on PATH, this checkout pinned) and v1.automode (1.x user-level lines, none permitting a never-list act), which warn as SPEC 23.7 and 01 define; any other warning is fixed before the item closes.
4. Given agents.toml, when `satelle doctor --agents --live` runs, then every agent it names passes.
5. Given a docs story on member self, when it is placed, then it runs from placement to done through the user service with no person typing a transition and is approved by a reviewer agent of another family than its performer.
6. Given a story in flight, when the Satelle 2 binary the unit runs is replaced by a new build, then the driver reloads into it (service-02) and the story continues to done, its next session running the new build.
7. Given a story in flight, when `satelle policy apply` applies a new revision, then the story keeps its pinned workflow version and the control checkout is clean after the apply.
8. Given the factory, when 02's checks run against it (a driven and an interactive session), then they hold.
9. Given criteria 2 to 8, when the owner closes the item, then its evidence holds each command's output, and only then may 05 start for this factory.
10. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

01, 02, 03; service-01 (sto_660b918e), service-02 (done), service-03 (done), improve-06 (done), agents-01 (done),
factory-01 (done).

## Out of scope

Moving any company repository (05). The hosted hub (09). Other 1.x factories (SPEC 23.16 open question 3).
