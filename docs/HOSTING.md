# Hosting satelle-server and satelle-hub

Two services are hosted: `satelle-server`, for people, and `satelle-hub`, for the work of
the machines. Each has an image of its own, runs on machines of its own, and works on the same
database: [The two services](#the-two-services). This repository says in `images.toml` what the
images hold. A third image, `worker`, is [a worker of a factory](RUN.md#a-worker-in-a-container) and is not deployed as a service.

Each [release](https://github.com/orbelle/satelle-2/releases) has the three images as files. The
worker's is also at `ghcr.io/orbelle/satelle-2-worker`. A release changes no server that runs. You
choose where yours run, keep their settings and secrets there, and put a new image in when you
want it: [Run the image](#run-the-image).

## Run the image

The images are for Linux on amd64. Beside a machine with Docker you need:

- a Postgres database that the container reaches. `localhost` in its address is the container itself.
- a client at an OpenID Connect provider: [The sign-in service](#the-sign-in-service).
- a proxy on the machine that ends HTTPS for the address that people open, passes requests on to
  `127.0.0.1:8080`, and sends exactly one header `X-Forwarded-Proto: https`: [The network](#the-network).

Both services are needed, so choose two addresses first: one that people open, such as `https://satelle.example`, and one that
machines use, such as `https://hub.satelle.example`. Each leads to a proxy of its own. These steps start `satelle-server`, which
makes the tables and the login of the hub. [The hub](#run-the-hub) comes after it, and only then do
machines [sign in](RUN.md#sign-a-machine-in).

1. Download the image of the newest release and check it. The last command must say `OK`:

   ```sh
   RELEASE=https://github.com/orbelle/satelle-2/releases/latest/download
   curl -fsSLO "$RELEASE/release.json"
   COMMIT=$(jq -r .commit release.json)
   FILE=satelle-2-server-$COMMIT.oci.tar
   curl -fsSLO "$RELEASE/$FILE"
   jq -r '.images[] | select(.kind == "server") | .sha256 + "  " + .archive' release.json | sha256sum --check
   ```

2. Load it. Docker then has it as `satelle-2-server:COMMIT`:

   ```sh
   docker load --input "$FILE"
   ```

   For a provider that takes images from a registry, copy it there instead. The digest stays
   that of `release.json`:

   ```sh
   skopeo copy --preserve-digests "oci-archive:$FILE" "docker://REGISTRY/satelle-2-server:$COMMIT"
   ```

3. Write the settings that the server requires into a file `server.env` that only you can read
   (`chmod 600 server.env`), one on each line and without quotes:

   ```
   SATELLE_SERVER_BASE_URL=https://satelle.example
   SATELLE_SERVER_HUB_URL=https://hub.satelle.example
   SATELLE_SERVER_DATABASE_URL=postgres://USER:PASSWORD@DATABASE:5432/satelle
   SATELLE_SERVER_OIDC_ISSUER=https://sign-in.example
   SATELLE_SERVER_OIDC_CLIENT_ID=CLIENT
   SATELLE_SERVER_OIDC_CLIENT_SECRET=SECRET
   SATELLE_SERVER_OIDC_NAMESPACE=sign-in
   SATELLE_SERVER_OWNER_EMAIL=ann@example.com
   SATELLE_SERVER_OWNER_PRINCIPAL=ann
   SATELLE_SERVER_HUB_LOGIN=HUB_LOGIN
   SATELLE_SERVER_HUB_PASSWORD=HUB_PASSWORD
   ```

   The server does not start without `SATELLE_SERVER_HUB_URL`, nor when that is the same address as
   `SATELLE_SERVER_BASE_URL`, and says which setting is wrong. The last two are a name and a password of your choice for
   [the login of the hub](#the-two-services), which the server makes. Take letters and digits, because both are also part of
   an address below. The server can run without these two when the hub uses the login of the server.

   The namespace is a name of your choice, under which the accounts of that provider are kept, so
   do not change it later. The principal is the name of the owner. The settings for
   [mail](#mail-to-the-factories), [files](#files-with-an-answer), [Slack](#slack) and
   [GitHub](#github) go into the same file. Only the private key of a GitHub App cannot, because it has
   several lines: set it in your shell and add `--env SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY` to the next command.
4. Start it:

   ```sh
   docker run --detach --name satelle-server --restart unless-stopped --stop-timeout 30 \
     --env-file server.env --publish 127.0.0.1:8080:8080 "satelle-2-server:$COMMIT"
   ```

   Do not publish port 9091, which has the metrics.
5. Ask it. The answer names the commit. When there is none, `docker logs satelle-server` says why:

   ```sh
   curl -fsS http://127.0.0.1:8080/healthz
   ```

To update, do steps 1 and 2 again, take the old container away with `docker stop satelle-server` and
`docker rm satelle-server`, and do steps 4 and 5. The server updates its tables when it starts.

### Run the hub

`satelle-hub` runs on another machine than the server, with a proxy of its own for the address that
machines use. That proxy ends HTTPS and sends the same header.

1. Do steps 1 and 2 above on that machine, with `FILE=satelle-2-hub-$COMMIT.oci.tar` and
   `select(.kind == "hub")`. Docker then has it as `satelle-2-hub:COMMIT`.
2. Write its settings into a file `hub.env` that only you can read:

   ```
   SATELLE_HUB_BASE_URL=https://hub.satelle.example
   SATELLE_HUB_DATABASE_URL=postgres://HUB_LOGIN:HUB_PASSWORD@DATABASE:5432/satelle
   ```

   The login and the password are those in `server.env`. The settings for
   [files](#files-with-an-answer) go into the same file.
3. Start it:

   ```sh
   docker run --detach --name satelle-hub --restart unless-stopped --stop-timeout 30 \
     --env-file hub.env --publish 127.0.0.1:8080:8080 "satelle-2-hub:$COMMIT"
   ```

4. Ask both services at the addresses that people and machines use. Each must answer `200`. The hub answers `503` until
   the server of the same release has started:

   ```sh
   curl -fsS https://satelle.example/healthz
   curl -fsS https://hub.satelle.example/healthz
   ```

5. Sign the machines in at the address of the server: [Sign a machine in](RUN.md#sign-a-machine-in). The server tells them
   that of the hub.

Update the hub with each release, after the server. Whoever still runs one service that does both goes
[from one service to two](#from-one-service-to-two) first.

## The server

- `satelle-server` shows people the [public pages](#the-public-pages), signs them in
  through the OpenID Connect provider (its redirect address is
  `SATELLE_SERVER_BASE_URL` + `/auth/callback`), and shows the factories at `/f/`,
  each as a tile that says how it stands, and the pages of each below it.
- It signs machines in, gives them their keys and git tokens, and tells them the address of [the hub](#the-hub), which does
  their work. A machine that calls it for that work is answered `421`, with the address of the hub and the advice to update
  satelle there. Nothing is asked of the database for it.
- `SATELLE_SERVER_DATABASE_URL` may lead through a pooler in transaction mode, such as PgBouncer. That pooler must keep prepared statements
  (`max_prepared_statements` above 0), or the address needs the parameter `default_query_exec_mode=exec`. The pages and `/healthz`
  use connections that set `enable_seqscan` when they begin, which PgBouncer refuses unless its `ignore_startup_parameters` names it.
- It keeps no data on its machine and can run as several copies. Every page of a factory, every answer to an AI client and to a
  service, and the page of a person who may only follow their own requests are read from [the live rows](#the-live-rows), with the
  ledger, and the tables of machines, acts and members. The live rows are derived from the ledger, so they need no backup.
- Nothing of a page is stored or kept in memory between two loads. What is next, what waits and the numbers are worked out at
  each load, with the rules of the engine, from the rows of the open items. So a load shows the last event that is stored, and
  what a machine, an act, a member or the time has changed. It takes as many statements and reads as many rows with 20,000
  stories as with 2,000. A page reads the text, the revisions and the history only of the items that it shows.
- No program works beside the pages to bring something up to date. Once a minute each copy asks with one statement whether a live
  row lacks something, such as a column that a new release brought, and [fills it](#the-live-rows). That statement reads nothing
  of the ledger. With one more statement it deletes [the records of sessions](#the-records-of-sessions) whose time is over. The
  metrics count this work as the route `fill`.
- `satelle-server` keeps the memory of Go within three quarters of the memory of its machine, or of its container (cgroup v2)
  when that has less. A value in `GOMEMLIMIT` goes first, and `off` means no limit, which the log gives as 9223372036854775807
  bytes. The limit is a soft one: Go cleans up earlier, and the program is not ended by it. At each start the log names the
  limit and where it comes from. When the memory of the machine cannot be read there is no limit, and the log says so.
  `satelle-hub` sets none.
- A factory whose live rows were never filled, because its server skipped the releases that did it, is filled from its ledger in the
  background, by one copy and with nothing to be done by hand. Until then each page of that factory keeps its head, its search, its
  menu without numbers, and its title. Where the data goes stands a skeleton, which says how many events of the ledger have been read,
  and the AI clients say that the factory is being read. The page fills in by itself at the end. All other factories are shown as
  always. When the program ends meanwhile, another copy begins again at the first event, a minute later at the latest. With a long ledger and the
  share of a processor that Fly gives, it can take hours.
- A release makes nothing again, also when it changes what the rows hold: see [how a column is added](#the-live-rows).
- An event that cannot be worked in is still taken from its machine. It stops the one item that it is about. The pages show that item
  as it was before, and say since which event they are behind and why. All other items go on. A program of another version tries it
  again.
- When somebody opens an item, the server reads from the database the at most 100
  events that the page shows, by their numbers, and those that they name, such as the
  question of an answer. No event of an item that has nothing to do with it is read.
  When the history cannot be read, the page of that item says so and the log has the
  cause. The other pages of the factory work.
- It takes `--addr`, `--behind-proxy`, `--metrics-addr` and `--drain`. Run with no
  arguments it lists its settings.
- Pages cannot hold machines up, because those work at the hub. A copy opens two pools of connections to the database: one for
  people, and one of at most 6 for the state of the factories, which also serves `/healthz` and what the copy
  [tells of itself](#how-the-services-do). So both are answered while the pages use every connection for people.
  However many calls wait for the lock of one factory, only one connection of a pool waits for it, and the others stay free for
  the health check, the pages and the other factories. At most 8 requests of people, AI clients and visitors
  are at work at once, and up to 64 wait for their turn. One more, and one that has
  waited 10 seconds, is answered `503` with `Retry-After: 5`. Requests under
  `/v1/items/` and `/v1/requests` wait for a turn too. The others under
  `/v1/`, and the styles, scripts and pictures of the pages, wait for no turn. A
  proxy that limits the requests at once must let in clearly more than 184: 72 of these, 64 AI clients that wait, and
  48 downloads of [files that came with an answer](#files-with-an-answer).
  Filling live rows does not take the whole processor: after each part the copy leaves it free for
  twice as long. So pages and the health check are answered while a long ledger is read.
- A page of a factory that somebody uses asks `GET /f/{factory}/changes` every 10 seconds
  whether the ledger or the machines have changed, and fetches itself again only
  then. A copy of `satelle-server` answers from memory: while somebody has a
  factory open, it looks once every 5 seconds at the number of the last event and
  at the machines, however many pages are open, and stops a minute after the last
  one. An asking costs the database the check of the sign-in only. A person who may follow their own requests or
  manage, but not see the factory, is answered too: while the factory is being read, with a mark that changes as more of the ledger
  is read, and after that with one mark that stays the same. That answer names no machine and tells of no later event,
  and of their pages only the skeleton asks. The metrics
  count these looks as the route `look`. A hidden tab asks nothing, and neither
  does a page that saw no mouse, key, click, scroll or touch for a minute. While the
  server does not answer the pauses grow to 5 minutes. The list of factories asks
  `GET /f/changes` in the same way: while somebody has it open, a copy looks every
  5 seconds at the number of the last event of each factory and at its machines, acts and members, and works no numbers out.
  Only when one of these has changed, or a moment has come at which the numbers change by the time alone, the list is
  fetched again.
- The pages take what [holds a factory back](RUN.md#what-holds-the-factory-back) from its ledger, where the prime records
  it. The server records nothing of it in the ledger. Update the machines of a
  factory before the server, so that its ledger has the blockers and limits when the list Issues goes. The table
  `cloud.cleared` holds which limit each member has cleared, by the number of the event since which it is one. The tables
  `cloud.issues` and `cloud.issue_entries` hold the record of before. It is only read, and an issue is deleted from it at
  the first sign-in after 90 days have passed since its end. The table `cloud.issue_turns` is no longer used. The tables
  themselves stay as they were, so the copies of the old and the new release can run beside each other in a rollout.
- It also answers AI clients at `/mcp` and signs them in under
  `/oauth/` and `/.well-known/oauth-*`, so a proxy must pass these on. It needs no
  setting. `satelle_mcp_call_seconds` of the metrics gives the calls by tool, outcome
  and time. A client can wait up to 50 seconds for a change, so a proxy must wait at least 60 seconds for the beginning
  of an answer. Such a call holds none of the places for work while it waits, and is counted with the outcome `held`. When
  the server is stopped, it is answered at once.
- `GET /healthz` says its name, version, commit, machine, whether the database
  answers, and the version of the schema of that database (0 when it
  cannot be read); it answers `503` when the database does not.
- The tables are in the Postgres schema `cloud`; nothing is done to the database
  before the first start. Give `SATELLE_SERVER_DATABASE_URL` the administrator's login of
  the database: at each start the server checks the database, makes or updates the schema, and only
  then listens. When a check fails it ends with one line that names the check
  and what repairs it.
- A new version of the schema adds and does not take away, so the running services
  go on. The database keeps the lowest version whose programs still work on it: a
  service works when its own version lies between that one and the version of the
  database. A version that takes something away raises the lowest one, in a
  release after the one that stopped using it.
- `cloud.events` has an index on the item of each event, by which the list of stories and Active find the last event of each row. Version
  43 of the schema makes it, and nothing can be stored in a ledger while it is made.
- A start that cannot get a lock on the database within 10 seconds ends and names
  the login that holds it. A change of the schema that could not get its tables
  has then changed nothing, and the release before goes on serving.
- The account of `SATELLE_SERVER_OWNER_EMAIL` is super admin after every start.
  When the setting names another address, the sessions, machine sign-ins, keys
  and AI clients of the earlier one end, unless a factory has them as a member.
- The same account can have [the live rows of a factory written anew](#the-live-rows), at `/replay`.
- Whoever a factory has invited, and each of its members, signs in too. Everybody else is
  refused. The provider of the sign-in must let invited people sign up, and must say that
  their address is confirmed. Only the owner makes factories.
- Update `satelle-hub` too before anybody is invited: an
  older one does not judge the rights of members. Update it as well before a factory allows
  [keys for work without a confirmation](RUN.md#keys-for-work-without-a-confirmation): an older one does not note that
  it saw a machine of such a key, and does not refuse a key that has ended.

## Another address

`satelle-server` can get another address while machines and links that know the former one go on. Two settings say it:

| Setting | What it is |
|---|---|
| `SATELLE_SERVER_BASE_URL` | The main address, which the server gives to people, to machines and to other services. |
| `SATELLE_SERVER_FORMER_URLS` | The addresses that it had before, with a space or a comma between them. Each is an https address. Without the setting the server has one address. |

With a former address that is no https address, or that is the main one, the server does not start and names the setting.

Before the move, with `https://old.satelle.example` as the address of today and `https://satelle.example` as the next one:

1. Let the DNS of both names lead to the server, and give the proxy a certificate for each. The proxy must pass on unchanged
   the name that was asked for. Without it pages are not redirected.
2. Add the new redirect addresses and keep the old ones: `/auth/callback` at [the sign-in service](#the-sign-in-service),
   `/slack/connected` at [Slack](#slack), and `/github/connected` at [GitHub](#github).

The move:

1. Set both, and start every copy of the server:

   ```sh
   SATELLE_SERVER_BASE_URL=https://satelle.example
   SATELLE_SERVER_FORMER_URLS=https://old.satelle.example
   ```

2. Change the address of the webhooks at Resend, GitHub and Slack when it suits. Until then they are taken at the former one.

What goes on at the former address:

- Everything under `/v1/`, and `/healthz`, is answered there as at the main address, without a redirect. A machine goes on with
  the sign-in that it has, and is told the address of [the hub](#the-hub) there too, which does its work.
- A new machine that has the former address in its configuration signs in there with its key, and so does a check.
- Signed calls to `/hooks/resend`, `/hooks/github` and `/slack/events` are taken.
- A link to a page leads to the same page at the main address, by a temporary redirect (`307`).

What does not:

- The sessions of browsers. Each person signs in once at the main address, and loads a page anew that was open at the move.
  A check or a reader opens pages only at the main address, so give it that one.
- The grants of AI clients. A grant names the address of `/mcp`, so each person adds the new one to their client once.

To go back, set the two the other way round and start every copy: the old address as `SATELLE_SERVER_BASE_URL`, and the newer
one as `SATELLE_SERVER_FORMER_URLS`. It works at once, because no browser keeps a temporary redirect. People sign in again,
and AI clients need the address that then holds.

Keep the domain of a former address for as long as it is in the setting, and take it out of the setting before you give the domain up.
Whoever holds the domain could pass on what a machine signs for it, and so sign in as that machine.

## An address that was version 1

A `satelle-server` that takes the place of version 1 of Satelle can answer its old links and programs.
One setting switches it on. A server that never was version 1 leaves it out.

| Setting | What it is |
|---|---|
| `SATELLE_SERVER_VERSION_ONE_URLS` | The other addresses that version 1 had, with a space or a comma between them. Each is an https address with `=main` or `=ended` behind it. |

```sh
SATELLE_SERVER_BASE_URL=https://satelle.example
SATELLE_SERVER_VERSION_ONE_URLS=https://www.satelle.example=main,https://api.satelle.example=ended
```

- At an address with `=main` every path leads to the same path at the main address, by a temporary redirect (`302`).
- At an address with `=ended` every path is answered `410`, with the words that Satelle 1.x is parked.

With at least one address in the setting, the main address answers the paths that only version 1 had. Each answer is for every method:

| Path | Answer |
|---|---|
| `/app` and each path below it | `302` to `/` |
| `/app/github/installed` | `410` |
| `/login` | `302` to `/auth/login` |
| `/logout` | `302` to `/` |
| `/github/webhook` | `410` |
| `/d/` and `/invites/`, with what follows them | `410` |
| `/.well-known/oauth-protected-resource/api` | `410` |
| what begins with `/satelle.` or `/satelleserver.`, the calls of the old program | `410` |

A `410` is one sentence of plain text that says what has ended. Every other path is answered as without the setting.
At [a former address](#another-address) a link to one of these paths leads to the main address first.

Let the DNS of each address in the setting lead to the server, and give the proxy a certificate for each. The proxy must pass on
unchanged the name that was asked for. `/healthz` at such an address is answered like every other path there, so probe it at another one.

The server does not start, and names the setting and the number of the value, when a value is no https address with `=main` or `=ended`,
is the main address, is also in `SATELLE_SERVER_FORMER_URLS`, or repeats an address.

To go back, take the setting out and start every copy. It works at once, because no browser is told to keep these answers.

## The hub

- `satelle-hub` does the work of the machines under `/v1/`, and has no pages: it takes the ledgers of the
  factories that have joined, and names one machine of each factory prime, by the
  clock of the database. Only the prime's events are taken. It keeps the lease of
  each piece of work that the prime gives to another machine, and its result until
  the prime has read it. After a schema update a program of the release before goes
  on taking the events of a factory until its first prime is named.
- A machine can keep one connection open, `GET /v1/notices?factory=NAME` with the sign-in that it uses for
  `POST /v1/prime`. The hub then tells it within a second that there is something for it, as the table below says. The
  answer is a stream of events (`text/event-stream`), and `data: {}` is one notice. It holds no content: the machine fetches that with
  `POST /v1/prime` as before, so a lost notice loses no work. The first notice comes at once after each connecting. The connection ends within
  20 seconds after the machine is removed or its sign-in revoked, and at once when the hub is stopped. A program that does not know
  the connection works as before.

  | What happened | Who is told |
  |---|---|
  | a lease is given, once the hub also holds its event | the machine that has the lease |
  | a lease is taken | the machine that had it |
  | a result, an act, an answer, an order or a command | the prime |
  | another machine begins or stops to serve, or its free places, its machine check, its role, or a tool, agent, repository, secret or commit that it has or lacks change | the prime |
  | another prime, or none after it leaves | every machine that listens |
  | an event of the ledger alone, or load figures and times alone | nobody |

  A machine learns of every other event at its next ordinary call, so it goes on calling.
- It takes [the records of sessions](#the-records-of-sessions) that a machine sends, and gives the list of them at `GET /v1/sessions`.
- For these connections a copy of the hub looks at the database: one statement four times a second, and one every 5
  seconds that checks the sign-ins, for all of them together and only while one is open. It does so on one connection to the
  database, however many machines listen, and does not use `LISTEN`, so it does not matter through which copy something came.
  The metrics count these statements as the route `notices`.
- Each machine that listens takes one of the requests that a proxy counts, for as long as it is connected. A proxy that
  limits the requests at once must let in clearly more than one for each machine. It must pass this answer on without buffering it, and may cut a connection that is
  silent for 60 seconds or longer: the hub writes at least every 20 seconds.
- It keeps no data on its machine and can run as several copies. Of each machine that is there a copy keeps in memory what
  that machine last told of itself, so that it need not read and write it anew at each call. It compares this with the database
  at every call, and loses nothing at a restart.
- A copy opens two pools of connections to the database: one for the calls of the machines, and one connection for the notices.
  However many calls wait for the lock of one factory, only one connection waits for it, and the others stay free for
  the health check and the other factories.
- `GET /healthz` says the same as [that of the server](#the-server). It takes the same arguments, and run with none it lists its settings.

## The live rows

Every page of a factory, and every answer to a machine, an AI client or a service, is read from live rows: tables of columns and `jsonb`
that Postgres filters, searches and counts, a page of at most 100 stories at a time. What is next, the menu of every page and the numbers
in the list of factories are worked out at each load from the live rows of the open items. A text or a patch is read from the ledger, by
the number of its event. [Live rows](LIVE.md) says why, and which page reads what.

| Table | One row for | What it holds |
|---|---|---|
| `cloud.live` | a factory | the last event that is worked in, the version of the workflows, what the rules need of the factory as a whole, and since when the rows are filled. `turned` has the event at which an open limit or blocker last became the other, and `turned_to` the event up to which that holds |
| `cloud.live_items` | a story or task | what the list shows, filters and searches, in columns, in `state` what the rules need besides, and in `tale` the way it went, its checks and what the check of the rules needs |
| `cloud.live_events` | an event about a story, a task or a blocker | its number in the ledger, so the events of one story are found without the others |
| `cloud.live_revisions` | a revision of a story | its base, its change and its paths. The patch is in the ledger. An item without a repository has none here, unless its workflow reads paths: its state holds the ID of its revision |
| `cloud.live_schedules` | a schedule | how it stands |
| `cloud.live_sets` | an applied version of the workflows | its source, the event that has it, and the steps that the list draws |
| `cloud.live_troubles` | a trouble | how it stands, and when it ended |
| `cloud.live_values` | a category, a repository or a tag | the newest story that has it, for what the form of a story offers |
| `cloud.live_strays` | a commit that came past the workflows | when it was reached, whether it was seen, and its explanation |
| `cloud.live_sections` | a part of a page, such as `active`, `stories` or `item:ID` for the page of one item | `version`, which rises with each change of what the part shows, `event`, the last event that changed it, and when. A program that reads the row by its key knows whether the part changed |

**When they are written.** In the transaction that stores the event, by the program that stores it, `satelle-hub`. Only the rows that the event touches are written. When the transaction
does not commit, neither the event nor its rows are there. The login of the hub may read, add and change live rows, and not
delete them, but for those of `cloud.live_values`, where a tag that no story has any more goes.

**What a release adds.** The rows of a factory are not made again. `satelle-server` fills what a new release adds in the background, for a
story or task from its row and the events about it, 20 of them in a transaction at most, and the open ones first. Until a row is filled, a page that
shows it works out what is missing for that row alone. A new factory has its rows from its first event.
`satelle-server` also empties the paths that a release before wrote for items without a repository, when it starts and then every hour,
unless their workflow reads paths.

**A factory that was never filled.** Its rows are made from its ledger, in the way of [writing them anew](#the-live-rows) below, but without
anybody starting it. Only its own pages say meanwhile that it is being read, and how many events have been read.

**While copies of the release before run.** They store events without what this release adds. The next event that a copy of this release stores,
or the next load of a page of the factory or of the list of factories, or the next question of an AI client, works in what is missing first, up to 500
events. When more are missing, the pages say from which event on they are behind, and `satelle-server` works in the rest in the background.

**Where the rows of an answer are read.** A machine puts a question with `POST /v1/query?factory=NAME`, and an AI client with
the tool `read`. [Ask the hub](RUN.md#ask-the-hub) says how. The same code answers both. Postgres chooses, sorts and
counts the rows of the first two lines, and sends only those that the answer needs:

| Part | Where its rows are read |
|---|---|
| `stories`, `releases` | `cloud.live_items` |
| `events` | `cloud.events`, and for events about an item `cloud.live_events` first |
| `work` | `cloud.live_items` and `cloud.live_revisions` for the items that are named, and from `cloud.events` the events with the text and the revision |
| `messages` with `where` on `item` | the same, with the events that hold the words |
| `runs` | `cloud.live_items`, of the stories with work under way, or of those that `where` on `item` names |
| `machines` | what the machines last told the hub |
| `item` | the row of the factory in `cloud.live`, the row of the item in `cloud.live_items`, its rows in `cloud.live_revisions` and `cloud.live_events`, from `cloud.events` the events with its texts and patches, and the `cloud.live_sets` that it names with their events |
| `applied` | the row in `cloud.live`, the applied one in `cloud.live_sets`, and the event of that one |
| `workflows` | the row in `cloud.live`, and for each version that is named its row in `cloud.live_sets` and the event of that |
| `items` | `cloud.live_items` and `cloud.live_sets` |
| `status` | `cloud.live`, the open items in `cloud.live_items`, and the ended ones that they name or that ended lately or have an open message, with their `cloud.live_revisions`, `cloud.live_schedules`, `cloud.live_sets`, what the machines last told the hub, single events by their number, and the notes about results that were set aside |
| `record` | the row in `cloud.live`, and one of `cloud.events` for each number |
| `actions`, and `messages` without `where` on `item` | `cloud.live_items` of the open items and of those with an open message, for an AI client only. A machine is refused with status 400, which names the part |

- An answer to a machine has at most 500 rows of a part, 1 MiB of one text and about 4 MiB in all. A question has at most 1 MiB.
- Without `where` on `item` at most 5000 events are looked through, and `stopped_at` says where that ended.
- A machine asks with its sign-in, and gets only the factories that it may join. A key for one factory is refused for each other.
- `named` in `cloud.live` is the event up to which `cloud.live_events` is complete. In a factory that was there before that table,
  `satelle-server` names the events in the background, 500 in a transaction. Until that is done, a
  machine is answered with status 409, and an AI client that the rows are still being filled. The same holds while a copy of the
  release before has stored events that are not named yet.
- For a story whose category or tags were changed after its text, the filling first puts the event of that change into `worded`.
  While `satelle-server` names the events, it puts the event with the text there. No question reads `worded` before that.
- `item`, `applied`, `workflows`, `items`, `status` and `record` are for machines only. An AI client is told that it does not know them.
- The notes about results that were set aside have an index of their own on `cloud.events`. `satelle-server` makes it once, when the
  release that brings it first starts. New events wait while Postgres reads that table once.
- When one story is stopped by an event, a question about another one does not mention it. `behind` in an answer says what is.

**An event that cannot be worked in** is stored all the same. It stops the one story that it is about: `stopped` has the number
of the event, `fault` why, and `program` the version that tried. The list shows that story as it was before, and says since which event
it is behind. All other stories go on. When the event is about no story, or its story has no row, the three columns of
`cloud.live` say so. A `satelle-server` of another version tries again and empties them when it succeeds. To find what is stopped:

```sql
SELECT factory, id, stopped, program, fault FROM cloud.live_items WHERE stopped IS NOT NULL
UNION ALL SELECT factory, '', stopped, program, fault FROM cloud.live WHERE stopped IS NOT NULL;
```

**Writing the live rows of a factory anew.** The owner of the server can have all live rows of one factory written anew from its
ledger. Nothing else does that for a
factory that is filled: no start of a program, no release and no page.

- *When it is of use.* When rows are wrong by a fault that wrote them, and the running release no longer has that fault.
  Also once after the update to the first release whose `satelle status` has the line `not done:`: rows from before do not hold when an
  item last came nearer to its end, and `progress` of the part `status` is wrong until then. `satelle status` of a machine is right without it.
  It is not for a story that is stopped at an event which the running program cannot work in: it stops there again. Nor is it for
  a factory whose first filling has not ended, and the page offers none there. Let all copies of `satelle-server` and `satelle-hub`
  be of one release first, because a program writes only the columns and keys that it knows.
- *How it is started.* The account of `SATELLE_SERVER_OWNER_EMAIL` opens **Settings**, then **Write live rows anew**, which is `/replay` of
  `satelle-server`, and presses **Write anew** at the factory. Everybody else is refused, also whoever has every right in that factory.
- *How its end is seen.* The same page says at the factory which event of how many it has reached, and then when it ended, or when it
  failed and why. Load the page again to see it go on. When the program ended meanwhile, it says that the writing was cut off:
  at once, or after a minute when the program was killed. After a failure or a cut the rows are as they were before. Press the button again: it
  begins at the first event.
- *What goes on meanwhile.* Machines store events and the pages show the rows of before. The events that come are in the new rows too. Only while the
  rows are exchanged, in one transaction at the end, does an event of that factory wait. No other factory is touched. After each part of
  500 events the program rests twice as long as the part took.
- *What it writes.* The new rows are made in tables of their own, `cloud.remade_NUMBER` and `cloud.remade_NUMBER_*`, with the number of the factory. They
  are dropped at the end. Those of a program that was killed stay until the next start for that factory. `cloud.replays` has one row for
  each factory for which it was ever started. The login of the hub has no right to any of these.

**How a column is added.**

1. A new version at the end of `Schema` in `cloud/store/schema.go` adds the column. It may be null and has no default, so Postgres
   does not write the table anew, and the release before goes on writing rows without it.
2. The function that writes the row writes the column as well. Each row has in `written_by` the version of the schema that its writer
   knew. A row with a lower number may lack the column, also when it was filled before and a copy of the release before has written it since.
3. `satelle-server` fills the rows with a lower number in the background, in small batches under the lock of the factory, from the row
   itself or from the events of that one story, and never by a replay of the ledger. The release that adds the first such column
   brings this filler.
4. Until a row is filled, the list works the value out for that row, or shows it as it did before.
5. A column goes in a release after the one that stopped using it.

What only the rules need has no column: it is a key in `state`, by the name of the field in Go. A program changes only the keys that it
knows and leaves all others, so a new key needs no version of the schema. The name of a key is never changed, and never gets
another meaning. A new key is added instead.

## The records of sessions

The server keeps a short record of each session of an agent that a person opened on a machine, when that machine sends one. The page
[Sessions](RUN.md#the-page-sessions) lists them. The list shows what was found and may miss some: a command inside a script is not
seen, and neither is a machine without Satelle.

**What is kept.** One record for a session has:

| Field | What it is |
|---|---|
| `id` | the ID of the session, at most 200 characters |
| `program` | the program of the agent |
| `started`, `last`, `ended` | when it began, when it last did something, and when it ended, which is left out while it is not known |
| `named` | the IDs of the stories, tasks and requests that it named |
| `changes` | each kind of command that counts as a change, with `kind`, `count` and the time of the `last` one |
| `log`, `fingerprint` | the place of the full log on its machine, and its fingerprint |
| `until` | the time until which the record is kept |

`id`, `program`, `started`, `last` and `until` are required. The hub adds the name of the machine and of the person from the sign-in that calls,
so a record has no field for them. There is no field for the text of a prompt, of an answer or of a command, and a record with a
field of another name is refused.

**How it comes.** A machine sends records in `sessions` of `POST /v1/prime`. The answer has in `sessions` one entry for each, with `n`, its
place in the call from 0 on, `id`, `kept`, and `why` when it was refused. A record above 2 KB (2048 bytes) is refused. The rest of
the call is done all the same. What the answer does not name as kept or refused was not taken, so the machine sends it again.
A later record of the same session, which is the same ID of the same program, person and machine, takes the place of the earlier one.
One whose `last` is earlier changes nothing, and is answered as kept.

**Where.** In the table `cloud.session_records`. It is not part of the ledger, so a record can be deleted. The full log stays on its machine and is
never sent. The page Sessions reads the table, and so does `GET /v1/sessions?factory=NAME` at the hub, for a machine that has joined. Both give
at most 100 records at a time. `next` in the answer of the hub is the `after` of the next call. No other page reads them, and a
record that arrives changes no mark of an open page and tells no machine.

**For how long.** Until the time in `until`, which the machine gives by the setting of its factory. From then on it is shown nowhere, and a running
`satelle-server` deletes it within about a minute. While none runs, it stays in the database.

**What it costs.**

- A call of `POST /v1/prime` with records takes one statement more, however many they are. One without records takes none more.
- Each copy of `satelle-server` runs one statement a minute, which deletes what is over.
- A record takes about 1 KB of the database with its indexes. 120 machines with 150 sessions a day, kept for 30 days, are 540,000
  records, which took 567 MB in a measurement, 145 MB of it for indexes.
- A load of the page takes 9 statements and reads at most 101 records, and beside them those whose time ended within the last minute.

The login of the hub may read, add and change these records, and not delete them.

## How the services do

The account of `SATELLE_SERVER_OWNER_EMAIL`, and nobody else, reads at `/logz` of `satelle-server` how each
running copy of `satelle-server` and of `satelle-hub` does. **Settings** leads there for that account.
Whoever is not signed in is led to the sign-in, and everybody else is refused. For each copy the page shows:

- whether it answers, and when it was last heard.
- what its `/healthz` says: name, version, commit, machine, and whether the database answers it.
- its newest 500 log lines, each with its time, its program and its copy.
- the figures that its `GET /metrics` gives. Port 9091 stays private: the page needs no way to it.

What stands behind it:

- Each copy stores this in the database at least every 15 seconds, and a new log line within about a second. No
  machine keeps it. The metrics count this as the route `tell`.
- A copy that was not heard for a minute is shown as not answering, with what it last said. It leaves
  the page 7 days after it was last heard. Until then a copy that was stopped or replaced on purpose is shown too.
- A log line on the page holds no text that could be a secret or the words of a customer: of an error it
  shows only its kind, such as the `SQLSTATE` of the database, and other texts are `(left out)`. The full text is in the
  logs of the provider, which are the standard error of the program.
- When `satelle-server` or the database does not answer, neither does the page, and the logs of the provider are the
  way. They also have the last words of a program that did not start or that crashed.

### Ask by a call

A program or an agent asks `satelle-server` the same without a page and without a token of the provider:

```sh
curl -sS -H "Authorization: Bearer $TOKEN" "https://satelle.example/v1/services?factory=NAME"
```

```json
{"factory": "NAME",
 "copies": [{"name": "satelle-hub", "version": "2.4.1", "commit": "4be1...", "machine": "148e...", "heard": "2026-12-30T09:17:21Z",
   "silent": false, "database": true, "started": "2026-12-30T08:02:11Z", "database_ms": 1.8,
   "errors": [{"route": "GET /v1/head", "shows": "SQLSTATE 57014", "count": 2}]}],
 "hub": {"answers": true, "ms": 3.1},
 "live_rows": {"events_behind": 3, "since": "2026-12-30T09:17:02Z"}}
```

| Field | What it says |
|---|---|
| `copies` | each copy of `satelle-server` and `satelle-hub` that was heard in the last 7 days |
| `name`, `version`, `commit`, `machine` | what `/healthz` of the copy says. `machine` is there only at Fly |
| `started`, `heard`, `silent` | since when it runs, when it was last heard, and whether that is a minute ago or more |
| `database`, `database_ms` | whether its database answers, and how many milliseconds the last answer took |
| `errors` | its errors since its start by kind, each with its number. A kind is the route or the task, and what the log at `/logz` shows of the error. A request that failed with nothing in the log is `status 503` or the like |
| `hub` | whether `satelle-hub` answers `/healthz` at `SATELLE_SERVER_HUB_URL` now, and in how many milliseconds. One that takes longer than 3 seconds is given as `"answers": false`, and so is another program at that address. |
| `live_rows` | by how many events the lists of the factory are behind its ledger, and the time in the first event that is missing |

- **Who may ask:** a machine that is signed in, with its token; [a reader](RUN.md#let-a-check-read-the-pages) and
  [a check](RUN.md#let-a-check-sign-in-with-a-key-pair), with the value of their cookie as `TOKEN` or with the cookie
  itself; a person in the browser; and [an AI client](RUN.md#connect-an-ai-client) with the part `services` of `read`.
  Each needs the right `see` in the factory. Without a sign-in the answer is `401`, and for a factory that the asker
  may not see it is `404`.
- The answer holds no secret, no address, no log line and no text of a story. The log lines stay on `/logz`.
- A copy of a release that does not tell them has no `started`, `database_ms` and `errors`.
- When `satelle-server` or its database does not answer, neither does this call. `/healthz` and the logs of the
  provider remain.
- On a machine that has joined, [`satelle services`](RUN.md#ask-how-the-services-do) makes this call with the sign-in of
  the machine.

## The public pages

`satelle-server` shows `/`, `/install`, `/docs` and `/blog` to everybody, and `/about` leads
to `/`. Who signs in arrives at the page they asked for, or else at the list of factories.
`/robots.txt` and `/sitemap.xml` name them to search engines. They are made once when the server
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

## Mail to the factories

A factory can have an address, and a mail to it becomes a request
([Ask by mail](RUN.md#ask-by-mail)). [Resend](https://resend.com) receives the mail, and the
server takes it over. What the factory [answers](RUN.md#write-with-whoever-asked) goes out through
Resend too, from the same address. [Invitations](RUN.md#invite-people-to-a-factory) go out from
`no-reply@` and the domain of `SATELLE_SERVER_MAIL_DOMAIN`, also for a factory without an address. The server has mail only with all three of these settings.
Without any it says nothing about mail, and with some of them its log names those that are missing.
In both cases there is no page for the mail, and the address of the webhook answers
as one that does not exist.

| Setting | What it is |
|---|---|
| `SATELLE_SERVER_RESEND_KEY` | A key of Resend with full access. One that may only send cannot read mail, or take an address off the list of those that get none. |
| `SATELLE_SERVER_RESEND_WEBHOOK_SECRET` | The signing secret of the webhook. It begins with `whsec_`. |
| `SATELLE_SERVER_MAIL_DOMAIN` | The domain of the addresses, such as `mail.example.com`. |
| `SATELLE_SERVER_RESEND_URL` | Another address of the API of Resend, for a trial. Leave it out otherwise. |

The key reads all mail of its account at Resend, so keep it as you keep the login of the
database. Mail to other domains of the account is not fetched, stored or named in the log.

1. At Resend add the domain, switch receiving on for it, and set the MX record that Resend shows.
   Take a domain or subdomain that receives no other mail. Set the records for sending too, and wait
   until Resend says that the domain is verified: before that no answer goes out.
2. Add a webhook for the events `email.received`, `email.sent`, `email.delivered`,
   `email.delivery_delayed`, `email.bounced`, `email.complained`, `email.failed` and
   `email.suppressed` to `SATELLE_SERVER_BASE_URL` + `/hooks/resend`,
   and copy its signing secret.
3. Give the server the settings and deploy it.
4. Update every machine of a factory, and `satelle-hub`, before somebody
   switches on the address of that factory. An older prime is not given the mail, which waits on
   the server until the machine is updated. An older hub does not hand the answers of a factory to
   the server, and with an older prime they wait.

- A webhook without a valid signature, or older than five minutes, is answered `401`. While
  Resend or the database does not answer, the server answers `503`, and Resend tries again.
- At its start and once an hour the server also asks Resend for what came since it last did so,
  and takes over what it missed. When that fails it tries again after 5 minutes. A mail is taken
  once, however often it comes and however many copies of the server run.
- An answer is sent with a key of its own, so that Resend sends it once, also when the server ends
  in between. While it is not known whether a mail went out, the server asks again with the same key
  every 5 minutes. Resend knows a key for 24 hours, so after 23 hours the server gives up and says so.
- When the quota of the account is reached, all mail that goes out waits until the time that Resend
  names. Resend names none for the quota of a day or a month itself, so without one the server tries
  again after the next midnight in UTC.
- What became of a mail is known only from the webhook. Without its further events a mail stays at
  `sent`, and a bounce stops nothing.
- After a bounce or a complaint Resend sends nothing more to that address for the whole account. A
  factory that says **Send again** takes the address off that list.
- What this cannot bring back: a mail that was deleted at Resend, and one that names the address
  under none of To, Cc and Bcc, such as a forwarded one, because the list of Resend does not say
  for whom it was received. The webhook does say it.

## Files with an answer

People can add pictures and files to an answer or to a message to the orchestrator
([how](RUN.md#what-comes-with-an-answer-a-message-or-a-request)).
Their content is kept in a private bucket at a store that speaks the protocol of S3, such as Tigris, and never in the
database, in the ledger or on the machine of the server. The server offers this only with all four of these settings.
Without any, the forms have no way to add a file, and answers and messages of words work as before. With some
of them it is the same, and the log of the server names those that are missing.

| Setting | What it is |
|---|---|
| `SATELLE_SERVER_ATTACHMENTS_BUCKET` | The name of the bucket. |
| `SATELLE_SERVER_ATTACHMENTS_ENDPOINT` | The address of the store, such as `https://t3.storage.dev`. It must be https. |
| `SATELLE_SERVER_ATTACHMENTS_ACCESS_KEY_ID` | The name of a key that may read, write and delete in this bucket, and nothing else. |
| `SATELLE_SERVER_ATTACHMENTS_SECRET_ACCESS_KEY` | The secret of that key. |

`satelle-hub` gives the files to the machines, and needs all four of these for that:

| Setting | What it is |
|---|---|
| `SATELLE_HUB_ATTACHMENTS_BUCKET` | The name of the same bucket. |
| `SATELLE_HUB_ATTACHMENTS_ENDPOINT` | The address of the same store. |
| `SATELLE_HUB_ATTACHMENTS_ACCESS_KEY_ID` | The name of a key for this bucket. One that may only read is enough. |
| `SATELLE_HUB_ATTACHMENTS_SECRET_ACCESS_KEY` | The secret of that key. |

Without them the hub does all else, and the forms of a factory offer no files. With some of them it is the same, and the log of the hub names those that are missing.

- Keep the bucket private, and give it no public address. Only the two services ask the store. People get a file
  from the server, which checks each time that they may see the story, or that the file came with a request of their own.
  Machines get it from the hub, which checks each time that the machine belongs to the factory.
- One answer or message takes at most 10 files of 10 MiB each. A file waits under `/tmp` until the whole form has
  arrived, and is never held in memory as a whole. At most 4 forms with files arrive at once in a copy of the server, so
  `/tmp` needs up to 400 MiB. One more is answered `503`. When `/tmp` is in memory, these files are too.
- At most 16 people get a file at once, and 32 more wait up to 10 seconds. The pages keep their own turns.
- A proxy must let a request of 102 MiB through, and give it up to 10 minutes.
- When an attachment is [taken away](RUN.md#what-comes-with-an-answer-a-message-or-a-request), its content is deleted from
  the bucket, unless another attachment of the factory still has the same. With a key that may not delete, the content
  stays, the page says so and the server tries again.
- Let the bucket keep no older versions of an object: a deletion would leave them there.
- The files of an answer that was not stored after they were stay in the bucket.

## The keys of checks

A check, such as a test after a deployment, can sign in with a private key and nobody present
([how, and how a key is replaced](RUN.md#let-a-check-sign-in-with-a-key-pair)). It takes both of these settings.
Without any, this way in is closed. With one alone, or with a value that is no public key, the server does not start and
names the setting that is wrong.

| Setting | What it is |
|---|---|
| `SATELLE_SERVER_CHECK_KEYS` | The public halves of the pairs, with a space or a comma between them. Never a private half. |
| `SATELLE_SERVER_CHECK_FACTORY` | The name of the one factory that they open. |

## The two services

Both services work on the same database. `satelle-server` asks the hub for `/healthz` when somebody asks it
[how the services do](#ask-by-a-call), and for nothing else, and the hub never calls the server. Each has connections to
the database and [metrics](#the-network) of its own, so one goes on while the other is slow, restarts
or is debugged. Run each on machines of its own.

| | `satelle-server` | `satelle-hub` |
|---|---|---|
| What it does | Shows people the pages, answers AI clients, carries mail, Slack and GitHub, and signs people and machines in, with the keys and git tokens of machines. Makes and updates the tables. | Does the work of the machines: takes the ledgers, names the prime, keeps the leases, passes on acts, orders and commands, tells machines what there is for them, and gives them files. |
| Its address | `SATELLE_SERVER_BASE_URL` | `SATELLE_HUB_BASE_URL` |
| The database | `SATELLE_SERVER_DATABASE_URL` | `SATELLE_HUB_DATABASE_URL` |
| Files, all four or none | `SATELLE_SERVER_ATTACHMENTS_*` | `SATELLE_HUB_ATTACHMENTS_*`, see [Files with an answer](#files-with-an-answer) |
| Only there | the sign-in, the owner, mail, Slack, GitHub, and the three settings below | |

The server has these settings for the hub:

- `SATELLE_SERVER_HUB_URL` is the address of the hub, which the server tells the
  machines. The server requires it, and it is not the address of the server.
- `SATELLE_SERVER_HUB_LOGIN` and `SATELLE_SERVER_HUB_PASSWORD`, both or neither: the
  server makes that login for the hub at its start and gives it only what the hub
  needs. The hub can also use the login of the server. A hub that starts first says
  in `/healthz` that its database is not ready, and works once the server is done.

### While one of them is away

While `satelle-server` is away:

- There are no pages, and AI clients, mail, Slack and GitHub get no answer.
- No machine signs in anew, and none gets a new key or git token. A machine goes on with the
  git token that it has until that ends. Without a good one it asks again for 2 minutes before the call of git
  fails, see [Without a git token](RUN.md#without-a-git-token). The finished work of a step that cannot be pushed
  without one [waits on its machine](RUN.md#without-a-git-token). No machine learns of another address of the hub.
- The machines go on: the prime stays, leases are renewed, events are
  taken and files are given. The pages show what came meanwhile soon after the server is back.

While `satelle-hub` is away:

- The pages, the sign-in and `/healthz` of the server are answered as before. They show what
  came last, and that no machine is heard.
- What people send waits for the prime. Once the time of the prime has ended, the forms offer no files.
- The machines do what [When the hub does not answer](RUN.md#when-the-hub-does-not-answer) says.

### From one service to two

A release before this one could do the work of the hub too. This one cannot, so the machines move while the release before still
runs. In this order no machine signs in again, and no factory stops:

1. Give the server that runs `SATELLE_SERVER_HUB_LOGIN` and `SATELLE_SERVER_HUB_PASSWORD`, and start it again.
   [Start the hub](#run-the-hub) from the same release as that server, with its settings, those for files too, and wait until
   its `/healthz` answers `200`. Until all have moved both answer machines, and the database decides which machine is prime.
2. Update satelle on every machine.
3. Set `SATELLE_SERVER_HUB_URL` on the server that runs, and start it again. The machines move as said below.
4. Look at `satelle_requests_total` in the metrics of the server, for the route `POST /v1/prime`. While it
   grows, a machine has not moved. Wait until it no longer grows.
5. Only then deploy this release, first to the server and then to the hub.

The server then refuses the work of a machine that was not updated, and the log of its `satelle serve` names the address of the hub.
What that machine has done stays in its own ledger. One that works alone for its factory goes on, and its events wait. One of
several starts nothing new. Once satelle is updated there, the machine goes on at the hub with the same sign-in, and
sends its events.

Machines take the address that the server names with the same sign-in and without a restart:

- A machine whose `satelle serve` runs for a joined factory asks once a minute, and
  works at the new address within 2 minutes.
- Where serve does not run, a command that calls the server for the factory, such as
  `satelle join`, asks first and works at the address that is named.
- A machine whose hub does not answer asks the server at once.
- When the server does not answer, or does not know the question, the machine stays
  where it is.
- An address that is neither https nor a loopback address is not taken, and the machine
  says so.

A machine that was off while the others moved does the same: it works at the hub within 2 minutes after its `satelle serve`
starts.

## The images

| Image | Program built by | Setting for its own address |
|---|---|---|
| `satelle-2-server:<commit>` | `scripts/build-satelle-server.sh` | `SATELLE_SERVER_BASE_URL` |
| `satelle-2-hub:<commit>` | `scripts/build-satelle-hub.sh` | `SATELLE_HUB_BASE_URL` |
| `satelle-2-worker:<commit>` | `cmd/dist`, as the release publishes it | none |

- `images.toml` names all that the images hold and how each starts: the packages, files,
  folders, account, program, user, environment, ports and labels. `cmd/images` makes the
  archives from it, without docker and without the rights of root. It runs nothing of an image.
- The server and the hub are each a static binary in an image that is empty otherwise, run as
  `10001:10001`. Both also hold the CA roots of Debian's package `ca-certificates`, and the
  server an empty `/tmp`. None declares a volume.
- The worker's image is Debian with git, the CA roots, `ps`, `tini`, `xz` and the
  released `satelle`, run as `10001:10001`. It holds no agent program, tool, factory
  or secret.
- The packages are the newest that Debian has when the image is built. Debian's signature
  and each sha256 are checked. A package whose install script nobody has looked at, so that
  `scripts` in `images.toml` does not name it, stops the build.
- `scripts/release/build.sh` builds the three, each as the archive that
  `release.json` names, with its digest. The worker's is published as
  `ghcr.io/orbelle/satelle-2-worker`.
- `satelle-hub.version` in `.version` holds `MAJOR.MINOR` for all of them. Each is
  stamped with the version and the commit it is built from
  ([Version numbering](RUN.md#version-numbering)): `VERSION` and `COMMIT` in the
  environment of its build script name them, and without one it is read from the Git
  history of the checkout. `satelle-server version` and `satelle-hub version` print both.

## The network

- The server starts with `--behind-proxy --addr private:8080
  --metrics-addr private:9091`. `private` is each private address of the machine.
  It listens in plain HTTP, so only a proxy that ends HTTPS may reach port 8080. A
  request without one `X-Forwarded-Proto: https` header is answered `403`, except
  `/healthz`. A hub starts in the same way.
- `GET /metrics` on port 9091 gives, for each route, its requests, time and errors
  and what it asked of the database, in the text format of Prometheus. Keep that
  port private. The label `kind` tells apart who asked:

  | Kind | What it counts |
  |---|---|
  | `page` | the pages of people, their sign-in, `/github/connected`, and the route `look` |
  | `machine` | everything under `/v1/`. At the hub these are the calls of the machines, and the route `notices`. At the server they are the sign-in, the keys, the git tokens and the other calls that it answers itself, and the calls for the work of a machine that it refuses |
  | `mcp` | AI clients: `/mcp`, `/oauth/` and `/.well-known/oauth-*` |
  | `public` | the public pages, `/robots.txt`, `/sitemap.xml` and `/blog/feed.xml`, and `/about` |
  | `slack` | `/slack/events`, `/slack/connected`, and the task `carry` that works off what came and what is to be posted |
  | `service` | `/healthz`, `/hooks/resend`, `/hooks/github`, an address that does not exist, the redirects from [a former address](#another-address), the answers for [version 1](#an-address-that-was-version-1), and the task `tell` with which a copy stores [how it does](#how-the-services-do) |

- On `SIGINT` or `SIGTERM` the server takes no new request and lets those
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

## Slack

Members of a factory can [ask it in Slack](RUN.md#ask-a-factory-in-slack). The server needs an
app of its own at Slack for that, one for all its factories. Without one it works as before and
shows nothing of Slack.

At <https://api.slack.com/apps>:

1. Create an app from scratch, in a workspace that you administer.
2. Under **OAuth & Permissions** add the redirect address `SATELLE_SERVER_BASE_URL`
   + `/slack/connected`, and these **Bot Token Scopes**. Add no **User Token Scopes**, and leave
   token rotation off: the server does not renew a key.

   | Scope | Why |
   |---|---|
   | `channels:history` | Slack sends the messages of a public channel only with it. It is also how the server looks whether an answer is there before it posts it again. |
   | `groups:history` | The same for a private channel. |
   | `chat:write` | Post the answers into the thread. |
   | `users:read` | Read who wrote a message: whether they are a person of this workspace, and whether their address is confirmed. |
   | `users:read.email` | Read that address, by which the member is found. |
   | `channels:read` | Check that the app is in the channel that somebody names, and read its name. |
   | `groups:read` | The same for a private channel. |

3. Copy from **Basic Information** into the secrets of the server, all three or none:

   | Setting | What it is |
   |---|---|
   | `SATELLE_SERVER_SLACK_CLIENT_ID` | the **Client ID** |
   | `SATELLE_SERVER_SLACK_CLIENT_SECRET` | the **Client Secret** |
   | `SATELLE_SERVER_SLACK_SIGNING_SECRET` | the **Signing Secret** |

4. Deploy the server. Slack asks the next address at once, so the server must answer there first.
5. Under **Event Subscriptions** switch the events on, with the request address
   `SATELLE_SERVER_BASE_URL` + `/slack/events`, and subscribe to the **bot events**
   `message.channels` and `message.groups`. No other event is needed.
6. When a factory is to use another workspace than the one where the app was made, switch on
   public distribution under **Manage Distribution**.

Then whoever has the right `manage` connects the workspace on the page of the factory.

- A proxy must pass `/slack/` on, with the body and the headers `X-Slack-Signature` and
  `X-Slack-Request-Timestamp` unchanged. What Slack has not signed, or signed more than 5
  minutes ago, is answered `401`. The clock of the server must be right for that.
- The server keeps what came in the database and answers Slack at once. Slack sends a message
  again a few times when the server does not answer, and it is taken once. What is written while
  the server is away for longer than that is lost: the person writes it again.
- The key of each workspace is in the database, encrypted with a key made from the client secret.
  No page, log or ledger holds it. After a new client secret each factory
  connects its workspace again, and the page says so.
- The messages that name the app, and those in the threads of requests, are kept until they are
  worked off, and what was taken is then in the request. Of the message itself the number and who
  wrote it stay for 7 days, so that none is taken twice. Other messages of the channel are not
  kept.
- `SATELLE_SERVER_SLACK_URL` is the address of Slack. Without it that is `https://slack.com`, which
  is right for every workspace.

## GitHub

A factory can be [connected to GitHub](RUN.md#connect-a-factory-to-github), to say which
repositories belong to it, and labelled issues of those become its requests. The server needs a
GitHub App for that, one for all its factories. It is the App that version 1 uses as well, until that
is retired. Without its settings the server works as before and shows nothing of GitHub.

In the settings of the App at GitHub:

1. Under **Callback URL** add `SATELLE_SERVER_BASE_URL` + `/github/connected`. An App can have
   several, so leave those of version 1 in place.
2. The page needs one of the **Repository permissions**: **Metadata**, read-only, with which it lists the
   names of the repositories. The [tokens for machines](RUN.md#connect-a-factory-to-github) also need
   **Contents**, **Pull requests**, **Commit statuses** and **Actions**, each read and write. Without
   Contents the page works, and no machine gets a token. Without one of the other three the tokens lack
   that right, and git works with them all the same. Actions is for the scripts of a factory that start
   workflows at GitHub and read their runs, as when a release is published. Without it all works but
   that. The App does not need **Workflows**, which changes the files under `.github/workflows`: the
   server never asks for it. For the issues it needs **Issues**, read-only, without which
   GitHub does not send their events. When a permission is added later, each organisation that
   installed the App must accept it at GitHub. It needs no permission of an organisation or an
   account. Leave those that the App has already as they are.
3. For the issues set the webhook, and switch it on:
   - The **Webhook URL** is `SATELLE_SERVER_BASE_URL` + `/hooks/github`, with the content type
     `application/json`.
   - The **Webhook secret** is a long random text of your own. Put the same text into the secrets of
     the server as `SATELLE_SERVER_GITHUB_WEBHOOK_SECRET`.
   - Under **Subscribe to events** tick **Issues**. The server ignores every other event.

   An App has one webhook address and one secret. While version 1 is in use its reviews need them, so
   leave them as they are until it is retired. Without the setting `/hooks/github` answers as an address
   that does not exist, the page GitHub says that issues do not come in yet, and connecting works.
4. For organisations other than the one that owns the App, it must be installable on any account.
5. Make a client secret and a private key, and put these into the secrets of the server, all five
   or none:

   | Setting | What it is |
   |---|---|
   | `SATELLE_SERVER_GITHUB_APP_ID` | the **App ID**, a number |
   | `SATELLE_SERVER_GITHUB_APP_SLUG` | the name of the App in its address, `github.com/apps/SLUG` |
   | `SATELLE_SERVER_GITHUB_APP_CLIENT_ID` | the **Client ID** |
   | `SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET` | the client secret |
   | `SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY` | the private key: the whole text of the `.pem` file, with its line breaks |

Then whoever has the right `manage` connects the factory on its page.

- A proxy must pass `/github/` on, and `/hooks/github` with its body and the header
  `X-Hub-Signature-256` unchanged. An event without a valid signature is answered `401`.
- GitHub does not send an event again by itself. One that failed is in the settings of the App under
  **Advanced**, where it can be sent again. Or put the label on the issue again. The server answers `502`
  when GitHub did not say whether whoever put the label on may write to the repository.
- The clock of the server must be right: GitHub refuses what the App signs with a wrong time, and
  the page then says that GitHub does not answer. The log names what failed, with the status.
- The server uses the sign-in of a person once, to ask which installations they reach, and keeps no
  token of theirs. What they reach is kept for 10 minutes, for the browser in which they began.
- To list the repositories, and to ask whether an account may write to one, the server takes a token of
  the installation that may read metadata only.
  It does not keep it, and gives it to no machine. A machine that asks for a git token gets another
  one, which the server gives out and does not keep. No page, log or ledger holds a key or a secret of the App.
- `SATELLE_SERVER_GITHUB_URL` and `SATELLE_SERVER_GITHUB_API_URL` are the addresses of GitHub and
  of its API. Without them they are `https://github.com` and `https://api.github.com`.
