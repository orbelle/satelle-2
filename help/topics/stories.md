Raise work as story files; the ledger mints the ID, numbers the acceptance criteria and writes the ID back.

MECHANISM

satelle story template [KIND] [--member M] prints a fill-in story file from the applied policy: the sections, criteria, tags and
categories its .satelle/kinds/<kind>.toml declares (before any policy declares one, only the front matter: no
section is prescribed), and for a member M that declares services the tags line shows service:<one of M's
services>. Fill
it in, then satelle story new FILE (or - for stdin) records it: it checks that the raiser holds role intake and
that the member is declared, mints <prefix>_<8 hex> (sto_ unless the applied policy declares another prefix for
kind story), records the file's repository path and a digest of its content, and writes the ID back into the
file's front matter as id = "...". Commit the file with its ID so the tracked story and the ledger stay linked. A
file is raised once: the same id, the same path or the same content is refused (exit 2, naming the story).

WHERE A STORY LIVES: before it is raised, a story is a draft: a file you write, with no id, anywhere. story new
submits it to the factory's inbox at the hub (INBOX below); after it is raised, the ledger holds it whole, and
what happens to the file is the applied satelle.toml's [stories] keep_files (before the first apply, the
working tree's):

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

LIMIT ON OPEN WORK: when the applied satelle.toml sets [flow] open_limit = N and N or more stories are not yet
started (in the inbox, unconfirmed included, or queued at their workflow's start station; a story at a later
station is not counted), story new by an agent principal raises the story unconfirmed into the inbox with the
reason, and only a principal holding a role [flow] over_limit_roles names (owner or operator by default), a
person or an agent, confirms it (satelle story confirm ID). With [flow] open_days = D the limit in force is the
larger of open_limit and D times the stories done per day over the last 7 days. Below the limit an agent's story is raised as
with no limit. A person, story new FILE --superseding ID (ID an open story this one replaces) and a story an open
story names in its dependencies are raised as with no limit. satelle status shows the unstarted count, the limit
in force and how it was computed, and the stories waiting for a role to confirm them, oldest first (satelle help workflows). An agent's story with origin =
"improvement" is held the same way, unconfirmed and unparked. The raised and done rates satelle
status shows never refuse anything.

