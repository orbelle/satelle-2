# 13 Move satelle.dev to the site and the server to app.satelle.dev

## Description

As a factory owner, I want the apex and the server's host moved in one step after 1.x is parked, with v2.satelle.dev
kept as the former base and every joined checkout following it, so that satelle.dev serves Satelle 2 and nobody signs
in again on the command line.

SPEC 17.4.2 (cutover), 23.9 and 23.10; step C17 of 23.2. A process item in satelle-2-factory running web-01b AC 3's
written plan, with a receipt in satelle-2-infra.

## Acceptance criteria

1. Given the parked record (11), C14 recorded (10), 07, 08 and 12 landed and deployed, when this item starts, then each is linked in the item.
2. Given the Clerk application, when the owner adds https://app.satelle.dev/auth/callback, then sign-in at the new host is possible before the switch.
3. Given 12's script, when it runs, then the apex, www and api point at satelle-2-site and app.satelle.dev at satelle-2-server, with certificates, and the receipt holds the previous values.
4. Given the server's settings, when they move in one deploy, then its base is https://app.satelle.dev, its site URL https://satelle.dev and its former base https://v2.satelle.dev, and the site's server URL is https://app.satelle.dev.
5. Given the moved hosts, when web-01b's check runs, then a browser sign-in, `satelle login`, an MCP connection and a web POST succeed on app.satelle.dev, and every row of SPEC 23.10's table answers on satelle.dev as 08's test does.
6. Given each joined checkout (satelle-2-factory's and the second factory's hosts, whose resources are <former>/v1 or <former>/f/<slug>/v1), when its next command runs, then it follows the move (07) to the same path at the new base, and `satelle status` shows the new base and resource.
7. Given a failure, when the owner rolls back, then the server's base returns to https://v2.satelle.dev and 12's rollback restores the records from the receipt.
8. Given the satelle-2 build used, when `go test -race -count=1 ./...` and `go vet ./...` run on its revision, then both pass.

## Depends on

07, 08, 10, 11, 12; web-01b.

## Out of scope

Removing v2.satelle.dev after 90 days (the owner). Renames (14).
