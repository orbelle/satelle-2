Packs: reference processes shipped in the binary as files you copy and own.

MECHANISM

A pack is a directory of substrate files with a manifest (pack.toml: name, version, description, requires, files,
questions). satelle pack add copies its files into .satelle/ (never overwriting a file it did not write), fills
{{key}} placeholders from --set KEY=VALUE answers and records the pack version in satelle.toml. A copied pack
belongs to the repository. No pack names the operator as approver.

    jidoka-delivery   backlog -> plan -> code -> unit -> pr -> approval, rework to code; stops at source
    release-train     approved stories -> one candidate -> integration -> fast-forward land (satelle help release)
    kaikaku           change -> review -> apply: the substrate workflow (satelle help kaikaku)
    andon             request policies and the screener (satelle help andon)
    starter           code -> approval -> done for a first repository

FORMAT (pack.toml)

    name = "jidoka-delivery"
    version = "1.0.0"
    requires = ["kaikaku"]
    files = ["workflows/delivery.toml", "gates.toml", "skills/plan.md", "skills/coder.md", "skills/code-review.md"]
    [[questions]]
    key = "test"
    prompt = "Command that runs the unit tests"

EXAMPLE

    satelle pack add jidoka-delivery release-train kaikaku andon --set test="go test ./..." --dry-run

DIAGNOSTICS

A copied pack is ordinary substrate: satelle validate reports on it like any other file. jidoka-delivery alone
leaves no-process-route and no-andon; add kaikaku and andon (or write their files) to clear them.

WHERE MEMBER COMMANDS GO: a pack's satelle.toml shows commands under members.self, which is right for one repository.
In a factory, stories sit on a member of their own: declare the commands (test, vet, pr, ...) under that member,
the one with default_workflow. satelle install --harness claude derives permissions from the commands of every
member a workflow places stories on, and satelle validate reports a station command none of them declares.
scripts/pr.sh runs as it is for GitHub; scripts/land.sh lands locally by a fast-forward push to any Git host and
documents a forge merge as the alternative where branch protection demands one.

STATUS IN THIS BUILD: pack list, show and add are not built yet. Write the files by hand from the examples in
satelle help start, workflows, gates, judges, kaikaku and andon; satelle validate checks them the same way.