The story's shape is substrate, not kernel. Every ## section becomes a field named after its heading in lower
case with hyphens (## Acceptance criteria is acceptance-criteria); tags and category come from the front matter.
A kind's shape (kinds/<kind>.toml) says which sections are required and what they must match, which section
holds the acceptance criteria and what each must match, and the allowed tags and categories. A story-shape gate
(builtin fields, shape = true) on the workflow's start station checks every submission before the story is
placed (INBOX below): in enforce a failing story is returned to the inbox, in observe it records a would_refuse
and the story is placed. The jidoka-delivery pack ships a BDD story: a Description (As a / I want / so
that), numbered Given/When/Then acceptance criteria, an optional Out of scope, a required category and free tags.

With an applied policy a confirmed story whose revision passes its start gates, and that nobody parked, is
placed in the same transaction at the start station of its workflow, chosen in this order:
the workflow it names (workflow = "..."), else the workflow its member routes its category to
(members.<m>.workflows in satelle.toml), else its member's default_workflow, else the only workflow of kind
story. Routing is read from the applied policy in the ledger, never the working tree, so an edited satelle.toml
routes nothing until it is applied. Without a workflow (or with no workflow of kind story) the story waits in
the inbox, and the policy apply that first gives its kind a workflow runs its start gates and places it if they
pass (in enforce a failure returns it, as below).

    [members.self]
    default_workflow = "delivery"
    [members.self.workflows]                    # category -> workflow, for stories that name none
    feature = "delivery"
    docs = "docs"
    process = "substrate"

At placement each item of the criteria section becomes an addressable criterion, AC1, AC2, ... in order;
item.place names each with a digest of its text, so a plan, a failing check (SATELLE-FINDING ID AC2 TEXT) or a
reviewer's finding cites exactly the criterion it covers. Acceptance is frozen once placed: a changed story is a
new, superseding story (satelle story cancel ID --superseded-by NEW).

INBOX: a submitted story is in the inbox until it is placed. An inbox story has an id and every revision is
recorded, but it has no station, no workflow version and no criteria IDs. It is placed (item.place, the freeze)
inside the transaction that submits or releases it: story confirm, story revise, unpark, or the policy apply
that first gives its kind a workflow; and only when a workflow takes it, its revision passes the workflow's
fields-only start gates, it is not parked, and it is confirmed.

CONFIRMATION: raising never queues a story; confirm does. Every story raised by a principal, whoever raised it
(intake, orchestrator, operator or owner, from the command line, the web or MCP), waits in the inbox unconfirmed:
its story.new records unconfirmed, it is never placed, and no driver claims it. A story with origin =
"improvement" raised by the kernel's improvement review waits unconfirmed too. Putting a story on the work list is
a separate, deliberate act by a principal holding role orchestrator or operator, or the owner (a person), and the
raiser may confirm their own story by it. Revising, parking and unparking an unconfirmed story keep it
unconfirmed, and story new --superseding OTHER cancels OTHER, superseded by the new story, in the same commit
that raises it. The cancel is authorised as story cancel --superseded-by is: role orchestrator (on a story it did
not perform or review) or the owner, outside a lease; anything else, or OTHER under a live lease, refuses the raise
and nothing changes. satelle show OTHER names its successor. Stories raised
before this rule keep the confirmed or unconfirmed state the ledger recorded for them.

    satelle story confirm ITEM                    # role orchestrator or operator, or the owner, outside a lease

FOLLOW-UPS: a follow-up story names the story it came from and always waits unconfirmed, whoever raised it, so a
worker captures a gap it finds without scheduling itself and the confirmer judges it against its parent. Its
story.new records follow_up_of = PARENT, the story carries the tag follow-up-of:PARENT, and it is placed only by
story confirm. A follow-up is raised three ways:

    satelle story new FILE                         # in an agent session: follows up the story its lease holds
    satelle story new FILE --follow-up-of ID       # anyone who may raise stories, in or outside a lease
    (the driver)                                   # a deferred review finding, once its story lands (SPEC 12.1)

A front-matter tag follow-up-of:ID links the same way. A story links to one parent: a tag that disagrees with
--follow-up-of, a bare follow-up-of: tag or an ID naming no story is refused. An agent session names its own
lease's story; outside a session an agent holding one lease follows up that story, and one holding several links
nothing unless --follow-up-of names the parent. A person's interactive lease (satelle open) links nothing: a person
names the parent with --follow-up-of. Revising a follow-up keeps its link, a revision naming another parent is refused, and story tag
neither adds nor removes a follow-up-of: tag. satelle show, story list --state unconfirmed (FOLLOW-UP OF), the TUI
detail and the web story page name the parent and its state. The tag is the kernel's link, so a kind's tag
vocabulary does not check it.

story confirm records story.confirm naming who confirmed it, who raised it and when, and submits the story to
its start gates (then placement and the freeze; a parked story stays parked until unparked). A principal with
role intake only, an agent holding a live lease, a lease credential and a run with
SATELLE_ITEM set are refused, as is a story already confirmed or finished. The web story page shows a Confirm
button to a person with the role, and the MCP tool confirm_story(factory, id) records the same event.

    satelle story new --park FILE                 # submit and keep it in the inbox for revision
    satelle story revise FILE --why REASON        # FILE carries the story's id; records the next revision
    satelle unpark ID                             # submit the current revision again
    satelle resume ID --why REASON                # release a story held in the inbox (orchestrator, operator or owner)

story revise is a person's act (role intake or operator; the driver and a lease credential are refused). It
records the actor, the reason, the revision number, the previous and new content digests and the new fields
digest, keeps the previous revision's body as a blob named on the event, and runs the start gates on the new
revision, placing the story when they pass and it is not parked. It may change title, body, criteria, member,
workflow, tags and category. A placed story is refused: "acceptance is frozen once placed; raise a new story and
cancel this one with satelle story cancel ID --superseded-by NEW". story new of a file carrying the id of an
inbox story names story revise.

A submission (story confirm, story revise or unpark) whose revision fails its start gates in enforce is returned:
the story stays in the inbox, unplaced, with the findings (story.return), and the submission counts one round of
the start station's rounds. Each finding names the gate, the revision's content digest and, for a criterion, its
ordinal (criterion 2), never a criterion ID, since IDs exist only from placement. When a failing submission
spends the start station's rounds the story is held in the inbox: story revise is refused until role orchestrator
or a person with role operator or owner runs satelle resume ID --why REASON, which clears the hold and grants one more set of
rounds, or the owner cancels it. In observe the failure is recorded as would_refuse (and a spent round as
would_hold), the story is placed and frozen as it is, and the findings stay on the item (satelle status shows
them); the author's route is then a superseding story.

satelle story list lists the stories from the ledger, the same rows the web's story list shows for the same
filters (frame.List): --state, --station, --member, --kind, --tag (repeat: every tag given must be carried),
--category, --raised-by, --mine (raised or held by me), --q (text in the title) and --id (an id prefix), all of
which must match. States are queued, unconfirmed, unplaced, running, gates, waiting, held, parked, done and cancelled; every
story is in exactly one, and any other state is refused. --sort orders by last activity (activity, the default,
newest first), id or raised (oldest first), ties broken by id; --limit N prints a page of N rows (at most 200)
and names the --cursor of the next. --state inbox lists each inbox story with its revision and its inbox
state: unconfirmed, submitted, returned, parked or held. --state unconfirmed lists the unconfirmed stories with who
raised them and when (RAISED BY, RAISED) and, for a follow-up, its parent and the parent's state (FOLLOW-UP OF). satelle status counts the inbox (returned, parked, held, unconfirmed),
and satelle tui shows it in the schedule with each returned or held story's findings and each unconfirmed story's
raiser and time. The frame (status --json) carries each
story's tags, category, criteria count and, for an inbox story, its state, revision and findings. A finished
story's labels stay at the hub, so on a replica --tag and --category match active stories only and say so; --all
builds the rows from the hub's full fold (GET /v1/snapshot) and filters finished stories too. Offline, --all says
the hub is unreachable and exits 1.

The web's story list takes the same filters in one box as key:value terms: state:, station:, member:, tag:,
order: (activity or updated, id, raised or created), kind:, category:, raised_by:, id:, mine:, and plain words
for the title. Each active term is a chip that removes it, and the box counts the rows shown of those matching.
A row shows the story's id, its title with its tags as chips under it, its state as a coloured badge, one pill
per station it visited with the visit count and its rejections marked, and when it was last updated. The story
page shows its member and who holds it, each review round with its reviewers' verdicts and findings, and the
route taken: each placement, advance and return with its time.

TAGS AND PRIORITY: tags group, search and order work (epic:NAME, sprint:NAME, depends:ID, priority:high). They
are set at raise and change after it, outside a lease, by role orchestrator or operator (or the owner):

    satelle story tag ITEM --add epic:ledger priority:high --rm sprint:1

The ledger records one story.tag event naming the tags added and removed, the resulting set and who ran it; the
title, description and acceptance criteria do not change. A tag that is not a plain name, or that the kind's
shape does not list, is refused and nothing is recorded; so is a change that leaves a story of a member declaring
services without exactly one service:<name> of them, or gives one to a member declaring none; so is a story that is done or cancelled, a change that
changes nothing, and any run inside an agent session's lease (SATELLE_ITEM set, a lease credential, or an agent
principal holding a live lease): a session does not reorder the queue. satelle serve claims queued stories by
priority, then age: priority:urgent, priority:high, no priority tag, priority:low, and the oldest raised first
within each. satelle story list --tag epic:NAME lists exactly the stories carrying that tag; --json rows carry
every tag. Over the hub's MCP endpoint, tag_story(factory, id, add, remove) records the same story.tag event,
park_story and unpark_story(factory, id, why) record what satelle park and satelle unpark record, each for role
orchestrator or operator with scope satelle.write, and list_items with tag returns the rows story list --tag does.

