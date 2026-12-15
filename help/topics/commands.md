Every command, grouped; global flags go before the command.

    satelle [global flags] COMMAND [command flags]
    global flags: -dir PATH (explicit ledger directory), -actor NAME (principal; default: the one mapped to
    your OS user), -server URL and -token-file PATH (remote hub, v2.1 commands only)

Setup
    satelle init                                   blank install: satelle.toml, .gitignore, ledger; you are owner
    satelle validate [--rev REV] [--plan]          check policy files (working tree, or a commit) and print posture
    satelle policy apply REV [--branch B]          a person with role owner: record REV (the control branch tip)
                                                   as the applied policy; regenerates installed harness rules
    satelle principal add NAME --kind person|agent --roles R,... [--os-user U]
                                                   the owner grants roles at the hub (replaces an earlier grant;
                                                   an existing OS user is kept unless --os-user is given)
    satelle advisory accept KEY --why REASON       the owner accepts one advisory; validate and apply stop repeating it
    satelle version                                "satelle 2.x" (the hook shim checks this to tell Satelle 2 from 1.x)
    satelle help [TOPIC] [--json]                  these topics
Harness (satelle help hooks)
    satelle install --harness claude [--binary P]  register the repository's hooks and generate permissions
                                                   from the applied policy (repository files only); --binary
                                                   pins the Satelle 2 binary the hooks run (machine-local)
    satelle uninstall --harness claude             remove only the entries Satelle's manifest lists
    satelle hook claude EVENT                      the hook shim's target: harness JSON on stdin; never fails
Intake
    satelle story new FILE|-                       raise a story (role intake); writes its id into FILE
    satelle story done ID --revision SHA           the owner records a bootstrap story as landed
Read
    satelle status --json                          the monitor frame; satelle status prints the full ledger

Later stages: install for grok, pi and cursor, pack, member add, doctor, serve, work, tui, pull, open, answer, resume, cancel, escape,
classify, and the agent commands (context, run, commit, push, attach, done, fault, ask).

v2.1 commands, kept for existing v2 ledgers (-dir) and removed as the stages replace them: commission, diagnose,
configure, example, commission-example, do, report, work, preview, stage, rollback.

Exit status: 0 success, 2 a refusal or hold, 1 another failure.
