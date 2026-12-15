Every command, grouped; global flags go before the command.

    satelle [global flags] COMMAND [command flags]
    global flags: -dir PATH (explicit ledger directory), -actor NAME (principal; default: the one mapped to
    your OS user), -server URL and -token-file PATH (remote hub, v2.1 commands only)

Setup
    satelle init                                   blank install: satelle.toml, .gitignore, ledger; you are owner
    satelle validate [--rev REV] [--plan]          check policy files (working tree, or a commit) and print posture
    satelle policy apply REV                       a person with role owner: record REV as the applied policy
    satelle principal add NAME --kind person|agent --roles R,... [--os-user U]
                                                   the owner grants roles at the hub (replaces an earlier grant)
    satelle help [TOPIC] [--json]                  these topics
Intake
    satelle story new FILE|-                       raise a story (role intake); writes its id into FILE
    satelle story done ID --revision SHA           the owner records a bootstrap story as landed
Read
    satelle status --json                          the monitor frame; satelle status prints the full ledger

Later stages: install, pack, member add, doctor, serve, work, tui, pull, open, answer, resume, cancel, escape,
classify, and the agent commands (context, run, commit, push, attach, done, fault, ask).

v2.1 commands, kept for existing v2 ledgers (-dir) and removed as the stages replace them: install-hook, hook,
agent-hooks, check-agent, bind-agent, commission, diagnose, configure, example, commission-example, do, report,
work, preview, stage, rollback.

Exit status: 0 success, 2 a refusal or hold, 1 another failure.
