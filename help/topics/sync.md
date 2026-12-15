One hub writes the ledger; machines read a verified replica.

MECHANISM

Every factory has exactly one hub: satelle serve on the factory host, or satelle.dev. On a single machine with no
hub named, the CLI opens .satelle/runtime/ directly and is its own hub. Every write (story new, claim, push,
present, apply, ...) is one transaction at the hub. Each event records actor, actor kind (person, agent or
satelle), session, host and time and is hash-chained: hash = sha256(prev || canonical JSON). The hub has an ID
(hub_<16 hex>) minted at init; a replica of another hub, or one whose chain disagrees, is quarantined, never merged.

FORMAT

    hub = "https://factory-host.lan:7443"     # satelle.toml; omit on a single machine
    # .satelle/hub.local.toml (machine-local): token_file = "~/.config/satelle/tokens/<factory>"
    satelle status --json                      # includes ledger {schema, hub_id, seq, head}

EXAMPLE

    satelle status --json | jq .ledger

DIAGNOSTICS: a tampered event (actor, kind, chain) makes every reader refuse the ledger.

STATUS IN THIS BUILD: the local ledger and its hash chain are built; serve, pull and replicas arrive later.
