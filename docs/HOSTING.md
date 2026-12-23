# Hosting satelle-server and satelle-hub

This repository defines the container images of two services: `satelle-server.Dockerfile`
and `satelle-hub.Dockerfile`. A third, `satelle-worker.Dockerfile`,
is [a worker of a factory](RUN.md#a-worker-in-a-container) and is not deployed as a service. satelle-2 builds and
publishes the images on the factory's machine, and its one GitHub workflow swaps
them in by digest ([Publish a release](RUN.md#publish-a-release)). A rollout is a
swap of the image and nothing else. satelle-2-infra owns apps, settings, secrets
and tokens, and an app's first deploy. Tests run in the factory's stations, never
on GitHub.

## The server and the hub

- `satelle-server` is for people: the [public pages](#the-public-pages), sign-in through the OpenID Connect provider
  (its redirect address is `SATELLE_SERVER_BASE_URL` + `/auth/callback`), the
  start page, the pages of each factory under `/f/`, and the sign-in of
  machines. `satelle-hub` is for machines: it takes the ledgers of the factories
  that have joined, and names one machine of each factory prime, by the clock of
  the database. Only the prime's events are taken. It keeps the lease of each
  piece of work that the prime gives to another machine, and its result until the
  prime has read it. After a schema update a hub of the release before goes on taking the events of a factory until its first
  prime is named.
- Each keeps no data on its machine, can run as several copies, and deploys
  alone. A copy of `satelle-server` holds in memory what it folded of a factory,
  reads only what is new for each page, and forgets a factory that nobody has
  read for 30 minutes. `SATELLE_SERVER_KEPT_MB` limits the memory for this: 384
  when it is not set, which fits a machine with 1 GB. Above the limit the
  factory used longest ago is forgotten first, and one that is larger than the
  limit is read whole for each page. `satelle_request_seconds` and
  `satelle_database_rows_total` of the metrics give the time and the rows of
  each page, by its route. Both take `--addr`, `--behind-proxy`, `--metrics-addr` and `--drain`.
  Each program run with no arguments lists its settings.
- An open page of a factory asks `GET /f/{factory}/changes` every 10 seconds
  whether the ledger or the machines have changed, and fetches itself again only
  then. A copy of `satelle-server` answers from memory: while somebody has a
  factory open, it looks once every 5 seconds at the number of the last event and
  at the machines, however many pages are open, and stops a minute after the last
  one. An asking costs the database the check of the sign-in only. The metrics
  count these looks as the route `look`. A hidden tab asks nothing, and while the
  server does not answer the pauses grow to 5 minutes.
- `satelle-server` also answers AI clients at `/mcp` and signs them in under
  `/oauth/` and `/.well-known/oauth-*`, so a proxy must pass these on. It needs no
  setting. `satelle_mcp_call_seconds` of the metrics gives the calls by tool, outcome
  and time.
- `GET /healthz` of each says its name, version, commit, machine, whether its
  database answers, and the version of the schema of that database (0 when it
  cannot be read); it answers `503` when the database does not.
- Their tables are in the Postgres schema `cloud`. Start the server first, then
  the hub; nothing is done to the database before. Give
  `SATELLE_SERVER_DATABASE_URL` the administrator's login of the database: at each
  start the server checks the database, makes or updates the schema, and only
  then listens. When a check fails it ends with one line that names the check
  and what repairs it.
- `SATELLE_SERVER_HUB_LOGIN` and `SATELLE_SERVER_HUB_PASSWORD` are optional: the
  server makes that login for the hub and gives it only what the hub needs. The
  hub can also use the login of the server. A hub that starts first says in
  `/healthz` that its database is not ready, and works once the server is done.
- A new version of the schema adds and does not take away, so the running services
  go on. The database keeps the lowest version whose programs still work on it: a
  service works when its own version lies between that one and the version of the
  database. A version that takes something away raises the lowest one, in a
  release after the one that stopped using it.
- A start that cannot get a lock on the database within 10 seconds ends and names
  the login that holds it. A change of the schema that could not get its tables
  has then changed nothing, and the release before goes on serving.
- The account of `SATELLE_SERVER_OWNER_EMAIL` is super admin after every start.
  When the setting names another address, the sessions, machine sign-ins, keys
  and AI clients of the earlier one end.

## The public pages

`satelle-server` shows `/about`, `/install`, `/docs` and `/blog` to everybody, and at `/` the
page of `/about` to a person who is not signed in. `/robots.txt` and
`/sitemap.xml` name them to search engines. They are made once when the server
starts, need no setting, and ask nothing of the database for a visitor. A browser
may keep a visitor's page for five minutes. A page with the name of a signed-in
person on it is never kept.

`/blog` lists the posts, the newest first, `/blog/SLUG` shows one, and
`/blog/feed.xml` is their Atom feed. A post is a file `SLUG.md` in `cloud/blog/posts`.
It begins with its title, date and summary, and its text in Markdown follows:

```
---
title: A harness, not an opinion
date: 2026-10-28
summary: One sentence for the list and the feed.
---

The text.
```

A new post needs no change of code, and is shown from the next release on.

`SATELLE_SERVER_SITE_URL` is no longer read. A server that still has it starts, and
it can be removed.

## The images

| Image | Dockerfile | Program built by | Setting for its own address |
|---|---|---|---|
| `satelle-2-server:<commit>` | `satelle-server.Dockerfile` | `scripts/build-satelle-server.sh` | `SATELLE_SERVER_BASE_URL` |
| `satelle-2-hub:<commit>` | `satelle-hub.Dockerfile` | `scripts/build-satelle-hub.sh` | `SATELLE_HUB_BASE_URL` |
| `satelle-2-worker:<commit>` | `satelle-worker.Dockerfile` | `cmd/dist`, as the release publishes it | none |

- Each of the two services is a static binary in a `scratch` image, run as `10001:10001`. Both
  also hold the CA roots of the builder, and the server an empty
  `/tmp`. None declares a volume.
- The worker's image is Debian with git, the CA roots, `ps`, `tini`, `xz` and the
  released `satelle`, run as `10001:10001`. It holds no agent program, tool, factory
  or secret.
- `scripts/release/build.sh` builds the three and saves each as the archive that
  `release.json` names. The apps on Fly are `satelle-2-server` and
  `satelle-2-hub`.
- `satelle-hub.version` in `.version` holds `MAJOR.MINOR` for all of them. Each is
  stamped with the version and the commit it is built from
  ([Version numbering](RUN.md#version-numbering)): the build arguments `VERSION`
  and `COMMIT` name them, and without one it is read from the Git history of the
  build context. `satelle-server version` and `satelle-hub version` print both.

## The network

- The server and the hub start with `--behind-proxy --addr private:8080
  --metrics-addr private:9091`. `private` is each private address of the machine.
  They listen in plain HTTP, so only a proxy that ends HTTPS may reach port 8080. A
  request without one `X-Forwarded-Proto: https` header is answered `403`, except
  `/healthz`.
- `GET /metrics` on port 9091 gives, for each route, its requests, time and errors
  and what it asked of the database, in the text format of Prometheus. Keep that
  port private.
- On `SIGINT` or `SIGTERM` the server and the hub take no new request and let those
  in flight finish for `--drain` (25 seconds unless given). Give the machine longer than that
  before it is killed.
- Probe `GET /healthz`. `go run ./cmd/validate-release -url ORIGIN -commit COMMIT
  -machines ID,ID` asks it of each machine of an app through the proxy of Fly, until
  every one names the commit, and fails after `-timeout` (5 minutes unless given)
  with what each one still lacks.

## The sign-in service

The server needs a confidential client at an OpenID Connect provider: scopes
`openid`, `email` and `profile`, and the redirect address `SATELLE_SERVER_BASE_URL`
+ `/auth/callback`. The email of a person must be verified there. At Clerk:

1. Select the **Production** instance of the application. A **Development** one is
   for trials only, and has user ids of its own, so it needs another
   `SATELLE_SERVER_OIDC_NAMESPACE`.
2. Require a verified email address of every user.
3. Under **OAuth applications** create one with those scopes and that redirect
   address. Copy its **Client Secret**, which Clerk shows once, and its **Client
   ID**. Leave **Public** off and **Require PKCE** on.
4. Copy the `issuer` in `<issuer>/.well-known/openid-configuration` exactly, as
   `SATELLE_SERVER_OIDC_ISSUER`.
