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
    satelle hub init URL [--ca FILE]           # sign-in hub awaiting its owner, no local ledger: start it blank
    satelle hub join URL --token-file FILE [--ca FILE]  # principal token; private machine settings
    satelle login [URL] [--no-browser] [--ca FILE]  # hosted hub sign-in; the bearer stays in hubs.toml
    satelle login [URL] --device [--as PRINCIPAL]   # the browser is elsewhere: approve a code at <base>/device
    satelle logout [URL] [--as PRINCIPAL]          # revoke the grant at the hub, delete that hubs.toml entry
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

A hosted hub (satelle-dev) takes sign-in instead of token files: satelle login URL opens the browser, stores
the credential in $XDG_CONFIG_HOME/satelle/hubs.toml (mode 0600) and, in a control checkout not yet joined,
joins it with auth = "login" in hub.local.toml and no token file. The bearer is, in order: SATELLE_TOKEN_FILE,
the sign-in credential, then hub.local.toml's token file. Access tokens last 1h: on a 401 the CLI refreshes once
under a lock on hubs.toml.lock (refresh tokens rotate and lapse after 30 days unused) and retries. On an empty volume satelle-dev awaits its owner: the
first verified sign-in with SATELLE_DEV_OWNER_EMAIL binds SATELLE_DEV_OWNER_PRINCIPAL, every /v1 route but seed
and init answers 503 awaiting owner, and login stores the credential without joining. The owner then runs
satelle hub seed URL (a local ledger they own) or satelle hub init URL (none), which joins the checkout. There is
no seed token.

A machine whose browser is elsewhere (a build box, or your home machine while you sit at another) runs
satelle login URL --device [--as PRINCIPAL]: it prints its host label, a code and <base>/device; a person signs
in at that page in any browser, enters the code and approves. A person approves only their own principal (no
--as); only an owner approves an agent principal; nobody approves another person. The device grant is the
hubs.toml entry of kind device for that principal, beside any other entry on the machine.

A colleague joins by invitation: the owner runs satelle hub invite PRINCIPAL --person --roles R,..., which records
the principal and roles on the ledger and prints a one-time code (valid 7 days, stored only as a digest) and
<base>/invite. The colleague signs in with their own account, either with satelle login URL --invite CODE or by
entering the code at <base>/invite; the code never travels in a URL. One account binds to one principal per
factory; a code for an account or principal already bound is refused (409) and stays unspent. satelle hub
members rm PRINCIPAL removes a binding and revokes its grants at once; the principal stays on the ledger.

Only the hub writes. A joined checkout sends every write to the hub over /v1, and the local store refuses a
write beside a replica, or where hub.local.toml names a hub ("joined replica"). The replica is a verified copy:
rewriting its events or snapshot, even with recomputed hashes, changes nothing at the hub, and the next pull
finds the chain, or the hub's integrity digest at the same head, differs and quarantines the replica; commands
are refused until a person runs satelle pull --reset. satelle-dev keeps the ledger in Postgres: only satelle-dev
holds the database role, it reads SATELLE_DEV_DATABASE_URL from its environment alone, and no /v1 reply, log
line or error carries it. A local file hub is honoured, not enforced: state.json is as writable as the OS user's
other files, and a rewrite with a recomputed integrity digest is accepted. satelle doctor says which applies:
"transitions attributable, not enforced: the ledger is writable by the agents' OS user" while sessions run as the
user that owns runtime/ (today, the user satelle serve runs as), and "transitions enforced" only with the hub
elsewhere and sessions run as a separate OS user.

DIAGNOSTICS: use HTTPS; --behind-proxy requires a private listener and TLS termination upstream. If unreachable, read locally and retry writes after checking sync.
On divergence, inspect runtime/replica/QUARANTINED. A person can run satelle pull --reset to archive
the replica and outbox, never merge them. See docs/HOSTING.md for setup and recovery.
