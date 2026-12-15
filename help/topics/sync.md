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
    satelle hub join URL --token-file FILE [--ca FILE]  # principal token; private machine settings
    satelle sync                               # pull now, replay pending observations
    satelle status --json                      # hub.ok, hub.age_ms and ledger {schema, hub_id, seq, head}

EXAMPLE

    satelle hub join https://factory-host.lan:7443 --token-file /private/owner.token
    satelle sync
    satelle story list

DIAGNOSTICS: use HTTPS; --behind-proxy requires a private listener and TLS termination upstream. If unreachable, read locally and retry writes after checking sync.
On divergence, inspect runtime/replica/QUARANTINED. A person can run satelle pull --reset to archive
the replica and outbox, never merge them. See docs/HOSTING.md for setup and recovery.
