Packs: reference processes planned for the binary; pack commands are not built yet.

MECHANISM

A pack is a directory of substrate files with a manifest (pack.toml: name, version, description, requires, files,
questions). Once satelle pack is built (stage 16), satelle pack add will copy its files into .satelle/ (never
overwriting a file it did not write), fill {{key}} placeholders from --set KEY=VALUE answers and record the pack
version in satelle.toml. A copied pack belongs to the repository. No pack names the operator as approver.

Reference packs embedded as examples in this repository (none can be installed with satelle pack add yet):

    kaikaku           change -> review -> apply: the substrate workflow (validates clean; satelle help kaikaku)
    andon             request policies and the screener (validates clean; satelle help andon)
    jidoka-delivery   backlog -> plan -> code -> unit -> pr -> approval (plan and pr are not built yet; validate errors)
    release-train     approved PRs -> merge candidate -> integration tests -> release (stage 14 actions not built yet; validate errors)

Planned (not embedded in this build): starter (code -> approval -> done).

FORMAT (pack.toml)

    name = "jidoka-delivery"
    version = "1.0.0"
    requires = ["kaikaku"]
    files = ["workflows/delivery.toml", "gates.toml", "skills/plan.md", "skills/coder.md", "skills/code-review.md"]
    [[questions]]
    key = "test"
    prompt = "Command that runs the unit tests"

EXAMPLE (planned for stage 16; satelle pack is not in this binary)

    satelle pack add jidoka-delivery release-train kaikaku andon --set test="go test ./..." --dry-run

DIAGNOSTICS

A copied pack is ordinary substrate: satelle validate reports on it like any other file. jidoka-delivery alone
leaves no-process-route and no-andon; add kaikaku and andon (or write their files) to clear them. In this build,
jidoka-delivery's plan (outputs and tree-less agent) and pr (action = "rebase") stations, and release-train's
candidate actions (select, merge, isolate, land), fail satelle validate because they are not built yet.

WHERE MEMBER COMMANDS GO: a pack's satelle.toml shows commands under members.self, which is right for one repository.
In a factory, stories sit on a member of their own: declare the commands (test, vet, pr, ...) under that member,
the one with default_workflow. satelle install --harness claude derives permissions from the commands of every
member a workflow places stories on, and satelle validate reports a station command none of them declares.
The shipped scripts (scripts/pr.sh, scripts/land.sh) run as they are for GitHub; edit them for another host.

STATUS IN THIS BUILD: satelle pack list, show and add are not built yet (stage 16). Write runnable process files
by hand from the examples in satelle help start, workflows, gates, judges, kaikaku and andon (omitting unbuilt
plan, pr and candidate stations); satelle validate checks them the same way.