A priority on a set: an operator places a priority on every story carrying a tag (an epic, a sprint, any set) in
one act, by role orchestrator or operator (or the owner), outside a lease:

    satelle priority set --tag epic:ledger urgent      LEVEL is urgent, high or low
    satelle priority set --story ITEM high             one story: sets its own priority tag (story.tag)
    satelle priority ls [--json]                       each tag with a priority: level, who set it, open stories
    satelle priority clear --tag epic:ledger           the order falls back
    satelle priority clear --story ITEM                removes the story's own priority tag

The ledger records one priority.set (or priority.clear) event naming the tag, the level and who set it, and no
event per story. A story's priority is the highest of its own priority tag and the priorities set on the tags it
carries, so a story raised later with the tag takes the tag's priority. Scheduling is a pull: every driver joined
to the hub claims queued stories in that order, then age, and no priority names a driver or a host. satelle story
list --json and the MCP list_items rows show each story's effective priority (urgent, high, none or low); the MCP
set_priority tool records the same events.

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

CLOSING AND CANCELLING: a person with role owner, outside an item lease, keeps a live ledger honest; an
orchestrator cancels a superseded or already landed story itself.

    satelle story close ID --landed REV --why REASON
    satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT]

story close is for a story whose work already reached its member's main outside the factory (merged by a pull
request, say). The story must be parked or waiting (or not yet placed): park an active one first. REV is resolved
in the member's checkout (members.local.toml; the control repository for self) and must be an ancestor of the
member's main, locally or at origin; anything else is refused. The ledger records story.close with the full
commit ID and the reason, clears the hold or wait, marks the story done at that revision and freezes its route;
story list --state done lists it. Its story file is not edited.

