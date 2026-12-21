One hub writes the ledger; machines read a verified replica.

MECHANISM

Every factory has exactly one hub: satelle hub serve on the factory host. On a single machine with no
hub named, the CLI opens .satelle/runtime/ directly and is its own hub. Every write (story new, claim, push,
present, apply, ...) is one transaction at the hub. Each event records actor, actor kind (person, agent or
satelle), session, host and time and is hash-chained: hash = sha256(prev || canonical JSON). The hub has an ID
(hub_<16 hex>) minted at init; a replica of another hub, or one whose chain disagrees, is quarantined, never merged.

FORMAT

    satelle hub serve --addr HOST:PORT --data DIR (--tls-cert CERT --tls-key KEY | --behind-proxy)
    satelle hub token add PRINCIPAL | rm ID | ls   # person owner, one per machine
    satelle hub seed URL --token-file FILE [--ca FILE]  # deployment secret; retires the local writer
    satelle hub seed URL [--ca FILE]           # sign-in hub awaiting its owner: the login credential, no token files
    satelle hub seed URL --check [--ca FILE]   # report every precondition of the seed, with the repair; changes nothing
    satelle hub seed URL --replace-blank       # the bound owner seeds over a hub whose ledger holds only its init events
    satelle hub seed URL --replace-unseeded    # the bound owner seeds over a hub never seeded that holds only people's events
    satelle hub unseed --restore               # the hub retires the factory (hub.retired), then the local writer returns
    satelle hub init URL [--ca FILE]           # sign-in hub awaiting its owner, no local ledger: start it blank
    satelle hub join URL --token-file FILE [--ca FILE]  # principal token; private machine settings
    satelle login [URL] [--no-browser] [--ca FILE]  # hosted hub sign-in; the bearer stays in hubs.toml
    satelle login [URL] --device [--as PRINCIPAL]   # the browser is elsewhere: approve a code at <base>/device
    satelle logout [URL]                       # revoke the grant at the hub, delete that hubs.toml entry
    satelle whoami                             # hub URL, principal, kind and roles
    satelle hub grants ls | rm ID              # sign-in grants (owner: all; a person: their own)
    satelle hub invite PRINCIPAL --person --roles R,...  # owner: a one-time code for a colleague
    satelle login [URL] --invite CODE          # sign in with your own account and join as the invited principal
    satelle hub members ls | rm PRINCIPAL      # owner: account bindings; rm revokes that member's grants
    satelle sync                               # pull now, replay pending observations
    satelle status --json                      # hub.ok, hub.age_ms and ledger {schema, hub_id, seq, head}

EXAMPLE

    satelle hub join https://factory-host.lan:7443 --token-file /private/owner.token
    satelle sync
    satelle story list

A hosted hub (satelle-server) takes sign-in instead of token files: satelle login URL opens the browser, stores
the credential in $XDG_CONFIG_HOME/satelle/hubs.toml (mode 0600) and, in a control checkout not yet joined,
joins it with auth = "login" in hub.local.toml and no token file. The bearer is, in order: SATELLE_TOKEN_FILE,
the sign-in credential, then hub.local.toml's token file. Access tokens last 1h: on a 401 the CLI refreshes once
under a lock on hubs.toml.lock (refresh tokens rotate and lapse after 30 days unused) and retries. On an empty volume satelle-server awaits its owner: the
first verified sign-in with SATELLE_SERVER_OWNER_EMAIL binds SATELLE_SERVER_OWNER_PRINCIPAL, every /v1 route but seed
and init answers 503 awaiting owner, and login stores the credential without joining. The owner then runs
satelle hub seed URL (a local ledger they own) or satelle hub init URL (none), which joins the checkout. There is
no seed token.

