Raise work as story files; the ledger mints the ID and writes it back.

MECHANISM

satelle story new FILE (or - for stdin) records a story in the ledger: it checks that the raiser holds role
intake and that the member is declared, mints <prefix>_<8 hex> (sto_ unless the applied policy declares another
prefix for kind story), records the file's repository path and a digest of its content, and writes the ID back
into the file's front matter as id = "...". Commit the file with its ID so the tracked story and the ledger stay
linked. A file is raised once: the same id, the same path or the same content is refused. On a ledger that lacks
the ID a file carries (a fresh machine), the story is raised under that ID.

With an applied policy the story is placed at once at the start station of its workflow: the workflow it names,
else its member's default_workflow, else the only workflow of kind story. Without one (or with no workflow of
kind story) it waits unplaced, and the next satelle policy apply places it. Acceptance is frozen once raised: a
changed story is a new, superseding story.

FORMAT: TOML front matter between +++ lines, then Markdown. ## Intent and ## Acceptance become fields.

    +++
    title = "Report lease holder in status"     # required
    member = "self"                             # default self; must be declared in satelle.toml
    workflow = "delivery"                       # optional; otherwise the member's default_workflow
    origin = "bootstrap"                        # optional: work recorded while Satelle was being set up
    +++
    ## Intent
    Operators can see which agent holds each story.
    ## Acceptance
    - Given a leased story, when I run satelle status, then holder, station and epoch are shown.

Keys: id (written by story new), title, member, workflow, origin, state, revision. Unknown keys are refused.
state = "done" with revision = "<landed commit>" records work that landed before Satelle recorded it; it is
allowed only with origin = "bootstrap", only for the owner (a person), and the story is never placed.
satelle story done ID --revision SHA does the same for a bootstrap story raised earlier.

EXAMPLE

    satelle story new stories/lease-holder.md   # prints sto_1a2b3c4d and writes id into the file
    git add stories/lease-holder.md && git commit -m "Story: lease holder in status"
    satelle status --json                       # the story with its state, station and route

DIAGNOSTICS

"lacks role intake": the owner grants it with satelle principal add NAME --kind person|agent --roles ...
"already raised": the file, its path or its content is in the ledger; write a new file for new work.
"several workflows carry kind story": name one with workflow = "..." or set members.<m>.default_workflow.
