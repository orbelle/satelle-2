Every command, grouped; global flags go before the command.

    satelle [global flags] COMMAND [command flags]
    global flags: -dir PATH (explicit ledger directory), -root DIR (find the factory from DIR instead of the
    working directory), -actor NAME (principal; default: the one mapped to your OS user), -server URL for v2.1.
    A command finds its factory from the control checkout, a story worktree, or a member checkout (or any
    directory under one) that a control checkout on this host lists in members.local.toml; status and tui
    then name the member after the factory. A checkout two control checkouts list is refused: name one with -root. --hub URL [--token-file PATH] reads a hub directly, for status
    and tui only, given before or after the command; without --token-file it reads with the credential
    satelle login URL saved (-actor picks one of several). An agent session (SATELLE_PRINCIPAL,
    SATELLE_AGENT, CLAUDECODE, GEMINI_CLI, GROK_SESSION_ID or AI_AGENT set) runs a guarded command, ask, fault, classify or
    open as its own agent principal, never as the OS user's person: the holder of the live lease that
    SATELLE_ITEM and SATELLE_EPOCH name (under a launch with no epoch, SATELLE_PRINCIPAL). Outside every item lease it is an orchestrator session the hub
    issues on the sign-in of a person with role operator or owner, whatever SATELLE_PRINCIPAL or
    SATELLE_ROLE says; with no such person signed in it is refused, naming satelle login. A stale lease,
    a person, or -actor naming anyone else is refused with the repair. SATELLE_ITEM without SATELLE_EPOCH names an item, not a lease. answer, hub seed,
    hub init, hub grants, hub invite, hub members and pull --reset are a person's acts, refused in an agent session.
    satelle --hub URL [--token-file PATH] status   satelle status [--json|--raw] --hub URL [--token-file PATH]
    satelle --hub URL [--token-file PATH] tui      satelle tui [--once] [--json] --hub URL [--token-file PATH]

