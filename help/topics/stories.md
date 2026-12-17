Raise work as story files; the ledger mints the ID, numbers the acceptance criteria and writes the ID back.

MECHANISM

satelle story template [KIND] prints a fill-in story file from the applied policy: the sections, criteria, tags and
categories its .satelle/kinds/<kind>.toml declares (before any policy declares one, only the front matter: no
section is prescribed). Fill
it in, then satelle story new FILE (or - for stdin) records it: it checks that the raiser holds role intake and
that the member is declared, mints <prefix>_<8 hex> (sto_ unless the applied policy declares another prefix for
kind story), records the file's repository path and a digest of its content, and writes the ID back into the
file's front matter as id = "...". Commit the file with its ID so the tracked story and the ledger stay linked. A
file is raised once: the same id, the same path or the same content is refused (exit 2, naming the story).

WHERE A STORY LIVES: before it is raised, a story is a file you write (drafts held in the hub's inbox are not
built yet); after it is raised, the ledger holds it whole, and what happens to the file is the applied
satelle.toml's [stories] keep_files (before the first apply, the working tree's):

    [stories]
    keep_files = false     # the ledger is the only copy; absent or true keeps files

- keep_files absent or true: story new writes the id back into the file, which stays (commit it), and stays
  after the story finishes until satelle story archive removes it.
- keep_files = false: story new writes the id into no file and removes the file it raised from the working tree
  (a file outside the checkout is left as it is); it prints the id on stdout and, on stderr, the path removed and
  satelle story export ID, which writes the story out again. When a story is done or cancelled, satelle serve
  removes any file still holding it from the control checkout in its next sweep and records story.file.removed
  naming the path. satelle factory doctor lists the tracked files that still hold raised stories and names
  satelle story archive --raised, which removes them. Committing the removals is yours.

Story ids are minted by Satelle: never write an id line yourself. A file whose id the ledger does not hold, or
whose id is not <prefix>_<8 lowercase hex>, is refused with exit 1 and nothing is recorded; remove the id line
and run satelle story new again to raise it under a minted ID.

LIMIT ON OPEN WORK: when the applied satelle.toml sets [flow] open_limit = N and N or more stories are open
(neither done nor cancelled, parked included), story new by an agent principal raises nothing: it exits 2 naming
the limit and the count, records flow.deferred with the file's path and content digest, and leaves the file
unchanged. A person, story new FILE --superseding ID (ID an open story this one replaces) and a story an open
story names in its dependencies are raised as with no limit. satelle status lists the deferred files still
waiting, oldest first; raise one with story new FILE once stories are done or cancelled below the limit
(satelle help workflows).