Before a seed, satelle hub seed URL --check reports each precondition (SPEC 22.1) as met, NOT MET or advisory,
with its repair: the hub's protocol, commands and features; where it keeps the ledger and blobs; whether it awaits
its owner, holds a blank ledger, holds unseeded work or holds work; serve stopped and drained; no live lease, no candidate between merge
and land, no queued gate run and an empty outbox; chain and store integrity; the owner, driver and agent
principals; the applied revision on origin; the seed size against 1 GiB; that .satelle/runtime.local.bak is
Git-ignored; and, as an advisory, host paths in substrate. It exits 0 only when all are met. A hub claimed blank
with satelle hub init accepts satelle hub seed URL --replace-blank from its bound owner's sign-in: it archives the
blank ledger (a Postgres hub marks its factory row archived; a volume moves authority/ aside to archived-HUB-SEQ),
accepts the seed (with a blob bucket, its blobs go to the bucket, indexed under the seeded factory) and records
hub.seeded naming the archived head and the seeding principal, its grant kind (person or device) and host label. Any other event, or any blob already at the hub, refuses it with 409 naming it; another principal, a lease credential or a device grant that does not meet the rule below gets 403. A hub never seeded whose ledger holds,
beyond its init events, only events people recorded (stories raised, revised, tagged, confirmed, closed or
cancelled, principals and tokens added, priorities set) and no blob but those its stories attach reports its state
as "unseeded work", naming its count of events and stories. Its bound owner seeds over it with satelle hub seed URL
--replace-unseeded: the hub archives that ledger as --replace-blank does, keeping its stories and their blobs, and
hub.seeded names the archived head and lists its stories (archived_stories). With --check, --replace-unseeded
reports that hub ledger as met and lists the stories it will archive. A driver, lease, session, gate or train
event, any event recorded by an agent (judged by the kind it was recorded under), a blob no story attaches, or a hub
already seeded refuses it with 409 naming the first such event or blob; a hub a seed imported directly (it keeps
the marker authority/SEEDED) counts as seeded, even when its ledger holds only its init events, so GET /v1/hub
reports it as work and --replace-blank refuses it too. Credentials are refused as for --replace-blank, and GET /v1/hub without
a credential names only the state, never the events or stories. Every seed first copies .satelle/runtime/ to
.satelle/runtime.local.bak and prints its head. While the hub has recorded nothing after the seeded head but
hub.seeded, satelle hub unseed --restore asks the hub to record hub.retired naming this host (it then refuses every
later write for the factory) and only after that answer restores runtime/ from the backup, keeps the joined
replica in runtime/unseeded-replica and removes hub.local.toml. Without an answer nothing local changes; run it
again. Once the hub has retired the factory to one host, a restore on any other host is refused.

A machine whose browser is elsewhere (a build box, or your home machine while you sit at another) runs
satelle login URL --device [--as PRINCIPAL]: it prints its host label, a code and <base>/device; a person signs
in at that page in any browser, enters the code and approves. A person approves only their own principal (no
--as); only an owner approves an agent principal; nobody approves another person. The device grant is a
hubs.toml entry of kind device. A host holds one sign-in for each hub: a new sign-in, of either kind, replaces it.

A person may seed from a machine signed in by their own device grant: satelle hub seed URL (and --replace-blank or
--replace-unseeded) accepts the owner's device grant as the owner's credential when the owner's own account approved it at /device for
their own principal within 1h of a fresh sign-in, and the seed runs within 1h of that approval. satelle hub seed URL
--check then reports owner principal as met, naming the device grant, its host and its approval time. A device grant
for an agent principal, approved by another account, approved more than 1h after the sign-in or older than 1h is
refused, naming why and the repair: sign in as the owner, or approve a new device grant and seed within the hour.

A colleague joins by invitation: the owner runs satelle hub invite PRINCIPAL --person --roles R,..., which records
the principal and roles on the ledger and prints a one-time code (valid 7 days, stored only as a digest) and
<base>/invite. The colleague signs in with their own account, either with satelle login URL --invite CODE or by
entering the code at <base>/invite; the code never travels in a URL. One account binds to one principal per
factory; a code for an account or principal already bound is refused (409) and stays unspent. satelle hub
members rm PRINCIPAL removes a binding and revokes its grants at once; the principal stays on the ledger.

