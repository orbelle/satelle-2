# Live rows: how the pages read a factory

This page is the design of the live rows, and says why they are as they are. Every page of a factory, every answer to an AI client, a
machine or a service, and the numbers in the list of factories read them. [The steps](#the-steps) say what each story brought.
[HOSTING.md](HOSTING.md#the-live-rows) says what runs today.

Before, `satelle-server` kept a second picture of each factory in `cloud.states` and `cloud.state_*`, in bytes that only a program with
the same Go types could read. A loop wrote it after the event was stored, and a changed Go type made it again from the first event. This
took its place:

- **The ledger is the one truth.** Everything here can be worked out from `cloud.events`.
- **Live rows hold each thing once**, in columns and `jsonb` that Postgres understands. A text that is in the ledger is read from there.
- **They are written in the transaction that stores the event**, by the program that stores it, and only those that the event touches.
- **No release makes them again.** A replay of the whole ledger is a repair that a person starts.

The figures below come from [the measurement](#the-measurement): those of the program that writes the rows, where the page says so,
and else those of the trial from which this design came. Where nothing was measured, the page says so.

## The tables

All are in the schema `cloud`, and every key begins with `factory`. None has a `form`.

These names of groups of events are used below:

| Group | Events |
|---|---|
| born | `engine.created`, `engine.tried` |
| worded | born, `engine.described`, `engine.reworded` |
| steps | born, `engine.moved`, `engine.adopted`, `engine.ended`, `engine.reworded`, and `engine.revised`, `engine.finished` and `engine.limited` when a new revision makes an item that stayed begin its step again |
| revisions | born, `engine.revised`, `engine.finished`, `engine.limited`, and `engine.reworded` when it changes the repository |
| calls | `engine.asked`, `engine.replied`, `engine.taken-back`, `engine.released`, `engine.withdrawn`, `engine.requested`, `engine.declined`, `engine.finished` of a review, and steps |
| carries | `engine.created` of a task, `engine.finished` that takes stories along or gives them back, and `engine.moved`, `engine.adopted`, `engine.paused` and `engine.ended` of a story or its task |
| of an item | every `engine.*` with an item, `message.*`, `finding.*`, `alert.*`, `talk.*`, `attachment.removed`, `share.left`, `share.ended`, `story.*` |

An event can also touch an item that is not its subject: `engine.created` the requests that it takes up, the stories that a
task carries and the item it came from, `engine.finished` and `engine.moved` the stories of a task, `engine.started` those
that it passes over, `trouble.*` the items that rest or go on.

### cloud.live

One row for a factory. Key: `factory`. No other index. Its pages are filled to half, so that Postgres can change it in place.

| Column | Type | Written by |
|---|---|---|
| `factory` | bigint | the first event |
| `sequence`, `hash`, `at` | bigint, text, timestamptz | every event: the last one that is worked in, and its time |
| `version` | text | `engine.applied` |
| `places` | bigint | born: the place of the next item |
| `placed` | integer | each event after which another number of items is at a place, such as `engine.started`, `engine.finished`, `engine.lapsed`, `engine.waited`, `parallel.left` |
| `worked`, `crowd` | bigint | every event that has a time: two running sums, see [the rules that look past the item](#the-rules-that-look-past-the-item) |
| `state` | jsonb | by key: `Limits` `engine.limited`; `Pace` `parallel.changed`; `Line` `line.ordered`, `engine.moved`, `engine.ended`; `Moved` carries, and steps at a step where stories are set aside; `Finished` `engine.moved`; `Questions` born from a question of a service; `Asks` `question.*`; `Orchestrating`, `Orchestrated` `orchestrator.*` and the events of the agent that acts; `Removed` `host.removed`; `Running` `running.taken`, `running.set`; `Ended` `running.set` of an apply, `running.seen`; `Members`, `Out` `member.*`; `Landings` `engine.moved`, `engine.ended`; `Until`, the latest time seen, every event that raises it |
| `filled` | timestamptz | no event: the filler, once the factory has all its rows |
| `filling` | timestamptz | whoever finds more events missing than one part holds. The filler works them in and empties it |
| `turned`, `turned_to` | jsonb, bigint | `trouble.*`: for an open limit or blocker that became the other, the event at which it last did, by its number; and the event up to which that holds. Both are null until the filler has written them |
| `added` | bigint | every event: up to which event `live_troubles` and `live_strays` are written |
| `written_by` | integer | every event: the version of the schema that the program knows |
| `stopped`, `fault`, `program` | bigint, text, text | an event about no item that cannot be worked in, and the event that mends it |

### cloud.live_items

One row for a story or task. Key: `(factory, id)`. Filled to 70 percent.

| Column | Type | Written by |
|---|---|---|
| `id`, `place`, `raised` | text, bigint, timestamptz | born |
| `open` | boolean | steps, calls: it is not ended, or something of it is still open |
| `asks` | boolean | calls: it has an open action |
| `ended`, `finished`, `closed` | boolean, boolean, bigint | steps: whether it ended, whether by passing, and the event that ended it |
| `stands`, `entered` | text, timestamptz | steps: the step it is at; `entered` also `engine.resumed`, `trouble.*` and each event of an item that rests, which take out the time in which nobody could work on it |
| `flow`, `version` | text | steps |
| `category`, `tags`, `title` | text, text[], text | worded; `tags` also `engine.tagged`, `title` also `engine.finished` with a wording |
| `repository` | text | born, `engine.reworded` |
| `carrier` | text | carries: the task that has it |
| `revision`, `revised` | text, bigint | revisions: its id, and the `event` of its row in `live_revisions` |
| `worded` | bigint | born, `engine.reworded`, and `engine.asked` and `engine.finished` with a wording: the event that has the text |
| `first` | timestamptz | `engine.started`, and `engine.moved` out of an end |
| `work`, `task`, `schedule`, `alert`, `people` | boolean, boolean, text, text, text[] | born; `schedule` also steps, when the run ends |
| `nothing` | boolean | steps: a run that found nothing |
| `source` | text | born, `engine.reworded` |
| `lands`, `homes` | boolean, text[] | born, carries, steps, `engine.reworded` |
| `breached` | boolean | of an item: it broke a rule |
| `talks` | boolean | `message.*`: it has an open message |
| `writers` | text[] | born, `story.contributor-added`, `story.contributor-removed` |
| `words` | text | worded, `engine.finished` with a wording: the id, the title and the text in lower case. What the search finds by a step, a category or a tag it takes from their columns, so a move does not write the text again |
| `state` | jsonb | of an item, and each event that touches it as above: what the rules need and no column has, such as open attempts, the results of the gates, the open action, a pause, how often a step was tried |
| `tale` | jsonb | of an item: its visits and stays at each step, its checks by their event, and what the check of the rules for a story needs. It names revisions by their event |
| `visited`, `stood`, `checked` | text[], timestamptz, timestamptz | from `tale`, for the pages that choose or sum by them: the steps it was at, when it last left one, and its last check with criteria |
| `event`, `written_by` | bigint, integer | every event that writes the row |
| `stopped`, `fault`, `program` | bigint, text, text | an event of the item that cannot be worked in, and the event that mends it |

Indexes, all beginning with `factory`: `place` (unique); a partial one of the open items; a partial one of those with an open
action; `closed` and `entered` of the ended ones; `(flow, place)`; `(schedule, place)` and `(alert, place)` where there is
one; `stood`, `checked`, and partial ones of the rows that a release without `tale` wrote, of the ended ones with an open message, of the
stopped ones, of the finished ones, of the runs that found nothing, `(category, raised)` of the work, of the releases that ended, and `(repository, stands)` of the work that ended; and two GIN indexes on `people` and on `tags`. An index of `cloud.events` on the item of each event finds the events of an
item. `cloud.live_events` does not take its place: it is complete only up to `named`, and has no row for an item with an ID of more
than 1000 bytes.

No index names `tale` or `state`, also not in its condition: nearly every event writes them, and Postgres changes a row in place only when
no column of an index changes. With an index of the rows without a `tale`, a run took 10.35 ms of the processor for an event, and one without it 8.23.

### The other tables

| Table, key | Columns | Written by | Indexes beside the key |
|---|---|---|---|
| `cloud.live_revisions` `(factory, item, event, id)` | `base`, `change` text; `paths` text[] | revisions, only when the content is new. A row never changes, but for one thing: `satelle-server` empties `paths` for an item without a repository whose workflow reads no paths, where the release before still wrote them. New revisions of such an item have no row. The patch is in the event | none |
| `cloud.live_events` `(factory, item, event)` | none | of an item: a row for the subject | none |
| `cloud.live_schedules` `(factory, name)` | `state` jsonb; `event` bigint | `schedule.*`, `engine.applied`, and born and steps of a run | none |
| `cloud.live_troubles` `(factory, id)` | `ended` timestamptz; `state` jsonb | `trouble.*` | `(factory, ended)` |
| `cloud.live_strays` `(factory, event)` | `reached` timestamptz; `state` jsonb | `branch.past` the row; `branch.seen` and `branch.explained` `state` | `(factory, reached)` |
| `cloud.live_values` `(factory, kind, value)` | `place`, `at` bigint: the newest item that has the value, and where the value stands among its tags | with the row of an item, only when one of its values is new or gone | `(factory, kind, place, at, value)` |
| `cloud.live_sets` `(factory, version)` | `event` bigint; `source` text; `looks` jsonb, the chain of steps of each workflow, as a list draws it | `engine.applied`, `engine.tried`. The workflows are in the event | none |
| `cloud.live_sections` `(factory, section)` | `version`, `event` bigint; `at` timestamptz | every event that changes what the section shows, see [How a change is seen](#how-a-change-is-seen) | none |

An item with an ID of more than 1000 bytes has no row in `cloud.live_events`, because no index takes it. A category, repository or tag of more
than 1000 bytes has none in `cloud.live_values`, for the same reason. No form offers one of more than 100.

`cloud.live_values` holds what the form of a story offers. Without it the page of an open story went through all stories three times, for the
categories, the repositories and the tags. The program before this one does not write it. The values of an item that it wrote come with the
filling of that item's row, and until then a page reads them from the row itself. A value that only such a program took from an item is offered until that
filling too.

The way of an item and its checks were first planned as the tables `live_steps` and `live_checks`, with more columns of `live_events`. They
are the one column `tale`, because a page always reads them together for the items that it shows, and an event then writes one row and
not three.

Three things came out of the measurement, and not out of the request:

- **A revision is held once.** Today each result of a gate repeats the revision with its paths and patches. With them, the
  trail of an open story of the real ledger took 180 KB in the mean, as the measurement writes it.
- **Each schedule has a row.** Together they had 144 KB, and in one value a change to one would write them all. While both
  were otherwise, an event added 6.9 ms at the median and 27 ms at the 95th percentile, and then 3.1 and 8.1 ms. The
  figures of before are from an earlier form of the measurement, which was not kept.
- **`event` is in the key of a revision**, because an id is not enough: in the real ledger 48 revisions came
  with an id that their story already had, and with another base or other paths.

`jsonb` refuses the character `\u0000`, so it is taken out of what goes into the rows. The ledger keeps it.

## What is not kept

The tables of the second picture are gone since sto_4d8cdc53. This is what the pages read in their place.

`cloud.states`:

| Column | What a page reads instead |
|---|---|
| `form`, `made`, `remake` | nothing needs them: rows have no form, and `live.filled` says that they are there |
| `sequence`, `hash` | `live`, the same names |
| `rest` | `live.state`, `live_schedules`, `live_troubles`, `live_strays`; which item has an open action or a place, `live_items` |
| `aside` | the last event `live.at`, the first the event 1 of the ledger, the latest time `live.state` |
| `stopped`, `fault`, `program` | the item or `live`, the same names |
| `numbers`, `counted`, `digest`, `worked` | nothing: they are worked out [at a load](#what-is-next-and-why-something-waits) |
| `changed` | `live_sections.at` |

`cloud.state_items`:

| Column | What a page reads instead |
|---|---|
| `form`, `small` | nothing needs them |
| `held` | `live_items.open`, and `talks` for an ended item with an open message |
| `brief`, `body` | the columns and `state` of `live_items`, and `live_revisions`. The text is in the event `worded`, a patch in the event of its revision, the text of a message in the event that has its number |
| `side` | its events by the index of `cloud.events` on the item, its way, stays, checks and trail `live_items.tale`, and who judged a gate and which answer belongs to which question those events |
| `stays` | `live_items.tale` |
| `seq` | `live_items.closed` |
| all others | `live_items`, the same names |

The other tables:

| Table | What a page reads instead |
|---|---|
| `cloud.state_sets` | the event that `live_sets.event` names |
| `cloud.state_acts` | the event that the act in `cloud.acts` names. An act of a ledger that came from another server has no row there, so an address of such an act finds nothing |
| `cloud.state_troubles` | `live_troubles` |
| `cloud.state_strays` | `live_strays`, and the event it names |
| `cloud.forms`: `form`, `layout`, `since` | nothing needs it. It served only to read bytes of another release and to say when they were deleted, and there are no such bytes |

A set of workflows and a revision never change, so a copy may hold them in memory once it has read them, up to a fixed
number, and need not ask whether they still hold. Besides, it holds the [sections](#what-a-copy-keeps-of-sections) that it worked out
in the last second, and nothing else of a factory: neither items nor the ledger.

Two things are kept although the ledger has them:

- **`words`.** The search looks for parts of words in every story. In the text of 20,000 stories that took 46 ms with
  `words`, and 515 ms by the events.
- **The reasons that the rules read**, in `state`. What is next can have the reason of a gate in it, and without them a load
  would open an event for each result. In the real ledger 213 open items had 600 results.

## How an event reaches its rows

`satelle-hub` alone stores the events of the machines, through `add` in `cloud/store/hub.go`. One function that `add` calls, in
`cloud/store/live.go`, writes the live rows. The
login of the hub may read, add and change them.

The function is Go and uses the rules in `engine`. In PL/pgSQL they would be there twice and could judge differently.
`engine` imports nothing of `cloud`, so `cloud/store` can import it.

All of this is under the lock of the factory that `begin` in `cloud/store/prime.go` takes today:

1. The events are stored as before.
2. In one round trip the row of `live` and the items that the events name are read, each with its revisions, and a savepoint is set.
3. The rules run in the program. Where they ask for more, it is read then: the items that these refer to, those with an open action,
   and for a gate for room or a look the open ones.
4. The rows that changed and the sums in `live` are written in one batch.
5. The sections that changed are raised as the last write of the transaction, see [How a change is seen](#how-a-change-is-seen).

Several events in one transaction read and write each row once. In the busy hour an event needed 20 statements in all at the
median, and 22 at the 95th percentile.

### The rules that look past the item

| Rule in `engine` | What it does today | What it reads and writes with live rows |
|---|---|---|
| `elapses` | adds the time since the last event to every item that is at a place | `live.worked` is the sum of these times, and `live.crowd` the sum of each time multiplied by `placed`. An item keeps both sums as they were when it came to its place. The difference is its share, so no other row is written |
| `opens` | hands the next waiting question to a person | the items with an open action, by their index, and the open troubles |
| `goesOn` | asks whether an item keeps its place | only for an item at a place. Where its workflow has a gate for room or a look, also the narrow columns of all open items |
| `restsNow` | lets items rest and go on with a trouble | the items of that trouble |
| `under`, `posed`, and the answer to a message | find one item by its revision, by a mark or by a message | `live_items` by the key, after one look in `live_revisions`, `live.state` or `live_events` |

`engine/live.go` gives the rules their rows and says what changed. It names no table.

## How long the factory is locked

The busiest hour of the real ledger had 1443 events, with 154 open items at its end. In milliseconds, by the program that writes the
rows:

| One event | Median | 95th percentile |
|---|---|---|
| from the lock to the end of the commit, the event alone | 0.59 | 2.69 |
| the same with its live rows and the rules | 5.05 | 13.45 |
| **longer in all** | **4.41** | **10.55** |

Two more runs gave 4.40 and 10.55, and 4.36 and 10.50. A run after the revisions came to be read with their item gave 3.82 and 9.43. The processor worked 5.7 ms more for an event, in the mean: 3.0 ms in the
program with the rules, and 2.7 ms in Postgres. That is 8 seconds in the busiest hour. The loop that wrote `cloud.states` took 63 to 89 statements and
about 0.6 s in the database for an event, as measured on the running server on 2026-12-29, after the event was stored. It has ended.

With `tale`, the troubles, the strays and the sections, measured on 2026-12-31 on the same hour of the ledger of 129,939 events with 154 open
items, on the same machine beside other work: the factory was locked 5.89 ms longer at the median and 18.02 ms at the 95th percentile, and the
processor worked 8.2 ms more for an event in the mean, 4.6 ms in the program and 3.6 ms in Postgres.

With `cloud.live_values` and the three indexes that came with it, measured on 2026-12-31 on the busiest hour of the ledger of 133,541 events, on a
faster machine beside other work: 4.49 ms longer at the median and 16.01 ms at the 95th percentile, and 6.3 ms more of the processor, 3.8 ms in
the program and 2.6 ms in Postgres.

**The limit for each step after this one, by the same command, with a whole processor, on the events of the busiest hour:**

- the factory is locked at most 10 ms longer at the median, and at most 50 ms longer at the 95th percentile;
- program and Postgres together work at most 10 ms more for an event, in the mean.

If every event took the 50 ms, the lock would be held 72 seconds longer in that hour, which is 2 percent of it. The second
line is there because `satelle-server` is held back for its use of the processor, and not for its number of statements. A
step above the limit reads or writes less. The limit is not raised to fit.

On Fly it will be longer. With the live rows an event needs up to two more round trips to the database, and a statement took
4 to 24 ms there on 2026-12-29. That was not measured for this design.

## What is next and why something waits

This is worked out **at a load**, or for the loads of one second together, from the live rows of the open items, by `Decide`, `Holding` and `WhatNext` in `engine`. The
numbers of the menu and of the list of factories come from the same function.

| | 20,000 stories, 104 items open | real ledger, 213 items open |
|---|---|---|
| at a load, median and 95th percentile | 15.0 and 23.7 ms | 32.3 and 43.0 ms |
| of it, reading the rows | 13.7 and 20.4 ms | 27.8 and 38.3 ms |
| rows, statements | 106, 4 | 318, 4 |
| processor for a load, program and Postgres | 19.4 and 6.5 ms | 38.7 and 17.9 ms |
| the first load of a copy, which reads each revision, median | 14.7 ms | 49.7 ms |
| stored with the event, on top of what it takes already | 17.2 and 24.8 ms | 35.6 and 46.8 ms |
| processor for storing it, program and Postgres | 22.2 and 7.7 ms | 46.4 and 19.2 ms |

These are of the trial. A load depends on the number of open items and not on that of all stories: of 20,000 stories it read 106 rows.

Of an ended story to which open ones refer, a load reads only the keys of `state` that the rules look at (`LiveNarrow` in
`engine/live.go`), and the whole one only when a rule asks for it.

With the program and its pages, measured on 2026-12-30 on the real ledger of 113,420 events with 154 open items, for one load
in the mean, with the check of the sign-in:

| | Active with the menu | the numbers in the list of factories |
|---|---|---|
| time, median and 95th percentile | 43.9 and 47.0 ms | 36.8 and 41.2 ms |
| processor, program and Postgres | 40.6 and 21.5 ms | 32.8 and 21.2 ms |
| **processor in all** | **62.1 ms** | **53.9 ms** |

These are from before a load read each state without a second copy, walked a workflow once for a decision, and had its states kept with
`lz4`. In turns with the program before that, on the same machine with much other work, a load of Active then took 125 ms of the
processor and not 151, and the numbers 111 ms and not 124.

A load may take 75 ms of the processor in the mean, and the measurement fails above that. An event was locked 3.9 ms longer at the
median and 10.3 ms at the 95th percentile, and took 5.2 ms more of the processor.

The full measurement of the program after that, but before Active read the last event of each row, took at best 78.7 ms of the processor for a load of Active and 61.6 ms for the numbers,
beside other work of the machine, and a load of Active took 17% less than before in runs taken in turns, 125.0 ms against 151.1. So 75 ms
was not shown for Active, and a note of the orchestrator of the factory, 123924 of 2026-12-30, let it through.

Reasons for the load:

- **The lock.** Stored with the event, the factory would be locked 36 ms longer at the median. That alone is above the limit.
- **The processor.** Stored, the busiest hour costs 95 s of processor, whether anybody looks or not. A load costs 57 ms, so
  storing is cheaper only above about 1,700 loads an hour. Loads that come together
  [share one result](#what-a-copy-keeps-of-sections).
- **It would be wrong.** The result also depends on the clock, on machines that come and go and on acts that wait. None of
  these is an event, so a stored result would need the loop again.

## How many statements a page takes

At most 10 for each page that [`make measure-pages`](RUN.md#what-the-pages-cost-on-a-real-ledger) loads, with the check of the sign-in, which also
notes the visit. The look at a factory that somebody has open, every 5 seconds, is not made by a load and is not among them. Eight are the
same for every page: the sign-in, the begin and the end of the snapshot, the row of `live`, the open items, what these name, the machines
and the acts. So a page has two for its own content. Therefore the page of one item is told to the reading of the open items, which brings
an ended one with it, and one statement returns the `tale`, the numbers of all events of the item, the at most 100
events that the page shows with those that these name, and the texts. The list counts all its groups in one statement and reads its rows in
another.

Measured on 2026-12-31 with the made-up ledger, 120 machines and a whole processor, beside other work: the first page, `needs`, `inbox`, `agents`,
`workflows`, `tasks` and `status` take 8 statements, `process`, `machines`, `epics`, `performance` and an ended story 9, and `stories` and an open story 10.
The sign-in that notes the visit is one of them.

A page that shows the same reads the same rows, however many stories have ended. How many ended stories the list hides is `places` less
the open items and the runs that found nothing, so no ended row is read for it. A number under a filter or a repository, of an epic, or of the days of the figures
is counted in Postgres from their rows, so there it goes through as many rows as it counts. A search goes through all stories that it may find.
The rows that Postgres sends stay the same.

## What a request may read

- **Only what is there.** A request reads rows that were written when the events came in. It works nothing out from events.
  What is not filled yet is said to be missing, and the filler brings it.
- **At most its bound.** Each read of a request has a bound in rows and in bytes. A column that can be large is
  read only for the one item that is shown: `paths` of `live_revisions`, `state` and `tale` of `live_items`, and the text of an event.
- **Also just after a start.** The bound does not depend on what the process remembers. A cold start reads what a warm server reads.

`TestEveryRequestReadsNoMoreThanItsBoundAlsoJustAfterAStart` in `cloud/web/bounds_test.go` holds `satelle-server` and `satelle-hub` to it.
It asks each route, each tool of the AI clients, and each view and act of the tools `read` and `do`. A server that has just started answers each of them, and the test
counts the rows and the bytes that Postgres sends for it. The bounds are in `cloud/web/testdata/bounds.txt`, one line for each
request: rows, bytes, name. A route, a tool or a view without a line fails the test.

A bound is found by running the test several times on main. The bound of rows is what was counted, since it is the same in every run.
The bound of bytes is the most that was counted, and on top of it the difference between the most and the least that the runs showed
for that request, since some values vary in length. So a request that reads one row more for each open story fails.

These reads are still far too much. The numbers are of the factory of the test, with 32 open items, 32 ended ones and three events of 280 KB:

| Read | Where | What it reads too much |
|---|---|---|
| the open items, for each page of a factory, for nearly every tool and for `GET /v1/items/{item}` | `liveItem` with `liveOpen` in `cloud/store/live.go` | `state` of every open item, with the reasons of its gates: 0.9 MB. Seven parts of the tool `read` do it twice |
| the items that a list shows, in `read` with `find` and in `stories` | the same, by `liveNamed` | `paths` of every revision of each item on the list: 1.3 MB |
| the events for a machine and for `GET /events` | `Events` in `cloud/store/hub.go` and `cloud/store/server.go` | 500 whole events, with no bound in bytes: 3.8 MB |
| `POST /v1/query`, and the parts of `read` that are asked there too | `status`, `Facts` and `events` in `cloud/store/ask.go` | whole items with all `paths` and `state`, and the text of the events: up to 4.9 MB |
| the tool `read` | `fills` in `cloud/pages/read.go` | the words of every item, from their events |
| `POST /replay` | `cloud/store/replay.go` | every event of the factory, since it writes the rows anew |

Whoever mends one of them lowers the bounds of its requests in the same change, and takes its line out of this table.

## How a column is added

1. A new version of the schema adds the column. It may be null and has no default, so Postgres does not write the table anew.
2. A program writes `written_by` with each row: the version of the schema that it knows. The program before writes its own,
   lower number. So each row that lacks the column can be told, also one that was filled already and that the program before
   has written since.
3. A filler in `satelle-server` takes such rows in small batches, each in a short transaction under the lock of the factory.
   It works the column out from the row, or from the events of that one item, by the index of `cloud.events` on the item. It never reads the whole ledger.
   A row lacks its `tale` when that is empty, or when `written_by` is below the version that brought it.
4. Until a row is filled, a page leaves it out of its figures, and says beside them that stories are still being read. What a page
   shows of one story it works out for that row with the same function: for at most 20 rows in one load, one after the other, and it
   begins no further row once that has taken half a second. An answer to an AI client keeps to the same limits.
5. The filler ends when no row is left. While the program before still runs, its events leave new rows with a lower number,
   and the filler takes those too.

`state` is changed key by key with `||`. A program leaves alone each key that it does not know, so the one before does not
drop what the new one wrote. A key that has become empty is written as null.

A column goes in the way of [HOSTING.md](HOSTING.md): in a release after the one that stopped using it.

## The first filling, and a factory that joins

**A factory that was never filled.** The releases before filled it from `cloud.states`. A server that skipped them has factories without
rows. The filler makes those from the ledger, with the same code as [the repair that a person starts](HOSTING.md#the-live-rows): into
tables of their own, in parts of 500 events, which are exchanged for the live ones in one transaction at the end. `cloud.replays` says
which copy does it and how far it is. When nothing was heard of that copy for a minute, another begins again. Until `filled` is
set, the pages of that factory say how far it is read. A new factory has its rows from its first event.

A program that knows no live rows stores events and leaves `live.sequence` behind. Whoever comes next, a writer or a load,
first works in what is missing. When more than one batch is missing, it sets `filling`, and the filler does the rest.

**A factory that joins with a long ledger.** Its events come in batches and go through `add` like all others, so it needs no
replay afterwards. With the program, a batch of 500 events of the real ledger took 218 ms at the median and 415 ms at the 95th
percentile. With batches of 500 in the trial:

| | 85,706 events, 20,000 items | real ledger, 105,378 events |
|---|---|---|
| a batch with rows and rules, median and 95th percentile | 71 and 105 ms | 110 and 319 ms |
| of it, storing the events | 16 and 28 ms | 27 and 147 ms |
| for each event | 0.15 ms | 0.27 ms |
| the whole ledger but for its busiest hour | 13 s | 29 s |

The limit above holds for the events as they come in a busy hour, and not for such a batch.

## An event that cannot be worked in

The event is stored in any case. When the rules refuse it, or its rows cannot be written:

1. The program goes back to the savepoint. The event stays, and what was written of its rows is gone.
2. It writes to the item of the event: `stopped` the number of the event, `fault` why, `program` its version. When the event
   is about no item, these go to `live`.
3. Later events of that item are stored, get their row in `live_events`, and change nothing else of it. All other items go on.

The page shows the item as it was before that event, and says since which event it is behind and why. The list and Active mark
it, and count it by its last known step. When `live` is stopped, items still go on, and the pages say what is behind.

A program of another version tries again, from the event in `stopped` and with the events of that item alone. When it
succeeds, it empties the three columns.

A lost connection, or a table that is not there, is no such fault. Then the transaction fails as a whole, the machine is
told so and sends the events again, as today.

## Postgres

| Used for | Feature | Since |
|---|---|---|
| the lock | advisory locks that end with the transaction | [9.1](https://www.postgresql.org/docs/9.1/release-9-1.html) |
| going back | savepoints | [8.0](https://www.postgresql.org/docs/8.0/release-8-0.html) |
| the open items | partial indexes | [7.2](https://www.postgresql.org/docs/7.2/release-7-2.html) |
| tags and people | GIN indexes | [8.2](https://www.postgresql.org/docs/8.2/release-8-2.html) |
| changing a row in place | heap-only tuples, `fillfactor` | [8.3](https://www.postgresql.org/docs/8.3/release-8-3.html), [8.2](https://www.postgresql.org/docs/8.2/release-8-2.html) |
| telling of a change | `pg_notify` with a text | [9.0](https://www.postgresql.org/docs/9.0/release-9-0.html) |
| what has no column | `jsonb` | [9.4](https://www.postgresql.org/docs/9.4/release-9-4.html) |
| many rows in one statement | `unnest` with several arrays | [9.4](https://www.postgresql.org/docs/9.4/release-9-4.html) |
| writing or changing | `INSERT ... ON CONFLICT` | [9.5](https://www.postgresql.org/docs/9.5/release-9-5.html) |
| changing one key | `jsonb` with `\|\|` | [9.5](https://www.postgresql.org/docs/9.5/release-9-5.html) |
| finding a value in it | SQL/JSON paths | [12](https://www.postgresql.org/docs/12/release-12.html) |
| reading `live_items.state` faster | `lz4` for a long value, where the server is built with it. Else the state is kept with the compression of that server, and nothing else differs | [14](https://www.postgresql.org/docs/14/release-14.html) |
| a new column | adding one [without writing the table anew](https://www.postgresql.org/docs/16/sql-altertable.html) | without a default in every version; with a constant one since [11](https://www.postgresql.org/docs/11/release-11.html) |

So the oldest version that has all that is needed is 12, and 16 lacks nothing. The measurement ran on 16.16 and on 17.12, with the
same rows and nearly the same times. No extension is used.

What later versions would bring. Nothing rests on it:

- [17](https://www.postgresql.org/docs/17/release-17.html): `JSON_TABLE`, which reads `jsonb` as rows; `MERGE` with
  `RETURNING`; a vacuum that needs less memory.
- [18](https://www.postgresql.org/docs/18/release-18.html): columns that are worked out when they are read; an index that
  also serves when its first column is not asked for; the old and the new value in `RETURNING`; several reads from the disk
  at once.

`look.sh settings`, in the folder `scripts` of the repository that sets up the running servers, reads `server_version` of
their database.

## Triggers and notices

- **Triggers: none.** The rules are in Go. `one_prime` and `only_prime`, which are there today, stay as they are. They run
  inside a statement, so they work through a pooler in transaction mode.
- **One notice:** `pg_notify('live', ...)` with the number of the factory and the names of the sections, in the transaction
  that changed them. Postgres sends it when that commits, and not at all when it does not.

| | Through a pooler in transaction mode |
|---|---|
| sending, `pg_notify` | works |
| hearing, `LISTEN` | does not work: it belongs to one session, and the pooler gives that to others. [PgBouncer](https://www.pgbouncer.org/features.html) says so |

So nothing rests on the notice alone. `live_sections` holds the same, and whoever missed a notice reads it there. No service
and no program is added. What many writers at once cost each other by the notice was not measured.

## How a change is seen

A section is a part of a page with a name of the program: `active`, `agents`, `epics`, `flows` for the page of the workflows, `inbox`, `machines`,
`members`, `menu`, `needs`, `performance`, `settings`, `status`, `stories`, `tasks`, `waits`, and `item:ID` for the page of one item. An ID of more than
1000 bytes stands there as its hash. Its row in `live_sections`
has a `version` that rises with each change, and the `event` that changed it last. So these are one read by the key each:

- "Has it changed since I read it?" The version is another one.
- "Has it changed since event N?" `event` is above N. This holds for changes by events alone. For all others the version is asked.

A view of one item uses `live_items.event` in the same way.

What is no event raises the version too, in the transaction that stores it: a machine that comes, goes or tells something
new, an act that is sent, taken or called back, a member. A machine that only renews its lease raises nothing. In doubt a section is
raised: a rise too many costs one reading, and a missing one would leave a page old. Not all of these hold the lock of the factory, since an act is
stored without it. So the function `cloud.raises` takes a lock of its own for the sections of a factory. It is the last write of
each transaction, so whoever has that lock waits for no other.

While copies of the release before run, a change by them that is no event raises no section. Their next event raises all, once it is worked in.

What changes by time alone, such as a lease that runs out, has no writer. A section is given out with the moment at which it
next changes by itself, and is asked for again then.

### What a copy keeps of sections

A section that many ask for within one second is worked out once. Each copy of `satelle-server` keeps in its memory what it has worked out: the
part of a page below its head, and the answer of a tool to an AI client. It is `shares` in `cloud/pages/share.go`.

| | |
|---|---|
| For how long | at most one second from the moment at which the work on it began |
| How much | at most 16 MiB of a copy, for all factories. The oldest section goes first, and one that is larger than that is not kept |
| For whom | for whoever asks for the same address with the same rights. A page with a form or with what one person may do is kept for that person and their sign-in alone: a story, an act, a question, a task, the process, the list Actions and the view of one thing. The members, GitHub, Slack and an issue are not kept |
| While it is worked out | whoever asks waits for that result. The work goes on when the one who began it breaks off, and ends when nobody waits any more |
| What is not kept | a fault, a page that is behind or not filled yet, and the answer to a form that was sent |

It holds no items and nothing of the ledger.

The statement that checks the sign-in also reads how the factory stands, so it costs no statement of its own. A section is given out only when the
factory stands as it did when the work on it began:

- the number of the last event, which is another one as soon as an event is stored, through whichever copy or service;
- the sum of the versions of its sections, which every act, every machine that comes or goes and every change of a member raises;
- which machines are there, serve, lead and are silent, by the clock of the database;
- for the machines, the status and the view of one thing also when each machine was heard last, since they show it. So these are worked out anew after each call of
  a machine.

The rights come from the same statement, so a change of them holds for the next request. And a section ends at the moment at which something in it changes by
the time, as `NextTurn` in `engine/turn.go` works it out: a limit, a schedule, an exception or an item that is at rest. An age, as in "3m ago", is put in
when a page is given out.

Two things can be up to one second old: the load of the last day, and what is left of an `agent_wait` in the text of a reason.

| Story | What it builds on |
|---|---|
| sto_022d61a0 | one function works out a section, from rows in the database and from the local state on a machine |
| sto_a541c921 | a refresh sends the versions that the page has, and fetches the sections with another one |
| sto_541089e1, which is done, in place of sto_e668fa87 | [a copy keeps a section](#what-a-copy-keeps-of-sections) for one second at most, for whoever has the same rights. It is not used after the next change, nor after the moment at which it changes by itself |
| sto_6ebea44d | a copy listens for the notice where the address gives it a session of its own. It finds that out by a notice to itself, so there is no setting. Else it looks at `live_sections` |

**Open for sto_6ebea44d.** Its AC6 wants news within 3 seconds also through a pooler, and its AC9 allows a copy one look in 30
seconds. With `LISTEN` out of reach, `live_sections` alone cannot give both. That story has to decide between a look every
few seconds through a pooler and another way from copy to copy. This page adds none.

## On a machine

`satelle status`, `satelle begin`, `satelle story ls` and `satelle story show` read files in `.satelle/runtime`, with a
server and without one:

- `state.db`, the state of the factory as this machine has worked it out, and `ledger.db`, the ledger, for the events after
  it and for texts;
- with a server also `joined.json`, what the hub said last, such as the other machines. `satelle serve` brings new
  events into `ledger.db`.

`satelle query --server` has the hub read live rows, and no other command does. `satelle services` asks only how far they are behind. Live rows do not come to a machine. So for sto_1f039227 the shared thing is the function
that works out a section, and not the store. `state.db` keeps its bytes and its form, so `internal/whole` stays, with what
the machines need of it.

## The steps

| Step | What the pages read after it |
|---|---|
| sto_b42a3b3a, which is done: the five tables that [the tables](#the-tables) names, writing them, filling them | the list of stories from live rows. All else from `cloud.states` and `cloud.state_*`, which the loop went on writing then |
| sto_38b28b25, which is done: [the repair that a person starts](HOSTING.md#the-live-rows) | the same |
| sto_3e1d610a, which is done: `cloud.live_events` with its key alone, and `named` in `cloud.live` | the answers to the questions of AI clients and machines from live rows, but for `actions` and for `messages` that name no item, as [Hosting](HOSTING.md#the-live-rows) lists them. The views of an AI client as before |
| sto_1544a159, which is done: the columns `turned` and `turned_to` of `live`, an index of the ended items by `closed`, and `lz4` for `live_items.state` | also Active, the menu and the numbers in the list of factories from live rows |
| sto_0d9bcf1a, which is done, in place of sto_53e32693: the columns `tale`, `visited`, `stood`, `checked`, `breached` and `talks` of `live_items` and `added` of `live`, the tables `live_troubles`, `live_strays`, `live_values` and `live_sections`, and the filler that fills a column from the item | every page and every answer to an AI client or a service from live rows. The loop has ended, and so has the making again |
| sto_4d8cdc53, which is done, in place of sto_1de4097b: the nine tables of the second picture are dropped | the same |

**Version 48 of the schema dropped all nine tables**, `cloud.state_rows` and `cloud.state_lines` among them, and raised the lowest
version to 46. A release before v2.3.484 still needs them, and does not start on that schema.

Where the design departs from the request:

| Departure | Why |
|---|---|
| `words` repeats text of the ledger | a search by the events took 11 times as long |
| the reasons that the rules read are in `state` | a load would open hundreds of events |
| an event that cannot be worked in stops one item, and not the whole factory as today | [a fault stops the one item it is in](PRINCIPLES.md) |

## The measurement

```sh
make measure-live LEDGER="$folder/copy.db"
```

[RUN.md](RUN.md#what-the-pages-cost-on-a-real-ledger) says how the copy of a ledger is made, and that it stays outside every
repository. Without `LEDGER` the ledger is made up: 20,000 items, 104 of them open, and 85,706 events. It needs
[Postgres or Docker](RUN.md#prerequisites) and took a minute and a half with the real ledger. It prints fixed names and numbers, and nothing of the ledger. For
another version of Postgres, give the address of a server that is there only for this:

```sh
SATELLE_TEST_POSTGRES_URL=postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable make measure-live LEDGER="$folder/copy.db"
```

`TestTheLiveRowsOfABusyHourAreMeasured` joins two factories with the ledger, one with live rows and one without. It stores each
event of the busiest hour in both, in turns, by the function that `satelle-hub` calls. It fails when an event is above
[the limit](#how-long-the-factory-is-locked), when an event cannot be worked in, and when an item does not stand in the rows as the ledger
says.

The processor of Postgres is counted only where the test can see its processes, and else the test says that it cannot. A container
shows them when it is started with `--pid=host`.

The figures of the program are of 2026-12-29, on Linux 7.3 with an Intel Core i5-10210U and Postgres 17.12 in a container on the
same machine, which had little other work. The container of the run in the table was started with `--pid=host` and the settings of its
image, and that of the two more runs by the test. The real ledger is that of the factory that builds Satelle, with 110,039 events and 2,135 items
at the end of its busiest hour.

The figures of the trial are of the same day, with the programs of commit 607b2ad7, on Linux 6.6 with 4 processors of an Intel Xeon
Platinum 8573C and Postgres 17.12, with 105,378 events and 2,403 items. The trial wrote all the tables of this page by a copy of the rules in
the test, and is no longer there.

What they do not show:

- A story that adds a table or a column measures again.
- The trial simplified `lands`, `alert`, `breached`, `homes`, `names`, `turns` and parts of `live.state`. Neither ledger had a gate that
  judged criteria, so it wrote no checks of a gate.
- But for the run in the table, the commit does not wait for a disk. One program writes at a time, and the database is on the same machine. A shared
  processor of Fly is slower.