story cancel withdraws an active, parked or waiting story: the ledger records story.cancel with the reason and,
with --superseded-by, the ledger item that supersedes it (never the story itself); the hold or wait is cleared,
the story is cancelled, story list --state cancelled lists it and satelle serve leaves it alone.

story cancel --landed-at COMMIT cancels a duplicate whose behaviour already reached its member's main from
another ledger or by hand. COMMIT is resolved in the member's checkout, as story close resolves REV, and must be
an ancestor of the member's main, locally or at origin; anything else is refused and nothing changes. The ledger
records story.cancel with the reason and landed_at, the full commit ID. --superseded-by and --landed-at are
evidence enough for a principal with role orchestrator (on a story it did not perform or review) to cancel; a
cancel with neither stays the owner's act. The two are not given together.

Both refuse (exit 2, nothing recorded) for an agent, a principal without role owner (bar an orchestrator's
cancel with --superseded-by or --landed-at), a run with SATELLE_ITEM set, a story under a live lease, a story
already done or cancelled, or a missing --why. Neither reopens a story.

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

IMPORTING FROM 1.x: the owner moves a 1.x project's stories, with their history, into the factory's ledger once,
in the control checkout:

    satelle story import-1x FILE --member M [--dry-run] [--allow-unverified]

FILE is a JSON Lines export of one 1.x project, one line per item: {"summary": {...}, "events": [...],
"attachments": [...]}, as 1.x get_item returns them, each attachment with its body ("body", or
"content_base64"). The import reads only FILE: it opens no connection to the 1.x server. It needs an applied
policy that declares member M and refuses before recording anything without one. Each item's 1.x events are
checked against the 1.x canonical hash chain; an item that fails (or whose attachment does not hash to its
recorded sha256) is refused and listed, unless --allow-unverified records it marked unverified. Items go to the
hub in batches of up to 100 through the owner's hub command story.import, one transaction per batch, which
records each item as one story.import event: kind story, member M, origin v1, its title, body and criteria, and
the 1.x id kept in the field v1-id. The 1.x id becomes the story's id only when it already has this ledger's story id shape and the
ledger lacks it; otherwise a new id is minted. 1.x status done or cancelled is recorded done or cancelled; any
other story is placed at its workflow's start and parked there in the same command, so nothing starts by
itself: satelle unpark ID queues it at its start station. The 1.x events and attachments are kept as blobs cited
by the story.import event (history, attachments), shown read-only on the item page. --dry-run prints a line per
item (id, title, 1.x status, the state it would be recorded in) and records nothing. A second run finds every
item by its v1-id, records nothing and says so.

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
"returned to the inbox": the revision failed its start gates; fix what each finding names and run satelle story
revise FILE --why REASON.
"held in the inbox": the start station's rounds are spent; an orchestrator, operator or owner runs satelle resume ID --why
REASON, then revise it.
"acceptance is frozen once placed": the story was placed; raise a new story and cancel this one as superseded.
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
for reference.