Only the hub writes. A joined checkout sends every write to the hub over /v1, and the local store refuses a
write beside a replica, or where hub.local.toml names a hub ("joined replica"). The replica is a verified copy:
rewriting its replica.db, even with recomputed hashes, changes nothing at the hub, and the next pull
finds the chain, or the hub's integrity digest at the same head, differs and quarantines the replica; commands
are refused until a person runs satelle pull --reset. satelle-server keeps the ledger in Postgres: only satelle-server
holds the database role, it reads SATELLE_SERVER_DATABASE_URL from its environment alone, and no /v1 reply, log
line or error carries it. A local file hub is honoured, not enforced: state.json is as writable as the OS user's
other files, and a rewrite with a recomputed integrity digest is accepted. satelle doctor says which applies:
"transitions attributable, not enforced: the ledger is writable by the agents' OS user" while sessions run as the
user that owns runtime/ (today, the user satelle serve runs as), and "transitions enforced" only with the hub
elsewhere and sessions run as a separate OS user.

COST

A replica pulls only when its hub's head moves. A lease renewal, a session's or the driver's, moves no head: the hub
keeps each lease's expiry as a row it updates in place and sends the current expiries with every reply (expiries),
which a replica and satelle status show over the last fold. The lapse of a lease, or the claim that takes it over, is
the one event that records it, with the time it was last renewed. satelle tui and a joined satelle serve each hold one
long poll on the hub (GET /v1/events?after=HEAD&wait=25&fold=changes) and apply its reply without a second request: the
new events, the header, the manifest entry and the item or stub of each item the commits changed (those the events name
and any other a commit changed), the IDs of the active set and the pinned events. The hub knows what changed from each
head it has loaded since it started, so a follower at a head the hub never held (one behind a hub restart) reads the
whole active fold. The replica rebuilds the hub's active fold from what it holds and verifies it against the hub's
seal, so a commit costs what it changed and not the size of the ledger; the hub encodes a head's changes once for
every follower waiting on it. A replica that cannot apply them (it holds an item only as its stub that is active
again, or the seal does not match) reads the whole active fold (fold=active) instead, as does a join, and a hub that
does not know fold=changes is asked for fold=active. A joined serve sweeps its stories and trains when that reply holds new events or when a deadline it
holds falls due (a lease it waits on lapsing, a driver wait's retry, an agent's cooling ending, a select's max_wait, a
gate's time limit, an overdue upgrade); it pulls on no timer, and --interval is the hub host's own sweep. Its claims,
lease renewals and driver acts are hub commands, and the sessions it launches act with lease credentials. It records
itself at the hub as host = in hub.local.toml, else as the machine's hostname, and judges every lease by the hub's
clock, which each hub reply carries (now). A command waits 10s for each hub answer, or the duration hub.local.toml
names as timeout = (timeout = "1m" on a host too busy to answer in 10s). When the hub does not answer, the poll is retried after 1s,
doubling to 30s, and the serve prints the replica's age once per outage; commands are still refused until the hub
takes them. An unreachable hub (no answer, or 503 awaiting owner) stops new work, not running work: the serve logs
"hub unreachable since T" once, claims nothing, runs no gate and queues no command, and asks again after 5s, doubling
to 60s; satelle status shows the hub unreachable since T. Running sessions keep running and their leases are renewed
when it answers. A session whose cached lease expiry passes during the outage is stopped through its launcher at that
expiry and its worktree kept; when the hub answers its unpushed commits are kept as orphan/<id>-<epoch> and named in
the next dispatch's context. Gate results finished during the outage are sent when it answers and accepted only if
the driver epoch and the item's presentation are unchanged; otherwise they are discarded and the gate runs again.
Hook observations and the driver's host reports go to the outbox on disk, and the host sends them at most once per
interval (30s) as one batch of up to 500 in the order they were made: host.batch (command set 8) when it holds a host
report, observe.batch (command set 4) when it holds only observations, one at a time to an older hub. An unchanged
host report is buffered once per report interval. A batch the hub did not answer stays on disk and is sent again
when it answers; the hub applies an observation once by its ID and a host report once by its sequence. A lease
renewal and every other command fenced on an epoch is sent at once, never held for the batch. A 401 refreshes the
credential once and retries; a 403 to the serve's own read stops serve (its role or grant was revoked); a 409 fenced
on a driver-lease command makes it a standby. Reads pull on demand when the replica is older than 2s.

A stopped factory says so. When no hub command has succeeded for 2 minutes, the driver lost and re-claimed its
lease 3 or more times in 10 minutes, or a session was stopped at its cached lease expiry, satelle status, satelle tui
and the factory page show a red FACTORY STOPPED banner (flashing in the TUI and on the page) with the reason, since
when, and the sessions, reviews and trains stopped. After 5 minutes of one stopped spell the driver raises one action
request to the owner, on the first declared request policy of mode person for role owner, with the hub latency,
lease churn and stopped sessions as evidence. Once the condition has been clear for 2 minutes the banner goes and the
spell's start, end and cause are recorded once (andon.factory_stopped). A hub whose median answer over a minute is
over 2s, yet within the client timeout, shows as "hub slow" in amber with the median, never "hub ok".

A join streams the hub's events from 0 in pages of 1,000 (GET /v1/events), verifying each link as it arrives, and
takes the fold on the last page; GET /v1/snapshot serves only reads with --hub and story list --all. The hub writes
a snapshot from the state it holds as it sends it, and sends at most two at once: a third is answered 503 with
Retry-After, and satelle sends it again after that wait, doubling it up to 8s, for up to a minute. A story list on a
replica checked within its 2s read budget reads the replica and sends the hub nothing. This build speaks /v1 protocol 3. A
protocol 3 hub still serves a protocol 1 satelle, with the full fold sealed for it with seal 1, and refuses a protocol 2
satelle, which reads seal 2 only, naming the release that reads seal 3 and the upgrade (satelle update).

The seal binds the state beside the events to the chain head. Seal 3, which this build writes, keeps each item's
manifest entry (its item and stub digests) in one of 4,096 leaves chosen by the FNV-1a hash of its ID, digests each
leaf (its entries' lines in ID order), each group of 64 leaves and then the head hash, the header and the 64 group
digests. A commit re-digests only the leaves of the items it changed and their groups, so sealing a commit costs the
same at 800 items and at 20,000. The seal is a function of the head and the state, as seal 2 was, so a replica, a
hosted store and satelle doctor verify it from the state at a checkpoint or by folding from genesis. A ledger sealed
with seal 2 is read and verified under seal 2 until a seal 3 build first commits to it: that commit records store.seal
{"seal":3} as its first event and seals its state with seal 3.

A replica is runtime/replica/replica.db, a SQLite database holding the active set in full (every item not done or
cancelled, the last landed candidates and the items they name, with their events), a stub of every other item (ID,
kind, station, title, done or cancelled), the pinned events the driver's rules read across items, and one chain index
row (sequence, hash, operation, item, actor, time) for every event it verified. A pull of k events adds k index rows,
the held bodies, the changed items and the head in one transaction, compacting every item that left the active set to
its stub; a crash loads at the old head or the new one. An item re-entering the active set is fetched with GET
/v1/items/ID and its events verified against the index before the pull is published. A read checks the checkpoint
(the seal over header and manifest, the last index row against the head, each item against the manifest) and hashes
no event; satelle doctor --replica re-hashes every held event and compares the index with the hub. A protocol 1
replica (events.jsonl, snapshot.json) is verified in full, written to replica.db and pulled on the first open by this
build, and only then are its files removed.

Cost per factory, measured on a ledger the size of this factory's (6,400 events, 5.7 MB of events, a 603 KB fold;
replica/testdata/ledger.json.gz, TestAC5CostPerCommitOfASizedFactory and TestAC4IdleHubsCostThreeLongPollsAMinuteAndNoWrites):

    requests per idle minute   2.4 per long poll (one every 25s), at most 3; a serve and a tui: 4.8. No replica file written.
    bytes per commit           received: the new events and one fold (one ~590-byte event: 604 KB);
                               written: the index rows, held bodies and changed items of the new events and the
                               head row (about 34 KB), never the 5.7 MB history
    CPU per pull               about 90 ms on one core at the replica, of which about 45 ms loads its checkpoint;
                               none while the head stands still

DIAGNOSTICS: use HTTPS; --behind-proxy requires a private listener and TLS termination upstream. If unreachable, read locally and retry writes after checking sync.
On divergence, inspect runtime/replica/QUARANTINED. A person can run satelle pull --reset to archive
the replica and outbox, never merge them. See docs/HOSTING.md for setup and recovery.