The story's shape is substrate, not kernel. Every ## section becomes a field named after its heading in lower
case with hyphens (## Acceptance criteria is acceptance-criteria); tags and category come from the front matter.
A kind's shape (kinds/<kind>.toml) says which sections are required and what they must match, which section
holds the acceptance criteria and what each must match, and the allowed tags and categories. A story-shape gate
(builtin fields, shape = true) on the workflow's start station checks it at story new: in observe it records a
would_refuse and never blocks. The jidoka-delivery pack ships a BDD story: a Description (As a / I want / so
that), numbered Given/When/Then acceptance criteria, an optional Out of scope, a required category and free tags.

With an applied policy the story is placed at once at the start station of its workflow, chosen in this order:
the workflow it names (workflow = "..."), else the workflow its member routes its category to
(members.<m>.workflows in satelle.toml), else its member's default_workflow, else the only workflow of kind
story. Routing is read from the applied policy in the ledger, never the working tree, so an edited satelle.toml
routes nothing until it is applied. Without a workflow (or with no workflow of kind story) the story waits
unplaced, and the next satelle policy apply places it by the same order.

    [members.self]
    default_workflow = "delivery"
    [members.self.workflows]                    # category -> workflow, for stories that name none
    feature = "delivery"
    docs = "docs"
    process = "substrate"

At placement each item of the criteria section becomes an addressable criterion, AC1, AC2, ... in order;
item.place names each with a digest of its text, so a plan, a failing check (SATELLE-FINDING ID AC2 TEXT) or a
reviewer's finding cites exactly the criterion it covers. Acceptance is frozen once placed: a changed story is a
new, superseding story.

THE INBOX: a submitted story waits in the factory's inbox (no station, workflow version or criteria IDs) while it
is parked or no applied workflow takes it. satelle story new --park FILE submits it parked, so it stays there for
revision; satelle park ID parks an inbox story too. satelle story revise FILE --why REASON (FILE carries the
story's id; a person with role intake or operator, never the driver or a lease credential) records story.revise
with the reason, the revision number, the previous and new content digests and the new fields digest, keeps the
previous revision as a blob, and places the story when a workflow takes it and it is not parked. satelle unpark
ID places a parked inbox story. satelle story list --state inbox lists each inbox story with its revision and
whether it is parked or submitted. story new of a file carrying an inbox story's id says to use story revise.
Once placed, story revise is refused: "acceptance is frozen once placed; raise a new story and cancel this one
with satelle story cancel ID --superseded-by NEW".

satelle story list [--tag T]... [--category C] [--state S] [--json] lists the stories the monitor frame shows,
from the ledger: every --tag given must be carried; states are queued, running, gates, waiting, approval, held,
escaped, done, cancelled, and inbox. The frame (status --json) carries each story's tags, category and criteria count.

FORMAT: TOML front matter between +++ lines, then Markdown.

    +++
    title = "Report lease holder in status"     # required
    member = "self"                             # default self; must be declared in satelle.toml
    workflow = "delivery"                       # optional; otherwise routed by category, then default_workflow
    category = "feature"                        # one value; the kind's shape may list the allowed ones
    tags = ["surface:cli", "priority:high"]     # plain names; the kind's shape may list the allowed ones
    origin = "bootstrap"                        # optional: work recorded while Satelle was being set up
    risk = "high"                               # optional: low, medium or high; raises the agent's required risk
    +++
    ## Description
    As an operator, I want each story's lease holder in satelle status, so that I can see who works on what.

    ## Acceptance criteria
    1. Given a leased story, when I run satelle status, then holder, station and epoch are shown.
    2. Given an unleased story, when I run satelle status, then no holder is shown.

    ## Out of scope
    Leases of requests.

Keys: id (written by story new; never by hand), title, member, workflow, origin, state, revision, tags, category. Unknown keys
are refused. state = "done" with revision = "<landed commit>" records work that landed before Satelle recorded
it; it is allowed only with origin = "bootstrap", only for the owner (a person), and the story is never placed.
satelle story done ID --revision SHA does the same for a bootstrap story raised earlier. With no shape declared
a story is a title and any sections. A file never fails to parse for its headings: a heading inside a code fence
is text, one named like a front-matter key (## Tags) stays body text only, and a repeated heading gathers every
occurrence into its one field; the fields gate judges what a kind needs.

CLOSING AND CANCELLING: a person with role owner, outside an item lease, keeps a live ledger honest.

    satelle story close ID --landed REV --why REASON
    satelle story cancel ID --why REASON [--superseded-by OTHER]

story close is for a story whose work already reached its member's main outside the factory (merged by a pull
request, say). The story must be parked or waiting (or not yet placed): park an active one first. REV is resolved
in the member's checkout (members.local.toml; the control repository for self) and must be an ancestor of the
member's main, locally or at origin; anything else is refused. The ledger records story.close with the full
commit ID and the reason, clears the hold or wait, marks the story done at that revision and freezes its route;
story list --state done lists it. Its story file is not edited.

story cancel withdraws an active, parked or waiting story: the ledger records story.cancel with the reason and,
with --superseded-by, the ledger item that supersedes it (never the story itself); the hold or wait is cleared,
the story is cancelled, story list --state cancelled lists it and satelle serve leaves it alone.

Both refuse (exit 2, nothing recorded) for an agent, a principal without role owner, a run with SATELLE_ITEM
set, a story under a live lease, a story already done or cancelled, or a missing --why. Neither reopens a story.

ARCHIVING AND EXPORTING: the ledger keeps a raised story whole (its front matter, every section, its criteria, the
path it was raised from and the digest of its content), so a finished story's file is not needed to list, show or
run it. The tracked directory, .satelle/stories, holds active and backlog stories; finished ones leave it.

    satelle story archive [--dry-run] [--raised] [ID...]
    satelle story export ID [--out FILE]

story archive deletes from the working tree the files of done and cancelled stories: every file under
.satelle/stories, and the file each finished story was raised from when it is in the control checkout. A file is
deleted only when it still holds its story: it carries the story's id, or, carrying none, its content matches the
digest recorded when it was raised. It prints one line per file: "ID STATE PATH" for a file archived, and
"keep PATH: REASON" for one left (an active or backlog story, a file no story was raised from, a path that now
holds another story, a file edited after raising). It writes nothing to the ledger, and it never commits:
commit the removal yourself. --dry-run prints the same lines and deletes nothing. With IDs only those stories
are considered, with the same checks; an ID that is not a done or cancelled story is refused (exit 2), naming
its state, and nothing is deleted. --raised archives the files of every raised story, open ones too, with the
same checks: the ledger already holds them (keep_files = false). satelle doctor reports, as an advisory, how many finished stories' files are
still present and names satelle story archive.

story export writes a story's file back out from the ledger, to stdout or to a new FILE (an existing file is
refused): front matter id, title, member, workflow, origin, category and tags, then the body as it was raised,
each section as its ## heading with the criteria as written; a story raised with no body (a jidoka correction)
gets each field as its section and its criteria numbered 1., 2., ... The file parses back to the same fields and
criteria as the ledger item, and its content has the digest recorded when the story was raised; it carries the
story's id, so story new refuses it as already raised. A path is raised once, even after its file is archived: story new refuses a new
file at an archived path, naming the archived story; give a new story a new file name.

EXAMPLE: the kind the jidoka-delivery pack ships, and the gate that checks it.

~~~toml
# .satelle/kinds/story.toml
description = "One behaviour: who wants what and why, proven by numbered Given/When/Then scenarios."
criteria = "Acceptance criteria"
criterion = '(?is)^given\b.+\bwhen\b.+\bthen\b\s*\S'
categories = ["feature", "fix", "chore", "docs", "process"]
require_category = true
tags = []

[[sections]]
heading = "Description"
required = true
matches = '(?is)\bas an? .+\bI want\b.+\bso that\b\s*\S'
template = "As a <role>, I want <one capability>, so that <the outcome it serves>."

[[sections]]
heading = "Acceptance criteria"
required = true
template = "1. Given <a context>, when <an action>, then <an observable outcome>."

[[sections]]
heading = "Out of scope"
~~~

~~~toml
# .satelle/gates.toml
[gates]
story-shape = { kind = "check", builtin = "fields", shape = true }
~~~

    satelle story template > stories/lease-holder.md   # fill it in
    satelle story new stories/lease-holder.md           # prints sto_1a2b3c4d and writes id into the file
    git add stories/lease-holder.md && git commit -m "Story: lease holder in status"
    satelle story list --tag surface:cli --state queued
    satelle story archive --dry-run                     # once stories are done: what would leave the tree
    satelle story archive && git commit -am "Archive finished stories"

DIAGNOSTICS

"lacks role intake": the owner grants it with satelle principal add NAME --kind person|agent --roles ...
"already raised": the file, its path or its content is in the ledger; write a new file for new work. A path
whose story is finished may have had its file archived: satelle story export ID writes it out again.
"story ids are minted by Satelle": the file carries an id the ledger never minted; remove the id line.
"several workflows carry kind story": name one with workflow = "...", route the category in members.<m>.workflows
or set members.<m>.default_workflow.
validate at members.<m>.workflows.<category>: the route names an undeclared workflow, a workflow not of kind
story, a workflow needing a command the member does not declare, or a category kinds/story.toml does not list.
would_refuse on story-shape: the finding names the failing fields and cites the criteria (AC2) that fail.
validate: a kinds/ file with a reserved or repeated section, a criteria section not declared, a bad expression,
or shape = true where the kind declares no shape.

STATUS IN THIS BUILD: stories only; satelle story new raises kind story, and template prints other declared kinds
for reference. Criteria are numbered at placement, so an unplaced story shows none until a policy places it.
