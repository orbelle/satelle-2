# 12 Admit the apex and app hosts in satelle-2-infra's DNS scripts after the parked record

## Description

As a factory owner, I want satelle-2-infra's DNS and certificate scripts to set the apex, www, api and app records
for Satelle 2 only once 1.x is parked, with the previous values saved for rollback, so that the apex move is a
reviewed, scripted step and cannot happen while 1.x still owns satelle.dev.

SPEC 23.9 and 23.10; needed before step C17 of 23.2. Code in satelle-2-infra (infra workflow). It carries the
change infra-04 (sto_cc6968ff, done) cannot: infra-04's allow-list keeps refusing these hosts until this lands.

## Acceptance criteria

1. Given a parked-record file in this repository naming the satelle-2-factory story id of docs/stories-cutover/11 and its done event's hash, when absent or empty, then the DNS and certificate scripts refuse the apex, www, api and app hosts before any request, exactly as infra-04 does today (the offline check asserts it).
2. Given the file present, when the DNS script runs with --dry-run, then it prints the planned records (apex and www to satelle-2-site, api to satelle-2-site, app.satelle.dev to satelle-2-server) beside the current values it read, and changes nothing.
3. Given a run without --dry-run, when it writes, then it first saves every current value it will change to a receipt file, then sets only the records listed in criterion 2; the vault host and every record not listed stay refused; the script still has no delete path.
4. Given the certificate script, when it runs for satelle.dev, www.satelle.dev and api.satelle.dev on satelle-2-site and app.satelle.dev on satelle-2-server, then it creates each certificate there, and refuses organisation satelle-server.
5. Given a receipt, when the rollback mode runs, then it sets each record back to its saved value.
6. Given the change, when `scripts/check.sh` runs offline with stubbed CLIs and no tokens, then every dry-run, refusal and rollback check passes.
7. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

infra-04 (sto_cc6968ff, done); web-01b (the satelle-2-site app).

## Out of scope

Running the move (13). Removing v2.satelle.dev (after the 90-day window, the owner).
