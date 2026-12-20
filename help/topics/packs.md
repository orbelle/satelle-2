Packs: reference processes planned for the binary; pack commands are not built yet.

MECHANISM

A pack is a directory of substrate files with a manifest (pack.toml: name, version, description, requires, files,
questions). Once satelle pack is built (stage 16), satelle pack add will copy its files into .satelle/ (never
overwriting a file it did not write), fill {{key}} placeholders from --set KEY=VALUE answers and record the pack
version in satelle.toml. A copied pack belongs to the repository. No pack names the operator as approver.

Installation targets and example files: a pack's installation targets are exactly the files its pack.toml lists
in files (workflows, gates.toml, kinds, skills, principles, scripts, requests.toml, constitution.md): those are
what satelle pack add will copy into .satelle/. Every pack also carries satelle.toml and agents.toml, which are
EXAMPLE FILES, never installed and never overwriting yours: satelle.toml shows the member commands the workflows
need, and agents.toml shows agents a roster may name (release-train's lists gemini and grok as an illustrative
objective-review roster). A pack whose stations dispatch no agent (publish) ships no agents.toml. An example that
carries comments starts with an "EXAMPLE FILE, not an installation target" header; one without comments (publish's
satelle.toml) is an example because pack.toml's files does not list it. Merge what you need into your own
.satelle/satelle.toml and .satelle/agents.toml by hand, declaring only agents you run.

Reference packs embedded as examples in this repository (none can be installed with satelle pack add yet):

    kaikaku           intake -> propose -> validate -> review -> land -> apply: the substrate workflow, assessed at intake (requires andon; satelle help kaikaku)
    andon             request policies, risk-approval among them, and the screener (validates clean; satelle help andon)
    jidoka-delivery   backlog -> code -> unit -> update -> pr -> approval: assessed at backlog, riskelle's report at pr (requires kaikaku; plan is not built yet, and pr opens no pull request)
    release-train     approved stories -> one candidate -> integration -> fast-forward land (validates clean; satelle help release)
    publish           main's tip, when it moved -> regression (the Regression run) -> publish (the Release run) -> verify (every server machine's /healthz) -> update (every joined worker): publishing as a workflow, never agent commands (requires jidoka-delivery; satelle help workflows, PUBLISHING AS A WORKFLOW)
    recovery          a stopped factory's blocker-breaker: code -> verify -> review -> present, run by satelle serve --recovery without the hub (requires jidoka-delivery; satelle help workflows, RECOVERY)

Planned (not embedded in this build): starter (code -> approval -> done).

FORMAT (pack.toml)

    name = "jidoka-delivery"
    version = "3.0.0"
    requires = ["kaikaku"]
    files = ["workflows/delivery.toml", "gates.toml", "skills/coder.md", "skills/code-review.md"]
    [[questions]]
    key = "test"
    prompt = "Command that runs the unit tests"

EXAMPLE (planned for stage 16; satelle pack is not in this binary)

    satelle pack add jidoka-delivery release-train kaikaku andon --set test="go test ./..." --dry-run

DIAGNOSTICS

A copied pack is ordinary substrate: satelle validate reports on it like any other file. A pack is added with the
packs it requires: jidoka-delivery requires kaikaku, which requires andon, because both workflows' high risk level
opens an Andon request under andon's risk-approval policy (satelle help jidoka, RISK BY DEFAULT). Alone,
jidoka-delivery or kaikaku reports that request as an error. Every embedded pack, with the packs it requires,
validates clean on the binary that embeds it.
jidoka-delivery uses only built station forms: the code station
identifies the change and a test for each criterion itself (a plan station, an agent station with worktree = false
that attaches its plan with satelle attach, is not in the pack yet), and its update station merges main into the story branch (action = "rebase" with no
command: opening a pull request is not built). release-train's actions (select, merge, isolate, land) are built
and satelle serve performs them.

WHERE MEMBER COMMANDS GO: a pack's satelle.toml shows commands under members.self, which is right for one repository.
In a factory, stories sit on a member of their own: declare the commands (test, vet, pr, ...) under that member,
the one with default_workflow. satelle install --harness claude derives permissions from the commands of every
member a workflow places stories on, and satelle validate reports a station command none of them declares.
scripts/pr.sh runs as it is for GitHub; scripts/land.sh lands locally by a fast-forward push to any Git host and
documents a forge merge as the alternative where branch protection demands one. A member command reaches the
applied policy's scripts as {scripts} (shell-quoted) or SATELLE_SCRIPTS: a private copy of .satelle/scripts at the
applied revision, so it works from a member checkout without .satelle/ and on any joined machine.

STATUS IN THIS BUILD: satelle pack list, show and add are not built yet (stage 16). Write runnable process files
by hand from the examples in satelle help start, workflows, gates, judges, kaikaku and andon; satelle validate
checks them the same way.
