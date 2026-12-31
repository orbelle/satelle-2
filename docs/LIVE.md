# Live rows: how the pages will read a factory

This page is a plan, and four of its steps are done: the list of stories, Active, the menu of every page and the numbers in the
list of factories read live rows, the owner of the server can have those of a factory written anew from its ledger, and questions
about a factory are answered from them. [The steps](#the-steps) say what is there
and what is still to come. [HOSTING.md](HOSTING.md#the-live-rows) says what runs today, and each step changes that page when it
lands.

For the other pages `satelle-server` still keeps a second picture of each factory in `cloud.states` and `cloud.state_*`, in bytes that only a
program with the same Go types can read. A loop writes it after the event is stored, and a changed Go type makes it again
from the first event. The plan replaces it:

- **The ledger is the one truth.** Everything here can be worked out from `cloud.events`.
- **Live rows hold each thing once**, in columns and `jsonb` that Postgres understands. A text that is in the ledger is read from there.
- **They are written in the transaction that stores the event**, by the program that stores it, and only those that the event touches.
- **No release makes them again.** A replay of the whole ledger is a repair that a person starts.

The figures below come from [the measurement](#the-measurement): those of the program that writes the rows, where the page says so,
and else those of the trial from which this design came. Where nothing was measured, the page says so.

## The tables

All are in the schema `cloud`, and every key begins with `factory`. None has a `form`. `cloud.live`, `cloud.live_items`,
`cloud.live_revisions`, `cloud.live_schedules` and `cloud.live_sets` are there. The other tables, and the columns and indexes that no page
reads yet, come with the step whose page reads them, as [the steps](#the-steps) say.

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
| `state` | jsonb | by key: `Limits` `engine.limited`; `Pace` `parallel.changed`; `Line` `line.ordered`, `engine.moved`, `engine.ended`; `Moved` carries, and steps at a step where stories are set aside; `Finished` `engine.moved`; `Questions` born from a question of a service; `Asks` `question.*`; `Orchestrating`, `Orchestrated` `orchestrator.*` and the events of the agent that acts; `Removed` `host.removed`; `Running` `running.*`; `Members`, `Out` `member.*`; `Landings` `engine.moved`, `engine.ended`; `Until`, the latest time seen, every event that raises it |
| `filled` | timestamptz | no event: the filler, once the factory has all its rows |
| `filling` | timestamptz | no event: the filler, with each part, and empty once it is done |
| `turned`, `turned_to` | jsonb, bigint | `trouble.*`: for an open limit or blocker that became the other, the event at which it last did, by its number; and the event up to which that holds. Both are null until the filler has written them |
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
| `breached` | boolean | of an item |
| `talks` | boolean | `message.*` |
| `writers` | text[] | born, `story.contributor-added`, `story.contributor-removed` |
| `words` | text | worded, `engine.finished` with a wording: the id, the title and the text in lower case. What the search finds by a step, a category or a tag it takes from their columns, so a move does not write the text again |
| `state` | jsonb | of an item, and each event that touches it as above: what the rules need and no column has, such as open attempts, the results of the gates, the open action, a pause, how often a step was tried |
| `trail` | jsonb | of an item: what the check of the rules for a story needs. It names revisions by their event |
| `event`, `written_by` | bigint, integer | every event that writes the row |
| `stopped`, `fault`, `program` | bigint, text, text | an event of the item that cannot be worked in, and the event that mends it |

Indexes, all beginning with `factory`: `place` (unique); a partial one of the open items; a partial one of those with an open
action; `closed` and `entered` of the ended ones; `(flow, place)`; `(schedule, place)` and `(alert, place)` where there is
one; and two GIN indexes on `people` and on `tags`. Those of the place, of the open, of the asking and of the ended ones by
`closed` and by `entered` are there, and one of the stopped ones. The columns `trail`, `breached` and `talks` are not there yet. An index of
`cloud.events` on the item of each event finds the last event of a row in the list of stories and in Active. `cloud.live_events` does not take
its place yet: it is complete only up to `named`, and has no row for an item with an ID of more than 1000 bytes.

### The other tables

| Table, key | Columns | Written by | Indexes beside the key |
|---|---|---|---|
| `cloud.live_revisions` `(factory, item, event, id)` | `base`, `change` text; `paths` text[] | revisions, only when the content is new. A row never changes, but for one thing: `satelle-server` empties `paths` for an item without a repository whose workflow reads no paths, where the release before still wrote them. New revisions of such an item have no row. The patch is in the event | none |
| `cloud.live_steps` `(factory, item, event)` | `step` text; `stands` boolean, false while it is paused or ended; `visit` integer; `by_hand`, `skipped` boolean; `at`, `until` timestamptz | steps, `engine.paused`, `engine.unpaused`: a new row, and `until` and `skipped` of the row before | `(factory, until)` |
| `cloud.live_events` `(factory, item, event)` | `at` timestamptz; `act` text; `names` bigint[] | of an item: a row for the subject and one for each request that is taken up. `act` when an act of a person made it, `names` the events that it answers or ends | `(factory, act)` where there is one |
| `cloud.live_checks` `(factory, item, event)` | `gate`, `step` text; `at` timestamptz; `worded` bigint | `engine.finished` with criteria. The criteria are in the event | `(factory, at)` |
| `cloud.live_schedules` `(factory, name)` | `state` jsonb; `event` bigint | `schedule.*`, `engine.applied`, and born and steps of a run | none |
| `cloud.live_troubles` `(factory, id)` | `kind` text; `since`, `ended` timestamptz; `items` text[]; `turns`, `state` jsonb | `trouble.raised` all; `trouble.ended` and `trouble.resolved` `ended`; every `trouble.*` `turns`, and `kind`, `items` and `state` when they change; an event that hands a waiting question on, `state` | `(factory, ended)` |
| `cloud.live_strays` `(factory, event)` | `reached` timestamptz; `said` boolean; `explained` text | `branch.past` the row; `branch.seen` `said`; `branch.explained` `explained` | `(factory, reached)` |
| `cloud.live_sets` `(factory, version)` | `event` bigint; `source` text; `looks` jsonb, the chain of steps of each workflow, as a list draws it | `engine.applied`, `engine.tried`. The workflows are in the event | none |
| `cloud.live_sections` `(factory, section)` | `version`, `event` bigint; `at` timestamptz | every event that changes what the section shows, see [How a change is seen](#how-a-change-is-seen) | none |

Of `cloud.live_events` the key is there. `at`, `act`, `names` and the rows for the requests that are taken up come with the
page that reads them. sto_53e32693, and sto_0d9bcf1a in its place, need not do again what a question reads. An item with an ID of more than 1000 bytes
has no row there, because no index takes it.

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
| `side` | its events `live_events`, its way and stays `live_steps`, its checks `live_checks`, its trail `live_items.trail`, who judged a gate and which answer belongs to which question the events that `live_events.names` leads to |
| `stays`, `stood`, `visited` | `live_steps` |
| `checked` | `live_checks.at` |
| `seq` | `live_items.closed` |
| all others | `live_items`, the same names |

The other tables:

| Table | What a page reads instead |
|---|---|
| `cloud.state_sets` | the event that `live_sets.event` names |
| `cloud.state_acts` | `live_events` by `act`, and that event |
| `cloud.state_troubles` | `live_troubles` |
| `cloud.state_strays` | `live_strays`, and the event it names |
| `cloud.forms`: `form`, `layout`, `since` | nothing needs it. It serves only to read bytes of another release and to say when they are deleted, and there are no such bytes |

A set of workflows and a revision never change, so a copy may hold them in memory once it has read them, up to a fixed
number, and need not ask whether they still hold. It holds nothing else of a factory.

Two things are kept although the ledger has them:

- **`words`.** The search looks for parts of words in every story. In the text of 20,000 stories that took 46 ms with
  `words`, and 515 ms by the events.
- **The reasons that the rules read**, in `state`. What is next can have the reason of a gate in it, and without them a load
  would open an event for each result. In the real ledger 213 open items had 600 results.

## How an event reaches its rows

`satelle-hub` stores the events of the machines, and `satelle-server` those of machines that were not told of a hub. Both do
it through `add` in `cloud/store/hub.go`. One function that `add` calls, in `cloud/store/live.go`, writes the live rows, for both. The
login of the hub may read, add and change them.

The function is Go and uses the rules in `engine`. In PL/pgSQL they would be there twice and could judge differently.
`engine` imports nothing of `cloud`, so `cloud/store` can import it.

All of this is under the lock of the factory that `begin` in `cloud/store/prime.go` takes today:

1. The events are stored as before.
2. In one round trip the row of `live` and the items that the events name are read, each with its revisions, and a savepoint is set.
3. The rules run in the program. Where they ask for more, it is read then: the items that these refer to, those with an open action,
   and for a gate for room or a look the open ones.
4. The rows that changed and the sums in `live` are written in one batch. `live_sections` comes with its story.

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
program with the rules, and 2.7 ms in Postgres. That is 8 seconds in the busiest hour. The loop that writes `cloud.states` took 63 to 89 statements and
about 0.6 s in the database for an event, as measured on the running server on 2026-12-29, and still runs after the event is stored,
until [the last page has moved](#the-steps).

**The limit for each step after this one, by the same command, with a whole processor, on the events of the busiest hour:**

- the factory is locked at most 10 ms longer at the median, and at most 50 ms longer at the 95th percentile;
- program and Postgres together work at most 10 ms more for an event, in the mean.

If every event took the 50 ms, the lock would be held 72 seconds longer in that hour, which is 2 percent of it. The second
line is there because `satelle-server` is held back for its use of the processor, and not for its number of statements. A
step above the limit reads or writes less. The limit is not raised to fit.

On Fly it will be longer. With the live rows an event needs up to two more round trips to the database, and a statement took
4 to 24 ms there on 2026-12-29. That was not measured for this design.

## What is next and why something waits

This is worked out **at a load**, from the live rows of the open items, by `Decide`, `Holding` and `WhatNext` in `engine`. The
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
  storing is cheaper only above about 1,700 loads an hour. Short of that many, sto_e668fa87 has loads that come together
  share one result.
- **It would be wrong.** The result also depends on the clock, on machines that come and go and on acts that wait. None of
  these is an event, so a stored result would need the loop again.

## How a column is added

1. A new version of the schema adds the column. It may be null and has no default, so Postgres does not write the table anew.
2. A program writes `written_by` with each row: the version of the schema that it knows. The program before writes its own,
   lower number. So each row that lacks the column can be told, also one that was filled already and that the program before
   has written since.
3. A filler in `satelle-server` takes such rows in small batches, each in a short transaction under the lock of the factory.
   It works the column out from the row, or from the events of that one item, by `live_events`. It never reads the whole ledger.
4. Until a row is filled, a page that needs the column works it out for that row with the same function.
5. The filler ends when no row is left. While the program before still runs, its events leave new rows with a lower number,
   and the filler takes those too.

`state` is changed key by key with `||`. A program leaves alone each key that it does not know, so the one before does not
drop what the new one wrote. A key that has become empty is written as null.

A column goes in the way of [HOSTING.md](HOSTING.md): in a release after the one that stopped using it.

## The first filling, and a factory that joins

**The factories that are there.** A filler in `satelle-server` goes through them one by one, in the background:

1. It reads the newest state that is made, in `cloud.states` and `cloud.state_*`, with its layout from `cloud.forms`, and
   writes the live rows from it, item by item and the open ones first. Each part of at most 100 items is a short transaction of its
   own, which reads the state and writes the rows over one connection. Between two parts it holds no connection.
2. The state may go on between two parts. The filler keeps which version of each row of `cloud.state_items` it filled from, as
   Postgres numbers the versions of a row. Each part fills those that are of another version now. So an item is filled again
   whatever changed it: an event about it, one about another item, or a state of another form. No list of such events is
   kept. At the end all rows are of the same event.
3. The state does not say which event brought a revision. For that it reads the events of the item that brought one, by their
   numbers. It runs no rule on them. Nor does the state say which event brought a version of the workflows, and no column or
   index of `cloud.events` does. So the filler first looks for those through the whole ledger, in parts of 500 events, each a
   short transaction of its own.
4. It works in the events that came after that state, by their numbers, in parts that hold the lock of the factory. The last of them
   sets `filled`. The parts before hold no lock that an event waits for: no event writes a live row of a factory that is not filled.

`filling` in `cloud.live` says when the filler last wrote a part. Another copy of `satelle-server` leaves the factory alone until that is a
minute ago, and then begins the filling again.

Until `filled` is set, the pages read as before. No ledger is replayed. A factory
without a made state waits until the loop has made one. A new factory has its rows from its first event.

**What a first filling costs.** Measured on the real ledger of 111,004 events, with its state made and nothing else at work, on a
machine of the factory:

| | |
|---|---|
| the whole filling of 2,670 items, without its pauses | 14 s |
| of it, looking for the 512 events that brought the 190 versions of the workflows, in 223 statements | 2.6 s |
| one such statement, median, 95th percentile and longest | 8, 31 and 83 ms |

The server rests after each part for twice as long as the part took, so there it takes at least three times as long. On Fly it
was not measured.

A program that knows no live rows stores events and leaves `live.sequence` behind. Whoever comes next, a writer or a load,
first works in what is missing. When more than one batch is missing, the filler does it.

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

A section is a part of a page with a name of the program, such as the list of stories or Active. Its row in `live_sections`
has a `version` that rises with each change, and the `event` that changed it last. So these are one read by the key each:

- "Has it changed since I read it?" The version is another one.
- "Has it changed since event N?" `event` is above N. This holds for changes by events alone. For all others the version is asked.

A view of one item uses `live_items.event` in the same way.

What is no event raises the version too, in the transaction that stores it: a machine that comes, goes or tells something
new, an act that is sent, taken or called back, a member. Not all of these hold the lock of the factory, since an act is
stored without it. The lock of the row in `live_sections` is enough, and every program writes the sections in the order of their names, so
that no two wait for each other.

What changes by time alone, such as a lease that runs out, has no writer. A section is given out with the moment at which it
next changes by itself, and is asked for again then.

| Story | What it builds on |
|---|---|
| sto_022d61a0 | one function works out a section, from rows on the server and from the local state on a machine |
| sto_a541c921 | a refresh sends the versions that the page has, and fetches the sections with another one |
| sto_e668fa87 | a copy keeps a section under its name, its version and the rights of the asker. It is not used after the moment at which it changes by itself |
| sto_6ebea44d | a copy listens for the notice where the address gives it a session of its own. It finds that out by a notice to itself, so there is no setting. Else it looks at `live_sections` |

**Open for sto_6ebea44d.** Its AC6 wants news within 3 seconds also through a pooler, and its AC9 allows a copy one look in 30
seconds. With `LISTEN` out of reach, `live_sections` alone cannot give both. That story has to decide between a look every
few seconds through a pooler and another way from copy to copy. This page adds none.

## On a machine

`satelle status`, `satelle begin`, `satelle story ls` and `satelle story show` read files in `.satelle/runtime`, with a
server and without one:

- `state.db`, the state of the factory as this machine has worked it out, and `ledger.db`, the ledger, for the events after
  it and for texts;
- with a server also `joined.json`, what the server said last, such as the other machines. `satelle serve` brings new
  events into `ledger.db`.

`satelle query --server` has the server read live rows, and no other command does. `satelle services` asks only how far they are behind. Live rows do not come to a machine. So for sto_1f039227 the shared thing is the function
that works out a section, and not the store. `state.db` keeps its bytes and its form, so `internal/whole` stays, with what
the machines need of it.

## The steps

| Step | What the pages read after it |
|---|---|
| sto_b42a3b3a, which is done: the five tables that [the tables](#the-tables) names, writing them, filling them | the list of stories from live rows. All else from `cloud.states` and `cloud.state_*`, which the loop goes on writing |
| sto_38b28b25, which is done: [the repair that a person starts](HOSTING.md#the-live-rows) | the same |
| sto_3e1d610a, which is done: `cloud.live_events` with its key alone, and `named` in `cloud.live` | the answers to the questions of AI clients and machines from live rows, but for `actions` and for `messages` that name no item, as [Hosting](HOSTING.md#the-live-rows) lists them. The views of an AI client as before |
| sto_1544a159, which is done: the columns `turned` and `turned_to` of `live`, an index of the ended items by `closed`, and `lz4` for `live_items.state` | also Active, the menu and the numbers in the list of factories from live rows |
| sto_53e32693 | every page and every answer to an AI client from live rows. The loop ends, and so does the making again |
| sto_1de4097b | the same. The old tables are dropped |

**After sto_53e32693 the new program reads and writes none of `cloud.states`, `cloud.state_*` and `cloud.forms`.** The one
before still does, so no program does once that release runs on every copy.

Until then `cloud.forms` and the showing of the state before stay as they are, because a release on the way can still change
the form. `cloud.forms` goes with the other six, in the same version of the schema, which raises the lowest version. The text of
sto_1de4097b names six tables and was written before `cloud.forms` was there: it is the seventh.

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

- The tables that are still to come cost more for each event. Each step measures again.
- The trial simplified `lands`, `alert`, `breached`, `homes`, `names`, `turns` and parts of `live.state`. Neither ledger had a gate that
  judged criteria, so it wrote nothing to `live_checks`.
- But for the run in the table, the commit does not wait for a disk. One program writes at a time, and the database is on the same machine. A shared
  processor of Fly is slower.
