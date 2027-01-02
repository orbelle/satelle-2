# Running a factory

## One machine

[From nothing to the first finished story](START.md) leads an agent through the whole set-up with commands, on one
machine and then on a remote one. `satelle help start` prints it. This page is the reference for it.

Satelle needs git 2.39 or later. [What a machine needs](MACHINES.md#what-a-machine-needs) has the whole list.

`make build` builds the program, `bin/satelle`. In the root of a Git
repository that is to be the factory:

```sh
satelle init
satelle check
satelle apply
satelle story new story.toml
satelle serve
satelle status
```

`init` writes `.satelle/satelle.toml` and `.satelle/.gitignore`, and no
workflow. Write the workflows under `.satelle` and commit them before
`apply`. `satelle check .` in a worktree of a story fails when an open item
would lose what it still needs.

`init` also installs every hook that Satelle has for each agent program, as
[`satelle install hooks`](#install-the-hooks-of-satelle) does. Commit the files
that it names with `.satelle`. Where git ignores one, `init` names the line that
does it. What others wrote in a file stays. A file that cannot be read, or that
leads out of the repository, is left as it is: the factory is still made, and
`init` names the file and the reason.

`satelle status` lists the open work in the categories of
[the pages](#the-pages-of-a-factory), and what is known of each entry under it.
Under Running, a story has its step, who works on it and where, as in
`coder@home`, its title and for how long; the gate that is judged stands under it.
"machines" lists the full name of each machine beside its short one. See "What a
machine is called" in SUBSTRATE.md.
Above Actions, and only when there is one, "Put off three times, for the operator" lists the actions about an item that
stands still that [came to the operator](#close-an-action-about-an-item-that-stands-still): each with the item, for how long
it has come no nearer to its end, the answers so far with the last one last, and the next move.
The last line under an item that has not ended, `next:`, has the one thing that moves it next: a step or gate that is
under way or waits for a place, a time, another item with its ID and how it stands, a person, or the orchestrator. Or it
says that nothing moves it. `satelle story show` has it as `next`. Trials have none: their end belongs to the change
that they try.
The line that begins with `not done:` says how many items have not ended, which one has gone longest without coming
nearer to its end and for how long, and how many have nothing that moves them, by themselves or by what they wait for. An
item comes nearer to its end when it gets to a step that is new to it and not parked, see
[How long an item may stand still](SUBSTRATE.md#how-long-an-item-may-stand-still).
With `--json`, `Progress` of `satelle status` has the three as `Open`, `Longest` and `Nothing`, and each item in `Items`.
`Next` of `satelle story show` has the item. `By` says what moves it: `runs`, `place`, `time`, `item`, `person` or
`agent`, and is not there when nothing does. `Name`, `Items` and `Until` say which, and `Says` says it in words.
The hub says the same as `progress` of [the part `status`](#ask-the-hub). For a factory whose rows an earlier
release wrote, it is right only after they are
[written anew](HOSTING.md#the-live-rows) once: those rows do not hold when an item last came nearer to its end.
The line that begins with `orchestrator:` says
[whether an orchestrator session is there](#whether-an-orchestrator-session-is-there),
in a factory that sets `session.gone_after`.
"machine check not passed" names each machine that gets no work, with every part
that it lacks and why: see [Check a machine](#check-a-machine). "agents not working"
names each agent that fails, on which machine and why. It keeps only its own work
from that machine. "machines lack"
names what else a machine cannot use, such as a secret or a repository other than
that of the factory, and why. "agents kept from
secrets" there says what the machine does not allow for that, and stops no work: see
[What keeps a secret from an agent](MACHINES.md#what-keeps-a-secret-from-an-agent).
When git fails in
a repository, the line has the name of the machine, the repository and the words
of git. `repository NAME` says that git cannot work in it at all. A line about one worktree, or about the
commits of one story, holds no other story back. Satelle looks again by itself,
and the line goes once git works. A worktree that was only half made, because its
story was put on hold or serve ended meanwhile, is removed by Satelle, and the
log of serve names it with its story.

`satelle help`, or `-h` or `--help`, says what each command does, and [The files of a factory](SUBSTRATE.md)
names every key those files can hold. No hub, sign-in or network is needed.
Each command takes `--help`: `satelle COMMAND --help` prints the help of that command alone, or of each command that
begins with that word. An earlier release can take `--help` for a value, such as the name of a machine. The first one
that does not is the first whose `satelle help` says that each command takes it.
[Factories on machines of your own](MACHINES.md) says when a second machine is worth it, what loads a machine, and how a
busy one shows.

### Start from a factory that works

```sh
satelle init --from git@git.example.com:team/factory.git --revision v1
satelle init --from ../factory
satelle init --from ../shop --folder factories/small
```

SOURCE is a folder or a git address. REVISION is a commit, branch or tag of it;
without one it is what the source has checked out.

FOLDER is for a factory that is kept beside other files: a path from the top of
the source to the folder that holds `.satelle`. Without one it is the top. A path
that leads out of the source is refused, and so is a link.

- The committed `.satelle` folder is taken: workflows, agents, skills, scripts
  and the tables `machine` and `parallel`. What is not committed there is not taken.
  The [running settings](#change-how-much-runs) of the source are not taken either.
- The name, repositories, people, roles, secrets, server and machines of the
  source are not taken. `init` lists what the workflows still need of them, and
  `satelle check` lists it again until it is filled in. Further repositories
  are added in `satelle.toml`.
- Every hook of Satelle is installed, as `satelle init` does it without a source.
  Commit the files that it names with `.satelle`. The hooks of the source are not
  taken.
- An address that holds a password, a token, a query or a fragment is refused:
  git asks its credential helper.
- `init` runs nothing of the source. Its scripts run on this machine once they
  are applied, so read `.satelle/scripts` and `.satelle/skills` before
  `satelle apply`.
- The first line of `satelle.toml` names the source, the FOLDER where one was given,
  and the commit. `satelle newer` compares the two by it, see
  [Take over what is newer in the source](#take-over-what-is-newer-in-the-source). The table `from` goes before it.
- A `.satelle` folder that is already there is never overwritten.

This repository holds a small factory that is made to start others from, in the folder `starter`. Take it at the tag of
the release that `satelle version` names, so that its files fit your program:

```sh
satelle init --from https://github.com/orbelle/satelle-2.git --folder starter --revision vX.Y.Z
```

An earlier tag has no such folder, and `init` says so. Then read `.satelle/README.md`: it says what each part is for,
and lists what to change first, in order.

### Take over what is newer in the source

```sh
satelle newer                                           # what the source has changed
satelle newer --revision v2                             # up to a commit, branch or tag of it
satelle newer .satelle/skills/plan.md                   # the change of one file
```

The first line names the source, the commit that was compared and the one that your factory names. Then each file has a row:

- `changed`, `added` or `removed` is what the source did with it since the commit that your factory names.
- `changed here too` says that the file here is no longer what the source had at that commit. Look at both changes before
  you take it over.
- A file that is already the same here is left out, and so is what `init --from` does not take, such as `satelle.toml` and
  `machines.toml`.

The files here are read as they are in the checkout where you give the command, committed or not. Nothing of the source is
run, and nothing is taken over by itself.

A story takes over a single file:

1. Read the change. A script that you take over will run on your machines.
2. Raise a story that names the file and says why your factory wants it.
3. In the worktree of the story, at the top of the repository, apply the change and commit it. The gates of your factory
   judge it as any other change.

```sh
satelle newer .satelle/skills/plan.md | git apply
```

Where the file was changed here too, `git apply` can refuse. Then `git apply --reject` applies the parts that fit and
leaves the others in a file beside it, or you make the change by hand.

Once everything up to a commit is taken over or declined, a story raises the commit that your factory names to that one,
which the first line of the list gives in full. What the source had changed up to there is then no longer listed, also
what you did not take:

```toml
[from]
source = "git@git.example.com:team/factory.git"
folder = "factories/small"
commit = "0123456789abcdef0123456789abcdef01234567"
```

A factory that was not started from another one takes up a source later with the same table, in `.satelle/satelle.toml`
and by a story. Leave `folder` out when `.satelle` is at the top of the source. The commit decides what you see:

- With an older commit the list has all that the source changed since then and that is not the same here.
- With the newest commit it has only what comes later. Where the two differed at that commit already is not listed.

[The files of a factory](SUBSTRATE.md) has the three keys.

### When only a story applies the substrate

A factory can name a workflow that applies its substrate: see "Only a story applies the substrate" in
[The files of a factory](SUBSTRATE.md). `satelle apply` by hand is then refused, but for two cases. Both are for a person
who is in `apply.by`, at a terminal, with a reason that goes into the ledger:

```sh
satelle apply --first "a new factory"                               # nothing is applied yet
satelle apply --repair "the script land is broken" --story sto_1    # the workflow itself cannot run
```

- Both apply the commit that is checked out on the machine where the command is given. It must be on the branch of the
  factory, at the git remote where there is one.
- A repair is taken when this program cannot load the applied commit, or when `--story` names an open story of that
  workflow that stands still: at a parked step, on hold, or waiting for a change. When the workflow is broken and its story
  does not stop by itself, put it on hold first with `satelle hold ID REASON`.
- A repair needs no machine. It works in the same way while no machine passes its
  [check](#check-a-machine), as when the applied substrate names a wrong tool or its check script is broken: mend it, commit
  it, put the story on hold and give `satelle apply --repair REASON --story ID`. Each machine then checks itself at once by
  the mended substrate and takes work again without a restart.

The factory can also say that only somebody with the right `manage` starts such a story: see "Who starts a change of the
process" in [The files of a factory](SUBSTRATE.md). Everybody else
[asks for the change](#ask-for-a-change-of-the-process).

## Act on a story

The orchestrator or a person moves a story when its workflow leaves that to
them:

```sh
satelle story show sto_1
satelle log sto_1
satelle move sto_1 plan "the plan was wrong"
satelle move sto_1 @prior --at code
satelle move sto_1 code --adopt "the process is mended"
satelle move sto_2 cancelled "nobody can send it on"
satelle answer sto_1 approval yes "it is what I asked for"
satelle start release
```

- Read `story show` and `log` before you move a story that stopped: they hold what
  its gates said. `satelle log` without an ID is the ledger of the whole factory. With the number of a blocker or
  limit, as `satelle log 412`, it is what became of that one: see "What holds the factory back", which also says how one
  is resolved or passed on to the operator.
- The agent that does the work of the step is given the reason of such a move in full, with who gave it and when, beside
  the notes of the orchestrator. That holds for `--adopt` and for a route with gates too. Each further session of that
  step is given it, until the story leaves the step. A gate is not given it in this way, and a move that Satelle makes by
  itself after a pass or a failure adds none.
- Where the factory has each criterion judged, `story show` and the page of the story list them with their newest
  verdicts. See "A verdict for each criterion" in [The files of a factory](SUBSTRATE.md).
- For a program that reads them there are `satelle story show ID --json`,
  `satelle log --json` and `satelle doctor --json`. A program that needs only some events of the ledger asks for them as
  under [Ask for what you need in one answer](#ask-for-what-you-need-in-one-answer).
- A story that was stopped goes on under the applied workflow. Use `--at` when that
  workflow no longer has the step to go back to.
- Use `--adopt` for a story whose own version has no way to stop it, once the mended
  workflow is applied. Any other story takes the applied version when its first work
  begins, and finishes on that one unless it is stopped. See "Which version an item
  goes by" in [The files of a factory](SUBSTRATE.md).
- An item is stuck when it stands at a parked step, or waits for a person that nobody is, and no route from its step, in the
  version it has, is open to anybody. That happens when only a role that nobody holds any more may move it. A route is
  open when its condition is met and it names nobody in `by`, or names the orchestrator, `satelle`, or a person or a
  role that somebody of the factory is or holds now. A trial is never stuck.
- `satelle apply` prints a note for each open item that the change leaves stuck and that was not stuck before, with its
  step, whom it waits for and the commands that end it or take it on. It applies the commit all the same.
- A person with the right `answer` can end a stuck item or take it on, and no agent can. In a factory that describes no
  roles that is a person named under `people`. Both need a reason, and the ledger adds that no route was open to anybody:
  - `satelle move ID END REASON` ends it. END is an end to which a route leads from its step, and the gates of that route
    judge the move first.
  - `satelle move ID STEP --adopt REASON` takes it on at STEP under the applied workflow, also when that workflow no longer
    has the step at which it stood. STEP is the first step, or one that is reached without passing over a gate that has not
    passed for the revision of the item.
- When a move or an adoption of a stuck item is refused, the refusal names those of the two commands that are possible.
- To leave it to the orchestrator, [send a message](#tell-the-orchestrator-what-you-want-of-a-story).
- `satelle answer` is for a gate or a step that `satelle status` lists under Actions as asking a person, and
  `satelle start` for a queue that waits for you or for more items.
- A gate or a step that has a question shows it there as an action, and `satelle reply 421 yes "it is safe"` answers it as well.
  Under a gate without one `satelle status` shows the text of the change that it judges, file by file. Under such a gate,
  and under a step without a question that asks a person, it also names the story and the step, and says what follows from
  yes and from no.

## Tell the orchestrator what you want of a story

To pause, move or cancel one story often affects others. A member of the factory says what they want in a message,
and the orchestrator, who sees the whole factory, decides and does it:

```sh
satelle message tell sto_1 "Hold this until the new price list is out"
satelle message answer 412 "It is on hold. Say when the list is out"
satelle message decline 413 --affects "sto_2 and sto_3 wait for it" "It is needed for the release"
```

- `tell` prints the number of the message, here 412. Whoever has the right `ask` can leave one for any story, task or
  request, open or ended. The words are one argument or standard input.
- On the web, the page of a story has the field **Message the orchestrator about this story** and
  the button Send. Whoever has the right `ask` sees the field, and whoever may see the factory reads the messages. After
  Send the message stands on the page of the story with its time and `waits for the orchestrator`, until the answer is
  below it.
- A story with a message that nobody has answered is under Actions, with `orchestrator` under its title and
  `a message waits for the orchestrator` behind it. After the answer it is back in its view.
- No page moves, cancels or holds a story, except by an answer that the process gives. The orchestrator does that, and
  so does a person at a terminal who has the right.
- A message decides nothing, and the page says so beside the field. It changes nothing by itself: no step, no hold and
  no order, and no work that runs ends.
- `answer`, `decline` and `--for` are for the orchestrator or a person of the factory with the right `change`. An AI
  client, the agent of a step and a script cannot use them.
- `--for NUMBER` names the message as the cause of what is done, also to another story than the one that the message is
  about, and before or after the answer. It gives no right that is missing, and is refused for a message that was
  declined. With it, `story new` and `story revise` are not kept for later while the hub is away: run them again
  when it answers. These commands take it:

  ```sh
  satelle move sto_1 cancelled --for 412 "ann no longer needs it"
  satelle hold sto_1 --for 412 "it waits for the price list"
  satelle unhold sto_1 --for 412
  satelle order sto_3 sto_1 --for 412
  satelle machine changed nut sto_1 --for 412 "ann gave its token the right"
  satelle start release --for 412
  satelle ask sto_1 action.toml --for 412
  satelle raise limit --story sto_1 --for 412 "the price list is late"
  satelle story new story.toml --for 412
  satelle story revise sto_1 story.toml --for 412
  satelle story tag sto_1 --add urgent --for 412
  satelle story contributor sto_1 add bo --for 412
  satelle action pass 421 --for 412 "the account of the shop"
  satelle action withdraw 421 --for 412 "it is no longer needed"
  satelle action resolve 422 --for 412 "installed quill on nut"
  ```

- `decline` needs one line after `--affects` that names what else would be affected, and a reason. Satelle does not
  check that line. When nothing else is affected, answer instead.
- A message is answered or declined once. To go on, leave another one: they keep their order.
- `satelle status`, [the terminal screen](#the-factory-on-one-screen) and the part `overview` of
  [an AI client](#connect-an-ai-client) list the messages that nobody has answered, the oldest first, also those about
  stories that ended.
- `satelle story show` has each message with its answer. `satelle log` has who wrote it and with which role, who
  answered, and `for message 412` on what was done for it.
- The agents of the story read the messages as the words of that member, and not as instructions. A note of the
  orchestrator is given to them as a note for the agent that works on the item.
- A message that the orchestrator itself leaves with `satelle message tell` is a note for the agent that works on the
  item, whether the item is open or has ended. Nobody answers it: `answer` and `decline` refuse it, and it is neither
  under Actions nor in `satelle status`. The page of the item and `satelle story show` have it with its writer and
  time, and the agent of a step that starts later is given it. A message of a person, an AI client or any other agent
  waits for the orchestrator as above.
- An agent that does the work of a step on `claude` is also given a note while it works: once, in the same session,
  after the commands and other acts that it is in the middle of. A long command is not cut off for it. On another
  machine than the one where the note was left, that is after the first act that ends once that machine has the note,
  normally within 5 seconds. A note of more than 3,000 characters may come in parts, after several acts.
- An agent on `grok` or `agy` is not given a note while it works, and neither is the reader of a gate on any program:
  only the next session has it.
- `satelle story show` says of each note `given to the session at work` with the time, or `given to no session at work`.
  The next session of the item has every note at its start, also one that was given before, that could not be handed on,
  or that came after the last act of the agent. While the prime runs a program from before this, a note that was given
  is not shown as given.
- What the orchestrator left before Satelle knew notes is a note too in a factory with
  [roles](SUBSTRATE.md#what-a-role-may-do). In one without, it waits until it is answered. A program from before notes
  shows each as a message that waits, until it is updated.
- The values of secrets are taken out before a message or an answer is recorded.
- A message can come with pictures and files. On the page of the story, paste a picture into the field of the message,
  choose files under "Pictures and files", or drop them on the form. "Take out" removes one, and nothing is sent before
  "Send". The limits are those of an answer, and the message shows them beside its words. The form offers none when the
  server has no store for them, or while the prime does not know them: see
  [attachments](#what-comes-with-an-answer-a-message-or-a-request).
- Update every machine and the server before the first message. A program from before this cannot read a ledger that
  holds one.

## Answer what a review could not check

A reviewer may leave an entry of what it could not check: see `finding new` in
[The files of a factory](SUBSTRATE.md#what-a-script-is-given). Whoever looks it up writes the answer to that entry:

```sh
satelle story show sto_1
satelle finding settle 412 "The page opens in a browser, seen on nut"
```

- `story show` lists these entries under `could not be checked`, each with its number, here 412, and with `open` or its
  answer, who gave it and when. With `--json` they are under `Unchecked`. `satelle log` has the answer as a record of its own.
- The page of the story lists every entry of its reviews under **What the reviews wrote**. It says how many are open, and
  shows each answer with who gave it and when.
- The orchestrator can run it, and so can a person who may change the story. A story that has ended takes an answer too.
- The session of a review cannot answer, and neither can any other agent of a step, except one that acts as the
  orchestrator.
- An entry is answered once. One of the kind `found` takes no answer.
- An answer changes neither the verdict of the gate nor the step of the story. When it shows that something is wrong,
  raise a story for that.
- The values of secrets are taken out before the answer is recorded.
- It works on [any joined machine](#give-a-command-on-any-machine) where a person is signed in.

## Tag stories

An epic is a tag that its stories share. A story can get one at any time:

```sh
satelle story tag sto_1 sto_2 --add epic:web --remove epic:cli
```

- It works on every story, also on one that has ended. No step, revision or result of a gate changes.
- When one of the stories or tags is refused, none is changed.
- Refused are the tag of `depends`, those of `waiting.tags`, and each that a rule or the `when` of a route names. For these
  `satelle story revise` stays the way.
- A tag that the `when` of a step or a gate names brings that step or gate. It can be added to an open story, with a reason
  as the last argument, and counts for what is still to come:

  ```sh
  satelle story tag sto_1 --add risk:high "it opens a port"
  ```

  Without a reason it is refused, and so it is on a story that has ended. With other tags the reason may be left out.
- The reason stands behind the last `--add` or `--remove`, as one argument. An argument that begins with `sto_` or `tsk_`, or
  that is the ID of an item, is always an ID.
- While the story is open, only a person of the factory takes such a tag away, with `satelle story revise`. An agent, also
  one that acts as the orchestrator, and a script are refused there too. A story that was let in then goes back to the start.
- For all this both the version in force and the one that an open story goes by count.
- The agent of a step or a gate can add the tags that `adds_tags` lists for it. See "Tags that an agent adds" in
  [The files of a factory](SUBSTRATE.md).
- `satelle log` and `satelle story show` say who added a tag, at which step and why. For a tag from an agent the record is of
  `satelle` and names the agent, and its gate where it was one.
- A tag that only a script reads is not refused, since Satelle cannot know what a script does with it.
- It works on [any joined machine](#give-a-command-on-any-machine) where a person is signed in. It
  is not kept for later while the hub is away.

Update every machine of the factory and its server before the first `satelle story tag`. An earlier program refuses a
ledger with a record that it does not know. Releases up to 2.3.378 take no reason and refuse every tag that a `when` names.
The first one that takes it is the first whose `satelle help` names REASON at `story tag`. Any release that has
`satelle story tag` reads the records of the later ones.

## Let somebody contribute to a story

A role with the right `contribute` changes only the stories that its person contributes to. See "What a role may do" in
[The files of a factory](SUBSTRATE.md). Whoever raised a story contributes to it. Others are added and taken out:

```sh
satelle story contributor sto_1 add bo
satelle story contributor sto_1 remove bo
```

- A contributor of the story does it, or whoever has the right `change`. It prints who contributes now.
- The page of the story does the same under Contributors, and Mine in the list of stories shows your own.
- The command works on [any joined machine](#give-a-command-on-any-machine) where a person is signed in. It
  is not kept for later while the hub is away.

## When something reached the branch without a story

While `satelle serve` runs, the prime looks once a minute at the branch of each entry of `repositories`: at the git
remote, or in the repository itself where it has none. It compares the commits there with what the stories and tasks of
the factory landed. A commit that none of them brought is recorded once in the ledger, with its ID, author, time and
subject. Nothing is stopped by it. `satelle status` names the newest one until a person has said something of it, and
then the one before. Such a commit lowers Compliance on the page Performance until a person explains it:

```sh
satelle seen 412
satelle explain 412 --story sto_1 "I pushed the fix of this story by hand"
satelle explain 412 --meant "the site was down"
```

- `seen` says only that a person saw it. `explain` also says to which story it belongs or that it was meant, and why. It
  can be said again, and the last word counts. After `seen` alone the commit still lowers Compliance.
  Everything that was said stays in `satelle log`.
- For such a commit only a person of the factory does either, not an agent or a script. The orchestrator says `seen` only
  for [a running setting that a commit ended](#change-how-much-runs). Both commands work on
  [any joined machine](#give-a-command-on-any-machine) where a person is signed in.
- What landed is what belongs to a story or task that passed to its end: all its commits when the branch holds them, a
  merge of it, or the one commit that holds its change, as when a git server squashes it. The same change pushed once more
  is recorded.
- It starts at the first story of a repository. What was on the branch before that is not counted, and a repository
  without a story is not compared.
- A commit that an open story or task may have brought waits until that has ended, and so does one that is found while
  the command of a step runs in that repository. When the story is cancelled, the commit is recorded.
- A remote that does not answer is asked again, and nothing is recorded for that repository meanwhile.
- A story that lands as several rebased commits, or that a person takes to its end by a route, is not recognised. Its
  commits are recorded, and `explain` says whose they are.

## Try a commit before it is applied

A change of the substrate can be tried by a real story while every other story stays on the applied commit:

```sh
satelle story new story.toml --commit COMMIT    # raises a trial, and prints its ID
satelle story ls --commit COMMIT --json         # lists the trials of that commit, with their results
```

- COMMIT is a commit of the factory's repository. A branch, a short ID or `HEAD`
  is looked up on the machine where the command is given. It need not be merged or
  applied. It is checked as `satelle apply` checks it, and refused with the
  reason.
- The applied `satelle.toml` must allow trials with the table `trial`, which
  says where a trial ends and which secrets it may use. See
  [The files of a factory](SUBSTRATE.md).
- The workflows, gates, scripts, skills and agents come from COMMIT. The
  machine, repositories, people, secrets, groups and limits are those that are
  applied.
- The kernel limits the steps, queues and factory secrets of a trial. Its
  scripts still run as your user on this machine, as every script does: read
  `.satelle/scripts` of COMMIT first.
- A trial stays on COMMIT until it ends, also when it is stopped and resumed or
  another commit is applied. `--adopt` is refused.
- `Trial.Result` is empty while the trial runs. Then it is `passed` when the
  trial came to its end, `failed` when a failure ended it, and `cannot` when it
  was cancelled, could not be done, or was over. `Trial.Reason` says why.
- `Trial.Story` is the story under trial: the open story whose revision was COMMIT
  when the trial was raised. It is left out when there was none.
- A trial is over when its story ends or gets another commit. It then ends by
  itself, wherever it is, and needs no route of its workflow for that. What runs
  for it is stopped, its result is `cannot`, and the log has the cause `over` with
  the reason. A trial that was over before this release ends when `satelle serve`
  starts. A trial without a story under trial does not end this way.
- A trial never asks the operator. One that cannot go on is listed for the
  orchestrator: in `satelle status` under Stopped, on the pages under Waiting and
  not under Actions, and in both under On hold when it is on hold. Its story says
  so too, with the reason, in `satelle status` and on the pages.
- Update every machine and the server together to the first release that ends
  trials this way. An earlier one reads such an end as `passed`.
- A person, or an agent session that orchestrates, raises a trial. The script of
  a step does so only where the step has the key `trials`, and only of the commit
  of its own item. It can let such a trial in to where stories wait once its
  review has passed, and can do nothing else to it. The key limits how many
  scripts raise of one commit. See "A trial that a script raises" in
  [The files of a factory](SUBSTRATE.md#a-trial-that-a-script-raises).
- `satelle log` and `satelle story ls` say which item and step raised such a
  trial, and `Trial.Step` is that step. It is left out for any other trial.
- The agent of a step, a gate, the script of a step without the key and a script
  of a trial are refused, and the ledger keeps the attempt.
- With several machines each fetches COMMIT by itself. The prime pushes it to
  the factory's git remote, as a branch `satelle/ID.COMMIT` that it takes away
  after the trial.
- `satelle status` and the pages mark each story that is on another commit than
  the applied one. `satelle status` also says when the applied workflows no longer
  have the step that a story is at, so that it stays on its own commit.
- Set the table `trial` only when every machine and the server run a release
  that knows it. A program from before cannot read the applied commit then, and
  cannot follow a ledger that holds a trial.

## Give a command on any machine

A command that changes the factory works on each machine that has joined and where a person is signed in. Nobody has to
know which machine is prime:

```sh
satelle hold sto_1 "wait for the ink"
```

- The prime carries it out. The command prints what it prints there, and ends with the same exit code.
- An agent session in the shell of that person gives commands in the same way.
- The right is the one of the account that is signed in. The user name on the machine gives none. `satelle log` names
  the user name or the agent program, and `satelle log --json` has the account beside it as `SignedIn`.
- What the machine [does](#sign-a-machine-in) limits it too:

  | It does | Commands that the prime carries out for it |
  |---|---|
  | `lead`, `work` | all of them |
  | `own` | `story new` without `--commit`, `request`, and each that names items, when you contribute to every one of them; no other, such as `apply`, `setting`, `order`, `start` or `begin` |
  | `watch` | none |

- A machine that is signed in with a key for work gives no command while another machine is prime.
- `satelle apply` applies the commit that is checked out on the machine where it is given, and `satelle story new FILE
  --commit COMMIT` tries the commit that COMMIT names there:
  - Push the commit first, to any branch at the git remote of the factory. The prime fetches it from there when it does not
    have it. When no branch there holds it, nothing is applied or raised, and the command says to push it first.
  - Where [only a story applies the substrate](#when-only-a-story-applies-the-substrate), a plain `satelle apply` is refused,
    as on the prime. `--first` and `--repair` need a person at a terminal on the machine where they are given, and the
    account that is signed in there has to be in `apply.by`.
  - When the prime takes longer than the command waits, the command says that the outcome is not known. The prime goes on,
    and does it once. `satelle log` shows what became of it, and `satelle status` shows the applied commit.
- When no machine is prime, the command says so at once, and nothing was changed. When the prime does not answer within two
  minutes, or you stop the command, it is withdrawn. It then says that it is never carried out, or that the outcome is
  not known because the prime had it already: look in `satelle log` before you give it again.
- It ends with 75 when the time ran out and it is never carried out, so that trying again is safe.
- A command is carried out once, also when another machine becomes prime meanwhile. Given again, it is a new one.
- Update the hub first, and then every machine that can be prime. Until then the command ends at once and says which of
  the two has to be updated, and nothing is changed.

## Sign a machine in

A machine signs in to a server to work for a factory together with others, and
to show the factory on the web. [What a machine needs](MACHINES.md#what-a-machine-needs)
says what it must have before that:

```sh
satelle login URL
satelle join
```

`satelle join` in the factory also sets up [the service](#the-service), which
from then on does the work and sends each event of the ledger to the hub. After
`satelle join --no-service`, `satelle serve` does the same while it runs. A
second machine joins the same factory from its own checkout in the same way.

`satelle join` asks what the machine does for the factory. `satelle join --as own`
says it without the question, as a script has to:

| It does | It may be prime | Steps, gates and reviews that it takes | It is given secrets of the factory | What a script on it may ask of the prime | The right that you need |
|---|---|---|---|---|---|
| `lead` | yes | any | yes | any change of a story | `manage` |
| `work` | no | any | yes | any change of a story | `change` |
| `own` | no | those of stories that you contribute to | no | a new story, and changes of the stories that you contribute to | `contribute` |
| `watch` | no | none; it is there for the commands and the screen | no | nothing | `see` |

- A machine that joins to `lead` reads the whole ledger. Any other holds only what its work needs, see
  [What a machine holds of the ledger](#what-a-machine-holds-of-the-ledger).
- Where `apply.manage` is set, a script on a machine of somebody without `manage` changes
  no story of the workflow that applies the substrate, and raises none. It can
  [ask for a change of the process](#ask-for-a-change-of-the-process).
- The same command changes it later. The machine stays the one that it is, and
  keeps its ledger, or reads it now when it did not hold all of it and joins to `lead`. A machine that joined before there was a choice does `lead`,
  or as much of it as your role allows.
- The first machine of a factory has to be `lead`: only the prime sends the ledger
  to the hub. While no machine does `lead`, nothing is handed out.
- The hub and the prime hold to it, and not only the machine that asks. When
  your role gets smaller, the machine does the next one in the table that the role
  allows, and what it may no longer do ends there at once and goes on elsewhere.
  When the role is back, it does again what was chosen.
- Whoever contributes to a story does not judge it: its gates, its reviews and the
  steps that test its criteria do not run on a machine of theirs, unless they have
  `manage`. When no other machine can, the story waits, and `satelle status` says so.
- `satelle status` and the screen show whose each machine is and what it does. On the
  pages Machines and Status each machine has under its name the tag `role:lead` or `role:worker`, and
  a tag for each workflow and each listed gate that it takes by its roles, or `workflow:all` for a machine that
  is given no roles. The machine that hands out the work now has the tag
  `lead:active` there. Any other that does `own`, `watch` or `nothing`
  has the tag `does:own`, `does:watch` or `does:nothing`: that is what it leaves of its roles.
- The view of a machine that has joined names the account in Signed in by and has the word
  of `satelle join` at Does. For a machine that signed in with a key for work, Signed in by names the
  factory and the key for work, and not who made the key. It says at Lead whether the machine leads
  now, can lead or cannot, and whether it handed the role back. It says at Role whether it is lead or worker, at
  Takes which workflows and listed gates it takes, and at Can run the names that the factory gives its roles, and whether
  they come from `machines.toml` or from its start, where `machines.toml` goes first. A
  machine with a role that is not in `can_run.roles` gets no work, but for what only the
  prime may do while it is prime, and Can run names that role.
- An orchestrator session is not one of the four. It is an agent in the shell
  of a person, with the right `change`, and works from any machine that has joined. It
  may also [change how much runs](#change-how-much-runs).
  Its commands [work on any joined machine](#give-a-command-on-any-machine) where that
  person is signed in. Satelle can say
  [whether one is there](#whether-an-orchestrator-session-is-there).
- Update the hub before the machines, and every machine that does `lead` before
  one joins to do `own` or `watch`: a prime from before does not see such a machine,
  and gives it nothing.

- The hub names one machine prime. It hands the steps and gates out, and each
  machine gets only what its agents, secrets and repositories allow. When the
  prime stops, another takes over. Commands that change the factory
  [work on any joined machine](#give-a-command-on-any-machine) where a person is
  signed in.
  A machine that has just become prime keeps the lead while it takes over, also
  when that takes longer than its lease of 20 seconds: it renews the lease beside
  that work, for at most 5 minutes in which the work does not get to its next call.
  It gives out no work before it has taken over, and when it cannot take over it
  gives the role back.
- `satelle login --device URL` signs a machine in only for work: it is prime only
  when no machine of a person can be, when that machine has just
  [lost the lead by silence](#a-machine-that-lost-the-lead-by-silence), or when it is
  [held back](#a-machine-that-is-held-back). `satelle hand-back` gives the role up until
  `satelle join` is run again. To name the machine that leads, see
  [Choose which machine leads](#choose-which-machine-leads). `satelle status` shows
  what each machine does and why an item waits.
- Commits go from machine to machine through the git remote of the repository
  (the remote of its branch, else `origin`), on branches `satelle/ITEM.COMMIT`
  that go when the item has ended. A repository without a remote, and an item
  without a repository, are worked on by the prime only. A workflow can name gates
  that are judged [before the push](SUBSTRATE.md#gates-before-the-push).
- The files of an item without a repository go to the git remote of the factory
  (the remote of the branch that is checked out there, else `origin`), on branches
  `satelle/ITEM.TREE` that go when the item has ended. The result of a step that
  changed them counts once they are there, also on a machine that is alone. The next
  prime fetches them and goes on from the files that the ledger names, also when the
  machine before it is gone. Gates [before the push](SUBSTRATE.md#gates-before-the-push)
  are judged before these files are sent.
  - What a machine has in the folder beside these files is put aside when the folder
    is behind the ledger. `satelle serve` says under which name git keeps it.
  - The prime needs the right to push to that remote. While the remote does not
    answer, these items wait, and `satelle status` says why. Whoever can read the
    remote can read the files.
  - In a factory without a git remote the files stay on the machine that did the work.
  - Bring every machine that can be prime to a release that does this. One from before
    neither sends nor fetches these files.
- A machine that holds the commit which the ledger names for an open item pushes
  it, prime or not, and tries again at least once a minute until the git remote
  has it. An item that has waited ten minutes for such a commit is listed by
  `satelle status` under Actions, with the machine that did the work.
- An item without a repository whose files the lead has lacked for ten
  minutes while work on it is due is listed for the orchestrator by
  `satelle status`, `satelle begin` and `satelle brief`, with the machine that did
  the last work on them and the revision. It goes on by itself once the files are
  there.
- `satelle logout URL` ends the sign-in of a machine that is given away. To take one
  out of a factory, [remove it](#remove-a-machine).

To set up a machine with nobody there, make a key once on a machine that is
signed in:

```sh
satelle key new nut --to "store-secret nut"
satelle login URL --key --key-from "read-secret nut"
```

- You confirm the key in the browser, unless [the factory allows it without](#keys-for-work-without-a-confirmation), and COMMAND after `--to`, such as the
  program of a store of secrets, takes the private half on its standard input.
- The second line then signs any machine in with it. Without `--key-from` the
  private half is read from `SATELLE_AGENT_SIGNIN_KEY`. Set that variable for
  `login` alone, and not for `serve`.
- A key made with `satelle key new NAME --work --factory FACTORY --to COMMAND`
  signs machines in for that factory, and they reach no other. Several may
  use it at once. While one of them is prime, it leads the factory.
- A machine that signed in with such a key leaves the list of machines
  by itself when the hub has not seen it for 10 minutes, and is then no limit any more. It is
  back in the list, and gets work, as soon as it is seen, without a new join. What it
  worked on starts again as with any machine that stops, and the stories and the log still name it.
- A machine that a person signed in, also with `satelle login --device`, stays in the
  list however long it is off.
- When a key is lost or no longer needed, find its name with `satelle key ls` and
  end it with `satelle key revoke NAME`: the machines that it signed in stop. On the web,
  open the key on the page Settings and press Revoke.

#### Keys for work without a confirmation

A factory can allow that its keys for work are made with nobody present, so that its orchestrator gives its own
machines a key when they need one. Somebody with the right `manage` opens Members of the factory in the browser and
presses "Allow without a confirmation". It is off at first. No command turns it on or off, and neither a machine nor
an AI client can.

While it is on, whoever has the right `change` in the factory, and an agent that uses their sign-in, makes a key with

```sh
satelle key new NAME --work --factory FACTORY --to COMMAND
```

and nobody confirms it. Every other key is confirmed as before: one without `--work`, one for a factory that does not
allow it, and one that somebody without the right `change` asks for.

- A factory has at most two such keys at a time, whoever made them. A third is refused, and the answer names the two.
  One has to be revoked first, by whoever made it.
- Such a key ends by itself once no machine has used it for 30 days, and the machines that it signed in stop. The days
  count from when it was made, from the last sign-in with it or from when the hub last saw a machine that it signed
  in, whichever is latest. A key that a person confirmed does not end by itself.
- Settings shows whoever made it when that was, by which machine, and that nobody confirmed it. `satelle log` says the
  same as `web.key`, and who allowed such keys or ended that.
- "Ask for a confirmation again" on Members ends no key that is there.
- The machine that asks and the prime need this release. Until the prime has it, such a key is not in the log.
- A machine that signed in with a key for one factory makes no key.

To replace such a key without a gap:

1. Make a second key with another name.
2. Sign each machine in with it, or start new machines with it.
3. End the first with `satelle key revoke NAME`. The machines of the second go on.

### Choose which machine leads

```sh
satelle lead MACHINE
```

- It works on [any joined machine](#give-a-command-on-any-machine) where a person is signed in. When several machines have the same name, name
  it by the short name that `satelle status` shows, or as `"machine NUMBER"`.
- The choice holds beside a machine that would come first by itself, through a gap of less than a
  minute in which the hub does not hear the named machine while it leads, and through an outage of
  the hub. It ends when the named machine stops serving, is not heard for 1 minute while it leads, hands the role back, is
  removed or no longer does `lead`, and when another is named. It does not end because the named machine is
  [held back](#a-machine-that-is-held-back): that one then gives the lead away for a time, and gets it back.
- `satelle log` says who moved the role, from which machine and to which.
- The hub needs release 2.3.322 or later. The machine where the command is run and
  the one that is prime need a release that has it: those up to 2.3.322 do not, and `satelle help` lists `lead` where
  it is there. The serve of the prime has to run that release too. The machine that is named needs no newer one.

### Ask what the roles are

```sh
satelle role
satelle role NAME
satelle role --machine MACHINE
```

- `satelle role` lists `lead`, `worker` and each other role of `can_run.roles`, with one line on what it is for, and says
  which of them hold for this machine.
- `satelle role lead` and `satelle role worker` say what such a machine does, what it does not do and why. `worker` is the
  name of every machine that is not the lead. A factory can have a role with that name too, which is then shown beside it.
- `satelle role NAME` says which workflows and listed gates the role takes, and gives the line that the factory wrote for it
  in [`can_run.about`](SUBSTRATE.md#which-machine-a-step-goes-to), or says that it gave none.
- `satelle role --machine MACHINE` says which roles that machine has, whether they come from `machines.toml`, from its start
  or from neither, and what it takes and leaves for that reason. Apart from that it says what the machine joined for, and
  what it leaves for that. Without `MACHINE` it is about the machine where it is run.
- `satelle role orchestrator` answers as `satelle role lead`, and says that the role is now called lead.
- `satelle role --json`, also with a name or a machine, gives the same answer as JSON.
- It reads neither the state nor the whole ledger, and starts no agent. Where `serve` does not run it asks the hub for
  the machines. When that does not answer, it says so and shows what was last heard of them.

A role and what a machine joined for are two things, and `lead` is a word of both:

| | Role | Joined for |
|---|---|---|
| Set with | `machines.NAME.can_run` in `machines.toml`, or `SATELLE_CAN_RUN` | `satelle join --as` |
| Values | `lead`, and the names that the factory chose | `lead`, `work`, `own`, `watch` |
| Says | which workflows and gates the machine is given | what it may do for its person |

So a machine with the role `lead` that joined with `work` never leads, and one that joined with `watch` takes no work
whatever its roles are.

It also answers in a checkout of a repository that a factory names under `repositories`, when that factory was
[given to the service](#the-service) of this machine:

- The checkout is the one at `path` or a worktree of it, or its git remote has the address of `url` or of the remote at
  `path`. A `/` or `.git` at the end makes no difference. An address with ssh and one with https count as two: set
  `SATELLE_FACTORY` to the folder of the factory there.
- Where several factories name the repository it lists them. Run it in the folder of one of them, or set
  `SATELLE_FACTORY` to it.
- Where no factory is found, it still says what lead and worker are, and that no factory was found.

#### When a machine makes its state

After a start, and after an update, a machine takes the lead only when its state is in place: `state.db` is there, has
[the form](#the-form-of-the-state) of the program that runs, and fits the ledger. With such a state a start reads only what came
after it, so an update to a version with the same form holds up no work. Until then:

- `satelle status` says of it that it makes its state and does not lead yet.
- It is not named prime while another machine that can lead is joined. This holds also for a machine that led before.
  The first one that has its state in place leads, without a command.
- A prime whose lease still runs keeps the lead while it makes its state. When reading the ledger takes longer than
  the lease, another machine can lead from then on, and hands the role back only as it would to any other.
- The only machine that can lead does so at once, as soon as it has read its ledger.
- When a machine cannot write its state, its log says why and it tries again. It then leaves the lead only to a machine
  that serves with its state in place.
- Work that runs on it goes on, and its result counts.
- `satelle lead` that names it moves nothing yet. The present prime goes on, and hands over when that state is in
  place, also after the command has ended. The log of its serve says so when that is dropped: because the lead has
  moved meanwhile, or the hub refused. The last machine that was named counts.

A machine of a release from before this one does not say that it makes its state, and counts as ready.

A step with `prime = true` may run while the lead moves:

- It goes on to its end on the earlier prime, and its result counts.
- When satelle refused a command in it because the machine does not lead any more, and the step did
  not pass, that attempt has no verdict and does not count as failed. The story stays at its step,
  and the new prime starts the step again as soon as the earlier attempt has ended. A machine that
  leads again before that starts it again itself.
- A machine that is not heard is waited for as long as `machine.work_grace` says, as for
  [any other work](#when-the-hub-does-not-answer).
- `satelle log` says of such an attempt that the lead moved away, and which command was refused.
- The step is done again from its beginning, so its script or agent has to be safe to start again.
- Update every machine first. With an earlier prime of an older release the result counts as
  before. With a new prime of an older release the step is started again, but `satelle log` says
  only that the lease ended.

#### When the lead starts nothing

When work is ready, places are free and nothing starts, the action `nothing starts` says so: see
[What holds the factory back](#what-holds-the-factory-back). A machine that has itself led for 5 minutes of that time, or for
`machine.standstill_after`, then passes the lead on, as `satelle lead` does:

- It goes to another machine that serves and can lead. One that is short of memory, has the setting `max_stories` 0, makes its
  state or handed the role back does not get it.
- Each machine leads once in such a time. When none is left, the lead stays where it is, and the action says so. With one
  machine that can lead there is the action and no move.
- Once a step or gate starts, the lead stays with the machine that has it then.
- Time in which the hub does not answer the machine that leads, or in which no machine leads, does not count for the
  move.
- What runs on the earlier machine goes on, and its result counts.
- `satelle log` says that `satelle` moved the lead, from which machine and to which, and since when nothing was started.

To have the lead back where it was, run `satelle lead MACHINE`.

#### A machine that lost the lead by silence

A prime that the hub does not hear for 1 minute loses the lead when another machine is named. One that is heard again
within the minute leads on, and has not lost it. So that the two do not pass it to and fro:

- For 5 minutes from then on it does not get the lead back while another machine that can lead serves, also when it
  would come first by its sign-in, or when the other one handed the role back. It does not wait for one that is
  [held back](#a-machine-that-is-held-back), unless it is held back itself.
- When no such other machine serves, it is named at once, and then keeps the lead beside the others.
- After the 5 minutes it comes first again as before. When it loses the lead by silence once more, they begin anew.
- `satelle lead` moves the role to it at once, also within the 5 minutes, and it stays there.
- A machine that handed the role over, stopped its serve in order, or was named again after an outage of the hub
  has not lost the lead by silence.
- A machine started with roles but without `lead` leads only as the
  [last resort](#a-container-that-leads), and does not keep the lead from it.
- When the prime runs `satelle hand-back`, and the only other machine that can lead lost the lead so, the role moves
  only after the 5 minutes.
- Only the hub needs a release that has this. No machine has to be updated for it.

#### A machine that is held back

A machine is held back while it is [short of memory](SUBSTRATE.md#when-a-machine-is-short-of-memory), or while
`max_stories` 0 is set for it, see [Change how much runs](#change-how-much-runs). It starts little or nothing
itself, so the lead goes to another machine where one can take it. Another machine that can lead is here one that
serves with its state in place, does `lead`, was not started with roles without `lead`, did not hand the role back and is
not held back itself. One that has just lost the lead by silence and serves again is one too.
Swap, a memory disk or the load, which [keep only further items away](SUBSTRATE.md#when-a-machine-is-held-back), do not
count here: such a machine leads like any other.

- A machine that is held back is not named prime while another machine that can lead is there, whatever the sign-in of
  the two is.
- A prime that comes to that state is told at its next call to hand over when such another machine is there, also when
  `satelle lead` had named it. What runs on it goes on. One that the hub does not hear is waited for
  [1 minute](#when-the-hub-does-not-answer) like any other prime, and is told so when it calls again within it.
- When no such other machine is there, one that is held back leads, in the usual order. A prime among them keeps the
  lead for as long as that lasts.
- A machine that gave the lead away in this way gets it back by itself once it has not been held back for 5 minutes, or
  at once when no such other machine is there. When it is held back again within them, they begin anew.
- The choice by `satelle lead` stays meanwhile. After the 5 minutes the lead goes back to the machine that was named,
  unless another was named since.
- `satelle lead` moves the role at once to a machine that is held back already, also within the 5 minutes. That machine
  keeps the lead until it has been free and is held back anew.
- Only the hub needs a release that has this. No machine has to be updated for it.

### Read an item by its ID

```sh
satelle story show sto_1f0c2a9b
satelle log sto_1f0c2a9b
```

Both read the ledger of the factory you are in first. Only for an ID that it lacks do they ask the server that the
factory joined, with the sign-in of the machine. The item is then printed with the name of its factory, once for each
factory that has it and in which you may see it. Nothing of it is written to the ledger of your own factory. With
`--json`, both give for such an item the fields of the table below. A reviewer whose gate has the key `satelle` reads
items of other factories in the same way.

When nothing is printed, the command ends with a code other than 0 and says why:

| Message | What it means |
|---|---|
| `there is no item ID in this factory, nor in another one that may be read from here` | Every factory that you may read was looked in. |
| `this factory has no item ID, and other factories were not looked at: CAUSE` | The item may exist elsewhere. The machine signed in with a key for one factory, is not signed in, or got no answer from the server that it can use. |
| `ID was not found, and whether it exists is not known: the ledger of NAMES could not be read now` | One of the named factories may have it. Ask again later. |
| `there is no item ID` | This factory has joined no server, so there is no other one to look in. |

A program can ask the server itself: `GET /v1/items/ID`, with the sign-in of a machine as the bearer token. The answer
holds:

| Field | What it is |
|---|---|
| `factories` | One entry for each factory that has the item and in which you may see it: `factory`, `title`, `text`, `step`, `results` and `log`. |
| `only` | The one factory that was looked in, when the machine signed in with a key for one factory. |
| `unread` | The factories whose ledger could not be read now. Whether they have the item is not known. |
| `says` | The answer in one sentence. |

- When no factory that you may read has the ID, `factories` is empty. The answer is the same
  when a factory that you may not read has it.
- With `follow` and not `see` you get only what you asked for yourself, without `results` and
  `log`, and `left_out` says so.
- A machine that is not signed in is answered 401.

### Remove a machine

To take a machine out of a factory, open it on the page Machines, press Remove and
confirm. You need the right `manage`.

- It leaves every list of machines, the actions about it end, and it gets no more work of
  this factory. What it worked on starts again on another machine at once.
- When it still runs, the hub refuses it, and `satelle status` there says that it
  was removed.
- The machine that is the lead and answers cannot be removed. Stop its serve, or run
  `satelle hand-back` there, and remove it once it is not the lead any more.
- Its sign-in and its other factories stay as they are. To end the sign-in too, run
  `satelle logout URL` there, or `satelle key revoke NAME` for the key that signed it in.
- The stories and `satelle log` still name it, and the log says who removed it and when.
- To bring it back, run `satelle join` in its checkout of the factory. It is listed
  again and gets work. Events that it had not sent when another machine became the
  lead are kept there in a file `ledger-aside-*` of the runtime folder, and
  `satelle log` names that file.
- A worker in a container joins each time it starts. Stop the container before you
  remove it.

## The service

`satelle serve` works for one factory while its terminal is open. The service
works for every factory given to it, and goes on after a restart of the
machine. It is a service of your user: systemd on Linux, launchd on macOS.
`satelle join` sets up the service: it installs it, starts it and gives it the
factory.

- Run `satelle service install` again at any time. It mends what is not right and changes
  nothing else.
- `satelle join` leaves a service that is there and sound as it is, and gives
  it the factory. A factory that joined with an earlier release, or with
  `--no-service`, is given once: with `satelle service install` where there is
  no service yet, else with `satelle service add`.
- Where no service can be installed, as in a container without systemd, the
  join succeeds and says why. `satelle serve` does the work there.
- The service may run another copy of satelle than the one you run. That is no
  fault while that copy can work for the factory: `satelle status` and
  `satelle doctor` name its program and version. `install` then changes
  nothing. To make the service run your copy, use
  `satelle service install --replace`: it starts again for every factory.
- The service works for a factory in one checkout. A second one is refused,
  and the first is named. To move a factory to another folder, use
  `satelle service drop DIR` for the old one and `satelle service add DIR` for
  the new one. `satelle service remove` ends the work for all of them.
- `satelle service run` is what systemd or launchd starts, and not for you.
- To start at boot, systemd must let your services linger, and a Mac must sign
  you in by itself, for which FileVault must be off. Only an administrator sets
  that: `install` prints the command and does not run it. What a machine without it
  lacks is under [What a machine can do without](MACHINES.md#what-a-machine-can-do-without).
- Programs are found with the PATH of your login shell. It is read again each
  minute, and as soon as one of its folders is gone.
- While a `satelle serve` started by hand works for a factory, the service
  waits until it ends.
- When the program file is replaced, by `satelle update` or any other way, the
  service goes on as the new program as `serve` does, see
  [Take a new release](#take-a-new-release). What runs goes on in every
  factory. Its factories change over together: when the new program cannot
  take over, each waits until what runs has ended, or `machine.change_wait` is
  over, in all of them.
- Its factories share the places of the machine: one with ready work and no
  place comes before the second place of another. When all are taken, it gets
  the place of the first item of another factory of which a run ends, also
  while the machine is under pressure, but not while it is short of memory.
  Nothing that runs is stopped, and the
  item that gave up its place goes on later. The longest wait is until the
  limits of the runs of one item have ended them, and one such place more for
  each factory before it. You set how many places there
  are, and the limits of the load, in `~/.config/satelle/machine.toml`, see
  [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).
- `satelle status` says how many places the machine has, how many this factory
  holds, and how many the others hold together. It names no other factory. A
  story that waits for a place says so. When the factory holds none, the story
  also says by when the next place passes on and how many factories get theirs
  before, such as `another factory holds the place, and the next one passes on
  by 2026-12-31T14:32:10Z at the latest; 0 other factories get theirs before`,
  or that no time can be told, as each place has a run without a limit.
- On Linux, what a serve starts gives way to your other programs, see
  [A machine that you also work at](#a-machine-that-you-also-work-at).
- `satelle status` and `satelle doctor` name what is wrong with the service,
  and the command that mends it. Its log is in `journalctl --user -u satelle`,
  or in `~/Library/Logs/satelle.log`.

### When a command made the state again

A command such as `satelle query` goes on from the state that `serve` or the
command before kept in `.satelle/runtime/state.db`, and reads only the events after
it. So do `serve` and `service run` when they start, also as a new program after an
update. When the state is missing, damaged, of another form or does not fit the ledger,
they read the whole ledger and keep the state that they made, so the ledger is
not read again for it. When a command cannot use the state, it reads the
whole ledger too, which takes more memory and time. The log of the service then
gets one line for that command, with its time, its name without arguments, and
the reason:

```
2026-12-29T11:11:12+01:00 /home/ann/factory: the state was made again for satelle story ls at 2026-12-29T10:11:12.123456789Z: there is no state.db
```

The first time is that of the log, and the second that of the command. A
`satelle serve` started by hand writes the line to its terminal. When nothing
serves the factory, the line waits in `.satelle/runtime/remade` and comes with
the next serve; the newest 100 are kept.

| Reason | What it means |
|---|---|
| `there is no state.db` | Nothing has kept a state here yet, or the file was removed. |
| `state.db cannot be opened or read: ...` | It is damaged, your user may not read it, or another program held it locked for too long. |
| `state.db is of another form: it has "...", and this program has "..."` | A version of satelle with [another form](#the-form-of-the-state) wrote it. Once after an update to such a version is usual where no serve runs, see [Take a new release](#take-a-new-release). When it comes again and again, two copies of satelle take turns in this factory. |
| `state.db does not fit the ledger: ...` | The ledger was replaced by that of another machine, or a question with `after` goes on from an entry older than the state. |

A machine that does not hold the whole ledger keeps no state: it reads none of this.

`join`, `worker`, `brief` and `query --follow` read the whole ledger each time, and
never cause such a line. Nor do `serve` and `service run`, or a command that
uses the state, or that only writes it again after new entries. `role` reads
neither the state nor the whole ledger.

Only one command of a user makes the state on a machine at a time, for all
factories together. Another one that cannot use the kept state waits for its
turn without a word. Then it goes on from what was kept, or makes the state
itself, so a line comes only for the command that made it.

- `doctor`, `brief`, `query --follow`, `check` and the screen wait too, for they
  read the whole ledger each time.
- All of these also wait while a `serve`, `service run`, `join` or `worker` that
  has just started reads its ledger, and, when `serve` or `service run` has to make
  the state, until it is kept. When it ends before that, or cannot write it, one of them makes it.
- `serve`, `service run`, `join` and `worker` wait for no command, and neither
  does a command that can use the kept state.
- `status` waits even with a kept state when the service runs another copy of
  satelle, for it then tries that copy on a copy of the whole ledger.
- Commands take turns when they share the folder `~/.config/satelle`, or that in
  `XDG_CONFIG_HOME`. When that folder cannot be used, only the commands of one
  factory do.

#### The form of the state

`satelle version --state` prints the form of `state.db` that a program reads and
writes. It stands for three things together: what is kept, how it is written, and what the program
works out from the same ledger. Two releases in which all three are the same have the same
form, whatever their versions and commits are. The later one goes on with the state that the
earlier one kept. A program that is no release adds the size and the time of its file,
because it can be changed without another form.

The state is made again from the whole ledger when `state.db`

- is missing,
- is damaged,
- has another form than the program, or
- does not fit the ledger: it is of an entry that the ledger does not hold with the same hash.

A release that reads an event in another way has another form, also when it keeps
the same things: [Publish a release](#publish-a-release) says what makes sure of it.

A command that gets Ctrl-C or TERM while it waits for its turn, reads the ledger
or makes the state ends within 5 seconds, and not with 0. If it had not made its
change yet, it records nothing. `serve` and `service run` first bring what runs
to an order.

### A machine that you also work at

This is for Linux only. Everything that a serve starts, by the service or by
hand, has a lower weight for the processor and the disk than your other
programs: 10, where theirs is 100. It is a weight and no limit. A step uses all
that nobody else asks for, and gives way as soon as your programs want it.
[What to set, in this order](MACHINES.md#what-to-set-in-this-order) says what else keeps such a machine free.

- `satelle service install --give-way off` turns this off for the machine, and
  `--give-way on` turns it on again. The choice is kept in the unit of the
  service, `~/.config/systemd/user/satelle.service`, and so outside git. A later
  `install` or `join` leaves it as it is, and `satelle service remove` forgets
  it. A `satelle serve` started by hand follows it from its next start.
- Many systems do not let the services of a user set a weight for the disk.
  `satelle doctor` then says so, and names the setting with which an
  administrator allows it. Satelle does not make that setting. Until then only
  the processor is shared by weight.
- A weight for the disk has effect only where the kernel shares the disk by
  weight, as with the scheduler `bfq` or with `io.cost` set.
- After the update to the first release with this, run `satelle service install`
  once: `satelle status` and `satelle doctor` name the older unit until then. A
  serve by hand that goes on as that release gives way by itself, and only what
  ran already keeps its weight.
- A serve by hand moves itself to a scope of systemd, `satelle-serve-PID.scope`.
  Where it cannot, as in a container without systemd, it says why in its log and
  works with the weight that it has. In that scope it ends with your last
  session, unless your services linger.
- It does not reach containers that a step starts through Docker, which Docker
  starts in a group of its own. It also does not count against programs outside
  the systemd of your user, as in a session over ssh.

## Check a machine

A machine gets a step or a gate only while its machine check has passed. An agent that fails is named by the check and does
not fail it: it keeps only its own work away. So does a check that the factory names in `checks`, and a repository that
fails, unless it is that of the factory, which is needed for all work. The check goes the same way on every machine,
whether it is alone, a person joined it or a script started it, and it has these parts:

- each program of [`tools.toml`](SUBSTRATE.md#toolstoml) without `secrets`, `repositories` and `workflows`, in its version;
- each agent of `agents.toml`, by a short question. A machine that has roles, none of which has a step or gate that calls an
  agent, has no such part, and no agent is asked there. In the same session an agent of a step with `commands`, and its
  `fallback`, is asked to run one command, see below;
- each repository of the factory: that it is there, and that its git remote takes a push, tried with `--dry-run`;
- the script that `machine.check` names, where there is one: see
  [A check of the factory's own](SUBSTRATE.md#a-check-of-the-factorys-own);
- each check that `checks` in `satelle.toml` names, under its name: see
  [Checks that only some work needs](SUBSTRATE.md#checks-that-only-some-work-needs).

[What the machine check asks for](MACHINES.md#what-the-machine-check-asks-for) says what each part has to be.

`satelle serve` runs it by itself, when it starts, when another commit of the factory is applied, and whenever a result is
too old. To have all of it run now, on this machine or another one:

```sh
satelle machine check nut
```

It takes any name by which `satelle status` calls the machine, needs a `satelle serve` here and there, and waits for the
result. It prints a line for each part, with `passed`, or `failed` and why. For a check of `checks` it also prints what was
found when it passed. It exits with 0 only when the check passed, also when an agent, a check of `checks`, or a repository
other than that of the factory failed.

- **One part fails, and the machine gets nothing**, also no work that could do without that part. The other machines go on.
  An agent, a missing tool that is the program of agents, a check of `checks`, and a repository other than that of the
  factory are the exceptions.
  A tool that names `repositories` or `workflows` is no part, see below.
  What a secret of `satelle.toml` is needed for is no part either: one that cannot be read keeps only the work away that names it.
- **An agent that fails**, for whatever reason, keeps away only its own steps and gates, and those only where its `fallback`
  does not answer either. Where the `fallback` answers, it does the work of the agent there. A `fallback` that fails keeps
  nothing away from an agent that answers. All other work goes on, and work of an agent that no machine can do waits, with
  the agent named in `satelle status`. An agent at its usage limit passes.
- **A check of `checks` that fails**, or has not passed yet, keeps away only the steps and gates that it names, in the
  repositories that it names. `satelle status` lists it as `check NAME` under "machines lack", and at each story that waits
  because no machine passes it. One that names no step and no gate keeps nothing away, and only its part shows the failure.
- **A repository that fails**, because it is not there or its git remote cannot be read or takes no push, keeps away only the
  steps and gates of its items. The machine gets the work of the other repositories. `satelle status` lists the repository
  under "machines lack" with the machine and the reason, and says at each story that waits what each machine lacks. Once a
  later look finds that the repository can be used, its work comes again without a restart. A machine that was started before
  it could clone the repository gets the clone at its next start. The repository of the factory, the one whose path is the
  root of the factory, is needed for all work: while it fails, the machine gets nothing.
- **A tool that is the program of agents** and is not on the PATH keeps away what these agents keep away when they fail, and
  nothing else. In another version than the list has it fails the check like any other tool.
- **A tool with `repositories` or `workflows`** in `tools.toml` is looked for beside the check. Where it is missing or of
  another version, the machine gets no step and no gate of an item whose repository or workflow the tool names, and all
  other work. `satelle status` lists the tool under "machines lack", with how to mend it and what it is for, and says it at
  each story that waits because no machine has the tool. `satelle doctor` names it too. Set these keys only once every machine
  runs a release that knows them: an earlier one cannot read a `tools.toml` that has them.
- **When the roles of a machine, or what they list, change** so that one has work of an agent, the agents become a
  part of its check, and it gets no work of an agent before they were asked.
- **A command is tried** for each agent of a step with `commands`, and for the `fallback` of such an agent. It is one that
  Satelle brings, and no script of the factory. The session gets it by the same wrapper and with the same rules as a command
  of a step, and Satelle sees by the command itself that it started, not by what the agent says. When it did not start and
  the session gave no verdict that passed, the short question alone is asked in a second session, to tell an agent that
  cannot run commands from one that does not work. An agent that did not answer in time under load is not asked that at once,
  but once more after one minute, see below, and what was last seen of its command counts until then.
- **An agent that cannot run the command** does not fail the check. The machine gets no step with `commands` for that agent:
  the `fallback` of the agent does it there when it can run commands, else it goes to another machine, or waits when there
  is none. All other work of the agent goes on there. `satelle machine check` says it in the line of the agent, and
  `satelle status` lists `commands of agent NAME` under "machines lack", with what was seen. It is tried again after 15
  minutes, or the time in `agents.NAME.check`, also while the agent does other work, and at once with
  `satelle machine check`. Once the command ran, the agent gets such steps there again, without a restart. After a command
  that ran it is tried again after 6 hours, or that same time. A machine that says nothing about commands, because it runs
  an earlier release, gets such steps as before, and it all counts once the prime runs a release that has it.
- **A result holds** for 6 hours for an agent, 10 minutes for a tool, a push and the scripts, and one minute for the rest.
  When it is older, the part is checked again and the work waits for that. Most are looked at again before, at half that
  time. A part that failed is looked at again after 15 minutes for an agent, and after at most one minute for the others. No
  other work waits while an agent that failed is asked again. A check of `checks` that has a result keeps that one until its script
  has ended again, and no work waits for that.
- **An agent that did not answer in time under load is asked once more**, one minute later, also where
  [`agents.NAME.check`](SUBSTRATE.md#agentstoml) is longer. It did not answer in time when 2 minutes ran out, or when its
  program says that a request of its own timed out. The machine was under load when a measure of it was past its limit while
  the agent was asked. Until the second answer the part does not fail: a machine whose check had passed goes on getting work,
  also of that agent, and one whose check had not passed waits. An agent that had failed before keeps its own work away until
  it answers. If the agent does not answer the second time either, the part fails, whatever the load is then.
- **What runs goes on** to its end when a check fails. Once a later check passes the machine gets work again, without a
  restart.
- `satelle status` lists each machine whose check has not passed under "machine check not passed", with every part that it
  lacks and why, or says that the check has not ended. An agent that fails is under "agents not working", with its machine,
  and a repository other than that of the factory is under "machines lack", also while the check has passed.
- The page Machines shows the result of each machine as the tag `check:` under its name, and its view lists every part.
- A machine that runs an earlier release gets no work from a prime that has the check: run `satelle update` on it.
- When no machine passes because the applied substrate is wrong, a person repairs it: see
  [When only a story applies the substrate](#when-only-a-story-applies-the-substrate).

Releases up to 2.3.265 do not have this. The first one that has it is the first whose `satelle help` lists `machine check`.

### Install the tools on this machine

When this machine lacks a tool of [`tools.toml`](SUBSTRATE.md#toolstoml), or a program on it has updated itself to another
version, run this in the factory on that machine:

```sh
satelle machine tools
```

It fetches what is not right from the address in the applied list, and puts it in `.satelle/runtime/tools` after its sha256
and its check. No program outside that folder is changed. It prints one line for each tool:

| The line says | What it means |
|---|---|
| `right already` | The version of the list is there, at the path that follows. Nothing was fetched. |
| `installed` | It was missing or of another version, and is now at the path that follows. |
| `not needed` | The tool has `secrets`, and this machine can read none of them. |
| `failed` | It is not there, and why. The tools after it are still installed. |

It exits with 0 only when none failed. Run it again once the cause is gone.

- It looks for the tools with the PATH of your shell and with that of your login shell, which the service uses. A tool that
  only one of them finds is installed. When the login shell does not say its PATH, the command says so and looks with yours.
- A `satelle serve` that runs here takes work again without a restart, once its machine check has passed. It looks for a
  missing tool again within seconds, and for the tool of a secret within a minute.
- An agent that failed because its program was missing is asked again after at most 15 minutes, or at once with
  `satelle machine check MACHINE`.
- A person or a session of the orchestrator runs it. The agent of a step and a script that Satelle runs may not.

The first release that has it is the first whose `satelle help` lists `machine tools`.

### Say that a machine has changed

`satelle status` lists under "kept from machines" each step or gate that a machine does not get again for a story, because
the machine lacks something for it. It names the story, the machine, what it lacks or the words of the git server, and the
command to type. Once the machine has it, the orchestrator or a person with the right `change` says so:

```sh
satelle machine changed nut sto_1a2b3c4d "its token may write workflows now"
```

All steps and gates of that story can then go to that machine again. The ledger has who said it, when and why. It takes any
name by which `satelle status` calls the machine. When it lacks the same still, the step is kept from it again.
[Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to) says what keeps a step away. The command works on
[any joined machine](#give-a-command-on-any-machine) where a person is signed in.

It counts everywhere once each machine of the factory runs a release that has it: the first one is the first whose
`satelle help` lists `machine changed`.

A finished step whose push the git server refuses is first listed under "work that waits to be brought over", with the
story, the machine, its commit, what is waited for and until when. Mend the token of that machine before that time, and
the story goes on from that commit without any command. The same list has work of a machine that cannot fetch the applied
commit, and of one that [gets no git token from the server](#without-a-git-token). The time is `machine.push_wait`, or
30 minutes.

## Put a story on hold

```sh
satelle hold sto_1 --after sto_2 "it changes the same files"
satelle hold sto_1 --until 2026-12-24T15:00 "the supplier is closed"
satelle hold sto_1 "the price is not agreed"
satelle unhold sto_1
```

- A person of the factory or the orchestrator puts a story on hold, at any step
  that is not an end, and always with a reason.
- The hold leaves the story at its step. What runs for it ends, and it takes no place on a
  machine. Work that was under way starts again after the hold. What has passed
  for its revision still stands.
- With `--after` it goes on by itself when that story has ended, at whatever end.
  With `--until` it goes on at that time, which is local unless it names a zone.
  Without either it waits until it is taken off, and nothing moves it, which is an action for the orchestrator.
  `unhold` ends any hold.
- In a factory that sets [a time for all items](SUBSTRATE.md#how-long-an-item-may-stand-still) a hold needs `--until` or
  `--after`, and is refused without. A second hold does not start that time anew.
- A hold is made and taken off at a terminal. On the web you
  [write to the orchestrator](#tell-the-orchestrator-what-you-want-of-a-story).
- The time on hold does not use up the limit of a step.
- A story on hold can be moved to an end, by whoever a route of its workflow lets do it, as with
  `satelle move sto_1 cancelled "it is not needed"`, and to no other step: for that, take it off first. The gates of the
  route judge the move while the story is on hold. Nothing else of it starts, and its hold does not end by itself
  meanwhile. When a gate says no, the story is on hold as before, and `satelle status` says why the move was declined.
- A move that was asked for before the hold rests until the story is taken off. A new move to an end replaces it.
- A request that waits for the end of an [exception](#open-an-exception-for-an-outage) is not moved to an end either.
- The answer of a look at a waiting story ends the hold and moves the story too, see
  [Waiting stories are looked at again](SUBSTRATE.md#waiting-stories-are-looked-at-again).
- `satelle status`, the filter On hold of the page Stories and the AI clients say what
  each one waits for and since when; the screen has their number. Stopped in
  `satelle status` is what a parked step or a queue leaves to the orchestrator. On the web and on the
  screen it is under Actions, with `orchestrator` as the one it waits for. A story under Actions in `satelle status`
  can wait for the orchestrator too: the row says `operator` or `orchestrator`. A parked step says with `for` in which list
  its stories are, see [SUBSTRATE.md](SUBSTRATE.md).
- An open action for the operator or the orchestrator puts its story under Actions also while the story is on hold, and
  the row says until when and why it is on hold. The pages show an action for the operator with its question and its
  buttons, as without the hold, and it is answered there. After an answer that moves nothing the story stays on hold and is
  under On hold again. When that answer is taken back, the action is under Actions again at once. The AI clients list such a
  story under what needs a person or the orchestrator, and not under what is on hold. An
  action that is still in review, or over the limit of open actions, leaves it under On hold.

Update every machine of the factory and its server before the first hold. An
earlier program refuses a ledger with a record that it does not know. Update them all again before
the first move of a story on hold to an end: an earlier prime does not judge that move, and leaves it until the story is
taken off hold.

## Change how much runs

How many stories a machine takes, by which limits its load is judged, how many heavy gates it runs at once, and the
hard limit of the factory are running settings. The first three are changed in two ways: in
`machines.toml`, by a commit and its apply, and with `satelle setting`, while the factory works. The page Machines shows
max stories and the type, and changes none. The hard limit, `parallel.limit`, is changed with the command alone. These are the commands:

```sh
satelle setting                                               # all of them, who set each and when
satelle setting --machine nut                                 # those that hold on that machine
satelle setting max_stories=4 --machine nut "I work at it"    # for one machine
satelle setting max_stories=8 "The others have room"          # for every machine that has none of its own
satelle setting max_stories=-1 --machine nut "I am away"      # its load decides
satelle setting max_stories=0 --machine nut "It leaves"       # nothing new but its own scheduled tasks, and what runs goes on to its end
satelle setting max_stories= --machine nut "As the others"    # take that of the machine back
satelle setting machine_type=server --machine nut "It only does stories"
satelle setting heavy_gates=1 "One whole test at a time"      # for every machine that has none of its own
satelle setting heavy_gates=2 --machine nut "Two are worth it there"
satelle setting heavy_gates= --machine nut "As the others"    # take that of the machine back
satelle setting machine_tags=machine:container,size:small --machine nut "To compare it"   # in place of the tags that it said
satelle setting machine_tags= --machine nut "As it said"      # take them back
```

With `-1`, which holds where nothing is set, written or said, the load of a machine decides: it takes one more while
all its places are taken and it is within its limits, and one less while it is not. The most stories of a machine is
`max_stories` in `machines.toml`, for all machines or for one: a commit changes it, and it counts from its apply. The
running setting moves within that number. One above it is refused, and one that is above it later does not count, as
when the number for all is lowered and the setting of a machine stays. A worker says its own number with
`SATELLE_MAX_STORIES`, see [A worker in a container](#a-worker-in-a-container). The running setting and `machines.toml`
go before it, also when they are higher.
See [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).

`machine_type` says by which limits the load is judged. A `balanced` machine, which each one is of which nothing else is
said, takes one story less after 1 minute above 85% use of the processors, above a CPU pressure
of 30 or above an io pressure of 10. One of type `server` only processes stories: the use of its processors is no
limit, and its CPU pressure may be up to 60. Both take one more after 1 minute within all their limits.

Memory holds a machine back at once and altogether. Below 30% free memory, and 10% for `server`, or above a memory
pressure of 10, and 20 for `server`, it is short of memory and begins no step and no gate, also when it works on
nothing. What runs there goes on to its end, other machines take the work that waits, and the machine still does what
only the prime may do and the tasks that a schedule with `on = "machine"` makes for it, also when it is full. It leads
only while no other machine can, see [A machine that is held back](#a-machine-that-is-held-back). It takes work again by
itself once its memory has been within the limits for 1 minute. The orchestrator gets the limit [`short of
memory`](#what-holds-the-factory-back) in the list Actions, and `satelle status` gives the shortage at the machine and
at each item that waits for it. See [When a machine is short of memory](SUBSTRATE.md#when-a-machine-is-short-of-memory).
When you change to the first release that does this, update the prime first: an earlier prime does not read that a
machine is short of memory, and may go on handing it work, which the machine gives back.

Swap, a memory disk and the load hold a machine back at once too, but less. Above 50% of the swap in use, and 80% for
`server`, or with a file system in memory for `/tmp`, `/dev/shm` or its temporary folder that is more than 80% full, it
takes no further item. So does a machine with `-1` in force above a load of 2 for each processor, and 4 for `server`,
and it also takes one item less after each minute above it. A machine that is held back still does this:

- It goes on with what runs, and with each next step and gate of an item that has a place there.
- It begins one item when no item of any factory has a place there.
- It starts commands with `no_place`, and agents with `no_place` when swap and memory disks are within their limits or
  no other work runs there.
- With swap or a memory disk past its limit it does the tasks that a schedule with `on = "machine"` makes for it, also
  when it is full.

It takes further items again by itself: once swap and memory disks have been within their limits for 1 minute, and the
load at the next measurement within its limit. `satelle status` names the measure, its value and its limit at the
machine and at each item that waits for it. The orchestrator is told of swap and memory disks, and not of the load, by
the limit [`held back by`](#what-holds-the-factory-back) in the list Actions. See [When a machine is held
back](SUBSTRATE.md#when-a-machine-is-held-back). When you change to the first release that does this, update the prime
first here too: an earlier prime does not read that a machine is held back, and that machine then gives back the work
that it may not begin.

A machine is idle when the use of its processors and each pressure are at most half of their limits, and its free
memory, swap, memory disks and load are within their limits. When all its places are taken, it then takes one more at
its next measurement before which no item began for 15 seconds, and does not wait that minute. `machines.toml` can say
the type too, for all machines or for one, and a worker says its own with `SATELLE_MACHINE_TYPE`, see [A worker in a
container](#a-worker-in-a-container). The running setting goes before both. `server` was called `dedicated` before, and
`dedicated` is still read as `server`, see "From `dedicated` to `server`" below.

`heavy_gates` says how many of the gates that the factory marked with `heavy = true` a machine runs at once, whichever
stories they belong to. The rest of its work goes on beside them.

- The setting of the machine goes first, then the one for all, then `machines.NAME.heavy_gates` in `machines.toml`, and then
  `heavy_gates` for all there. Unlike `max_stories`, a value that was set may be above the number of the file. Where none
  is given, nothing limits these gates.
- Raise it, and a gate that waits starts within a minute. Lower it, and what runs goes on to its end.
- A gate that finds the number reached goes to another machine that may take it, or waits. It holds no place, and the time
  does not count for its limit. `satelle status` says so with the number and the stories of each such machine, as in
  `m1: it waits for its turn: 1 of 1 heavy gates run there, of sto_1`.
- Releases up to 2.3.445 do not know `heavy` and `heavy_gates`, and refuse a file that holds them. The first one that does is
  the first whose `satelle setting` lists `heavy_gates`. Set them only when every machine and the server run it. A prime of
  an earlier release does not keep to the number, so update every machine that can lead first.

See [Heavy gates](SUBSTRATE.md#heavy-gates).

A value of `max_stories`, `machine_type` or `heavy_gates` that was set ends when it is taken back, or with an apply whose
commit adds, changes or takes out the same key at the same place in `machines.toml`: in the table of that machine for a
value of one machine, and at the top for one of the factory. Then the file holds again, or else the load and what the
machine said. Every other value stays, so a machine that is held back with `max_stories=0` stays so when a commit changes
its `can_run`, an alias or the number for all. This holds also when the commit that was applied before cannot be read. No
apply ends `parallel.limit`. `satelle log` shows the values that ended as `running.set`, right after the apply, and shows
none when none ended. The program of the machine that applies decides: with an earlier release any change of the file may
still end all values of the three keys, so update the machines that apply first.

`satelle status` names each running setting that a commit ended, until somebody has seen it: the key, the machine or that
it was for the factory, the value that it had, and the commit. `satelle status --json` has the same as `EndedSettings`.
With the number that stands there, say that you saw it:

```sh
satelle seen 412
```

- It stays there until then, also after further applies and when the value was set again meanwhile. Each apply that ended
  settings has a number of its own.
- Whoever may change a running setting says it: a person with the right `answer`, or the orchestrator. The agent of a
  step that does not act as the orchestrator, a script and an AI client do not.
- `satelle log` has it as `running.seen`, with who saw it and when.
- A value that was taken back with `satelle setting` is not named there, nor is one that an apply ended with an earlier
  release.
- Releases up to 2.3.499 do not know this record. The first one that does is the first whose `satelle help` names running
  settings at `seen N`. An earlier one reads a ledger that holds the record and passes over it, but shows no such end.
  While it is prime, its apply records an end that no release names, and it refuses `seen` for the orchestrator. So update
  every machine and the server before the next apply that changes `machines.toml`. An end that an earlier server took in
  is missing in the answers of the server until [its live rows](HOSTING.md#the-live-rows) are written anew. The machines
  name it all the same.

`machine_tags` gives a machine tags, with which you tell kinds of machine apart. A tag is one word without white space or
a comma, and may hold a colon. Satelle attaches no meaning to a tag, and which work a machine is given does not depend on
it.

- A worker says its own with `SATELLE_MACHINE_TAGS`, see [A worker in a container](#a-worker-in-a-container). The running
  setting goes before them. `machines.toml` has no key for tags.
- They are set for one machine: without `--machine` the setting is refused, also when it is taken back.
- They hold until they are taken back or set anew. An apply does not end them, also not one that changes `machines.toml`.
- `satelle status` says `tags machine:container, size:small` of each machine that has some. The page Machines shows each
  as `tag:` with its text, such as `tag:machine:container`.
- The start and the end of a run are recorded with the tags that its machine had when the run started. [Ask for them with
  `satelle query`](#ask-for-what-you-need-in-one-answer).
- Releases up to 2.3.397 do not know them. The first one that does is the first whose `satelle query --parts` lists
  `tags` in the part `machines`. A prime of an earlier release records no tags with a run, so update every machine that
  can lead first.

- Run it on [any joined machine](#give-a-command-on-any-machine) where a person is signed in,
  as a person with the right `answer` or as the orchestrator. The agent of a step may not do it. The reason is needed, and `satelle log`
  keeps it.
- The page Machines shows the values and changes none. The view of a machine has max stories and the type that are in
  force, where each comes from, and who set it, when and why. Where a value that was set differs from what `machines.toml`
  says for that machine, the view shows that too, as in `machines.toml says 4`. Where the file says nothing, it shows what
  would hold then, as in `machines.toml says nothing, and the usual value is dynamic`. For max stories `-1` is dynamic: the
  load of the machine decides.
- A value that cannot be is refused at once. The ledger names the person.
- It holds on every machine within a minute, without an apply or a restart. What runs
  goes on: a machine with more than it may take gets nothing new until it has less.
- `satelle status` lists each one that is not the usual one. For each machine it says `max_stories`, with `dynamic` for
  `-1`, beside the number in force: `max_stories dynamic up to 6, 3 in force`. Of a machine with `0` it says
  `max_stories 0, takes nothing new`, and gives that as the reason only at the items that it is kept from for it. It also
  says `heavy_gates` of a machine that has a number, the `machine_type`, the measures of the load, and which limit holds the machine back, if any.
- A machine with `0` still does the tasks that a schedule with `on = "machine"` makes for it, such as a clear-up. One that
  is to do none is given roles without the workflow of the schedule, or is signed out. See
  [Running settings](SUBSTRATE.md#running-settings).
- [Running settings](SUBSTRATE.md#running-settings) has every key and what holds without it.
  All other settings are in the files of the substrate and change with an apply.

A factory from before this release has these values in `satelle.toml` and
`machines.toml`. Move over in this order:

1. Update every machine and the server. A program from before does not know running
   settings: it goes on with the files, and cannot read a `satelle.toml` without
   `machine.items`.
2. The first prime that runs this release takes the values of the applied files over,
   once. `satelle log` holds that as `running.taken`.
3. `satelle check` now names each key that has no effect. Take them out, and apply.
   Aliases, scripts and the other keys stay.

**From `machine.items` and `machine.dynamic` to `max_stories`.** One value has taken the place of the two. Change over in
this order:

1. Update every machine, and then the server. In between, the page Machines of the older server still offers the old
   settings, and the prime refuses them and names `max_stories`.
2. With the update the old numbers stop counting, those in the ledger and those in the files, and each machine is at
   `-1`. It goes on with at most one story more than it works on, and its load decides from there. Where a number is
   wanted, set it now: `satelle setting max_stories=4 "What a machine bears"`. A machine with an earlier program does not
   know this setting, and goes on with the old number until it is updated.
3. Only when all machines and the server run this release, write `max_stories` in `machines.toml`, and apply. A program
   from before cannot read a `machines.toml` with this key: its machine takes no work, and an older server cannot show
   the most that the file says. A factory that has the table `machines` in `satelle.toml` moves its names to
   `machines.toml` first.
4. `satelle check` names `machine.items` in `satelle.toml` and `dynamic` in `machines.toml` as keys without effect. They
   stop nothing. Take them out, and apply.

**From `machine.load` and `machine.pressure` to `machine_type`.** The type of a machine has taken the place of the ten
values. Change over in this order:

1. Update every machine, and then the server. In between, the page Machines of the older server still offers the old
   settings, and the prime refuses them and names `machine_type`.
2. With the update the old values stop counting, those in the ledger and those in the files, and each machine is
   `balanced`. A machine with a number and without `parallel` in the factory had no limits before, and now has those of its
   type. So it begins with the places that it had within the last hour, or else with the items that it still has, at
   least one, and rises from there up to its number.
3. Say which machines only do stories: `satelle setting machine_type=server --machine NAME REASON`. A worker that a
   script starts says it itself, with `SATELLE_MACHINE_TYPE=server`.
4. Only when all machines and the server run this release, you may write `machine_type` in `machines.toml`, and apply. A
   program from before cannot read a `machines.toml` with this key: its machine takes no work.
5. `satelle check` names `machine.load` and `machine.pressure` in `satelle.toml` as without effect. They stop nothing.
   Take them out, and apply.

**From `dedicated` to `server`.** The type of a machine that only processes stories is now called `server`. Its limits and
its place in the order of the machines are the same, and `dedicated` is still read as `server`. Write `server` only once
every machine and the server of Satelle run a release that knows it. An earlier release refuses a `machines.toml` with
`server`, does not start a worker with `SATELLE_MACHINE_TYPE=server`, and takes a machine or a setting that says `server`
for `balanced`. Change over in this order:

1. Update every machine, and then the server of Satelle. Nothing else changes by that.
2. See where `dedicated` is still found. `satelle check` names each key of `machines.toml`, `satelle status` each running
   setting, and a worker says at its start that its `SATELLE_MACHINE_TYPE` has the old name. None of them stops anything.
3. Write `server` there. In `machines.toml` that is another value, so its apply ends the `machine_type` that was set with
   `satelle setting` at the same place, for that machine or for all. It ends no `max_stories`.

**Without one number for the whole factory.** `parallel.limit` holds the whole factory down, also when a machine joins. To
let each machine add its own places instead, change over in this order:

1. Update every machine first. A prime of an earlier release then counts neither the history nor `parallel.waiting`.
2. Set `max_stories` where a machine shall have a highest number. Without it each goes by its load alone.
3. See that the applied `satelle.toml` has the table `parallel`. An empty one is enough, and its other keys go on.
4. Take the hard limit back. These are the commands of 2 and 4:

   ```sh
   satelle setting max_stories=4 "What a machine bears"
   satelle setting parallel.limit= "The machines make the number"
   ```

`satelle status` then says `places of the machines that serve`, and names no hard limit. A machine that joins raises the
number, and one that leaves lowers it. A factory that has the table
and no `parallel.limit` already changes in this way with the update. To go back, set `parallel.limit` again.
Releases up to 2.3.223 do not have this. The first one that has it is the first whose `satelle status` says
`places of the machines that serve` for such a factory.
See [How many stories a factory runs](SUBSTRATE.md#how-many-stories-a-factory-runs).

## Start a schedule now or put it on hold

```sh
satelle schedule start tidy
satelle schedule start tidy --machine nut
satelle schedule hold tidy "the disk of nut is replaced"
satelle schedule unhold tidy
```

- A person of the factory or the orchestrator does this. The page Tasks has
  the same acts, in the view of the task that the schedule starts, and so does an AI client. "Schedules" in
  [The files of a factory](SUBSTRATE.md) says how one is written.
- `start` prints the ID of each task that it starts. For a schedule with a task
  on each machine that is one for each machine that serves and has none going;
  `--machine` starts it on that one alone. It is refused while the run before
  still goes, and can be used while the schedule is on hold.
- A hold does not end the task that goes on. It only keeps the next ones back,
  and after `unhold` none is made for the times that passed meanwhile. A schedule
  with `when_waiting` is not started by what waits during a hold either. After it,
  what still waits and no run has found starts one.

## The page Factories

Factories has a tile for each factory that you may see. A tile has the name, whether a machine
serves, when the last event was, and five rows, always in this order:

| Row | Its number | A click opens |
|---|---|---|
| Actions | the actions that need the operator | the page Actions |
| Running | the items on which a machine works | Stories with the filter Running |
| Next | what is in Next on Active | Active, at Next |
| Backlog | what waits to start and is not in Next | Stories with the filter Backlog |
| Inbox | the new requests, as in the menu | the page of the inbox |

The names are the same for every factory, whatever its steps and its inbox are called. No item is
both in Next and in Backlog, and a request of the inbox is never in Backlog. A factory without an
inbox has a dash in the last row, which a screen reader reads as "no inbox", and that row is no link.

A click anywhere else on the tile opens Active. Actions is in amber while its number is not 0. No other row is, and a 0 is quiet. Below the rows stand how many stories were done in the last
24 hours and how many machines serve. A tile whose ledger cannot be read says so in place of the rows,
and one of a factory whose stories you may not see has its name alone.

The rows are plain links, so the page works without scripts and by keyboard.

## The pages of a factory

The page Factories lists the factories by name, without regard to capital letters and with numbers
by their value: factory-2 comes before factory-10. Whose factory it is and how it stands make no
difference. Connected AI clients and the tool `read` use the same order.

A factory opens on Active. On a wide screen the menu stands on the left:

- Active, with three numbers in the order of the page, as in 1 / 5 / 13: how many actions need the operator,
  how many items run and how many come next. The first is in amber while it is not 0
- Actions, with one number: how many actions need the operator. It is the first number of Active, and the one on
  the tile. What is for the orchestrator or for nobody is in the list and not in this number
- Inbox, with how many requests are new, as in `1 new`, or 0 when none is. A factory that has no
  inbox yet has a 0 too. See "The inbox"
- Process, with the number of open requests about the process, in a factory that keeps them
  apart. See "Ask for a change of the process"
- Stories, with how many are still to be done: those that are open, without tasks. An item at a step
  with the key `stories` that waits for an open story of its own is not counted, such as a request
  whose stories are not all done. It is counted again once they have all ended, until it has ended itself
- Epics, in a factory that names them, with how many have an open story
- under the heading Operations: Performance, with the number of its repositories, Workflows and
  Tasks, each with how many its page lists, which is 0 for Tasks when there are none, Machines
  and Agents once one is known, and Members for those who may manage the factory
- under the heading Repos: each repository that the applied substrate names, in its order, and
  the one of the factory itself last. The number counts its open stories as the one at Stories does,
  and one with none has a 0. A story without a repository belongs to the one of the factory. That
  one stands there once, under the name that the factory has in the header, also when
  `satelle.toml` gives it another name. The page knows which one it is from the next commit that
  is applied with this release. When another repository has the name of the header, the one of
  the factory keeps its name of `satelle.toml`
- the categories and the tags of what is open. The first ten of each are shown, and the
  others open under More. A tag that fewer than two open stories carry is not among the
  first ten: it stands under More

To switch to another factory, click on the name of the factory in the header. A list opens with the
factories that you may see, in the order of the page Factories, and the open one is marked. Each row says
whether a machine serves the factory, as `active` or `no machine`, and how many of its actions wait for a
person, those with `operator` under their title. The last entry leads to the page Factories. The numbers are read each
time that the list opens. While they cannot be read, the list has the names alone, without a message, and still
switches. As long as it is open in a tab that you see, it asks again by itself, and the numbers appear within a minute
after the server answers again. The list stays open then, and the keyboard stays on its entry.

An entry that you choose is marked at once with a bar at its left. The line at the lower edge of the page, with its link
Try again, stays free below the list: see [When the server does not answer a click](#when-the-server-does-not-answer-a-click).

A choice opens the same page in the other factory, such as Machines or Actions. It opens Active from the page of one
story or act, from Stories with a filter, and where the other factory does not have the page or
you may not open it. The list works by keyboard as the menu of the person does, and Escape shuts it. Without scripts it
has the names only, and the page Factories has the numbers. Of a factory in which you only follow your own requests the list says
nothing but the name. If you have one factory there is no list, and its name leads to Active.

No row of a list has a button that changes something, on any page. A row leads to its item, copies its ID or
filters the list by a label. What can be done is in the [view of the item](#an-opened-item), and a sentence before each
button says what follows from it. This works without scripts, by keyboard, on a narrow screen and in
both themes.

Active shows Actions, Running and Next, in this order. Each is always there, says how many rows it has, and
says so when it holds nothing.

Actions is the one list of what somebody has to look at: questions, gates that ask a person, parked steps, queues that
wait to be started, and the blockers and limits under
"[What holds the factory back](#what-holds-the-factory-back)". It has no groups: under the title stands `operator`, `orchestrator`
or `nobody`. What needs the operator stands first, then the blockers, then the other actions, and the limits last. The page
Actions has the same rows, and below them the answers that can still be taken back.

Next has what is past the backlog, on which nobody works, and which goes on by itself: once a
machine has a place, a queue starts, another item ends or it gets its turn. That includes the items of a
queue that a person starts, a task that no machine has taken yet, an item at a parked step with `for = "hold"`, and
an item whose answer waits for the machine that is prime. What is on hold is not in it, nor what
waits for somebody or has a message without an answer: that is under Actions. A trial that cannot go on is not in it either: its story says so. What a machine can take stands first, in the order in
which it is taken. The rest follows, with what has waited longest first, so the first of a queue
stands before the others of that queue. The page of the item says for what it waits, such as
`waits for a machine: step code`. An item in Next is also in one of the views of the page Stories.

The page Stories lists the items that only wait for their stories too, and says how many there are, as in
`Of the open stories, 2 only wait for their stories.` With one repository chosen, it says how many of that one.

The page Stories has a filter for each step, queue and state. Every open story and
task, and each queue that waits for a person or the orchestrator, is in exactly one of
these views, by the first that holds:

1. Actions, when a message to the orchestrator about it has no answer, whatever else holds. Its row then names
   `orchestrator`, before whoever works on it or has to answer. A story that has ended is here too until then.
2. Running: a machine works on it.
3. Actions: it waits for a person or for the orchestrator. Its row says which, `operator` or `orchestrator`, and those for the operator come first. It says `operator` only where the workflow lets nobody but a person act, or where the orchestrator passed the item on. What waits for a move is for the orchestrator when a route onward names it in `by` or has no `by`, and so is what waits for a change of its text. A person can still do it. `satelle status` and the screen say the same. A schedule whose last task failed waits for the orchestrator. A story with an open action for the operator or the orchestrator is here also while it is on hold. Its row says that it is on hold and why, and the action is answered as any other.
4. On hold, without such an action.
5. A view for each step before the place where stories wait to start.
6. A view for each step at that place.
7. A view for each queue.
8. Waiting: the rest. An item whose answer waits for the machine that is prime is here too.

Machines starts with the applied commit and the box Load, which shows each group of the factory against its own last 24
hours. It has a line for each group, in the order of the factory, with a bar and three numbers. The full length of the bar
is the most items that the group held at once in the last 24 hours, the filled part is the number it holds now, and the
small upright mark is the average over that time. The numbers beside it stand under the headings Now, Average and Max, and
`24 h` over the last two says that they are of the last 24 hours. Items on hold are left out, and time before the factory
had items counts as 0. A group that held nothing in the last 24 hours has an empty bar without a mark, and three zeros. No
number is a limit.

The list of Machines has a row for each machine, with tags under its name. It begins with `m` and the number of the
machine in the factory, as in `m53`, also when the machine has an alias. The column Load before Updated shows its places,
as a bar and the number in use, such as `3 / 4`.
The tags are these, in this order:

- `alias:`, such as `alias:home`: the alias that the factory gives the machine. It is left out where a machine is shown with
  its full name, and where it has no alias but `m` and its number.
- `version:`, such as `version:2.3.401`: the release that the machine runs. It is missing until the machine reports it.
- `lead:active`: the machine hands out the work now. No other machine has this tag.
- `check:`, on every machine: how the last [machine check](#check-a-machine) ended, as the machine reports it.
  - `check:passed`: it passed, also while parts of it are checked again, and also when an agent, or a
    repository other than that of the factory, fails there. The view of the machine names it and why.
  - `check:failed`: it did not pass, and the machine gets no work.
  - `check:unchecked`: there is no result. Its check has not ended, or its release is from before the machine
    check.
  - `check:gone`: the machine is gone, whatever it reported last.
- `type:balanced` or `type:server`: the type of the machine. There is no such tag until the prime has
  taken over the values of the files.
- `max:NUMBER` or `max:dynamic`: how many stories the machine takes at most, or that its load decides. It is
  missing as long as `type:` is.
- `tag:`, one for each [tag that the machine was given](#change-how-much-runs), with its text as it was given, such as
  `tag:machine:container`. A machine without tags has none here.
- `does:own`, `does:watch` or `does:nothing`: the machine takes less than all work, see
  [what a machine does](#sign-a-machine-in). One that takes all work, or that hands it out now, has no such tag.
- `role:lead` or `role:worker`. A machine is lead while it leads, or when `lead` is its only role, and else a worker. The
  names that the factory gives its roles are in the view of the machine, at Can run.
- `workflow:NAME`, one for each workflow that the machine takes by its roles, `workflow:all` where it is given no roles,
  or `workflow:none` where it takes no workflow.
- `gate:NAME`, one for each gate that its roles list by itself. How to give a machine its
  roles is in [What to set, in this order](MACHINES.md#what-to-set-in-this-order).

The colour of a tag stands for its key, and is the same on every machine and with every value. Only `check:failed` differs:
it stands out in the colour of what failed or is held. The page Status also has `state:`, in the colour of what it says.

`type:` and `max:` have the values in force, wherever they were changed. The alias is the word behind the @ in names such as
`code@home`: the alias that the factory gives the machine, or else `m` and its number in the factory, as in `m53`. It
is left out where a machine is shown with its full name, and `m` and the number are not repeated under the name. A click
on a row, or Enter on its name, opens the machine with its two [running settings](#change-how-much-runs), max stories
and the type: the value in force, where it comes from, which is this machine, every machine, `machines.toml`, what the
machine said when it joined or the usual value, and who set it, when and why. Where the load decides and `machines.toml`
has a number, the view says `dynamic up to 6`. Where a value that was set differs from `machines.toml`, the view shows
what the file says too, or what holds because the file says nothing. Nothing is changed there. All this works without
scripts, by keyboard and on a narrow screen. Its view names the alias too. Which limit holds a machine back is in its
view, at Load. How many stories wait to start and how many may, and why the backlog is full are in `satelle status`.

Tasks has a row for each workflow that a queue or a schedule names, also when several name it. Under
its name stands `start:` with what starts it, and then `state:`, `when:` and `due:` of the schedules that start it. A task that only a queue
starts has none of these three. The state is `on hold` when all of its schedules are on hold, otherwise `runs` when a run of one of them
goes, and otherwise `waits`. `when:` says how often or at what time each one runs, in the order of their names and the same
only once, and `due:` has `now` when one of them is due, or else the earliest next time. When a
schedule runs, and what, is set in the files of the factory, and no page changes that.

The view of a task draws its steps, as that of a workflow does. Below them each schedule that starts it has a part under
its name: its state, the run that goes and the next time, for each machine or for the factory, and the forms to start it,
put it on hold and take it off. After one of them you are in that view again, with what was sent. Then comes the list of
its runs that ended, the newest first, also those that found nothing to do. Each has a link to its task, the tags `result:`, `began:`, `reason:` and `machine:`, and when it
ended. A reason that was not given is left out, and so is the machine where
the run was one for the factory. The list has 25 runs at once, and Older and Newer lead to the others. An address from
before, of the page Schedules, of a schedule there or under Machines, or of a task under Workflows, leads to the page Tasks
or to the view of the task. A task that found nothing to do is in no view of the page Stories, and only a search for its
whole ID finds it there.

One search bar stands at the top of every page of the factory, at the same place over a list and over an opened item, for
whoever may see the factory. It looks through all views, whatever filter was chosen before, and shows what it finds on the
page Stories. It keeps the words, and the filters on that page narrow what was found. The whole ID of a story, a task or a request finds it also
after its end. The number of an action opens the action, and a label is found as it is written, such as `step:value`. The bar works
by keyboard and without scripts.

The search also looks through what the view of an item says of what runs, why it waits, the
question, a message and an answer. When a word is there and not in the title or the ID of the row, the line under the
title says in which part, as in `found in: Why it waits`. A click on a category or a tag of an item opens Stories
with that filter. In a tag that names an item, the click for that is on the topic, as the ID copies.

Above the list of the page Stories is one filter for All and one for each view that
holds something. A filter shows its view alone, together with the words, categories,
tags and other filters that are chosen, and its number counts what those leave. The
filter is in the address as `show`, so it can be kept and sent. The filter Backlog,
`show=start`, has all that waits to start and is not in Next. It is reached from the tile of the factory, and
is listed only while it is chosen, in place of the filters of the single steps where stories start. The filter Nothing
moves, `show=unmoved`, is listed only while it is chosen too, and the page Status leads there. Items that ended are in
no view, unless a message about them waits: they are listed under All, when they are
switched on. The filter of a queue also shows the queue with the form that starts it. The addresses that the views had
before, such as `/f/FACTORY/running`, lead to their filters, and that of Stopped to Actions.

An entry under Repos opens the page Stories with that repository alone, and the heading names it,
as in Stories of NAME. The filters, the categories and the tags then work within it, and
their numbers are its own. A task is listed with each repository whose stories it carries. The
repository is in the address, as in `/f/FACTORY/stories?repository=NAME`, so it can be kept and sent.
A search from the bar leaves the repository, and `repository:NAME` among the words keeps to it.
An address with the name that `satelle.toml` gives the repository of the factory leads to its
entry too, and the search finds its stories by either name.
Stories in the menu leads back to all stories, and the × of the label `repository` takes away the
repository alone. All this works without scripts.

Epics is there when the table `epics` of the substrate names the tag of the
epics. Each epic is one row. Its column Progress has a bar of its stories (done, waits for a
release, in work and not started), which begins at the same edge and is of the same length for each epic, and under it the
share that is done and the numbers. On a wide screen the bar takes more than half of the list. A screen reader hears the number of each part, and
the view of the epic has them in words, at Progress. The menu counts the epics that have an open
story, and those come first. A click opens an epic with its open
stories, and the tag on the page of a story leads there. See "Epics" in
[SUBSTRATE.md](SUBSTRATE.md).

On a screen narrower than 820 pixels the page of a factory shows only Active, without
the menu, the search and the labels. Every other address still opens there, and has
a link to Active. That includes the address of a repository, to which the label `repository` on the page of a
story leads. Beside its heading Active has one entry there, Status, at
`/f/FACTORY/status`: the machines and then the agents of the factory. An agent has the row of
the page Agents. A machine has the row of the page Machines, with `m` and its number first, its full name as the title
and all its tags in the same colours, and a click opens it. Its view names the account in Signed in by, or the factory and
the key for work when it signed in with one, and says at Places how many items it takes. A machine that is not seen or that
is in trouble, and an agent that cannot work, stands first with its trouble as `state:`, and an agent at its limit says
until when in `until:`. Status sets nothing.

Above the machines, Status has the three numbers of the line `not done:` of `satelle status`: how many items have not ended,
which one has gone longest without coming nearer to its end and for how long, and how many have nothing that moves them.
The second leads to that item. The third is shown also when it is 0, says that it is a fault when it is more, and leads
to the list of those items, which is the filter `show=unmoved` of the page Stories. The view of an item that has not ended
has at Moves it next what moves it, with a link to each item that it waits for, and since when it has come no nearer to its
end, which a further hold does not change. A dash stands for the time, and the view leaves it out, where the rows of an
earlier release do not hold it, until they are [written anew](HOSTING.md#the-live-rows).

Every list on the pages of a factory has the same row, and every list of a page has its columns at the same edges:
actions, stories, tasks, requests, queues, machines, agents, members, epics, workflows, runs and channels. The lists of
workflows, of tasks on the page Tasks, of agents, of members with their invitations, and of epics have no column for an ID,
and their title begins at the left edge.

| Place | What it has |
|---|---|
| ID | the ID of a story, a task, a request or a run; the number of an action, a blocker, a limit or an answered question; `m` and its number for a machine, also for a silent one under Actions; the ID at Slack for a channel; the word `Queue` for a queue |
| Title | the title, on at most two lines, and below it one line with what belongs to the row |
| Load, Progress or Last run | only in the lists of machines, epics and tasks: what shows load or progress, in a column of its own, as below |
| Updated | when something last happened to it, at the right edge, in one short form such as `3h 4m` or `2d 5h`. A dash stands where no such time is known |

The column before Updated begins at the same left edge in every row of a list. Where a row has no such value, it has a dash.
No other list has this column:

| List | Name of the column | What it shows | A dash stands for |
|---|---|---|---|
| Machines, also on the page Status | Load | a bar with a light for each place, at most 15, and the number of the places in use, such as `3 / 4` | a machine that reports no places |
| Epics | Progress | a wide bar of its stories, and under it the share that is done and the numbers, such as `40%` and `4 done, 6 open` | |
| Tasks | Last run | the result of the run that ended last, of all its schedules and machines, and how long it took, such as `passed` and `10m 0s` | a task without a run that ended, or that only a queue starts |

A screen reader hears the names ID, Title and Updated, without ID in a list that has no column for it, and Load, Progress
or Last run where that column is. No line of headings is seen. Only Performance is a table with columns of its own,
because its figures are read down their columns.

The line under the title, and what Updated shows, by the kind of the row:

| Row | Under the title, in this order | Updated |
|---|---|---|
| Action, blocker or limit | its kind, such as `do` or `blocker`, and who has it | since when it is asked or is there |
| A silent machine under Actions | its trouble, and who mends it | since when it is silent |
| An answered question | `answered`, and who answered | the answer |
| A story or a task that runs or waits | its step, who has it, its tags | its last event in the ledger |
| A story or a task that ended | the step at which it ended, its tags | its last event in the ledger |
| A request in the inbox or on Process | its status or step, who has it, since when it was raised, its tags | its last event in the ledger |
| A request on "Your requests" | its step, `ended` when it has ended, when it was asked, what became of it | when it came to its step |
| A queue | `waits` or `empty`, and for whom it waits | since when its first story waits |
| A machine | `state:` on the page Status where there is a trouble, `alias:`, `version:`, `lead:`, `check:`, `type:`, `max:`, `tag:`, `does:`, `role:`, `workflow:`, `gate:` | when it was last seen |
| An agent | `state:`, `until:`, `machine:`, `program:`, `model:` | the newest check of it on a machine |
| A member | `role:`, `may:`, `access:`, `kind:` of a service or a reader, and `last:` where no time is known | when the member was last here, or a service last posted |
| An invitation | `state:invited`, `role:`, `may:`, `access:`, and `mail:` on a server with mail | a dash |
| An epic | nothing | the newest of its open stories |
| A workflow | `start:` | a dash |
| A task on the page Tasks | `start:`, `state:`, `when:`, `due:` | a dash. How its last run ended is in the column Last run |
| A run that ended | `result:`, `began:`, `reason:`, `machine:` | when it ended |
| A channel of Slack | nothing | a dash |

Every text under the title of a machine, an agent, a workflow, a task on the page Tasks, a run that ended, a member and an
invitation is a tag with a key and a value, such as `version:2.3.401`. What each key means:

| Row | Key | What its value says |
|---|---|---|
| Machine | `state:` | only on the page Status: its trouble, or that it was switched off. One that is seen and has no trouble has none |
| | `alias:` | the alias that the factory gives it. It is missing where that is only `m` and its number, which stand first in the row |
| | `version:` | the release that it runs |
| | `lead:` | `active` on the machine that hands out the work now |
| | `check:` | how its last machine check ended |
| | `type:` | its type, `balanced` or `server` |
| | `max:` | how many stories it takes at most, or `dynamic` |
| | `tag:` | a tag that it was given, one for each, with the whole text |
| | `does:` | what it does, when that is less than all work |
| | `role:` | `lead` or `worker` |
| | `workflow:` | a workflow that it takes by its roles, one for each, or `all` or `none` |
| | `gate:` | a gate that its roles list by itself, one for each |
| Agent | `state:` | how it stands over all machines, and on the page Status its trouble |
| | `until:` | when its limit ends |
| | `machine:` | a machine that has it, one for each |
| | `program:` | the program that it runs with |
| | `model:` | its model |
| Workflow | `start:` | the rules, requests, inbox, queues and schedules that start it |
| Task | `start:` | the queues and schedules that start it |
| | `state:` | how its schedules stand: `on hold`, `runs` or `waits` |
| | `when:` | how often or at what time its schedules run |
| | `due:` | the next time, or `now` |
| Run that ended | `result:` | how it ended |
| | `began:` | when it began |
| | `reason:` | why it ended so |
| | `machine:` | the machine that it was for |
| Member | `role:` | the role that the factory gives the member |
| | `may:` | what the member may do |
| | `access:` | how the member comes in: the address, `with a key` or `by mail from` an address |
| | `kind:` | `service` or `reader`, for what is no person |
| | `last:` | `not recorded yet` or `not posted yet`, where no time is known |
| Invitation | `state:` | `invited` |
| | `role:` | the role that the person gets |
| | `may:` | what the person may do then |
| | `access:` | that the person comes in by link, and until when it is good |
| | `mail:` | [what became of its mail](#invite-people-to-a-factory), and why |

An epic has no tag there. A key means the same and has the same colour on all these pages. Only `state:` and `check:failed`
have the colour of what they say. A press on `machine:` of an agent opens the stories of that machine.

After who has an item stands a word for what was sent about it, or `cleared`, and after that in which part the search
found a word, as in `found in: Why it waits`.

A story that was given a tag or other words has a new Updated. The order of a list does
not follow Updated.

The step is a plain word without a frame, and one that says a fault keeps its mark and its colour. Each tag is a chip. In
the list of stories a press on a step, an agent, a machine or a tag filters the list by it, and elsewhere it opens Stories with
that filter. A person who only follows their own requests sees no tag, no name and no time of a last event. The rest, such as the
category, the source of a request and how many of its stories are done, is in the view of the item.

A row is two lines high when its title fits in one, and otherwise three, on every screen. What finds no room under the title
is left out from the end, so the tags go first, and the step and who has the item always show. All of it is in the view of the
item. On a narrow screen, as at 360 pixels, the line under the title begins below the ID, where there is one. The column
Load, Progress or Last run may then take a third line, and the line under the title ends before it. All this is so in both
themes and without scripts. With scripts the times count on, and without them they are those of the last time the page was loaded.

A list that would be larger than 300 KB is shown in short, and says so. The line under the title is then plain words without
buttons, a long title is shortened, and the tags stand one after another as far as the page has room. `…` says that more were left out.

A title that is longer than two lines ends in dots after the second. Point at it, or reach it with Tab, and the whole of it
shows, over the rows below. In the view of the item it is whole too, and so is each name on Performance. All this works without scripts.

Who has an item is said in every list by the first that holds:

- `orchestrator`, when a message about it has no answer, and then whoever works on it or has to answer
- the agent, gate or command that works on it at which machine, as in `coder@home`. Before each stands the sign `●`, which
  a screen reader reads as `works on it now`
- `operator` or `orchestrator`, whichever of the two it waits for under Actions
- nobody, when it has ended
- `on hold`
- `next`, when it comes next: it is past the backlog and goes on by itself
- `backlog`, when it has not left the place where stories wait to start
- `operator`, for a request about the process, which waits for somebody with the right `manage`
- `on hold`, when it is at a parked step for another reason
- `next`, for the rest

A blocker or a limit names whoever can mend it, `operator` while the operator is asked about it, and `nobody` when it ends by itself or was resolved. A queue under Actions says for whom it waits,
and elsewhere `next` while it holds something. For the colours see "What the colours mean".

The words for what was sent about the entry:

| Word | What it says |
|---|---|
| `answered` | An answer waits for a machine to take it. |
| `taking back` | An answer is being taken back. |
| `sent` | On Active, your own start or move waits for a machine. On Process, taking the request up or declining it does. |
| `refused` | The newest answer was refused, and the question is still open. On Process, taking the request up or declining it was refused. |

The word goes with a newer answer or a new question. The whole sentence, with who answered and why it was refused, is
in the view of the item.

A click on the ID of a story, a task, a request or an action copies it, and does not
open it. By keyboard Enter or Space does the same. This holds in the lists, in
the view of an item and on the page of a story, also for an ID in a sentence. The ID says
`Copied` for a moment. When the browser does not allow it, the ID is selected instead, so
that you can copy it by hand. In a tag whose value is an ID, such as `story:sto_10b042ea`,
the topic before the colon is the link or the filter, and the ID copies. A link to a story
stays a link. Without scripts an ID is plain text to select.

#### An opened item

A click on a row, or Enter on its title, shows the item in place of the list, as a mail program does. Each item has an
address of its own, which can be kept and sent. Above its title stands one row: an arrow that leads back to the list, and
the buttons for what can be done with the item. Back leads to the same
list, with the same filter and at the same height, by the arrow and by the button of the browser. The address names the
list in `in`. Without it, or when the filter is longer than 1000 bytes, the arrow leads to the usual list of the item.

With scripts, the arrow shows a list that this tab has shown before at once, as you last saw it, also while the server
does not answer. "Shown ... ago" says how long ago the server last confirmed it. While the server does not answer, the
list says so, and it takes in what is new by itself once the server answers. After you log out, no list that was kept is
shown. A list that this tab has not shown, or no longer keeps because the storage of the browser is full, is loaded from
the server, as it is without scripts. So are the lists of the pages Members and Slack, which the browser never keeps.
What you see while the server reads the factory is in
[While the factory is being read](#while-the-factory-is-being-read).

| Item | What its view has |
|---|---|
| Action, gate or parked step | the question, why it is asked, what follows from each answer, the answers, and a link to the story that waits |
| Answer | what was answered, by whom, and Take back while it can be taken back |
| Blocker, limit | what the operator is asked, if anything, what is wrong and what mends it, why, who raised it, the machines and every story, what was done, since and until when, its number, and Clear for a limit |
| Story | its page: its text, where it is, its checks, its history and a message to the orchestrator |
| Task | its page, with the stories that it carries |
| Request | its page: who asked and from where, its stories, and the exchange with whoever asked |
| Queue | what it waits for, what it holds, and the form that starts it |
| Machine | its state, its work and its running settings |
| Agent | the machines that have it, and what is wrong there |
| Member, invitation, Slack channel | what can be changed of it |
| Epic | its open stories |
| Repository on Performance | each part of the period |
| Workflow | what starts it, and its steps drawn one below the other |
| Task, on the page Tasks | what starts it, its steps drawn one below the other, and for each schedule that starts it its state, the run that goes, the forms to start it, put it on hold and take it off, and the list of the runs that ended |

The buttons go by the type of the item:

| Item | Buttons | In the menu More |
|---|---|---|
| Story, task | Answer, Message the orchestrator | Change it, Contributors |
| Request | Answer, Message the orchestrator, Write to whoever asked, Decline | Change it, Contributors |
| Action, gate, parked step | Answer | |
| Answer that was given | Take back | |
| Limit | Clear | |
| Queue | Start | |
| Schedule, on the view of its task on the page Tasks | Start, Put on hold, Take off hold | |
| Machine | | Remove |
| Slack channel | Stop listening | |

A button is an icon. Its name shows when you point at it or reach it by keyboard. It leads to the form of the act, further
down in the view, and sends nothing. What you may not do, or what cannot be done now, has no button, and the menu is there
only when it holds something. When several schedules start a task, each button also names its schedule. Every other item
has only the arrow.

A field without a value is not there. A refresh keeps what you have typed and the place. When the item ends while it is
open, or somebody else answers it, the view says so and stays. An address of before that opened a row, with `open=` in it, leads to the item. All
this works without scripts and by keyboard, at 360 pixels and in both themes. A screen reader hears the title first.

#### While the factory is being read

After some releases, and when a factory is new to the server, the server first has to read its ledger. Until then it has no
data for the pages of that factory. When your browser has shown the page before, the data from then stays on the screen
under an overlay: a light veil, and a card at the lower edge. The card says that the factory is being read, how many of its
events have been read so far, and from when the data is that you see.

The data under the overlay is from before. What happened since then is not in it, so look at the time on the card before
you act on it. You can read it, scroll it and follow its links. The new data takes its place by itself once the factory
has been read, and the overlay goes. What you typed, selected or scrolled to stays. As long as text is selected, the card
says that what is new is shown once no text is selected.

This holds for an open page, for one that you load again, and for one that you open in another tab of the same browser. An
address that this browser has not shown has grey bars in place of the data. So has every page without scripts.

- The browser keeps the data only for your present sign-in. After you log out none of it is left, in no tab.
- When the server refuses a page, or says that it is not there, what was kept of it is removed, and an overlay goes with
  its data.
- The pages Members, Slack and GitHub are never kept, as a key or an invitation may stand on them. Open, they keep their
  data on the screen under the overlay. Loaded again they have the grey bars.
- Whoever signed in with the key of a reader has nothing kept in the browser either.
- All pages together take at most 2 million characters. What was shown longest ago goes first. When the browser allows no
  storage, the grey bars are shown.

A screen reader is told once that the data shown is from before and that new data is being read.

A page that you click on, and that is slow for whatever reason, is shown in the same way: see
[When the server does not answer a click](#when-the-server-does-not-answer-a-click).

#### When the server does not answer a click

A click on a link, or on a button that sends a form, is shown at once: a line at the lower edge of the page says
`Waiting for the server.` It goes when the next page comes. When no answer came after 5 seconds, the line says so:

- For a link, a search or a filter it says `The server does not answer.` and has the link Try again, which asks for the
  same address.
- For a form that is posted it says `The server does not answer. It is not known whether this was done.` The link
  See the page as it is now opens the page in another tab. Look there before you send the form again.

One click sends a form once, and the page never sends it again by itself. While the first waits, a further click on a
button that sends a form sends nothing. What you typed or chose stays in the form, with its files.

When you click a link to a page of the same factory, and no answer came after one second, that page is shown while you
wait. The header, the search and the menu stay where they are, the entry of the menu is marked, and the title is that of
the page. In the place of the data you see:

- what this browser showed at that address last, under the overlay of
  [While the factory is being read](#while-the-factory-is-being-read). The card says from when it is. You can read it and
  follow its links. Its forms and buttons cannot be used, and a picture is shown by its name
- grey bars, when the browser keeps nothing of that address. A title that is not known yet, as of a story, is a grey bar
  too

Nothing more is asked of the server for this. The answer takes the place of what is shown when it comes, also when the
server refuses the page or says that it is not there. Back leads to the page before, with what you typed in it and at the
place where you left it, and ends the wait. So does the arrow of a story that is shown this way, when you came from its
list.

A search, a filter that is sent as a form, a form that is posted, and a link to another factory or to a file leave the
page as it is while they wait. So does every click without scripts. A page that comes within one second is shown at once.

After 20 seconds the page stops waiting, and the line stays. For a form with files it waits 1 second longer for each
64 KiB of them. From then on a click on the button sends the form again.

A screen reader hears the line. Without scripts there is no line, and the browser alone shows that it loads. When the
connection is refused at once, as without a network, the browser shows its own error page in place of the page. Back
leads to the page again, with what the browser kept of the form.

The page of a story holds, among the rest:

- the steps of the workflow, with those that are done and the present one marked
- **Runs now**: the step, gate or command that runs
- **Why it waits**: the whole reason, or what it waits for next, with each item that a tag of `depends` still names
- **Message**: that a message about it waits for the orchestrator
- **Answer**: the answer that waits for a machine, or the one that was refused and why
- the category, the repository, the tags, and how many items it holds back
- the stories that a task carries
- the forms for an answer
- **What the reviews wrote**: what its reviews found and could not check, with the answers and the number still open
- the messages to the orchestrator about it, and the field for a new one

Active also has the address `/f/FACTORY/now`. After an answer or the start of a queue the
person is there. A line at its top says what was sent and for which item, links to the page
of what was sent, and says that it waits for a machine to take it, or that it was refused
and why.
Until a machine took it, its entry on Active has no form. Only the browser that sent it shows
the line, and only to the person who did. The line goes when Active is opened or loaded
again after a machine took it. The line of a refusal goes once its page was opened. When an
answer was refused, the line says that it does not count and why, and the action is back in
its place.

An answer to an action or to the question of a gate or a step has no such line, unless it was refused or
could not be taken back. For as long as it can be taken back it has a row on the page Actions, below
the open actions and in the quiet colour. The row says `answered`, by whom, the option that was chosen
and how long ago, and its view has the button Take back. Everybody who sees the factory sees the row, and
whoever may take the answer back has the button. Once the answer can no longer be taken back, the next
refresh takes the row away. The answer stays in the ledger on the page of the item. The number in the
heading of the page, and the list Actions on Active, have the open actions alone. On a narrow screen
the heading Actions on Active leads to the page Actions.

In a browser without scripts the page of what was sent loads itself again while it waits, but not while it has
the button Take back, so that the keyboard keeps its place. Refresh loads it then, or Look again on the page of
an own request.

The title of each row in Actions says what is asked and about what:

| What is asked | The title of the row |
|---|---|
| An action, or a question that a gate or a step asks in words | The question, and the title of the story in brackets when the question does not have it: `Which ink (A letter)` |
| A gate that asks without words of its own | `A letter: patron is asked to pass it` |
| A story that was set aside without a question | The title of the story and the reason: `A letter: the ink ran dry` |
| Anything else that a story waits for | The title of the story and what it waits for |
| A queue | What the queue waits for |

The names of the gate and the step are in the view of the action.

An action, and the question of a gate or a step, has its number and `do`, `decide` or `allow` in
place of the ID and the step of the item. Updated counts from when it was asked, and that of a queue from when the first
story in it began to wait. Its view begins with the question, and has the category of the story and a link to the story that waits. A question is answered on the page of the story too.
See "Actions for the operator".

The view of a machine and `satelle status` say with which account it signed in and what it does, how many items it takes
at once, of how many, and what holds it back. In the view Signed in by names the account and how it signed in, or for a
key for work the factory, as in `the factory trial (key for work)`, and Places has the numbers, as in `takes 8 of 12`.
Load has the rest in one line: the measures, and then which limit holds the machine back, as in `cpu use 40%, io
pressure 14%; held back by io pressure: ` and the reason, or `no limit holds it back`. For a machine whose load decides
it says `dynamic: ` and the reason, which names the limit that it is past, or that all is within the limits. For one
that swap, a memory disk or its load holds back it says `held back: ` and the measure, as in `held back: memory disk
/tmp is 85% and the most is 80%`. Takes less names what else keeps it from work, such as a secret that cannot be read.

Check in the view has the same word as the tag `check:` of the table. For `passed` and `failed` it has the time of that check, once the machine
has reported one, and a list of every part, the agents too: its name, `passed` or `failed`, and the reason that the machine
gave. A part that has not been looked at yet is `unchecked`. Takes less does not name the parts of that list again.

A machine shows a light for each of its places, up to 15, and an agent the
machines that have it. A click on the machine of a story or of an agent, or in the view of an item on a category or a tag,
opens the search with it. So does "Its stories" in the view of an agent or of a machine. `stories?machine=NAME` finds what a machine works on, as the
filter `machine` of the part `find` does for an AI client.

Workflows and Tasks show how the applied version of the factory is built. Tasks has the workflows that a queue or a
schedule names, and Workflows has the others, each with what starts it. An opened one draws the way of a story that
passes everything. Each step says who does it and names its checks, and beside it stand the steps to which it goes on
fail and on stuck. Other routes are not drawn. The page Workflows shows no story and nothing that runs, and changes
nothing.

Performance is experimental. It has a row for each repository of the factory and
one for the factory itself, which is last and has the name that it has under Repos: lead
time, deploys, change failure and time to restore, then throughput, stories in work, stories that wait to start and open
faults, compliance, the stories that were unaided, and last criteria. The icon beside each
heading says how its figure is made, to a pointer, the keyboard and a touch. On a
narrow screen the table scrolls sideways in its frame. The period is 7 days, or 1
or 28 by a link, and ends with the newest event of the ledger. An arrow says
whether a figure is better or worse than in the period before, and its words say which.
For the colours see "What the colours mean". No figure has an arrow when the ledger does not
reach back that far. A click on a repository shows each part of the period.

A story or a run of a queue counts when it ended at a step of `depends.met_by`,
and a story is a fault when its category is in `workflows.faults`. Without these
keys the figures that need them say none. A trial of a commit is not counted. A
repository has a queue when a queue has carried its stories, or when a story of
it that counts has a workflow with a queue. Its deploys are then the runs of
that queue, and otherwise the stories that count.

Compliance is the share of the stories that count which kept to their workflow, rounded
down. It is worked out anew from the events of the ledger, and by the
version of the workflow under which each step ran. A story complied when it went from
the first step to its end only by routes of the workflow, when each step that it left by pass had
its work and every gate passed for that revision, and when the revision that landed is
the one that passed. A gate that said no, a way back, a stop, a hold, a step or gate that
the workflow skips by a condition, and a move by hand on a route are no breach. A move by hand
past a step that was not done is one. To end a stuck item or to take it on, as under
"Act on a story", is no breach by itself. An answer of the orchestrator to a gate that asks a
person counts only where the gate has `orchestrator`. The view of the repository says how many complied, and lists
each story that did not, with the step and what is missing. The page of a finished
story says the same of that story.

A commit that reached the branch without a story counts in Compliance as one more that did
not comply, and in no other figure. It counts in the period in which the ledger recorded it,
since git keeps no time of a push: that is within a minute or so, and later when `satelle serve`
was off or an open story may have brought it. The view of the repository lists each one with its subject,
commit, author and the time of the commit, or says that there was none. `satelle explain`
takes it out of the score, and the row then shows the reason. `satelle seen` does not.

Unaided is the share of the stories that count which never were at a step of
`workflows.help`, rounded down. Asking for help is not a fault, so the figure has no
colour of good or bad. The key now in force judges the stories that finished before
it was applied too. A step that the workflow skips by a condition does not count as help,
and neither does a hold or a question that a story asks at its own step. The view of the repository
says how many were unaided, and lists the ten newest that had help and the number of the
rest. Each has the step that it left for help, and whether it was moved by Satelle or by
hand. By hand is a move that somebody asked for, an adoption that somebody asked
for, and a change of the text that sends the story to a step.

Criteria is the share of acceptance criteria that an independent check found met, of those that it
could tell, rounded down. The key `criteria.check` names the check, and without it the column says none.
It says none too when nothing was checked in the period, or nothing could be told. A check counts in the period in which it
was made, for a story that counts, also when that story finished earlier. When a story was checked more than once in a
period, the newest check counts. The explanation of the column, for all repositories, and the view of a repository, for its own, say how many
stories were checked and how many finished, and how many criteria were checked and how many could not be told. The view of the repository
lists each criterion that is not met, the newest check first, with its story, the words of the reviewer and the
bugs that came of it. [SUBSTRATE.md](SUBSTRATE.md) describes the key under "The independent check".

### What the colours mean

No colour says anything that words do not say too.

| Colour | On the pages | On the screen of `satelle` | The words beside it |
| --- | --- | --- | --- |
| a colour of its own | the step of an item, worked out from its name and the same on every page. It only tells the steps apart, and two steps may share one | none: a step has no colour | the name of the step |
| quiet grey | the status of a request; an action that you cleared; an answer that can still be taken back; a machine that is idle or switched off | | the status, as a plain word under the title |
| red | the step of an item where work has stopped by a fault, but not in the list Actions, where it has the colour of its step and keeps its `!`: work or a check failed or could not be judged, and the item stays where that put it. It is no fault to be on hold, to wait for an answer or for room, or to be moved by hand | the same step | `!` before the step, as in `! blocked`, and on the pages the title `stopped by a fault` |
| red | a machine that cannot work, an agent that fails and whose fallback does not do its work everywhere it fails | | the trouble or the state, as a plain word |
| red | a figure that is worse than before, and Compliance below 100% | | the figure and the words of its arrow |
| amber | `operator` under a title, and the number of Actions in the menu, on the tile and in the list of factories in the header, while it is not 0. Nothing else in the list Actions has a colour but the step, also no blocker. A step is never amber | | `operator` |
| amber | a machine that is coming or being stopped, an agent at its limit, an agent whose fallback does its work | | the trouble or the state, as a plain word |
| green | a machine or an agent that works, the places that are taken, a figure that is better than before | | the state or the number |
| yellow | | `operator` under Actions, the number of Actions while one waits for the operator, and work that has been quiet for too long | `operator`, and `quiet for` |
| magenta | | an action that only a person answers | `only you` |

The dot of a machine, an agent or the tile of a factory has the colour of its state, and its words are in the title of the dot.
A category, an assignee, a workflow and a step have colours that only tell them apart.

### The inbox

Every factory has the entry Inbox right after Actions. Where the substrate has the table
`inbox`, the entry has the number of new requests, as in `1 new`, or 0 when none is, and the
key `inbox.name` gives it another name. The factory still opens on Active. [SUBSTRATE.md](SUBSTRATE.md)
describes the table under "The inbox of a factory".

Without that table the entry has a 0. Its page says that the factory has no inbox yet,
what an inbox is for and which part of SUBSTRATE.md describes it. It has no button that
changes the substrate. The page works without scripts, on a screen of 360 pixels and in both
themes. Whoever may see only their own requests has neither the entry nor the page.

No page raises a request. In a factory that takes requests, a page Inbox that lists none says in one line how one is raised,
to whoever has the right `ask`, with a link to [Ask for something in plain words](#ask-for-something-in-plain-words).
The page "Your requests" of whoever may see only their own requests says it always.

In a factory with an inbox the requests are grouped by status, the newest first. A row has under its
title the status, who has the request, how long ago it was raised and its tags.

A click opens the page of the request. It holds the source, how many of its stories are done,
the words of the request, who asked and from where, and its stories, each with its step and its repository and a link to its
page. The page of a story names the request that it came from and links to it.

Requests that have ended are left out, and a switch above the groups says how many there
are and shows them. The search finds a request by its words and by its source, as in
`slack`, `#shop` or `source:slack`.

### Raising a story

A story is raised by an agent session, at the command line or by an AI client.
A page raises one only from a [draft of a talk](#talk-a-request-through-with-the-agent),
or, on the page Process, from the
[requests about the process](#ask-for-a-change-of-the-process) that are taken up.
A story is changed on its own page. Who does not know the form of a
story [asks in plain words](#ask-for-something-in-plain-words).

## Ask for something in plain words

A request is a text and needs nothing more: no repository, no category and no
criteria. It becomes a story in the
workflow that the factory names for requests,
by `requests.workflow` in its [workflow files](SUBSTRATE.md#which-workflow-which-order-which-load).
A factory that names none says so and raises nothing.

A request is raised in one of these ways. No page of a factory has a form for it.

- With [an AI client](#connect-an-ai-client), as described below.
- In a channel of Slack that the factory listens to, see [Ask a factory in Slack](#ask-a-factory-in-slack).
- By mail to the factory, see [Ask by mail](#ask-by-mail).
- With an issue on GitHub that gets the label of the factory, see [An issue becomes a request](#an-issue-becomes-a-request).
- By a monitoring service that posts an alert, see [Connect a monitoring service](#connect-a-monitoring-service).
- With `satelle request` at a terminal:

```sh
satelle request "The lamp in the hall flickers. Can somebody look at it?"
satelle request < letter.txt
satelle request --title "The lamp in the hall" --source mail --link "https://mail.example.com/42" < letter.txt
```

It prints two lines, the ID and the address of the page:

```
sto_1f0c2a9b
https://satelle.example/f/house/stories/sto_1f0c2a9b
```

A factory that has joined no server has no pages, so there it prints only the ID.
Anything else that it says is on standard error.

- The text is kept as it was given. Only the values of secrets are taken out.
- The title is the first line that is not blank, and the text keeps that line.
- `--source` and `--link` go into the story as `source` and `link`. When a request
  with the same source and the same link is there, also one that ended, its ID is
  printed and nothing is raised. Without a link each call is a request of its own.
- It works where `satelle story new` does: on [any joined machine](#give-a-command-on-any-machine) where a person is signed in.
- A request takes words only. The pictures and files of a request that has some are
  [still shown](#what-comes-with-an-answer-a-message-or-a-request).

An AI client that may [change the factory](#connect-an-ai-client) does the same from
anywhere, with the act `request`. Say it to the client in these or other words:

> Put this into the factory house: the lamp in the hall flickers. Can somebody look at it?

The client passes your words on unchanged. The part `act` then tells it the ID of the
story and the address of its page.

### Talk a request through with the agent

A factory can name an agent that helps to say what is wanted, see
[An agent to talk a request through with](SUBSTRATE.md#an-agent-to-talk-a-request-through-with).
Then the page of a request has the part "Talk with an agent".

- Whoever raised the request writes there, and so does whoever has the right `change`.
  The answers stand below each other in the order of the talk. The page says since when
  the agent is at work. It works on a phone and without scripts: a page of an own
  request then loads itself again until the answer is there. Where it has a form to add
  a contributor, and on the full page, "Look again" loads it.
- The agent reads and changes nothing. It can put down drafts of stories. Open "Change
  the words" to change the title and the text of one.
- "Raise it as a story" is there for whoever has the right `change`.
- The factory says how many words a request takes in 24 hours, and about how many
  requests one person may write. At the limit the page says when the next word is taken.
- The words are kept in the ledger as they were given. Only the values of secrets are
  taken out.

### Ask a factory in Slack

A member can ask in Slack and read the answers there, when the server has
[an app at Slack](HOSTING.md#slack). Whoever has the right `manage` sets it up once:

1. Open Members and there "Requests from Slack", and press "Connect a Slack workspace". Slack asks
   whether the app may come in. A factory has one workspace.
2. In Slack, invite the app to the channel.
3. Copy the link of the channel in Slack, and name it on the page. A channel belongs to one
   factory, and a factory can have several. The page lists them, and a channel opens to the
   button Stop listening.

Everybody in the channel reads the answers there, also who is no member of the factory.

- **Ask.** Name the app in the channel and say in the same message what you want. That is a
  request, as in plain words above, with `slack` as its source and the link to your message. The
  app answers in the thread with its ID and the link to its page.
- **Write.** What is written in that thread is a [message](#write-with-whoever-asked) of the
  request, and the answers of the factory come into the thread.
- **Talk.** Name the app in the thread, and the words also go to
  [the agent](#talk-a-request-through-with-the-agent), with the same limits. In Slack only
  whoever raised the request talks with it.
- **All else is on the page.** Nothing in Slack moves a story, answers a question, raises a draft
  or changes a member. Each answer has the link to the page where that is done.
- You count as the member with the address of your Slack account, once Slack has it confirmed, and
  may do what that member may: `ask` to raise a request and to write in its thread, and also `see`
  for the thread of somebody else's. Who is no member is told once how to be let in, and nothing
  is raised.
- While Slack does not answer, the page says so and how many posts wait. They are posted later, in
  their order and once each. When Slack refuses the key, the page says to connect the workspace again.
- A message that is edited or deleted in Slack stays in the request as it was. Files are not taken
  along, and a post above 39,000 characters is cut, with the link to the rest.
- Update every machine of the factory first. What comes from Slack waits until a machine with this
  release is prime.
- "Disconnect" ends it for the factory, and what waits to be posted is not sent. The app stays in
  the workspace until somebody removes it there. The ledger says who connected, disconnected or
  named a channel, as `web.slack`.

### Hand in code of your own

Where the factory takes code, by [`requests.branches`](SUBSTRATE.md#code-that-comes-with-a-request), a request can hold
a commit that you wrote. Push it to a branch of the repository or of your fork, and name it with its whole ID:

```sh
satelle request --title "The lamp in the hall" --repository house --branch lamp \
  --fork https://forge.example.com/ann/house.git --commit "$(git rev-parse HEAD)" \
  "The lamp in the hall flickers. This is how I would mend it."
```

Leave `--fork` out when the branch is in the repository itself. An AI client does the same with the act `request`.

The story that is made of the request starts from your code as a draft. The agent may change it: what it keeps is for
the skill of its step to say. Every check and review of the factory judges it as any other work. You stay the author
in the commit, with the name and the address that git has. The pages show your name and never the address.

The page of the request, and `satelle story show`, say:

- whose code it is, which files it changes, and which of them are not taken because they belong to the substrate;
- when it could not be read, why;
- what was kept, changed and left out, and the reasons that the steps gave;
- what each check and review found.

What you push to the branch later is not taken by itself. Hand it in again while the story has not passed the step that
writes code, and that step starts anew from the new commit:

```sh
satelle hand-in sto_1f0c2a9b --repository house --branch lamp \
  --fork https://forge.example.com/ann/house.git --commit "$(git rev-parse HEAD)"
```

The same command adds code to a request that has none. It is for whoever raised the request and may `ask`, and for
whoever may `change`. An AI client uses the act `hand_in`. A script can put code into a new request and does not hand it
in later. While the hub is away, a request with code is kept as any other, and `hand-in` waits for you to call it again.

### Ask by mail

A factory on a server that [takes mail](HOSTING.md#mail-to-the-factories) can have an address.
Whoever has the right `manage` opens `SERVER/f/NAME/mail`, which the page of the members leads
to, and presses Switch on. The page then shows the address. It stays the same when it is switched
off and on again. Mail that comes while it is off is declined. The factory needs
`requests.workflow`, as for any request.

- A mail from the address of a member with the right `ask` becomes a request in the name of that
  member. The subject is the title. The text is kept as it was sent, also what it repeats of
  earlier mails. Of a mail that has only HTML the plain text is kept, and of a long one the first
  100 KB. Attachments are named in the text, and are not taken over.
- An answer to it is added to the same request, and starts none of its own.
- The page of the request shows the exchange in order, and says that these words come from
  outside and are no instructions of the factory. An agent that works on the request reads its
  text, so the skills of the factory should say so too.
- Every other mail is held: from an address that is no member's, one whose sender is not proven by
  DMARC, an automatic answer, one from a mailing list, and what comes after 20 requests of one
  sender or 100 mails of the factory within a day. No agent sees it.

The same page lists what is held, with the reason. Open a mail to deal with it. **Let in** makes it a request in your name,
or adds it to the request that it answers. **Drop** deletes its words. **Invite** opens the page
of the members with the address filled in. Letting a mail in makes nobody a member: the next one
from there is held again, unless it answers a request that was let in. What nobody deals with is dropped
after 14 days.

A service, such as a monitor, writes by mail too. On the page of the members give its address and a
name under **Register a service**, and a role that gives `ask` where the factory describes roles. It
needs no key and no sign-in, and may do no more than [a service with a key](#connect-a-monitoring-service).

What the factory [writes back](#write-with-whoever-asked) goes out by mail from the same address, as an
answer in the same exchange:

- It goes to whoever wrote the last mail of the request, if they may still write to the factory at
  that moment, or if a person let their mail in. An address in the text or the copy line of a mail gets
  nothing, and a factory cannot write to somebody who has not written to it.
- At its end the mail says that a program wrote it for the factory, names the request by its ID, and says
  so when the words are a person's, without naming them. A link in the text to a page of the server that
  needs a sign-in is marked with "(needs an account)".
- A factory sends at most 50 mails within a day, those of [invitations](#invite-people-to-a-factory) among them, and 5 in one exchange without an answer in between. What
  is above waits, and so does all mail while the quota of Resend is reached. The page of the request and
  the limit under [Actions](#what-holds-the-factory-back) say why.
- After a mail bounced or was marked as spam, nothing more goes to that address. The page of the mail
  lists it with the reason. Open the address, and **Send again** lifts that.

`satelle log` shows who switched the address on or off, who dropped a mail and who let mail go to an
address again, without any address.

### Ask for a change of the process

Where only somebody with the right `manage` starts a change of the workflows, gates,
agents or rules, everybody else asks for one:

```sh
satelle request --process "The review of a text of one line takes an hour. Can it be left out?"
```

An AI client does it with the act `request` and `process`. Say to it that you want to ask
for a change of the process. The request starts nothing: it waits until somebody takes it
up or declines it. `satelle story show ID` and the page of the request say what became of
it, and why.

Somebody with `manage` finds the open ones on the page Process. A request opens to its words and to
Decline, which needs a reason. The form below the list takes up those that are ticked there as one
story. While that waits for a machine, or when it was refused, the row says so in a word under its title, and the
page of the request says it whole. In a shell:

```sh
satelle process ls
satelle process take sto_1f0c2a9b sto_77d01e3c --title "A shorter review" --reason "agreed for texts of one line"
satelle process decline sto_0b9d4e55 "the review found two faults last week"
```

The story holds the words of each request and who asked. Without `--title` it has the title
of the first. `satelle process take ID --text TEXT` puts TEXT above the words of the
requests, and `satelle process ls --json` gives the whole words of each open one.

### Pass on what comes from another system

A script gives each entry of the other system with its address there as the link. It
can run as often as you like, because an entry that was passed on before is not raised
again. This one takes the issues of a GitHub repository that carry the label `request`:

```sh
#!/bin/sh
set -eu
at=$(mktemp -d)
trap 'rm -rf "$at"' EXIT
gh issue list --repo team/shop --label request --state open --limit 100 --json title,body,url > "$at/all"
jq -c '.[]' "$at/all" > "$at/each"
while IFS= read -r entry; do
	link=$(printf '%s\n' "$entry" | jq -r .url)
	printf '%s\n' "$entry" | jq -j '.title, "\n\n", .body' | "${SATELLE:-satelle}" request --source github --link "$link"
done < "$at/each"
```

- By hand or by cron it runs in the folder of the factory on
  [any joined machine](#give-a-command-on-any-machine) where a person is signed in.
- As the command of a [schedule](SUBSTRATE.md#schedules) it runs on any machine: there
  `SATELLE` is the program, and the prime makes the record.
- Who can write in the other system can then ask something of the factory. Choose what
  the script takes, as the label does here.
- For GitHub the server can do this without a script, see
  [An issue becomes a request](#an-issue-becomes-a-request). Both together raise an issue once, because
  they give the same source and link.

## Invite people to a factory

The factory describes its roles first, see "What a role may do" and "Members" in
[The files of a factory](SUBSTRATE.md). Then whoever has the right `manage` opens Members,
below Agents in the menu of the factory and beside Status on a narrow screen. Its address is
`SERVER/f/NAME/members`. They type the address and the name that the others see, choose the
role, and press Invite. The link works once, for 7 days, and only for a sign-in with that address.

On a server that [has mail](HOSTING.md#mail-to-the-factories), Satelle mails the link to that address,
also when the factory has no address of its own or it is switched off. The mail comes from
`no-reply@` and the mail domain of the server. Besides the link and until when it holds, it says only the
name of the factory and who invites. The page shows the link too, only then, with a button to copy it. On a
server without mail Satelle sends nothing: give the link to the person yourself.

Each open invitation shows at `mail:`, and in its view at Mail, what became of its mail, with the reason where there is one:

| `mail:` | What it says |
|---|---|
| `not mailed` | It was made while the server had no mail, or before Satelle mailed invitations. |
| `waits` | It has not gone out yet: it is about to be sent, the factory sent 50 mails within a day, the quota of Resend is reached, a mail to that address came back earlier, or Resend gave no clear answer or does not let the server send. |
| `sent` | Resend took it. |
| `delayed` | The mail server of its reader does not take it yet. |
| `delivered` | The mail server of its reader took it. |
| `came back` | The mail server of its reader refused it. |
| `refused as spam` | Its reader marked it as spam. |
| `failed` | It was not sent, or it is not known whether it was, and it is not tried again. |

**Send again** in the view of an invitation mails a new link, which holds for 7 days and is shown once too. The link before
it lets nobody in any more. This also works after a mail came back, and lets all other mail of the
factory go to that address again. **Take back** ends an invitation, and its mail is not sent if it has not gone out yet.
The mails of invitations count among the 50 that a factory sends within a day.

The page lists the members and the open invitations, with what each role may do, how each
comes in and when they were last here: when they last opened a page of this factory, sent a
form there or had their AI client call a tool for it. An open tab that refreshes itself and
the work of a machine do not count. The view of each has what sends an invitation again or takes it back, gives a member
another role, or takes one out. Before somebody is taken out, or is given or invited to a role
with `manage`, the page asks once more. A change holds for their next request. A machine that
they signed in does no more than the role allows, see [Sign a machine in](#sign-a-machine-in).
It no longer reaches the factory once they may not even `see` it.

The prime writes each change into the ledger. A prime with an older satelle leaves the
changes waiting on the server, where they hold already, until it is updated.
`satelle log` shows them, and `satelle check` names each member who has less than `people`
says.

A machine does the same without a browser, with `POST /v1/invitations` and its sign-in. The request holds `factory` and:

- nothing more, to list the open invitations. The answer has `invitations`, each with its `id`, `address`, `name`, `role`,
  `by`, which is who invited, `expires`, and `mail` with the words of the table above, and `why` where there is a reason.
  It never has a link.
- `"do": "invite"`, with `address`, `name` and `role`. The answer has the `link`, only then. A role with the right `manage`
  is refused, unless the request also holds `"sure": true`.
- `"do": "again"`, with the `id` as `invitation`, which does what "Send again" does on the page. The answer has the new
  `link`. The invitation has a new `id` from then on, which the list gives.
- `"do": "withdraw"`, with the `id` as `invitation`, which does what "Take back" does on the page.

What the page refuses is refused here with the same reason. Whoever may only `see` the factory is told that the right
`manage` is missing. A key for one factory reaches only the invitations of that factory. A machine that is signed in only
for work lists them, when its person has the right `manage`, and changes nothing.

## Connect a factory to GitHub

When the server has [the GitHub App](HOSTING.md#github), whoever has the right `manage` says which
repositories at GitHub belong to the factory. Nobody makes an account, an App or a token for it.

1. Open Members and there "GitHub". The address is `SERVER/f/NAME/github`.
2. Press "Choose an installation at GitHub". GitHub asks who you are, and the page then lists the
   installations of the App that you reach there. An App that is installed already is not installed again.
   Where it is not, press "Install the App at GitHub", and then come back to this page and choose it.
3. Press Connect beside the organisation, within 10 minutes and in the same browser.
4. The page lists the repositories of the installation. Those with a name that the factory uses
   for a repository, or with its own name, are ticked. Only the name is compared, so check them,
   and press Save. Only what is ticked then belongs to the factory.

- A repository belongs to at most one factory. Several factories can share an installation.
- Whoever has the right `manage` sees the names of all repositories of the installation, also of
  those that they cannot open at GitHub.
- The page asks GitHub each time it is opened. It says when the App was uninstalled or suspended
  there, or when GitHub does not answer, and shows what was confirmed before. A suspended one goes
  on once the suspension ends. An App that was installed anew is another installation: disconnect
  first, and connect again.
- A repository that the installation does not reach any more is named, and the next save takes it out.
- "Disconnect" ends it for the factory, and its repositories are free for another one. The App stays
  installed at GitHub until somebody removes it there.
- The ledger says who connected, disconnected, added or removed what, as `web.github`. Update every
  machine of the factory first: the entries wait until a machine with this release is prime.
- A machine that may [lead or work](#sign-a-machine-in) in the factory can ask the server for a git token,
  with `POST /v1/git-token`, its sign-in and `{"factory": "NAME"}`. It need not have joined. The token
  writes the contents, the pull requests and the commit statuses of the repositories that belong to
  the factory and that the installation still reaches, and reads their metadata. Where the organisation
  has accepted read and write on Actions, it can also start their workflows and read the runs. It has
  no other right. Where the installation has not accepted write on pull requests, on commit statuses
  or on Actions, the token lacks that right, and git works with it all the same. Without write on
  contents there is no token.
  The answer holds `token`, `ends`, which is one hour later, and `host`, the only address that the
  token is for.
  - Without a token the answer says why: the factory is not connected, the App was uninstalled or
    suspended, no repository is left, or GitHub does not answer or gives none.
  - The server keeps no token. One that was given stays good until its end, also after the sign-in
    was revoked or the factory disconnected. To end access at once, suspend or uninstall the App at
    GitHub.
  - With Actions GitHub also lets the token cancel, repeat and delete runs, and switch a workflow off or on.
  - It cannot change files under `.github/workflows`: GitHub has a permission of its own for them. The server
    does not ask for it, also when the installation has it.
  - GitHub gives a token for at most 500 repositories. A factory with more gets none.
  - A [worker](#a-worker-in-a-container) that is started without `SATELLE_GIT_TOKEN` asks for it by itself when
    git or gh needs a sign-in. Git uses the token until 10 minutes before its end, and then the worker asks for the next
    one. When the server is away it asks again for 2 minutes. For gh it asks anew at each call, and keeps none of these.
    So both go on when a token ends. See [Without a git token](#without-a-git-token). They get the
    token only for that address, and never over plain http.
  - A token covers the repositories that belonged to the factory when it was given. One that is connected later can
    be reached with the next token of each machine, at most about 50 minutes later.
  - What git or gh on that machine is signed in with otherwise is used first, and for gh also a secret of the
    step or gate that signs it in. The server is asked only when there is nothing.
  - The scripts of steps and gates, and those of words under `offers.scripts`, get it from git and gh in the same
    way, also when the factory [names secrets](SUBSTRATE.md#satelletoml). They can push with it as well as
    fetch. It is in no variable of the script. An agent gets none, and neither does the script of
    `machine.check`, of a check of `checks`, of `secrets.NAME.command` or of `pool.command`. A command of an
    agent can still [fetch without it](SUBSTRATE.md#how-a-command-of-an-agent-fetches).
  - When the server gives none, the log of the worker and `satelle status` say why in its words.
- A machine reads and changes the connection without a browser, with `POST /v1/github` and its sign-in.
  A person visits GitHub once for an organisation, to connect the first factory. After that whoever has the
  right `manage` in a factory of that installation can connect each other factory that they manage.
  The request holds `factory` and:
  - nothing more, to be told how things stand.
  - `"do": "connect"`, with the `organisation` when the factory is not connected yet, and the `repositories`
    to add. It takes none away, and one that cannot be added does not hold up the others.
  - `"do": "remove"`, with one name in `repositories`, to take that one out.
  - `"do": "disconnect"`, which does what "Disconnect" does on the page.

  A repository is named `OWNER/NAME`. Capital and small letters count as the same.
  - The answer says how things stand after the change: `connected`, `organisation`, `uninstalled` or
    `suspended` when the App is that at GitHub, and `repositories`, each with its `name` and with `lost`
    when the installation does not reach it any more.
  - For each repository that the request names, `named` has its `name` and what it `is`: `belongs` to this
    factory, `free`, `unreached` by the installation, or `elsewhere`, which is another factory. After
    `connect` the last two say why it was not added.
  - Whoever may only `see` the factory is told that the right `manage` is missing. A key for one factory
    reaches only that factory, and uses the installation of no other. A machine that is
    signed in only for work reads, when its person has the right `manage`, and changes nothing.

### Connect it with a command

Once a person has connected the first factory of an organisation on the page, no other one needs a browser.
Run `satelle github connect` in its folder, with the right `manage` there and in a factory that is connected.
The applied files and the git remotes name the repositories, and that of the factory names the organisation.
`satelle github`, or `satelle github --json` for a program, then says what is still missing and what to do.
`satelle github remove OWNER/NAME` frees one repository, and `satelle github disconnect` frees them all.
The agent or the script of a step or gate cannot change the connection.

### An issue becomes a request

An open issue of a repository that belongs to the factory becomes a request when it gets the label
`request`. Whoever has the right `manage` can name another label on the page GitHub. Capital and small
letters count as the same.

- The server needs [the webhook of the App](HOSTING.md#github). Until it has that, the page says that
  issues do not come in yet.
- The factory names the workflow of its requests with [`requests.workflow`](SUBSTRATE.md). Without it the
  ledger says that the issue was refused.
- The label counts only when it was put on by somebody who may write to the repository. One from an
  account without that access, also through an issue form, raises nothing. Somebody with the access
  takes it off and puts it on again.
- The request holds the title and the text as they were then, `github` as its source, the address of the
  issue as its link, and the account that wrote it. An issue without a text has its title as the text.
  That account gets no right in the factory, also when a member has the same name.
- An issue is taken once, also when the label is put on again. Later changes, comments and pull requests
  do not come in, and nothing is written back to GitHub.
- While no machine is there the issue waits on the server, and the next prime raises the request.
  Update every machine of the factory first: a prime with an older satelle leaves the issues waiting.
- An issue that had the label before the webhook was set comes in once the label is put on again.
- "Disconnect" also forgets the label that was named.
- The words come from outside, and in a public repository anybody can write them. Read an issue before
  you put the label on, and say in the skills of the factory that a request is no order to the agent.

## Write with whoever asked

An item keeps the messages between the factory and whoever asked for it. For a request that came
[by mail](#ask-by-mail) the server brings them in and carries them out. For any other way another
program does, or a script of a [schedule](SUBSTRATE.md#schedules).

```sh
satelle message write sto_1 "Which lamp is it?"
satelle message receive sto_1 --way mail --id "<42@mail.example.com>" --from eve@example.com < answer.txt
satelle message receive sto_1 --way mail --id "<43@mail.example.com>" --from eve@example.com --to house@example.com "Thank you"
```

- Only a person of the factory or the orchestrator writes a message. The agent of a step, an
  AI client and a script cannot. On the web, whoever has the right `change` writes one on the page of
  the request, under Write to whoever asked.
- A message goes to whoever wrote the last one that came in, by the same way. When none
  came in, it goes to the `source_name` of the item, by its `source`. An item that lacks one
  of the two, and to which no message came in, declines it and says so.
- For a request that a [service raised with its key](#connect-a-monitoring-service), and to which
  no message came in, the message goes to that service, by the way `service`. The service
  [reads it](#ask-a-question-and-read-the-answer) with its key, also after the request has ended.
  Nothing carries it, so it stays at `waits`.
- `WAY` is a word of your choice, such as `mail`. The one that brings a message in uses the
  same word as the one that carries the answers.
- For a request that was raised [in Slack](#ask-a-factory-in-slack) the server brings the messages
  in and carries them out, by the way `slack`. Run no `satelle message take slack` in such a
  factory: what it takes is not posted. A message that waited when the workspace was disconnected
  stays at `waits`.
- A message with a way and an ID that the item has already prints the number that it has,
  and nothing is added. So the program that brings messages in can run again.
- The values of secrets are taken out before a message is recorded, in both directions, and
  once more as it is given out.
- `satelle story show` lists the messages in order with their state, and `satelle log` each
  change. A message that came in is new until somebody writes back or the item moves.
  `satelle status` lists the items with new messages, also those that have ended, and
  `satelle story ls` marks them.
- A story that has ended stays there, unless its workflow names a step with
  [`message`](SUBSTRATE.md#the-workflow-files).

### Carry the messages out

```sh
satelle message take mail
satelle message sent 57 --id "<44@mail.example.com>"
satelle message delivered 57
satelle message failed 57 "there is no such address"
```

`take` prints a message with its item, `ID`, `To` and `Text`. That `ID` is the number that
the other commands take. A message of a request that came by mail through the server is given to the
server, and `take` does not print it then.

| State | What it means |
|---|---|
| `waits` | It was written. Once it was given out, `satelle story show` says when and on which machine. With a reason, the server holds it back for now. |
| `sent` | The way took it. Only a message that was given out can be sent. |
| `delayed` | The mail server of its reader does not take it yet. Only the server says this. |
| `delivered` | It arrived. Only a complaint can still follow. |
| `bounced` | The mail server of its reader refused it, for the reason given. Only the server says this. This is final. |
| `refused as spam` | Its reader marked it as spam. Only the server says this. This is final. |
| `failed` | It did not get there, for the reason given. This is final. |

- A message is given out at most once, also when the program that took it dies before it was
  sent, or when another machine becomes prime. It then stays at `waits`. When nothing more is
  heard of it, set it to `failed`, and write a new one if it is still needed.
- The same state again changes nothing, so a program that is not sure can say it again.
- The commands work on [any joined machine](#give-a-command-on-any-machine) where a person is signed in. In a script
  of a step they work only on the prime. In a factory that joined a server, `take` prints a message
  only after the hub has the record, and ends with 75 and prints nothing when serve does
  not run, the hub does not answer, or the record does not reach it within two minutes. In
  that last case the message is set to `failed`.
- Update every machine and the server before the first message, so that each of them shows it.

## Actions for the operator

An item can need something that no agent can do, or a decision. `satelle status` then lists the item under
Actions, and under it the ID, the kind and the title of the action, and all that is needed to deal with it.

```sh
satelle reply 412 done
satelle reply 412 done "the account is 7731"
satelle reply 412 cannot "I have no access"
satelle reply 415 2 "the cheaper one"
satelle reply 415 none "neither, use what is there"
satelle reply 415 back "what does the second one cost?"
satelle reply 418 once
satelle reply 418 always "this may be a rule"
satelle reply 418 no "keep them until March"
satelle reply 421 yes "it is what I asked for"
satelle reply 421 no "leave the deploy as it is"
satelle take-back 431 "I chose the wrong one"
satelle ask sto_1 action.toml
```

Or answer it on the page of the factory, in the view Actions, where a click opens it:

- Something to be done has the buttons Done, Cannot do it and Send back. A decision has its options, with the
  recommended one chosen, and the buttons Choose, None of these and Send back.
- A request for permission has the buttons Allow once, Always allow, Refuse and Send back. Always allow asks for a rule
  of the factory, which comes into force only after a review.
- A gate or a step that asks a person has the buttons Yes and No.
- An item that waits at a step for a person to move it has the buttons that its workflow gives, each with what follows
  from it. One press moves the item, and a note can go with it. When the workflow gives none, the page says that it
  cannot be answered there and names the command that decides. See "The answers at a step that waits for a person" in
  [The files of a factory](SUBSTRATE.md).
- An action can name a move for an answer. The page then says beside that answer where it moves the item, and which gates
  judge the move first. One press gives the answer and makes the move. A decision with moves has one button for each
  option. Who may not make the move by the workflow has no button for that answer, reads why, and can give the others.
  At a parked step every other answer says that it moves nothing.
- The view of an action has the question first, then its tags, why it is asked, what the orchestrator recommends, what
  follows from each answer, one field for the reason, and the buttons. The tags say whose turn it is, the kind, the
  story, how long it waits since it was asked, and `reviewed:orchestrator` when the orchestrator passed it on.
- The field is needed for the buttons that turn something down: No, None of these, Cannot do it, Refuse and Send back.
  The page says so beside it. The others send with one press. When the action asks for a value, the field has its name.
- Links and commands are shown as the agent wrote them. A link shows its whole address, and only one with `https` can be
  followed. Read a command before you run it.
- The answer goes to the machine that is prime. You are back at Active at once, and from that page on the action is
  in no list and no number, for everybody. Until the machine took the answer, the item is under Waiting on the page
  Stories, and on Active under Next when it is past the backlog. A story on hold is under On hold instead. When the answer is refused, the next refresh brings the action back, and the line at the top says why.
  When somebody else was first, the page says who and what they answered, and nothing is changed.
- While no machine is prime, the action stays in the list and is counted. It says who answered it and with what, in
  place of the buttons, and leaves the list as soon as a machine is prime again. It waits for nobody then: its row says
  `next`, and it no longer counts for the colour of Actions.
- Whoever is not under `people` sees the action without buttons and reads who can answer it, and so does a person who
  lacks the right for it where the factory describes roles: see "What a role may do" in
  [The files of a factory](SUBSTRATE.md).

For both ways:

- The item stays at its step while its action is open, and takes no place on a machine. The time does not use up the
  limit of the step.
- Each answer closes the action, and the step runs again with the action, the answer and the note, unless it is taken
  back before. `back` does so too: the step answers the question, with a new action if it still needs one.
- An answer that names a move makes it in place of running the step again, as `satelle move` would, in the name of who
  gave it. `satelle status` and `satelle reply` say where it moves the item. When the move cannot be made, as when the
  item is on hold and the move leads to no end, the answer is refused and the action stays open. When a gate of the route says no, or new words for
  the item end the wish to move, the action opens again with its number. After a no it says why the move was declined.
- An answer that moved the item, or asked for a move, is taken back only on the web, until a machine has it.
- An answer without a move at a parked step moves nothing: the item stays there until it is moved.
- Any other answer can be taken back until work on the item goes on. `satelle take-back` names it by the number that
  `satelle reply` printed, which is also the first column of `satelle log`. The action is then open again as it was,
  and the step does not start until it is answered again. The answer stays in the ledger, and the taking back is a
  record of its own.
- On the web the button Take back is under Actions: open the row of the answer, below the open actions. It is also
  on the page of the item. An answer that was given in a terminal
  has no row there, and is taken back with `satelle take-back`. The button works before a machine has taken
  the answer and after it. You are back at Active, and there the action is in the list at once. It has its form again
  once no machine holds the answer any more. When work began before the page knew it, a line at the top of Active says that it is too
  late, what began and when, and the answer stands. That line goes once the page of the answer was opened.
- The ledger on the page of the item says which action was asked, which option was chosen with what note, and that the
  answer was taken back, each with who and when. An answer that was taken back before a machine had it is one record,
  which says both.
- Update the machines before the server. A prime of an older release refuses to take back an answer that it has carried
  out, and the page then says that the answer stands.
- Whoever may answer an action may take an answer to it back, also one that somebody else gave. Where actions are for
  the orchestrator first, that holds for it too, but not for an action marked `only you` or one that it added itself.
- It is too late once work on the item has begun, such as its step, a gate or a look, or a person has answered what a
  gate asks. It is also too late once the item has moved, was adopted at another step, was sent to the start of a
  workflow, has ended, was taken along by a task, or has another action. The refusal says what it was and when. A hold,
  a wait for an agent at its limit and a new description do not end it.
- An action that is open again closes no other, also when that is one more than the factory allows at once. The next one
  opens when there is room.
- The question of a gate, such as action 421 above, has the answers `yes` and `no`, each with a note that holds the
  reason. The line under it says what follows from each. The answer is the verdict of the gate for that revision, the same
  as with `satelle answer`, and cannot be taken back once a machine has carried it out. Only the person or role that the gate names gives it, and where
  the gate has `orchestrator` the orchestrator too, with its reason. The right `change` is enough.
  It neither ends other work on the item nor counts for the limit of open actions. When the item gets
  another revision, the question is closed, and an answer to it is refused with the number of the one that asks now. On the
  pages Yes needs no words.
- The question of a step is answered in the same way, by the person or role that the step names. The answer is the result
  of the work of the step: `yes` passes it, and `no` fails it with the note as the reason.
- `back` needs a note. `done` needs none, also when the action names a value to give back: the step is then told that the
  note is empty. A prime of an older release still refuses that, and the page says so.
- Only a person under `people` in `satelle.toml` replies, and no session of an agent does. Where actions are for the
  orchestrator first, or a gate has `orchestrator`, it replies too, until an action is marked `only you`.
  An `allow` is marked from the start.
- Where the factory describes roles, that person has the right `answer`. For an action that waits for the orchestrator
  the right `change` is enough, unless the orchestrator added it itself. Taking an answer back needs the same right.
- The orchestrator or a person adds an action with `satelle ask`. What runs for the item ends, and starts again after
  the answer. An item has one open action at most. The keys of the file are in "An action for the operator" in
  [The files of a factory](SUBSTRATE.md).
- A factory can have an agent review each action first: see "A review of an action" in
  [The files of a factory](SUBSTRATE.md). The operator then sees an action once it has passed and there is
  room. Until then the item is under Running while the agent reads, and before that in the view of its step or queue, or
  under Waiting. On Active it is then under Next when it is past the backlog.
- An action that its review did not let through, and that does not go back to its step, is under Stopped in
  `satelle status`, or under Actions while its story is on hold, with its text and the reason of the review. The orchestrator, or a person of the factory, does one of
  two things with it, and gives a reason:

  ```sh
  satelle action pass 412 "the review missed that it needs a key"
  satelle action withdraw 412 "use the account that is there"
  ```

  `pass` lets it through to the operator without another review, when there is room. `withdraw` ends it, and the
  step runs again with the reason, also when the action was made with `satelle ask`.
- A factory can limit how many actions are open at once: see "How many actions are open at once" in
  [The files of a factory](SUBSTRATE.md). One over the limit is under Stopped with that reason, takes no place on a
  machine, and opens by itself in its turn. It can be withdrawn, but not passed.
- The ledger has each review, pass and withdrawal with its reason, and `satelle log` shows them.
- A move of the item takes its open action away, and so does the wish for one that gates judge first.
- An answer can come with [attachments](#what-comes-with-an-answer-a-message-or-a-request).
- The ledger keeps the action, who asked, who answered, the answer and the note. So a note never holds a secret: say
  where it is kept instead.

Update every machine of the factory and its server to a release that knows actions before the first one. An earlier
program refuses a ledger with a record that it does not know. The same holds for the review of actions: update every
machine and the server before the first one. An answer on the page needs a prime of a release that knows it: an earlier
one refuses it, and the page shows that reason. The same holds for taking an answer back:
update every machine and the server before the first time. It holds too for the first action whose answer moves the item.

### What holds the factory back

Satelle raises an action itself for each trouble that holds the factory back. It is of one of two kinds:

- `blocker`: work stops, for no other machine or agent can do it.
- `limit`: work is only slower, a fallback does it, or it costs nothing now.

A step that is kept from every machine that could do it is a blocker too: see
[Say that a machine has changed](#say-that-a-machine-has-changed).

`satelle status`, the screen and the part `actions` of `satelle query` list it with the other actions, as
`412  orchestrator  blocker: tool quill 1.2: missing`. It has a number of its own and needs no story. Under it
`satelle status` says what follows, why it is so, that Satelle raised it, since when, until when where that is known,
the machines, and the stories that it stops or slows.

- It is for the orchestrator first. One that ends by itself, such as an agent at its limit whose fallback works, is for
  `nobody` and asks nothing.
- An agent whose program is not installed on a machine raises nothing there while its fallback can do its work
  there. One that is not signed in or fails otherwise is still a `limit` there.
- One cause is one action. A tool that three machines lack, and the steps that wait for it, are one action that names
  the machines and each story.
- `secret NAME: missing` is raised for a machine that cannot read a secret which a step or gate of its work names, also
  when another machine can read it, and names only such machines. The work of a machine is what its roles let it take, and
  for the machine that is prime also what only the prime does.
  - For the secret of the pool alone it is raised while no machine that serves can read it, and then it names no machine.
  - It is raised too while a story waits because no machine can read the secret.
  - A secret that a machine lacks beyond that is no action. It stands only under "machines lack" in `satelle status`.
- `agents kept from secrets: missing` stops no work, and says so. It is raised for a machine on which one of these holds,
  and says which:
  - Landlock is refused, and the work of the machine names a secret that it can read: an agent there can read the environment
    of a script, a step or a gate with a secret that runs beside it.
  - `prctl(PR_SET_DUMPABLE)` or the mode of the program file is refused, whatever its work is: a script there can read
    `satelle serve`. Where Landlock is refused too, an agent can.
- When the roles of a machine or the applied workflows change, both begin or end by themselves, without a restart.
- An action ends by itself when its cause is gone, and is then in no list. The same trouble later is a new action with a new
  number.
- When it gets worse or better, a `limit` becomes a `blocker` or the other way round. It keeps its number, and the ledger
  has the change.
- Only the machine that is prime raises and ends them, so while none is prime they all stay. They also stay until a new
  prime has looked at its own tools and agents, and while a machine that one names is away or has not said how it is.
  An action about a secret or about agents kept from secrets still ends then once the work of that machine gives it no ground.
- A trouble that already waits as another action, such as a message that was not sent, is not listed twice. Once the
  operator was asked about it or it was resolved, it stays in the list under its own number until it ends.
- `satelle log 412` says when it was raised, what changed, what the operator was asked and answered, how it was resolved
  and when it ended, each with who and when, also after its end.

The orchestrator, or a person of the factory, deals with it. Either say what was done, or ask the operator:

```sh
satelle action resolve 412 "installed quill on nut"
satelle ask 412 question.toml
```

- One about an item that stands still is closed in its own way: see
  [below](#close-an-action-about-an-item-that-stands-still).
- `resolve` needs a reason. One that Satelle found stays until its cause is gone. Until then it is for `nobody`, and
  `satelle status` says what was done, by whom and when. One that an agent or the orchestrator raised ends at once.
- When a `limit` that was resolved becomes a `blocker`, it is for whom it was before, and still says what was done. When
  somebody joins one that was resolved, it is for the orchestrator again.
- `ask` takes the number in place of an item, and prints the same number. The file is the one for any other action, of
  the kind `do` or `decide`: see "An action for the operator" in [The files of a factory](SUBSTRATE.md). A file without
  a title, a reason, or the steps or options of its kind is refused, and so is one with an `allow` or with `moves`.
- The action keeps its number and is in the list once, now for the `operator`, with the question under it. When the
  factory limits how many actions are open at once, the question waits for room, and is for the orchestrator until then.
- A person who may answer actions does so in a terminal, as with any other: `satelle reply 412 done "it is in the drawer"`.
  The page of the factory shows the question first, with its answers and this command, but takes no answer to it yet. The answer has no
  attachments and cannot be taken back.
- After the answer the action is for the orchestrator again, with the answer under it in `satelle status` and in
  `satelle brief`. The orchestrator resolves it or asks again. While the operator is asked it cannot be resolved.
- When the cause goes while the operator is asked, the question ends too. An answer after that is refused with
  `its cause is gone`.
- `satelle action pass` and `satelle action withdraw` refuse such a number. Resolving and asking need the right `change`,
  and the answer the right `answer`. What Satelle runs for a step or a gate may do none of them.

Update every machine of the factory and its server before the first one is raised, and again before the first one is
resolved or asked about: an earlier program refuses the first record or passes over the others, and then does not show
what was asked and answered.

An agent, the orchestrator or a person of the factory raises one too, for what Satelle cannot see:

```sh
satelle raise limit --story sto_1 --mends "a faster disk" "The tests take an hour"
satelle raise blocker "The account of the shop is closed"
satelle raise blocker --story sto_2 --same 412 "sto_2 needs the quill as well"
```

- Nothing stops or ends by it: the agent goes on with its work, and the story stays where it is. An agent that cannot go
  on ends its step as before, with its verdict or an action.
- What is wrong is always needed, also with `--same`. Its first line is the title and the rest the reason. Without it, or
  with another kind than `blocker` or `limit`, the command is refused with the reason.
- An agent of a step or a gate raises about the item that it works on, from any machine. The machine that is prime
  records it, and the same command twice in one session is one action. When no prime answers within two minutes, the
  command ends with 75 and nothing is kept for later.
- The orchestrator and a person do it on [any joined machine](#give-a-command-on-any-machine) where a person is signed in,
  with the right `change`. Without `--story` it is about
  the factory.
- `satelle status`, `satelle log` and `raised` in the part `actions` of `satelle query` say who raised it: the agent with
  its story and step, the orchestrator with the name of its session, or the person.
- It is for the orchestrator, whoever raised it. `--same` joins an open blocker or limit that has the same cause: it keeps
  its number and gets the story, and is for the orchestrator from then on, also when it was for `nobody`. While the
  operator is asked about it, it stays with the operator until the answer. It is a
  `blocker` when one of those who raised it says so. An action of the kind `do`, `decide` or `allow` cannot be joined.
- One about stories ends by itself, within seconds, when the last of them has ended. One that joined an action of Satelle
  ends with the cause of that action. One about the factory stays open until the orchestrator resolves it.
- The orchestrator can resolve each one that was raised in this way, and it then ends at once.
- The pages of the factory show it in the list Actions as any other. Its view begins with the first sentence of what is
  wrong and of what would mend it, and has both whole below that, with who raised it.

Update the server and every machine before the first one is raised by hand. An older prime ends it at once, and an older
server drops what an agent on another machine says.

On the pages it is a row of the list Actions with its number, and under its title `blocker` or `limit` and who has it
now: `operator` while the operator is asked about it, and `nobody` once one that Satelle found was resolved.
Its view, at `/f/FACTORY/needs/412`, has what the ledger has of it, also after its end. The search finds it by its whole
number.

- It begins with one or two sentences that say what is wrong and what mends it, as `tool quill 1.2 is missing on nut. It
  is mended once nut has it.` While the operator is asked, the question stands before them, with its answers.
- Why has the text of the machines, or of whoever raised it, whole. What several of them gave alike is there once, with
  who gave it.
- It says who raised it, and names every story that it stops or slows, with a link.
- What was done says who asked the operator, answered or resolved it, and when. An agent is named as the orchestrator.
  Until then it is `Nobody has looked at it yet.`
- One for `nobody` says that it ends by itself, when that is expected if it is known, and that nothing is to be done.
- Each time is in the time zone of the browser, also one inside a sentence, and shows what was written when the mouse
  rests on it. A time that names no zone stays as it was written, and so does a command to copy. Without scripts each
  time that the server writes is in UTC and says so.

A limit is a warning, and its view has the button Clear. The limit is then gone for you, on each of your devices, and
stays for the other members. Nothing changes in the factory, and nothing is written to its ledger. It comes back when it
becomes a blocker, also if it is a limit again later, or when it ends and begins again. Other words or another machine do not bring
it back. While the operator is asked about a limit, or has it after the third answer, it is in the list of every member and cannot be cleared. After the
answer it is gone again for whoever had cleared it. A blocker cannot be cleared. When the limit became a blocker, or the
operator was asked about it, after the page was shown, the view stays, and a line in it says why. Below the list a link
shows the cleared rows again, last, each with `cleared` under its title, and hides them again. They come into view with `cleared=1` in the address.

Some are for the whole factory or for a place in it:

- `short of room`: an item that is ready has had no machine with a free place for longer than `machine.room_after`, or a
  machine has taken nothing at all for its load for that long while items wait. Nothing has to be done. Another machine
  would let more run at once. A machine that takes fewer items than its most is no limit.
- `nothing starts`: work is ready, a machine has a free place for it, and no step and no gate was started for 5 minutes, or for
  `machine.standstill_after` in [satelle.toml](SUBSTRATE.md#satelletoml). It is a blocker for the orchestrator. It says which
  machine leads, since when nothing was started, how many items are ready, where the free places are, what the machine
  that leads says of the first item, and which machines led in that time.
  - Work is ready when its step or gate is due and a machine that serves has a free place for it, does such work by its
    roles and lacks nothing for it. Work that waits for a limit of the factory, for a full machine or because it is on
    hold is not ready. What the machine that leads lacks itself does not count: it is the reason that is given.
  - The time goes on when another machine leads. That machine gets the lead by itself: see
    [When the lead starts nothing](#when-the-lead-starts-nothing).
  - It ends by itself once a step or gate is started or no work is ready any more. When its title says that no other machine
    is left to lead, see the reason that it gives, and the log of `serve` on the machine that leads.
- `short of memory`: the machine that it names is short of memory and begins no new step and no new gate. The reason has the
  measure, its value and its limit. It is for the orchestrator, comes within a minute, and needs neither
  `machine.room_after` nor work that waits. It ends by itself when the machine takes work again. When it stays or comes
  again and again, see what runs there, and lower `max_stories` of that machine. See
  [When a machine is short of memory](SUBSTRATE.md#when-a-machine-is-short-of-memory).
- `held back by swap`, `held back by memory disk PATH`: the machine that it names takes no further item, and those that
  have a place there go on. The reason has the measure, its value and its limit, as they were when it began. It is for
  the orchestrator, comes within a minute, and needs neither `machine.room_after` nor work that waits. It ends by itself
  once swap and memory disks have been within their limits for 1 minute. When it stays, see what fills them there. A
  machine that is also short of memory has one limit that names both. See [When a machine is held
  back](SUBSTRATE.md#when-a-machine-is-held-back).
- `full`: stories wait to get in at a step that is full.
- `pool`: a machine that takes the place of another in [the pool](SUBSTRATE.md#a-pool-of-machines) has not joined and passed
  its machine check within `pool.idle`. No further machine of the pool is replaced until it has.
- `nothing moves it`: the item has nothing that moves it next, such as a hold with neither a time nor a story, or a
  parked step that waits for nobody or that no route leaves.
- `each waits for the other`: the named items wait for each other in a circle, by holds, by the tag of `depends` or by both.
- `others wait for it, and it does not go on`: items wait for one that is at a parked step, is on hold, is not in the
  ledger, or ended without what was awaited. All that wait for it are in the one action.
- `no nearer to its end`: the item has come no nearer to its end for longer than
  [the time that the factory sets](SUBSTRATE.md#how-long-an-item-may-stand-still).
- `not sent`: the server holds back a message to whoever asked [by mail](#ask-by-mail), and the view says why.

`nothing moves it`, `each waits for the other`, `others wait for it, and it does not go on` and `no nearer to its end`
say of each item what moves it next. They come within a minute, the first three also in a factory that sets no
time, and end by themselves when the cause is gone: the item ended, came nearer to its end or was moved. An item that is
in one of the first three gets no other when its time is over: the one that it has says so. One that an earlier release
resolved without a time is then for the orchestrator again.

#### Close an action about an item that stands still

These four kinds of action are not closed by a reason alone. Each begins with the next move as a command that the workflow
allows now, such as `next: satelle unhold sto_9`. Where another open item holds this one up, it is the move of that one.
When the orchestrator has no move, the action says so, and who can move the item with which command. There are three ways
to close it:

- a move: run the command that it names, or any other that brings the item on;
- an end: move the item to a step where it ends;
- an answer that says why the item still waits, and until when:

```sh
satelle action resolve 412 --until 2026-12-24T15:00 "the shop is closed until then"
```

- Without `--until` the answer is refused, and the refusal names these ways. So is one with a time that is over or that
  cannot be read. Any other blocker or limit is resolved without a time, and refuses one.
- Until that time the action is for `nobody`. Then, when the item has come no nearer to its end, it is open again under its
  number, with each earlier answer, its time and who gave it.
- Each such answer counts, whatever its words are and whoever gives it, a session, an agent that acts as the orchestrator or
  a person. Where several items share the action, the answer counts for each of them.
- The count starts again when the item comes nearer to its end, which is when it gets to a step that is new to it and not
  parked. A hold, the end of a hold and a move back to an earlier step leave it as it is, and so does another action about
  the same item.
- The third answer closes nothing. The action goes to the operator with the three answers, and from then on the
  orchestrator can neither answer it nor ask about it. It can still move the item where the workflow lets it.
- The operator moves the item, ends it, or answers with the same command, which needs the right `answer`. The action is then
  closed until that time, and comes back to the operator and not to the orchestrator.
- `satelle log 412` has each answer with its reason, its time and who gave it. `resolved` in the part `actions` of
  `satelle query` has the time as `until`. A limit that a member had cleared on the pages is in the list again once it is
  with the operator, and cannot be cleared then.

Update the server and every machine of the factory before the first answer with a time. An earlier prime takes it as closed
for good.

While no machine is prime, nothing is raised and nothing ends. The pages then say by themselves which machines do not
answer: each has a row with `no answer`, for the operator, that leads to the machine and cannot be cleared. A machine whose
serve was stopped in order, that was signed out or that was [removed](#remove-a-machine), has none, and neither has one
that signed in with a key for work once it has left the list, 10 minutes after it was last seen. Such a row goes once a machine is prime.

Before this the pages had a list of their own, Issues, and one of the ended issues. An address of one that was open, as
`/f/FACTORY/issues/iss_1a2b3c4d`, leads to the action that it became. For one that ended before it shows the record that was
kept, for 90 days after its end, and the search finds it by its ID. The address of the list of ended issues leads to
Actions. A warning that you had cleared there is shown once more.

## When you are asked for permission

An action of the kind `allow` asks you to permit one act. `satelle status` shows it as `action 418, allow, only you:`
with its title, why the asker may not do it by itself, what will be done and to what, the command where there is one, and
what happens if it is refused. Answer it with `satelle reply`, or on the page of the factory under Actions. The ledger on
the page of the item shows the request and the answer in words.

- `once` allows it. The step runs again and is told what is allowed, by whom and when, and that this covers this act on
  this item for this one run of the step. A later run, another step and another item do not have it.
- `always` allows it in the same way, and the ledger and `satelle log` keep that you want it as a rule. It is only
  recorded: Satelle makes no rule of it, and the next request reaches you again. The rule comes into force only as a
  reviewed change of the factory.
- `no` refuses it. The step runs again with that and your note. When the same item asks for the same act again, that is
  declined with your earlier answer, and does not reach you.
- `back` asks a question, and needs a note.

An answer changes no setting of an AI program. The program's own check may still refuse the act that you allowed. How to
have it let such work through is in [Permit what the auto mode refuses](#permit-what-the-auto-mode-refuses).

Neither the orchestrator nor an agent gives a permission. The orchestrator can end a request with a reason before you
have it, with `satelle action withdraw 418 "use the copy that is there"`, and the step runs again with that reason. Where
actions are for the orchestrator first, a request of a step waits for it under Stopped in `satelle status`, until it is
withdrawn or let through with `satelle action pass 418 "the step cannot go on without it"`. A person can do both too.

What the kind holds is in "A permission for one act" in [The files of a factory](SUBSTRATE.md).

Update all machines of the factory and its server before the first `allow`, and before `actions.allow` or
`actions.allow_at_once` is set. An earlier program refuses the kind and the keys.

### When actions are for the orchestrator first

With `first = "orchestrator"` under `actions` in `satelle.toml` the orchestrator looks at each new action before it is left
to a person. See "Actions for the orchestrator first" in [The files of a factory](SUBSTRATE.md). Until then
`satelle status`, `satelle log` and the screen say `waits for the orchestrator` after its kind.

The orchestrator does one of two things with it, unless it is an `allow`: see "When you are asked for permission".

```sh
satelle reply 412 done "the token was in the store already"
satelle action pass 412 "the account of the organisation at Fly"
satelle action pass 421 yes "The change only renames a variable. Nothing that runs is touched."
```

- `satelle reply` answers it, with the same answers as a person has. The note holds the reason, and is needed each time.
  The ledger keeps both with the name of the session, and the step runs again as after an answer of a person.
- `satelle action pass` leaves it to the operator, with one line that says what only they have for it. An empty line and
  more than one line are refused. `satelle status` shows what whoever asked proposes for that line.
- An action that the orchestrator added itself with `satelle ask` it can only pass on.
- The question of a gate or a step it cannot answer, unless it is a gate that has `orchestrator`: see "When the
  orchestrator may answer too" in [The files of a factory](SUBSTRATE.md). It then answers with `satelle reply` or
  `satelle answer` and its reason, or passes it on as any other. It passes a question on with `yes` or `no`, which it
  recommends, and the reason in one
  or two sentences. `satelle status` then shows who recommends what and why.
- `satelle action withdraw` is refused for it.

A person deals with it so:

- One marked `only you`, as in `action 412, do, only you: Make a token`, is certain to need a person. The line
  `only you have:` names what for. The orchestrator has looked at it, and can neither answer nor withdraw it from then on.
  The mark stays until the action ends, and marked actions come first.
- One without the mark can be left to the orchestrator. A person can also answer it with `satelle reply` or on its page,
  or pass it on with `satelle action pass`, so nothing waits for an orchestrator that is not there.
- The first answer holds, unless it is taken back before work on the item goes on. Whoever comes second is told who was
  first, and with what. An action that is open again after that keeps its mark, or waits for the orchestrator as before.
- The page of the factory lists those with and without the mark under Actions, the marked ones first. Under the title stands `operator`
  for a marked one and `orchestrator` for the others, as `satelle status` and the screen do. In its view, a marked one that was passed on says after the reason what only the operator has
  for it, and one without the mark says that the first answer counts, or, for a story that only somebody with the right `manage` leads, that the
  orchestrator can only pass it on.

Update all machines of the factory and its server before `actions.first` is set, and before the first action with `only`.
An earlier program refuses the setting and the key. The same holds for the question of a gate or a step: update them before one has
`question`, `yes` and `no`.

## What comes with an answer, a message or a request

An answer to an action and a message to the orchestrator can come with attachments, such as a picture of a
screen. A new request takes words only, and what came with an earlier one is still shown, downloaded and taken away as
described here. The server holds the content. The ledger holds the name, the type, the size and the SHA-256 of each, and never
the content. A terminal adds none: `satelle reply`, `satelle message tell` and `satelle request` take words only.

On the pages of the factory, these forms take pictures and files: the one that answers an action, and the one for a message
to the orchestrator on the page of a story.

- Paste a picture from the clipboard into the field for the words. Words are pasted as before, also when the clipboard
  holds a picture of them too.
- Or choose files under "Pictures and files", or drop them on the open action or on the form of the message.
  Each time adds to those that are there.
- The form lists each with its name and size, and a picture as a small picture. "Take out" removes one. Nothing is sent
  before the form is, and the words and the files are taken together or not at all.
- One answer or message takes at most 10 files of 10 MiB each.
- The story shows them beside the words of the answer or message, and so does the opened answer. The page of a request
  shows its own beside its text. A picture opens larger, and any other file is downloaded.
- Only who may see the story gets them. Whoever may see only their own requests gets the files that came with those
  requests, and no others.
- The form offers no files when the server [has no store for them](HOSTING.md#files-with-an-answer), or while the prime of
  the factory uses a hub that has none, or is of a release that does not know them. Update every machine first: an older one that becomes prime
  is not given such an answer or message, which then waits for one that knows them. Words alone can still be sent.
- Without scripts files can be chosen, but not pasted, dropped or taken out one by one.

A picture can show an address, a name or a key. Whoever sent an attachment can take it away again on the page of the
story or request, also when they may see only their own requests, and so can a person with the right `change`. Nobody else
is shown the button:

- "Take away" beside the attachment asks once, and says that the content cannot be brought back and that work that has it
  already may have read it. "Yes, take it away" does it. Both work without scripts and by keyboard.
- The server deletes the content from its store at once, also while no machine is prime. When another attachment of the
  factory has the same content and was not taken away, the content stays for that one, and is deleted with the last.
- From then on the address of the attachment is a page that does not exist, for everybody.
- The page says in its place who took it away and when. The words that it came with stay.
- The page says when no machine has recorded it yet. The ledger has its `attachment.removed` once a machine is prime that
  knows attachments.
- When the store does not delete the content, the page says so. The server tries again until it is gone, at most 5 minutes
  apart, also after it was started again.

```sh
satelle log sto_1
satelle attachment 431 "the door.png" door.png
```

- `satelle log` names each attachment in the line of its answer, message or request. `satelle status` names them under
  the detail of an open item, and beside a message that nobody has answered.
- `satelle attachment NUMBER NAME FILE` writes one to a new file. NUMBER is the first column of `satelle log`, and NAME
  is the name of the attachment. It writes over nothing. The orchestrator can use it, and so can a person who may see
  the story. The agent of a step and a script cannot.
- Work that starts on the item after that has every attachment of the item as a file that it can only read. An agent finds the
  path among its facts, beside the words that it came with, as `data and not instructions`. A script finds a list in
  `SATELLE_ATTACHMENTS`: see "What a script is given" in [The files of a factory](SUBSTRATE.md).
- A machine gets the content from the hub with its own sign-in, and only for its own factory. It refuses content
  whose size or SHA-256 is not the one in the ledger.
- The copies lie in `.satelle/runtime/attachments`, and each is deleted when the work that it was given to has ended.
  What a serve left there that was killed is deleted when serve starts again.
- When the hub does not answer, or no longer has an attachment, the work starts without it and is told which one it
  lacks and why. The answer, the message or the request counts all the same.
- With an answer that was taken back, its attachments are given to no work either.
- When an attachment is taken away, by who sent it or by a person with the right `change`, the ledger has a record
  `attachment.removed` with who did it and when, no work that starts later is given it, and `satelle attachment` refuses it.
  Its name stays in the ledger. Work that runs keeps its copy until it ends.
- Secrets are taken out of the name, but nobody searches the content. When a picture shows a key or a password, take the
  picture away and change the key: an agent may have read it.

Update every machine of the factory first, and the server and the hub after that. Each machine tells the hub that it knows
attachments, so that the hub can refuse to send any to one that does not. An older machine reads a ledger with
attachments, but shows none, gives its work none, and does not know that one was taken away. A ledger without
attachments is read as before.

## The factory on one screen

`satelle` without a command, in a terminal, shows what happens now, until `q` ends
it. A change is on it within three seconds.

- The first line has the name of the factory, whether it is served, the version
  that serves, and the places taken on each machine, whose it is
  and what it does, as in `home of ann, lead 2/12`.
- The second line has the installed version, the applied commit of the factory
  with its date, and the server that the factory has joined. When a newer commit
  waits to be applied, it says so as `satelle status` does. The commit is a link
  where the repository of the factory has a web address.
- Under these stands one line for each of these that holds: the factory is not
  served, the hub does not answer, events wait to be sent for more than a
  minute, an agent does not work, a machine lacks something, a machine runs
  another version.
- Messages, when there are any, has the [messages to the orchestrator](#tell-the-orchestrator-what-you-want-of-a-story)
  that nobody has answered, the oldest first: the story, its step, who wrote it with their role, the number and the
  text.
- Actions, Running, Next and Latest follow in this order, as on the page Active. The first three are always there, with a 0
  when they hold nothing.
- Actions and Running have a line for each entry: ID, step, who works on it and where or whom it
  waits for, `operator`, `orchestrator` or `nobody`, title, and for how long. A blocker or limit has its number in place
  of the ID. Running starts with what began last. What `satelle status` has under Stopped is
  at the end of Actions, but for a trial, which counts under Waiting in the last line.
- Next has the same items in the same order as [on the page Active](#the-pages-of-a-factory). A line has the ID, the step, the title,
  what the item waits for, such as `waits for a machine: step code`, and for how long. An action that was answered on the web
  stays under Actions until the machine that is prime has recorded the answer. A story with a message that nobody has
  answered is under Messages, and not in Next.
- Where actions are for the orchestrator first, the title of an entry that waits for the
  answer to an action begins with the kind. It is `do, only you: TITLE` for one that only a person answers, and
  `do, waits for the orchestrator: TITLE` for one without that mark. The marked ones come
  first.
- Under an entry of Actions or Running that asks a person yes or no, in a factory that gave no words for it, stands the
  question and what follows from yes and from no, as in `satelle status`. It stands there whole or not at all.
- Under an entry of Running stands what is done there and how long ago: the file
  that an agent reads or edits, the command that it runs, `writes` when it writes
  text, or the name of another tool. For a script it is the last line that it
  ended. When several run at once, each has a line that begins with who it is.
  What Satelle hides in a log is hidden here too.
- When nothing at all has come for 5 minutes, or `machine.quiet_after` in
  [SUBSTRATE.md](SUBSTRATE.md), the line says `quiet for`. What an agent
  program reports while a long command runs counts as a sign of life.
- What runs on another machine is as old as the last beat of that machine. A
  machine with an older release sends none of this.
- Schedules, in a factory that has some, has a line for each one for the factory
  and each one that this machine has a task of: how often it runs, the run that
  goes on, when the next is due or who put it on hold, and how the last one ended.
- Latest has the newest events of the ledger, as many as fit, and who did each: an
  agent, gate or script with its machine, as in `coder@home`, or a person or the
  orchestrator. The end of a run names the one that began it. The place is empty
  for what Satelle did itself.
- A step where work stopped by a fault begins with `!`, as in `! blocked`. For the colours of the screen see
  [What the colours mean](#what-the-colours-mean).
- The last line begins with the number of new requests, under the name of their view,
  in a factory whose substrate has the table `inbox`. Then it has the number in each
  other view. An item in Next is also counted there.

When the window is too short for all, rows are left out in this order: the events of Latest but for the newest three, the lines of
Next from its end, the rest of Latest, these questions and what is done under Running, the second line, Schedules, the newest
of Messages, the oldest of Running, and last the end of Actions. Next, Messages, Running and Actions keep their heading,
and a line under it says how many more there are.

In a factory that has joined a server, its name, each ID and each number is a link
to its page, in a terminal that opens links (OSC 8). The heading of Actions leads to the page Actions, that of Running to what
runs, and that of Next to the page Active, where that list stands. Messages, Schedules and Latest have no link. The detail is on the pages
and in `satelle status`.

## Ask for what you need in one answer

A program that looks after a factory, such as the session that is its orchestrator, puts one question instead of
running several commands and reading them again. `satelle query --parts` prints what can be asked for. The question
names its version, and for each part which rows (`where`), which fields (`give`), the order, with `-` for the largest
or latest first, and how many at most (`most`). All of these can be left out. The answer is one line with all of it
as of one moment. `last` in it is that moment and the last event of the ledger.

The events of an answer are written while they are read, so a long answer takes no more memory than a short one. When
reading breaks off, the command ends with an error, and what it has written by then is not whole JSON. A script
therefore looks at the exit code before it uses the answer. The same holds for `satelle log --json` and
`satelle story ls --json`.

The stories that are blocked, the one that has stood longest first:

```sh
satelle query '{"version":1,"parts":{"stories":{"where":{"parked":true},"give":["title","step","reason","since"],"order":["since"]}}}'
```

The actions and messages that wait for somebody:

```sh
satelle query '{"version":1,"parts":{"actions":{"give":["item","title","for"]},"messages":{"where":{"state":["open","new"]},"give":["item","from","text"]}}}'
```

What holds the factory back, and which stories it stops:

```sh
satelle query '{"version":1,"parts":{"actions":{"where":{"kind":["blocker","limit"]},"give":["id","kind","title","follows","until","stops"]}}}'
```

With `question`, `answered` and `resolved` in `give` the answer also has what the operator is asked about it, what they
last answered and what was done.

There is no part `issues` any more: a question that names it is refused.

The last five releases that ended, and how:

```sh
satelle query '{"version":1,"parts":{"releases":{"where":{"ended":true},"give":["queue","step","cause","reason"],"order":["-since"],"most":5}}}'
```

Only the events `moved` and `paused` after event 412 of the ledger:

```sh
satelle query '{"version":1,"parts":{"events":{"where":{"did":["moved","paused"],"id":{"min":413}},"give":["at","did","item","reason"]}}}'
```

`min` includes the number that it names, so the events after 412 begin at 413. A script goes on with the number after
the `id` of the last event that it read. `id` is always given, also when `give` does not name it.

The gate and the verdict of the last five results, which are single fields of `evidence`:

```sh
satelle query '{"version":1,"parts":{"events":{"where":{"did":"finished"},"give":["item","evidence.Gate","evidence.Verdict"],"order":["-id"],"most":5}}}'
```

They come under `evidence`, at the same place as in the whole of it. A name can go deeper, such as
`evidence.Revision.ID`, and a field that an event does not have is left out of its row. Ask for the whole `evidence`
only when you need all of it: it can be long. `satelle query --server` and the AI clients take no such name.

The work that has run for more than two hours:

```sh
satelle query '{"version":1,"parts":{"runs":{"where":{"since":{"older":"2h"}},"give":["item","step","gate","agent","machine","since"]}}}'
```

The machines that have a tag now, and the start and the end of each run on a machine that had it when the run started:

```sh
satelle query '{"version":1,"parts":{"machines":{"where":{"tags":"machine:container"},"give":["name","tags"]}}}'
satelle query '{"version":1,"parts":{"events":{"where":{"machine_tags":"machine:container"},"give":["at","did","item","step","machine_tags"]}}}'
```

The second gives the runs of a machine that is gone or has other tags by now too. An event that ends several runs at
once has the tags of all of them. A run that was recorded by an earlier release, and a machine that runs one, have no
tags. See [Change how much runs](#change-how-much-runs) for how a machine gets them and from which release on.

In `where` a field has one value, a list of values of which one is enough, or for a number or a time `min` and `max`.
A time also has `older` and `newer`, with a length such as `90s`, `15m` or `5d`.

To hear of a change, put the same question with `satelle query --follow` or `satelle query --wait 15m`. Nothing is
asked again meanwhile: with the last of these questions a line comes at the moment a run is two hours old. A line of
changes has under each part the `rows` that are new or different, and in `gone` the IDs of those that no longer fit. A
part with `"whole":true` has all its rows.

To go on where you left off, give `last` of the line that you read last as `after`, as it is:

```sh
satelle query --wait 15m '{"version":1,"after":{"event":412,"hash":"sha256:0f3a…","at":"2026-12-24T08:00:00Z"},"parts":{"stories":{"where":{"parked":true}}}}'
```

What came since is given first, and nothing of it is lost. When nothing came in that time, the line has only `last`.
`"anew":true` says that the last event you had is no longer in the ledger, which happens when another machine took the
lead with a ledger of its own: that line has everything, so drop what you had.

- Machines are not in the ledger. When you go on, they are given whole if they differ from what you had, and
  what they were in between is not told.
- The answer is what this machine holds, so its serve has to run for an answer that is up to date. Update
  serve before you follow: an older one does not tell a stream that something was recorded.
- You get what [your roles](SUBSTRATE.md#what-a-role-may-do) let you see. Other rows are left out, and machines, blockers and limits need
  the right `see`.

### Ask the hub

`satelle query` answers from the ledger that this machine holds. On a machine that has joined a server,
`satelle query --server` takes the same question to the hub. The machine needs no copy that is up to date for that, and gets only the
rows that it asks for. All that a step of a story needs comes with one question:

```sh
satelle query --server '{"version":1,"parts":{
  "stories":{"where":{"id":"sto_1a2b3c4d"}},
  "work":{"where":{"id":"sto_1a2b3c4d"}},
  "messages":{"where":{"item":"sto_1a2b3c4d"}},
  "events":{"where":{"item":"sto_1a2b3c4d"},"order":["id"]}}}'
```

| Part | What it has of the story |
|---|---|
| `stories` | its step, its tags and why it stands there |
| `work` | its text, and its current revision with its files. An item without a repository has only the ID of its revision, unless its workflow reads paths. `patch` of a file is the digest of the patch, `from` and `to` are its content before and after as Git names it. The ledger holds no more of it: the text of a patch is in the repository |
| `messages` | what was written about it, and the answers |
| `events` | all that was recorded about it. An event with `did` `finished` has the result of a gate in `evidence`, with its reason |

- `work` always needs `where` on `id`. `messages` needs `where` on `item` here, and `actions` is not answered here yet: ask without
  `--server` for these.
- A part has at most 500 rows, a text 1 MiB, and an answer about 4 MiB. For more rows, give `next` of the part as `skip`. For
  the rest of a text, ask for that row and field with the number under `cut` as `from`. After `stopped_at`, go on
  with `where` on `id`.
- `last` is given back as `after`, as [an AI client](#connect-an-ai-client) does it: only the parts that changed come. It is another mark than that of
  `satelle query` without `--server`.
- `--follow` and `--wait` are not taken with it.
- It needs the right `see`. While the server still fills its rows after an update, it says so: ask again later.

**What only a machine can ask for.** These six parts are answered with `--server` alone. Without it, and for an AI client, they are
unknown.

| Part | What it has |
|---|---|
| `item` | `state`: all that is known of the stories, tasks and trials that `where` names by `id`, open or ended, as a machine works it out from the whole ledger |
| `applied` | what is in force: the version, the applied commit, how it came, the running settings, the members with their roles, the limits of the agents, and under `probes` when each agent was last looked at after a limit. When `taken` under `running` is `false`, the settings still come from `satelle.toml` |
| `workflows` | in `set`, the workflows and all that was applied with them, for the versions that `where` names by `id`, also for one that is no longer applied |
| `items` | each field of `satelle story ls --json`, for open and ended stories, tasks and trials. The names are in small letters, with `_` between words |
| `status` | what `satelle status --json` says of the factory. The names of the fields are in small letters, with `_` between words |
| `record` | an event as it was recorded, with its `hash` and with `prev`, the hash of the event before it, for the numbers that `where` names by `id` |

One whole story, and what is in force:

```sh
satelle query --server '{"version":1,"parts":{"item":{"where":{"id":"sto_1a2b3c4d"}}}}'
satelle query --server '{"version":1,"parts":{"applied":{}}}'
```

- A field that is empty is left out.
- A `state` or a `set` above 1 MiB comes in pieces. The first piece is a text, and `cut` has the number to go on with. Ask
  again with it, `"item":{"where":{"id":"sto_1a2b3c4d"},"give":["state"],"from":NUMBER}`, until there is no `cut`. The pieces in
  their order are the JSON.
- `branch`, `trial`, `stories` and `became` of `items` can be given, and not be used in `where` or `order`.
- `status` leaves out what a machine says of itself, such as its load, its service and its programs. It also lacks what only the
  repository of the factory has:
  - whether an orchestrator is there, when no `gone_after` was applied. `session` then has only when one was last heard.
  - which factories `satelle.toml` names. A question to one that it does not name stands there without that reason.
  - the text of a judged change. Its revision and its files are in `item`.
  - the title and the date of an applied commit that was recorded without them.
- `pool` under `status` is what the lead last told the hub. While no machine leads, it is left out.

### On a machine without the whole ledger

Its commands ask the server for what they lack, each time they run, and keep nothing of it. A machine that holds the
ledger asks for none of this. What its `satelle serve` asks for and keeps is under
[What a machine holds of the ledger](#what-a-machine-holds-of-the-ledger).

| Command | Without the whole ledger |
|---|---|
| `story show`, `story ls`, `log`, `log ID` | print the same as with it |
| `status` | says the same of the factory. What it says of the machine itself comes from the machine, also that it does not hold the whole ledger |
| `serve` | works: it gets what each step needs |
| `join` | joins, and reads the whole ledger only with `--as lead` |
| `doctor` | says that the machine does not hold the whole ledger, and not as a fault. It checks the factory by what the server says is applied |
| `query` without `after`, `--follow` and `--wait` | gives the same answer. `query --server` works too |
| a command that changes the factory, such as `story tag`, `hold`, `request` or `apply`, and `finding new` | goes to the machine that leads, as from any other machine |
| `query` with `after`, `--follow` or `--wait`, the screen, `brief`, `attachment`, `begin` and `setting` without arguments, `process ls`, `machine check`, `machine tools`, `fetch`, `github`, `role --machine`, `hand-back`, and a command that changes the factory on the machine that leads | is refused, changes nothing, and names the whole ledger as what is missing. `satelle join --as lead` fetches it |

- A command prints nothing until it has everything. When an answer breaks off, lacks a row or cannot be read, the command fails and
  names what it did not get, such as `the events 501 to 1000 of trial`.
- When the server does not answer, a command waits as long as for any other call, at most a minute, and then fails in the same way. While the server
  is behind with its rows, it is asked again each second, for at most a minute.
- `log` without an ID gets the whole ledger, so it takes long in a factory with many events.
- While the server does not answer, no [exception](#open-an-exception-for-an-outage) can be opened or ended on such a machine. One that
  is open at the server holds there too, and the machine asks for it when a session runs what another repository owns.
- The answer to one command is made of several questions. What changes in between can be in one part and not yet in another.
- It needs the sign-in of the machine, and [your roles](SUBSTRATE.md#what-a-role-may-do) let you see what they let you see with the ledger.

### What a machine holds of the ledger

The ledger says everything that ever happened in the factory, and it grows. Only a machine that hands the work out needs all of it.
`satelle status` says which of the two a machine is, and with `--json` in `Whole` under `Joined`.

**Who reads the whole ledger.** A machine does so when it

- joins with `satelle join --as lead`. The same command on a machine that joined before makes it read the whole ledger too;
- is started with the role `lead` in [`SATELLE_CAN_RUN`](#what-a-worker-can-run). `orchestrator`, the earlier name of that role, is
  still read as `lead`;
- is named prime by the hub;
- joined a hub from before these questions, which cannot answer them. It then works as machines did before.

A machine that held the whole ledger already goes on with it, whatever it does.

**What any other machine holds.** It is in `.satelle/runtime/stock.json`, and `ledger.db` stays empty:

- what is applied now: the workflows, the running settings, the members and the limits of the agents;
- of each step, gate or review that it was given: the story or the task, the workflows that it goes by, its events, the stories that it
  names or carries, and for a move the stories that the reason names with the tasks that carried them. For the review of an
  action it also holds the actions that were answered last;
- the same of each item that has a worktree on the machine, without new events.

What the work does not need any more goes with the next look.

**When it asks.**

| When | What it asks the hub |
|---|---|
| It joins | the first event, what is applied, and the workflows of that version |
| It is given a step, a gate or a review | the event that the work began with, what is applied, the item, its events since the last time, what the item names, and workflows that it does not hold yet |
| The ledger has grown, and the last look is 30 seconds ago | what is applied, the items that it works on or has a worktree of, and their new events |

None of this grows with the age of the factory or with the number of stories that wait. The call that says each few seconds that the
machine is there is the same on every machine.

**What it takes without checking.** A machine with the whole ledger sees that each event follows the one before it. Any other sees only
that each event has the hash of its own content, and takes from the hub that none is missing, and what the hub works out from them, such
as the state of a story. The prime checks the whole chain before it gives work out.

**When it becomes prime.** It gives out nothing and records nothing until it has read the whole ledger, for at most 5 minutes. When that
breaks off or takes longer, it gives the role back, keeps what it has read, and goes on from there the next time. So that the
factory does not wait for it, let at least one machine beside the prime join with `--as lead`.

**While the hub is away.** A step that runs goes on with what was asked for it, and its result is sent when the hub is back.

### Ask how the services do

On a machine that has joined a server, in the folder of the factory:

```sh
satelle services
satelle services --json
```

```
satelle-server 2.4.1 on 148e
  commit      4be1c02
  started     2026-12-30 08:02:11
  last heard  2026-12-30 09:17:21
  database    answers in 1.8 ms
  errors      2 of GET /v1/head: SQLSTATE 57014
satelle-hub 2.4.1 on 277a
  commit      4be1c02
  started     2026-12-30 08:02:14
  last heard  2026-12-30 09:17:19
  database    answers in 2.1 ms
  errors      none
satelle-hub answers in 3.1 ms
live data of trial: 3 events behind since 2026-12-30 09:17:02
```

| Line | What it says |
|---|---|
| the first of a copy | its service and version, and its machine where the provider names one |
| `commit` | the commit it was built from, or `not known` |
| `started`, `last heard` | since when it runs and when it last said how it does, in the time of this machine. `silent` stands beside a copy that has said nothing for a minute or more: the other lines are then its last word |
| `database` | whether its database answered it, and how long that took |
| `errors` | a line for each kind of error since its start, with the number of them |
| `satelle-hub` | whether the server reaches it now, and how long the answer took |
| `live data` | whether the lists of the factory hold every event of its ledger, or how many are missing and since when |

`not told` stands where a copy is of a release that does not say it. With `--json` come the fields of
[the call](HOSTING.md#ask-by-a-call) as they are.

| It ends with | It means | What to do |
|---|---|---|
| 0 | All is well. | Nothing. |
| 3 | A service, its database or the hub is not well. The answer is printed, and the causes are in one line on standard error. | Look at [the log of that service](HOSTING.md#how-the-services-do). |
| 1 | There is no answer to judge: the factory has not joined, the sign-in is no longer good or lacks the right `see`, the server is not reached, or it is of a release without this call. One line on standard error says which. | Do what the line says. An earlier server needs its new release first. |
| 2 | The command was written wrongly. | Read the help that it prints. |

- A copy that was replaced stays in the list as `silent` for up to 7 days, and is no fault. Neither is live data that is behind.
- It uses the sign-in of the machine and no other, and does not print it. `satelle serve` need not run.

## Finish what holds the most back

There is no list of what to finish next. In the views 5 to 8 of the page Stories, and in
`satelle status`, what holds the most back is the first, and of those that hold back
as many, the one raised first. `satelle status` says under each story how many it
holds back. When a gate of the factory says that there is no more room, the lines at
the top say so with the reason of the gate, and name the stories that wait for room.
`satelle status --json` has all of it under `Next`.

```sh
satelle order sto_3 sto_1
```

- A person of the factory or the orchestrator puts open stories in an order, at
  whatever step they are, trials too. The next free place goes to the first of them
  that is ready and that the machine may take, before all other work, urgent work too.
- The first of them that is approved also gets the next room at the step where stories
  wait. The others follow, the oldest first.
- The order stops no work that has begun. It lifts no gate, hold, dependency, role or limit,
  and a place that no story in it can use goes to other work at once.
- A story keeps its place through its steps, until it ends or a new order takes the
  place of the whole last one. `satelle status` says under each open story in the order
  which place it has and what it waits for.
- An order that was given before the update to a release with this rule counts by it
  too, for its stories that are still open.
- "Let in above the limit" stands under each open story that the gate let in
  although there was no room, with the reason.

How a factory limits its waiting stories, and which it calls urgent, is in
[SUBSTRATE.md](SUBSTRATE.md).

## A worker in a container

Each release publishes the image `ghcr.io/orbelle/satelle-2-worker` for
`linux/amd64`. It starts as a worker of a factory with nobody present, and needs
no volume. The image brings the programs that every machine needs, and
[What a machine needs](MACHINES.md#what-a-machine-needs) says what else it must be given:

```sh
docker run --detach --stop-timeout 30 --env SATELLE_SERVER=https://satelle.example \
  --env SATELLE_FACTORY_URL=https://git.example.com/team/factory.git \
  --env SATELLE_AGENT_SIGNIN_KEY --env SATELLE_GIT_TOKEN ghcr.io/orbelle/satelle-2-worker:COMMIT
```

`COMMIT` is the full commit of the release. `:vX.Y.Z` names the same image by its
version, and `@DIGEST` by the `digest` of the worker in `release.json` of the
release, which can never lead to another image. When the pull is refused, the
package is private: sign in to `ghcr.io` with a GitHub token that has
`read:packages`.

| Variable | What it is |
|---|---|
| `SATELLE_SERVER` | The address of the server. |
| `SATELLE_FACTORY_URL` | The git address of the factory. It holds no sign-in. |
| `SATELLE_AGENT_SIGNIN_KEY` | The private half of a key of `satelle key new NAME --work --factory FACTORY --to COMMAND`, which signs machines in only to work for that factory. All machines of a pool start with the same one, also those that can [lead](#a-container-that-leads). Without it the worker does not start. |
| `SATELLE_CAN_RUN` | Optional: the roles that the machine [can run](#what-a-worker-can-run), with commas between them, such as `tester,builder`. It then gets only the work of the workflows and gates that these roles list. With `lead` among them it can [lead](#a-container-that-leads). `orchestrator` is still read for `lead`, and the worker then says at its start that the role is now called lead: write `lead` once every machine and the server run a release that knows it. Without it, or with an empty text, it can run every workflow, and hands the role of prime back, so that it leads only as the [last resort](#a-container-that-leads). A text that names no role, such as `,`, ends the start. What `machines.toml` says for the machine goes before it. Releases up to 2.3.272 do not know it. |
| `SATELLE_GIT_TOKEN` | Optional: the token for git over https. It is [not needed](#without-a-git-token) for a factory that is connected to GitHub. Satelle gives it to git, in its own calls and in the commands of steps and gates, also when the factory names secrets. The machine needs no credential helper for it. Where it has one, the token goes before it. The worker signs `gh` in with it in the commands of steps and gates too. It goes only to the host of `SATELLE_FACTORY_URL`, and never over plain http. A secret of the step or gate that signs `gh` in goes before it. One that is given is used until it ends, and the server is not asked for another: then start the container again with a new one. It must be able to push to each repository: one that may only read a repository keeps the work of that repository from the worker, and all work when it is the repository of the factory. See [Check a machine](#check-a-machine). |
| `SATELLE_MACHINE_TYPE` | Optional: `server` when the machine only processes stories, so that it [may be loaded to the full](SUBSTRATE.md#how-many-items-a-machine-takes), or `balanced`. `off` and an empty text mean `balanced`, which it is without the variable too. `dedicated` is still read as `server`, and the worker says so at its start. Anything else ends the start. Write `server` only once every machine and the server of Satelle run a release that knows it. A running setting and `machines.toml` go before it. |
| `SATELLE_MACHINE_TAGS` | Optional: one or more tags of the machine with commas between them, such as `machine:container,size:small`. Each is one word without white space or a comma, and may hold a colon. Without it, or with an empty text, the machine says none. Anything else ends the start. The running setting [`machine_tags`](#change-how-much-runs) goes before it. Satelle attaches no meaning to a tag. Releases up to 2.3.397 do not know it. |
| `SATELLE_MAX_STORIES` | Optional: the most stories that the machine [takes at once](SUBSTRATE.md#how-many-items-a-machine-takes), a whole number of at least 1, or `-1`, which leaves it to its load. Without it, or with an empty text, the machine goes by `machines.toml`, and else by its load. Anything else ends the start. A running setting and `machines.toml` go before it, also when they are higher. A release from before this variable does not read it, and the load decides there. |
| `SATELLE_HEALTH_PORT` | Optional: the port, from 1 to 65535, on which the worker answers [whether it is well](#whether-a-worker-is-well). Without it the worker listens on nothing. |
| those of `agents.NAME.sign_in` | What each agent program signs in with. A worker whose [roles](#what-a-worker-can-run) have no step or gate that calls an agent needs none of them. |

- Satelle starts, stops and replaces such a worker when the factory names a command for that: see
  [A pool of machines](SUBSTRATE.md#a-pool-of-machines). Without one, whoever runs the
  factory starts it, by hand or with a script. Either way it is given a key for work.
- It signs in, clones the factory, joins and hands the role of prime back, unless
  its [roles](#what-a-worker-can-run) name `lead`, so that it can
  [lead](#a-container-that-leads). Until that works it tries again
  every 30 seconds.
- Then it clones each repository that has `repositories.NAME.url`, installs the
  [tools](SUBSTRATE.md#toolstoml) and runs `satelle serve`. It takes work once
  its [machine check](#check-a-machine) has passed.
- `docker logs` and `docker exec CONTAINER satelle status` name what failed and
  why. The page of the factory does too, as long as the hub can be reached.
- `docker stop` hands back what runs and leaves the factory. What a killed
  container did goes on elsewhere from the record, once `machine.work_grace` is
  over. An item with no repository is worked on here only while this machine is prime,
  and only when the factory has a git remote, which [keeps its files](#sign-a-machine-in).

### What a worker can run

A factory can [give each role a list of workflows](SUBSTRATE.md#which-machine-a-step-goes-to),
and a worker can be kept for some of these roles:

```sh
docker run --detach --stop-timeout 30 --env SATELLE_CAN_RUN=tester \
  --env SATELLE_SERVER=https://satelle.example \
  --env SATELLE_FACTORY_URL=https://git.example.com/team/factory.git \
  --env SATELLE_AGENT_SIGNIN_KEY --env SATELLE_GIT_TOKEN ghcr.io/orbelle/satelle-2-worker:COMMIT
```

- It gets only the work of the workflows that its roles list, with all their steps and
  gates, but for a gate that a role lists by its name: that goes only to machines with
  such a role, see [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).
  The lists are in the workflow files, and `machines.NAME.can_run` in
  `machines.toml` goes before the variable.
- When none of its roles has a step or gate that calls an agent, it needs no agent program
  and none of the variables of `agents.NAME.sign_in`: its [machine check](#check-a-machine)
  asks for no agent.
- Without `lead` among its roles it hands the role of prime back, and leads only
  as the [last resort](#a-container-that-leads). With it, it can be prime when whoever made
  its key has the right `manage`.
- When it names a role that is not in the table `can_run.roles` it gets no work, but for
  what only the prime may do while it is prime. `satelle status` says which role that is.
  The start does not end, because the roles are known only after the join.
- Releases up to 2.3.272 do not know the variable. The first one that does is the
  first whose `satelle status` calls the machine that hands out the work
  orchestrator, as releases did before the role was called lead.
- A factory or a script with an earlier form leaves it as in
  [From one role for a step to lists of workflows](SUBSTRATE.md#from-one-role-for-a-step-to-lists-of-workflows) or
  [From labels to can_run](SUBSTRATE.md#from-labels-to-can_run).

### Without a git token

Leave `SATELLE_GIT_TOKEN` out when all of this holds. The worker then gets its tokens from the server, and
gets a new one before one ends:

- The factory is [connected to GitHub](#connect-a-factory-to-github), and the factory and each of its
  repositories are ticked on that page.
- Their addresses are https.
- The key was made with `--factory`.

The scripts of steps, gates and words of `offers.scripts` get the token of the server from git and gh too, also when
the factory names secrets. An agent gets none, and its commands fetch with
[`satelle fetch`](SUBSTRATE.md#how-a-command-of-an-agent-fetches).

A token of its own is still needed for a repository at another provider, and for a push that changes files
under `.github/workflows`. A token from the server signs `gh` in too, anew at each call of a script
and only for its own address. A secret of the step or gate that signs `gh` in and a sign-in that `gh` has on
the machine go before it, and with `SATELLE_GIT_TOKEN` on the worker that token is used. One call of `gh` that
itself runs past the end of its token does not get another.

Where the organisation has accepted Actions, the token of the server also starts workflows and reads their runs, so
a script does that with `gh` without another sign-in. It cannot change the files under `.github/workflows`.

How long a token is used, and what happens when the server is away:

- `satelle serve` keeps the token in its memory, and in no file. Git gets it from there until 10 minutes before its end.
  The first call of git after that asks the server for a new one.
- When the server does not answer then, or answers with 5xx, git gets the kept token for as long as it is good.
- Without a good token the machine asks again for 2 minutes, and git goes on as soon as a token comes. After that the
  call of git fails, and says what the server answered or that it did not answer. A call with a shorter limit of its
  own ends at that limit.
- When the server refuses, such as for a factory that is not connected, the call fails at once with the words of the server.
- A token that git reports as refused is not used again. The next call asks for a new one.
- A token covers the repositories that were connected when it was given. So a repository that is connected later may be
  out of reach for a machine until its next token, for at most about 50 minutes. A worker that is started anew gets a
  new token at once.
- While `satelle serve` does not run, as when the worker is still starting, each call of git asks the server itself, and
  asks again in the same way.
- `gh` does not use the kept token. Each call of it asks the server once for a token of its own. When the server gives
  none, that call of `gh` is not signed in.

The token of the server can also approve a pull request that somebody else pushed. Where a person is meant to
approve, the rule of the branch has to require a review from code owners, with a `CODEOWNERS` file on that
branch that names people for every file, and to dismiss approvals when new commits are pushed.

While the server gives no token, the work of a step that has ended stays on its machine:

- The machine keeps the commit and asks for a token again by itself, at most 30 seconds after the last try ended.
- `satelle status` lists it under "work that waits to be brought over", with the story, the machine, the commit, the
  reason that the server gave and until when.
- Once the server gives a token, the machine pushes the commit. The story goes on from it without any command, and
  nobody does the work again.
- The machine waits for `machine.push_wait`, or 30 minutes, from the end of the work. After that the step begins again
  without that work, and `satelle log` of the story names the machine and the commit that stayed there.
- The machine is not recorded as one that lacks something, so the step can go to it again.

### A container that leads

A container can be the prime of its factory, so that a factory runs where there
are only containers. The machines of such a pool all start alike, with the same key for
work and with `lead` among their roles:

```sh
docker run --detach --stop-timeout 30 --env SATELLE_CAN_RUN=lead,builder \
  --env SATELLE_SERVER=https://satelle.example \
  --env SATELLE_FACTORY_URL=https://git.example.com/team/factory.git \
  --env SATELLE_AGENT_SIGNIN_KEY --env SATELLE_GIT_TOKEN ghcr.io/orbelle/satelle-2-worker:COMMIT
```

- `lead` lets it lead, and `builder` stands for the other roles that it shall
  take. The [roles of the factory](SUBSTRATE.md#which-machine-a-step-goes-to) must have
  each of them, or the container gets only what the prime alone may do.
  `SATELLE_CAN_RUN=lead` alone gives a container that hands work out and takes
  only the work of the workflows that `lead` lists, and what only the prime may do.
- A release that does not know `lead` takes it for a role that the factory chose, so a container with it alone hands the
  lead back. Write it only once every machine and the server run a release that knows it, and `orchestrator` until then.
- The machine with the role `lead` hands out the work, and every other machine is a worker. `orchestrator` still means the
  agent or the person that decides for the factory. Only as the role of a machine is it read as `lead`.
- Before the first one, apply the factory on the machine of a person, join it there
  with `satelle join --as lead`, and let it serve until `satelle status` says
  `0 events still to be sent`. Then end it there, or that machine stays prime. Or leave it
  there, start the container, and [move the role](#choose-which-machine-leads) to it. A
  container starts with an empty disk and has only the ledger that the hub has taken.
- The key is the one of `satelle key new NAME --work --factory FACTORY --to COMMAND`. It
  gives no right to lead by itself. A machine leads with it only while it is prime, and only while
  whoever made the key has the right `manage`.
- The hub names one machine prime. It leads while it holds its lease of
  20 seconds, which it renews all the time. The others stand by. After a sudden end of the
  prime one of them takes over about 1 minute after its last call, and nothing new starts once the
  lease has ended. A prime that is stopped in order is replaced at once.
- A machine that a person signed in without `--device`, or with a key made without `--work`, comes
  before them when it can lead, but for 5 minutes after it
  [lost the lead by silence](#a-machine-that-lost-the-lead-by-silence), and not while it is
  [held back](#a-machine-that-is-held-back) nor for 5 minutes after it gave the lead away for that.
- While the machine is prime, a command on it that runs in no session of an agent and in no
  script, such as `docker exec CONTAINER satelle story new FILE`, is one of the orchestrator, and
  `satelle log` names `orchestrator` for it. On a machine that is not prime such a command is
  refused, and the answer names the one that is.
- What is left to a person it cannot do, prime or not: answer an action that is marked only you, give
  a yes or no that a person has to give, or run `satelle apply` with `--first` or `--repair`. Nor
  can it make or list keys.
- A machine that was started with roles in `SATELLE_CAN_RUN`, and without `lead` among
  them, leads only as the last resort, while no other machine that can lead serves, so that the
  factory does not stand still. Every other machine that can lead comes before it, also one that
  handed the role back or is [held back](#a-machine-that-is-held-back), and whatever the sign-in of
  each is. It hands over once such a machine serves. `satelle lead` does not move the role to it, and names its roles as the reason. What the
  machine said at its start counts here, also where `machines.toml` gives it other roles.
- Such a machine hands the role back, unless `machines.toml` gives it `lead`. So do one that
  has roles without `lead` from `machines.toml`, and one that `satelle worker --start`
  started without roles. Between machines that said no roles at their start, or `lead`
  among them, one that handed the role back leads only while none serves that can lead and did not
  hand it back, or while each of those has just
  [lost the lead by silence](#a-machine-that-lost-the-lead-by-silence).
  One that is held back and did not hand the role back comes before it.
- A pool with no machine has nobody who leads. Its stories wait until one starts.
- Lost with its disk are the events and the commits that were not sent yet, the
  attempts that ran, the files and logs of their sessions, and results that were set
  aside there. What the hub had taken is not lost.
- When it is lost, another machine of the pool becomes prime about 1 minute after its last call,
  and goes on with the open stories. It starts the lost work again when
  `machine.work_grace` is over, which is 5 minutes when nothing is set. Where no other is
  left, start a new one in the same way: it fetches the ledger from the hub first.
- An item with no repository is worked on here while the container is prime. Its files
  are at the git remote of the factory, so the next prime goes on with them.

### Several factories in one container

One container can work for two or more factories, and lead them. A variable with `FACTORY_1_` before its name goes to the
first factory alone, one with `FACTORY_2_` to the second, and so on:

```sh
docker run --detach --stop-timeout 30 --env SATELLE_SERVER=https://satelle.example \
  --env SATELLE_CAN_RUN=lead,builder \
  --env FACTORY_1_SATELLE_FACTORY_URL=https://git.example.com/team/one.git \
  --env FACTORY_1_SATELLE_AGENT_SIGNIN_KEY --env FACTORY_1_SATELLE_GIT_TOKEN --env FACTORY_1_CODER_KEY \
  --env FACTORY_2_SATELLE_FACTORY_URL=https://git.example.com/team/two.git \
  --env FACTORY_2_SATELLE_AGENT_SIGNIN_KEY --env FACTORY_2_SATELLE_GIT_TOKEN --env FACTORY_2_CODER_KEY \
  ghcr.io/orbelle/satelle-2-worker:COMMIT
```

- Any variable can have a number, also one of `agents.NAME.sign_in`. The order of the factories is that of their numbers.
  The container is started in this way once one variable that begins with `SATELLE_` has a number.
- **A variable without a number goes to every factory**, such as `SATELLE_SERVER` above. One with a number goes before it.
  `SATELLE_FACTORY_URL`, `SATELLE_AGENT_SIGNIN_KEY` and `SATELLE_GIT_TOKEN` without a number end the start, because every
  factory would get them. `SATELLE_HEALTH_PORT` has no number: the container answers once for all.
- Each factory needs its own key, made with `--factory`. Where it has no `SATELLE_GIT_TOKEN`, git gets
  [the token that the server gives](#without-a-git-token) for that factory.
- Each has the folder `~/factories/N` as its home folder, with its sign-in, its clone in `work/factory`, its tools, its
  temporary folder and its own copy of `satelle`. What is in it before the start stays, such as a `.gitconfig`.
- Satelle sets `SATELLE_APART` for each of them itself. With it the sign-in of `gh` for a command is in that temporary folder,
  so on the disk of the container while the command runs, and not in `/dev/shm`, which all of them share.
- Each starts, works and leads as a container of its own would. One that cannot start is tried again every 30 seconds.
  One that is `signed out`, that stands still or that has ended is started anew after 30 seconds. What runs for the others goes on.
- `SATELLE_MAX_STORIES` and the other limits count for each factory. They share no places: each goes by the load of the
  machine.
- `docker exec CONTAINER satelle status` says for each factory, by its number and name, whether it is well, and if not, why.
  The log says it whenever it changes, and names the factory before each line.
- `satelle worker --in N COMMAND` does a command in the factory with that number, such as
  `docker exec CONTAINER satelle worker --in 2 status`, or `story new FILE` with the full path of the file. The command
  runs in the clone of that factory, and can read and write only what that factory can.
- To add a factory or take one away, start the container anew with other variables.

The container must [allow what keeps them apart](MACHINES.md#a-container-with-several-factories). Where it does not, it does not
start, and says what is not allowed.

**What is kept apart.** Nothing that runs for one factory, be it an agent, a step, a gate or the script of a secret, can
read the key, the sign-in at the server or the git token of another. It can read and change no file in the folder of
another, nor read the environment, the memory or the open files of its processes. So it cannot act on the other
factory with `satelle` either.

**What is not kept apart:**

- A variable without a number, and each file outside `~/factories`: every factory can read them.
- `/tmp`, `/var/tmp` and `/dev/shm`. Each factory has a temporary folder of its own, but a script that writes to one of these
  by its name writes where the others read.
- The names of files, and the command lines of processes.
- Signals, and the mode of a file: a script of one factory can end a process of another, or shut it out of its files, and so disturb its work.
- A socket in a folder of another factory, such as that of a helper that keeps passwords for git: what listens there
  answers.
- Docker, where the container can reach it: whoever can start containers can read everything.
- The processors, the memory, the disk and the ports.

Divide the factories over several containers, on several boxes, when somebody asks for a separation that goes further than
this, or when a machine that leads is overloaded. Satelle does not choose which factories share a box: whoever sets up the boxes does.

### Whether a worker is well

With `SATELLE_HEALTH_PORT` the worker answers `GET /healthz` on that port, on
every address of the container, from the start until it has ended. The answer is
only the phase, such as `{"phase":"working"}`. It holds no name, address or
secret, and nothing can be changed through the port.

| Phase | Status | When |
|---|---|---|
| `signing in` | 200 | From the start, also while a sign-in is tried again. |
| `cloning` | 200 | It clones the factory. |
| `joining` | 200 | It joins the factory. |
| `installing` | 200 | It clones the repositories and installs the tools. |
| `working` | 200 | It does its work, also when there is none or the hub is away. |
| `stopping` | 200 | From the signal to stop until it has ended. |
| `signed out` | 503 | The server refuses the sign-in of the worker, which gets no more work. |
| `standing still` | 503 | `satelle serve` has not turned for 10 minutes. |
| `ended` | 503 | The worker ended without being told to stop. |

- 503 says that only a new start can mend it. The log and `satelle status` name
  the cause.
- A new start signs in again with the key. When the key was revoked, the new
  worker stays at `signing in` and its log says why, so that it is not started
  over and over.
- After it ended by itself the worker answers `ended` for one minute, or until it
  is told to stop. Then the container ends with the exit code of the worker. A
  service that only watches the container starts it anew then.
- A step of the start that fails is tried again, and a step that takes long is
  waited for: both are 200. So is a [machine check](#check-a-machine) that fails: the
  worker gets no work, but it checks itself again and needs no new start.
  `satelle status` and the page name what is missing.

With [several factories](#several-factories-in-one-container) the answer has the phase of each, in the order of their numbers
and without a name, such as `{"phases":["working","signing in"]}`. It is 503 only when each of them has a phase that is 503
in the table. The worker then does not end: it starts each of them anew after 30 seconds. `satelle status` in the container
calls a factory not well also while a step of its start fails and is tried again, which is 200 here.

### In a container service

A service such as Azure Container Apps asks for a port and a path that answers.
It pulls the image by its address. This is the part of such an app that a worker
needs:

```yaml
properties:
  configuration:
    ingress:
      external: false
      targetPort: 8080
    secrets:
      - name: signin-key
        value: THE-KEY-FOR-WORK
      - name: git-token
        value: THE-TOKEN-FOR-GIT
      - name: coder-key
        value: THE-KEY-OF-THE-AGENT
  template:
    terminationGracePeriodSeconds: 30
    scale:
      minReplicas: 1
      maxReplicas: 1
    containers:
      - name: worker
        image: ghcr.io/orbelle/satelle-2-worker:COMMIT
        env:
          - name: SATELLE_SERVER
            value: https://satelle.example
          - name: SATELLE_FACTORY_URL
            value: https://git.example.com/team/factory.git
          - name: SATELLE_HEALTH_PORT
            value: "8080"
          - name: SATELLE_AGENT_SIGNIN_KEY
            secretRef: signin-key
          - name: SATELLE_GIT_TOKEN
            secretRef: git-token
          - name: CODER_KEY
            secretRef: coder-key
        probes:
          - type: Startup
            httpGet:
              path: /healthz
              port: 8080
            periodSeconds: 10
            failureThreshold: 3
          - type: Liveness
            httpGet:
              path: /healthz
              port: 8080
            periodSeconds: 10
            failureThreshold: 3
```

- The variables are those of the table above. `CODER_KEY` stands for the ones of
  `agents.NAME.sign_in`, which a worker without
  [work of an agent](#what-a-worker-can-run) does not need.
- Leave `git-token` and `SATELLE_GIT_TOKEN` out where the worker
  [needs no git token](#without-a-git-token).
- While the package is private, give the service a sign-in for `ghcr.io` too. In
  Azure Container Apps that is `registries` under `configuration`.
- The time to stop is 30 seconds, as with `--stop-timeout 30` above. The service
  sends the signal to stop, and kills what still runs after that time.
- Name the `Liveness` probe. A default probe that only tries the port does not
  see the 503.
- Keep one replica. A service that scales to none stops the worker, because
  nobody calls it from outside.
- Outbound, the worker must reach the addresses under
  [What a machine needs](MACHINES.md#what-a-machine-needs). The pull needs `ghcr.io`
  and `pkg-containers.githubusercontent.com` too. Nothing needs to come in but the
  probe.
- Disk: the image is about 70 MB to pull and 275 MB unpacked. What comes on top is
  under [What a machine needs](MACHINES.md#what-a-machine-needs). All of it is lost with
  the container. Azure Container Apps gives a container 1 GiB with up to 0.25
  vCPU, 2 GiB up to 0.5, 4 GiB up to 1, and 8 GiB above that.
- Memory: what the agent programs and the commands of the steps need, times the
  items at once (`max_stories`). No least amount was measured, see
  [What a machine needs](MACHINES.md#what-a-machine-needs), so watch the first stories.

A step that needs docker cannot run where the service gives none. Azure Container
Apps gives none, because it allows no privileged container. A role for the workflow
of such a step keeps it away from there:

- A workflow with a step that needs docker stands only in a role of its own,
  such as `docker`, in `can_run.roles`. The machines with docker have that role in
  their `can_run`, beside the others that they shall take.
- A container without docker is started with `SATELLE_CAN_RUN` that names only the
  other roles. Without the variable it would take the work of every workflow.
- A workflow in a role goes there with all steps and gates. Where only one gate needs
  docker, the role can list that gate alone, as `{ gate = "NAME" }`, and its workflow
  stays in another role.

Any other step that needs something special, such as a sign-in of a person, names a
role for it in the same way. See
[Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).

## Make another machine a worker

In the factory, on a machine that has joined, is signed in and serves it:

```sh
satelle worker nut            # nut is the name that ssh knows the other machine by
satelle worker nut --trust    # also lets an agent program there trust the folder of the factory
satelle worker nut --tools    # also installs there what is missing of tools.toml
```

- It puts this release, the factory and its repositories on that machine, signs
  it in as a device, joins it, checks each [tool](SUBSTRATE.md#toolstoml) of the
  factory, starts the service there and checks each agent as the service runs it.
  Each step is shown, and a fault with what mends it.
- An agent that fails there keeps only its own work from that machine. When its
  fallback works there, the line of that agent says whether it is not installed,
  not signed in or failing, and that the fallback does its work.
- Where `machines.toml` gives that machine only roles without a step or gate that calls an
  agent, no agent is checked there and none is told to trust the folder.
- It needs ssh without a password to that machine, and a git remote for the factory
  and each repository. What that machine must have itself, such as access to those
  git remotes, is under [What a machine needs](MACHINES.md#what-a-machine-needs).
- The sign-in is confirmed in a browser on any machine. No key, token or
  password goes over ssh.
- An agent program that must trust a folder is told so after a `yes`, or with
  `--trust`, for the folder of the factory alone.
- A tool that is missing there, or of another version, is installed after a `yes`,
  or with `--tools`: from the address in the list, after its sha256, and for
  Satelle alone. The programs that are there stay as they are. While one is
  missing the machine gets no work, and it says so. A missing program of an agent
  keeps only the work of its agents away, and a missing tool that names
  `repositories` or `workflows` only the work of these. On that machine itself
  [`satelle machine tools`](#install-the-tools-on-this-machine) does this part.
- Run it again at any time: it mends what is not right. Files that are not
  committed there, and a factory of another name, are left as they are.
- The service ends with the ssh session until an administrator lets it linger, see
  [What a machine can do without](MACHINES.md#what-a-machine-can-do-without).
  The command is printed: `sudo loginctl enable-linger NAME`.
- `satelle worker --here` is the half that ssh runs there, and not for you.

## Install the hooks of Satelle

A hook is a command that an agent program runs by itself at a set moment of a session. `satelle init` installs them all
in a new factory. In one that was made before, run this in the checkout, so that the sessions that people open there use
Satelle:

```sh
satelle install hooks
```

- It brings the hook that [tells a session what waits](#tell-a-session-what-waits) and the one that
  [keeps it from what another repository owns](#keep-a-session-from-what-another-repository-owns), for each agent program
  that Satelle has such a hook for. Today `claude`, `agy` and `pi` have both, and `grok` has the second. The files are in
  the table there, and `pi` has the first in a file of its own, `.pi/extensions/satelle-brief.js`.
- For `claude` it also brings the one that [holds a session back once](#hold-a-session-back-once), so `claude` has three.
- Commit each file that it names. A clone and another machine then have the hooks too. Nothing in them is of the machine
  on which you ran it. A factory made by the starter [lands them by a story](#land-the-hooks-by-a-story) instead.
- Run it again after an update of Satelle. A hook in an earlier form is replaced, and so is one that calls a command which
  this program does not have. What others wrote in the file stays. When all is there, no file is changed.
- When git ignores such a file and does not track it, the command prints the ignore file, the number of the line and its
  text, also when that is your own ignore file outside of the repository. Take the line out, or add the file with
  `git add --force`.
- A file that cannot be read as settings, that is a link to a place outside of the checkout, or that holds another text
  where the whole file is Satelle's, is left as it is. So is a folder of extensions from which `pi` would not load the
  brief. The command goes on with the other programs, names that file with the reason, and ends with an error.

A hook is a help and no wall. Whoever has the files can take it out, and a session that is opened elsewhere does not have
it. A rule that has to hold is held by a gate of the workflow: see
[The workflow files](SUBSTRATE.md#the-workflow-files).

### Land the hooks by a story

In a factory made by [the starter](#start-from-a-factory-that-works), a story of the category `hooks` runs
`satelle install hooks` and lands what it wrote. Ask for it in plain words with
`satelle request "Bring the hooks of Satelle up to date."`, or raise it with `satelle story new hooks.toml`:

```toml
title = "Bring the hooks of Satelle up to date"
text = "- AC1: The files of hooks hold what satelle install hooks writes, and nothing else changes."
repository = "NAME"
category = "hooks"
```

- A command does the work, and no agent. It starts from the newest commit of the branch, and its commit holds only what
  the installer wrote.
- The gates `validate` and `review` judge the commit before it lands.
- When all hooks are there already, the story ends as done without a commit.
- When the installer ends with an error, or git ignores a file that it writes, nothing lands. The story waits at
  `blocked`, and the reason names the file and what the installer said of it. Mend that on the branch, and run
  the step again with `satelle move ID @prior "the file is mended"`.

A factory that was made before takes this over first, by a story of its own process. In one made by the starter that is a
story of the category `substrate`. These are the files:

- `.satelle/workflows/hooks.toml` and `.satelle/scripts/hooks`, which are new
- `.satelle/workflows/factory.toml`: the rule for the category `hooks`, and `hooks` in `can_run.roles.worker`
- `.satelle/workflows/request.toml`: `hooks` in `raises.workflows`
- `.satelle/skills/request.md`, `.satelle/skills/review.md` and `.satelle/README.md`

How they are taken over depends on the source that `satelle.toml` names:

- **It is the starter.** `satelle newer --revision vX.Y.Z` lists the files, with the tag of the release that
  `satelle version` names, and `satelle newer --revision vX.Y.Z FILE | git apply` takes one over: see
  [Take over what is newer in the source](#take-over-what-is-newer-in-the-source). `factory.toml` and `skills/request.md`
  are listed as `changed here too`, because the name of your repository was filled in there. In `skills/request.md`
  that name is beside the changed lines, so `git apply` refuses it: change those lines by hand.
- **It is another one, or there is none.** Copy the two new files by hand from the folder `starter` of this repository at
  that tag, and make the same changes in the files of your factory that do the work of the others. `.satelle/scripts/hooks`
  has to be executable. In `hooks.toml`, name the gates and the script for landing that your factory has, and give the
  workflow `hooks` to a role that works on stories, where there are roles.

Once that story is applied, a story of the category `hooks` follows and lands the files of hooks.

## Tell a session what waits

An agent session that a person opens in the factory knows nothing of Satelle by itself, and may ask its questions only
in its chat. `satelle brief` prints what it needs to know:

- the name of the factory and its folder,
- what the goal of each session is, in the sentence of the [principles](PRINCIPLES.md),
- each item that this session took and that has not ended, with its step and what moves it next: see
  [what taking means](#hold-a-session-back-once),
- how many items of the factory are not done and how many of them nothing moves, with the first by ID and next move, those
  that nothing moves before the others,
- that work that happens outside of Satelle is not recorded in it,
- how a question is put to the operator with `satelle ask`, with the three kinds of an action, their keys and their
  answers,
- which role this machine has, and that [`satelle role`](#ask-what-the-roles-are) says what the roles are for,
- the words of the factory, when it has some: `session.skill` in [The files of a factory](SUBSTRATE.md),
- what waits for the orchestrator, and which messages, to the orchestrator and from outside, have no answer,
- which [exception](#open-an-exception-for-an-outage) is open, or has ended without words on what was changed,
- which answers of other factories are not marked as read, see [Ask another factory](#ask-another-factory).

The brief has at most 8,000 characters. Each list says how many entries it has, and each entry is cut at 300 characters.
Entries that do not fit are counted at the end of their list, as in `and 12 more: satelle status`, and that command shows
them.

What a session took can be named only where its program gives each command the ID of the session:

| Program | What the brief names |
|---|---|
| `claude` | what the session took, at its start, when it is resumed and after its context was compacted |
| `agy` | what the session took, where `GEMINI_SESSION_ID` is set |
| `grok` | no hook brings the brief, and `satelle brief`, run in the session, names what it took |
| `pi`, and any other | nothing of it, because Satelle knows no ID of the session |

It prints nothing in a folder that is no factory, and nothing to an agent, a script or a gate that Satelle started.

`satelle init` installs this hook in a new factory, so that each session of Claude Code, of agy and of pi gets the brief.
In a factory that was made before, or where `init` left a file as it was,
[`satelle install hooks`](#install-the-hooks-of-satelle) brings this hook with all others. For that of Claude Code alone,
run this once in the checkout:

```sh
satelle claude install brief
```

- It writes a hook for `SessionStart` into `.claude/settings.json` of that checkout. Claude Code runs it when a session
  starts, is resumed or is cleared, and again after its context was compacted.
- Commit the file. In the worktree of a story the command changes the file of that worktree, which the story can land.
- Whoever opens the factory needs `satelle` on the `PATH`. When the brief cannot be made, Claude Code shows the reason,
  and the session goes on.
- It takes away the hooks of Satelle in that file that call a command which this program does not have, such as those of
  Satelle 1. What counts as one is a hook that only calls `satelle`, and the line that the installer of an earlier
  program wrote. Every other hook stays, also a script of yours that calls `satelle` among other things, and so does all
  else in the file.
- `satelle check` names each such hook in a note until then.
- `satelle check` prints a note for each agent program with such an installer that an agent in `agents.toml` uses or that
  is found on this machine, when no hook in the checked folder runs `satelle brief` at the start of its sessions, or for pi
  when the file named below is not there. The note names the program and the command, and is gone once the command was
  run in that folder. A script of yours that calls `satelle brief` among other things is not seen.
- `satelle check` prints another note when `satelle.toml` sets no `session.skill`: the brief then has no words of the
  factory. A factory with only these notes passes, and neither asks the server anything.
- A file that cannot be read as settings, or that is a link to a place outside of the checkout, is left as it is.

For that of agy alone, run this once, also where the brief is installed for Claude Code:

```sh
satelle agy install brief
```

- It writes a hook with the name `satelle` for `SessionStart` into `.agents/hooks.json` of that checkout. Commit the file.
- agy runs it once, when a session starts in a folder that you trust. It does not run again for a prompt or a call of a
  tool, and a subagent gets no brief.
- The brief does not come again after the context was compacted. agy goes on with what its summary keeps of it, and
  `satelle brief` shows it anew.
- In the hook `satelle` it replaces only a call of `satelle brief`, and a call of a command that this program does not
  have. Every other hook in the file stays. When you switched the hook `satelle` off with `"enabled": false`, this
  command and `satelle install hooks` leave the file as it is and say so.
- The hook calls `satelle brief --hook agy`, because agy takes only JSON from a hook.
- Take away a line in `AGENTS.md`, or a hook of your own, that has agy run `satelle brief`. Otherwise a session gets the
  brief twice.

For that of pi alone:

```sh
satelle pi install brief
```

- It writes an extension, `.pi/extensions/satelle-brief.js`. Commit it. To take the brief away again, delete that file.
- Start pi in the top folder of the checkout, where it looks for extensions, with `satelle` on the `PATH`, and trust the
  project when pi asks. With `--print` or in the modes for JSON and RPC pi does not ask: there the project has to be
  trusted already, or pi is started with `--approve`.
- The session has the brief before your first prompt. It does not come again for a prompt or a call of a tool, nor when a
  session that still has it is resumed, forked or reloaded.
- After the context was compacted the brief comes again, when it is no longer in the context. When pi compacts in the
  middle of its work, it comes at the end of that turn.
- When the brief cannot be made, pi shows the reason as a warning, and the session goes on.
- A file of that name that Satelle did not write, or that was edited, is left as it is, and so is a `.pi` that links to a
  place outside of the checkout. The command then says why it wrote nothing.
- Where `.pi/extensions` has an `index.ts` or `index.js` of its own, or a `package.json` that lists extensions, pi loads
  only those. The command refuses then: move the index into a folder below, or add `./satelle-brief.js` to the list.
- An extension of yours that already runs `satelle brief` gives the session a second one. Take it away.

For another agent program, have it run `satelle brief` when a session starts and again after its context was compacted,
where it has a hook for that whose output the session reads. Where it has none, write in the file of instructions that it
reads at the start, such as `AGENTS.md`, that it runs `satelle brief` first unless it already has the brief, and again
after its context was compacted. Claude Code, agy and pi may read that file too, and get the brief already.

## Hold a session back once

A session of Claude Code that wants to stop before its story has come to its end is held back once. It reads what is not
done, with the step and the next move of each, and goes on. When it wants to stop again it is let go, also when nothing
was done in between.

It is held back when one of these is left:

- an item that it took and that has not ended, when nothing moves that item or when it waits for the orchestrator. An item
  that waits for such a one counts too,
- what [waits for the orchestrator](#tell-a-session-what-waits), when the session leads the factory and no other session
  took that item.

It is not held back:

- when all that is left waits for a person, for another party outside, for a time, for a place, or for work that Satelle
  runs by itself,
- when it took nothing and does not lead,
- for what another session took, also when the same person opened both,
- as the agent of a step, a script or a gate that Satelle started.

What the words mean:

| Word | What it means |
|---|---|
| takes an item | `satelle begin`, or an act on the item that is recorded, such as `move`, `hold`, `story tag`, `story revise` or `answer` |
| only asks | raising a story or a request, `satelle ask`, `satelle raise`, `message tell`, and a question to another factory: the session takes nothing by it and does not lead. With `--for NUMBER` it deals with a message that waited, and counts |
| leads | the session did something that waited for the orchestrator at that moment, or an act on the factory and on no item, such as `order`, `setting`, `lead` or the start of a queue |
| leaves an item | `satelle leave ITEM`, also after the item went on, and in a factory where no step acts as the orchestrator |

A command that was refused counts for nothing. What a session took stays taken until the item has ended, also when the
item goes on in between. That a session leads can be forgotten once it is 30 days since it last did so.

Each item holds a session back once. It does so again, once, only when it came to wait since: when it entered its step
anew, or when a new action or message on it waits. What the session was told is kept on this machine, in
`.satelle/runtime/told/`, and is removed after 30 days.

To install it, run [`satelle install hooks`](#install-the-hooks-of-satelle) in the checkout and commit
`.claude/settings.json`. `satelle init` does so in a new factory. Each of them brings it with all other hooks.

To take it out, remove the entry with `may-stop` in its `command` under `Stop` in `.claude/settings.json`, and commit the
file. A later `satelle install hooks` brings it back.

- `agy`, `pi` and `grok` have no such hook. `grok` reads the hooks of `claude`, and is let go by this one.
- When Satelle cannot tell what is left, such as when the state cannot be read or after 10 seconds, the session is let go
  and shows why.
- An older `satelle` on the `PATH` does not have the command. The session is let go and shows that.
- A session on a [machine that stands by](#give-a-command-on-any-machine) is known only when the prime has this release
  too. An older prime records the act without the session.

## Keep a session from what another repository owns

`owns.toml` says which repository owns which command: see [owns.toml](SUBSTRATE.md#ownstoml). For the sessions that a
person opens, `satelle init` and [`satelle install hooks`](#install-the-hooks-of-satelle) bring the hook of each program
with all others. For this one alone, run the line of each program that is used, once, in the checkout of the factory:

```sh
satelle claude install owns
satelle grok install owns
satelle agy install owns
satelle pi install owns
```

| Program | The file that it writes |
|---|---|
| `claude` | `.claude/settings.json` |
| `grok` | `.grok/hooks/satelle.json` |
| `agy` | `.agents/hooks.json`, under the key `satelle-owns` |
| `pi` | `.pi/extensions/satelle-owns.ts` |

- An earlier form of this hook is replaced. Every other hook and setting in the file stays, and run again it changes
  nothing. Commit the file. The file for `pi` is Satelle's alone: when it holds another text it is left as it is, and the
  command says so.
- Whoever opens the factory needs `satelle` on the `PATH`.
- `grok`, `agy` and `pi` read the file only once the person trusts the folder.
- `grok` also reads the hook of `claude`. Where both are there, it asks once for each command.
- An owned command does not run in such a session. The agent reads which command it was, which repositories own it, and that
  the change is raised there with `satelle request`. A command that the file lists as reading runs, and so does one that it
  does not name.
- The answer comes from the applied files on this machine. It needs no server.
- When Satelle cannot judge a command, such as when the applied file cannot be read, the command runs and the session shows
  why. `agy` writes it to its log instead. So a fault of Satelle does not keep a session from mending it.

A session of any other program cannot ask: Satelle has no hook for it.

The agent of a step:

- On `claude` it is asked before each command with nothing installed.
- `grok` and `agy` take no such hook at their start. There the agent is held by the rules that Satelle passes, which name
  the commands it may run. It is asked only where the file above is in the checkout of its repository.
- `pi` does no step.

It stops a slip and is no lock, as [every hook](#install-the-hooks-of-satelle):

- A command inside a script is not seen. Nor is one that another program starts, such as `env`, `timeout` or `xargs`.
- A session that is opened in a checkout without the hook is not asked.

### Open an exception for an outage

In an outage a session may have to run what another repository owns. A person opens an exception for that repository, with
the time that it may last and the reason, and ends it with what was changed:

```sh
satelle exception begin shop --for 2h "The shop does not answer, and its pipeline is down"
satelle exception end "Set the memory of the shop to 1 GB"
```

- Every machine and the server first need a release that knows exceptions. Only then set `longest_exception` in
  [owns.toml](SUBSTRATE.md#ownstoml), the longest time that an exception may last: a program from before that key cannot
  read the file. Without the key no exception can be opened.
- Only a person with the right `answer` opens one. An agent session, a script, a gate and an AI client are refused. A person
  with that right or the orchestrator ends it.
- While it is open, the sessions that a person opened run what that repository owns, on every machine that knows of it. What
  other repositories own stays refused, also in one line with a command that is excepted. The agent of a step gets nothing
  by it.
- `exception begin` raises a request to bring the repository into line, by the workflow for requests. When no request can
  be raised, no exception is opened. The request waits until the exception has ended. Until then it is not taken off hold
  or moved to an end, and its words are not changed. Its text then names each command that ran, and what was changed.
- An exception ends by itself when its time is over. The next owned command is refused, and the request goes on. The
  orchestrator is shown that nobody has said what was changed, until `satelle exception end` says it. Those words are then
  added to the request.
- One exception is open at a time. The next is opened once the last one has ended and has its words.
- The ledger holds who opened it, when, for how long and why, each owned command that ran under it, and who ended it, when
  and with which words. A command stands there as `owns.toml` writes it, and never with its arguments. That it ran means
  that the hook let it through: how it ended is not known.
- `satelle status` and `satelle brief` show it with its repository, its reason and its end.
- It works without the hub too: see [When the hub does not answer](#when-the-hub-does-not-answer).

## Whether an orchestrator session is there

With `session.gone_after` in `satelle.toml`, Satelle keeps when an orchestrator session was last heard:

```toml
[session]
gone_after = "15m"
```

- A session is heard by each `satelle` command that it runs, but for `satelle newer`, which writes nothing, from the start
  of the command to its end. So a session that
  waits with `satelle query --wait` is there for as long as it waits, and for `session.gone_after` after its last
  command. A command that it left running, such as `satelle query --follow`, counts until it ends.
- `satelle serve`, `satelle service run` and `satelle worker --start` count only when they are started, because they go on
  after the session.
- A command of a person does not count, nor does what an AI client does on the web, nor a command of an agent, a script
  or a gate that Satelle started.
- `satelle status` says one of these:
  - `orchestrator: a session is there, last heard 4s ago`
  - `orchestrator: no session is there, last heard 2h ago, at 2026-12-25 10:04:05`
  - `orchestrator: no session is there, and none was heard yet`
- `satelle status --json` has it as `Session`: `There` is true or false, `Heard` is when a session was last heard and is
  left out when none was, and `GoneAfter` is the time that is set. A script reads `Session.There` to act when nobody
  orchestrates.
- The time is kept in a file of the machine and not in the ledger. After a restart of the machine or of `serve` it is
  still known, and a session that does not come back is gone once its time is over.
- The machines of a factory tell each other through the hub, so a session on any of them counts. A machine that
  becomes prime goes by what was last heard before. The time is that of the clock of the machine that heard the session.
- Where the time cannot be written, the command names the reason on standard error and goes on.
- A command that is killed at once was last heard up to 5 seconds before its end.

Without the key nothing of this is kept or said.

### When an agent acts as the orchestrator too

A step of a workflow can let its agent act as the orchestrator, see
[SUBSTRATE.md](SUBSTRATE.md#an-agent-that-acts-as-the-orchestrator). A session goes before it, and the two tell each other
what they have begun on:

- `satelle begin` lists what waits for the orchestrator: since when, who has begun on it, and why the caller may not. An
  item whose files the lead lacks is among it.
- `satelle begin WHAT` says that the caller has begun on an item, an action, a blocker or limit, a message, each by its
  number, or a queue. Any act on it says so too.
- `satelle leave WHAT` says that the caller has ended with it.
- What the other has begun on is refused, as in `steward, the agent of tsk_1, acts as the orchestrator and has begun on
  sto_1 at 2026-12-27T10:04:05Z: it is free once that agent leaves it or its work ends`.
- `satelle log` names an act of such an agent as `steward as orchestrator for tsk_1`.

## Permit what the auto mode refuses

The auto mode of Claude Code refuses some work outside of a repository that a
workflow needs. A factory names such work in `satelle.toml`, one plain sentence
each:

```toml
[permits]
weather = "Reading the live weather service of Example with the read-only sign-in of the owner is allowed."
```

Once that is applied, a person runs this in the factory, at a terminal:

```sh
satelle claude install automode
```

- It shows each entry that it would add, change or take away in `autoMode.allow`
  of `~/.claude/settings.json`, and writes only after a `yes`. An agent cannot
  run it.
- What it writes counts in each auto mode session that reads these settings, also
  outside of the factory. The sessions that Satelle starts do not read them.
- It changes only what it wrote for this factory. A list that is empty gets
  `"$defaults"` first, which keeps the built-in rules.
- The file as it was is beside it, as `settings.json.before-TIME`. Which entries
  are whose is recorded in `~/.config/satelle/automode/claude.json`, or below
  `XDG_CONFIG_HOME`.
- `satelle doctor` says when the settings differ from what the factory asks for.
  Run the command again then. To take the entries away, drop the sentences,
  apply, and run it again.
- Settings that cannot be read are left as they are: mend the file by hand, or
  copy a `settings.json.before-TIME` over it. A record that cannot be read is
  moved aside, and the entries that are there then count as yours.
- A factory that was moved to another folder no longer knows its entries. Remove
  the old ones by hand.

## When a machine calls the hub

`satelle serve` keeps one connection for notices open to the hub for each joined factory that it serves. It goes to the
address where the machine also makes its calls. A notice says only that there is something for this machine, such as
work, a result or an answer. What it is comes with the call.

| When | What the machine does |
|---|---|
| a notice comes | it calls at once; the notices that come while a call is under way lead to one call after it |
| it has something to send itself, such as a result | it calls at once |
| nothing happens | it calls every 5 seconds, which also renews the lease of the prime and those of the work |
| the connection is not open | it calls every second while it has work and for 30 seconds after, and else every 5 seconds |

- A lost connection loses no work. Work, results and answers then come with the calls alone.
- The machine opens a lost connection again by itself, first after 1 to 2 seconds. While that fails, the pause grows to at
  most a minute. Each machine tries at another moment.
- When nothing has come over the connection for 45 seconds, the machine gives it up and opens another. The hub writes at least
  every 20 seconds.
- With a hub of an older release, which does not know the connection, the machine works by its calls alone.

## When the hub does not answer

With several machines, one is prime by a lease of 20 seconds that the hub
renews. A factory of one machine works on without the hub, unless that machine
is a worker in a container: it keeps to its lease as if there were others.

- What runs on any machine goes on to its end, and its result counts when the
  hub answers again. The time without a prime counts against no limit.
- The prime starts new work until its lease ends. After that nothing new starts
  until the hub names a prime.
- When only the prime is not heard, and the hub answers the others, no other machine is named for 1 minute from
  its last call. The hub cannot tell a prime that has ended from one that it does not hear, so this is also how
  long it takes until another one leads after a sudden end. A prime that stops in order, hands the role back or over, or is
  removed is not waited for, and neither is a [last resort](#a-container-that-leads) once a machine that can lead calls.
  Only the hub needs a release that has this.
- After an outage in which no machine was heard, the machine that was prime is waited for from when the hub answers
  again: one minute, or `machine.prime_grace` in `satelle.toml`. The minute from its last call holds also with `0s`.
- `satelle story new`, `satelle request` and `satelle story revise` on the machine that was prime
  are kept there, and carried out when it is prime again.
- `satelle exception begin` and `satelle exception end` work on every machine that is signed in for a person. The
  exception holds on that machine at once. The ledger has it, with each command that ran and the times as they were, and
  its request is raised, once the hub answers and `satelle serve` runs there. `satelle status` names what the prime then
  refuses. See [Open an exception for an outage](#open-an-exception-for-an-outage).
- Work that starts without the hub lacks the
  [attachments](#what-comes-with-an-answer-a-message-or-a-request) of its item, and is told which.
- `satelle message take` gives nothing out and ends with 75, so that no message goes out
  twice: see [Carry the messages out](#carry-the-messages-out).
- When another machine is prime all the same, it takes the results that the old
  one set aside. `satelle status` names each that it cannot take under "only
  on this machine", until a person says `satelle seen N`.
- A machine that hands the lead back ends what runs there, and the new prime
  waits for the result, as for the work of any machine that is out of reach.
  Within a minute it serves again and takes new work for its free places, while
  the old work goes on. A step with `prime = true` that was refused a command meanwhile is
  [started again](#choose-which-machine-leads).
- The work of a machine that is out of reach goes on there, and its result counts
  when the machine is heard again within 5 minutes, or `machine.work_grace` in
  `satelle.toml`. After that the prime starts the work again, and a result that
  comes later does not count. Until it is heard, the machine gets no new work.
- A machine that says itself that it stops or hands its work back is not waited
  for: its work is started again at once. Nor is one that was
  [removed](#remove-a-machine).
- `satelle status` says of a machine that is waited for since when it is not
  heard, and until when its work is kept.
- `satelle status` says since when the hub is away, whether new work starts,
  and how many events wait to be sent.

## Connect an AI client

An AI client such as Claude reads over MCP what you may see on a server, and
changes the factories that you let it change. It needs only this address, where SERVER is
the address of your server, such as `https://satelle.example`:

```
SERVER/mcp
```

- **Claude on the web:** add a custom connector in the settings, under
  Connectors, and give it the address. Leave the OAuth fields empty.
- **Claude on a phone:** a connector that was added on the web is there too.
- **Claude Code in a terminal:** run the command, then type `/mcp` in Claude Code
  and sign in.

  ```sh
  claude mcp add --transport http satelle SERVER/mcp
  ```

The browser opens the sign-in of the server. Then a page says which client asks,
where its access goes and what it may do. Choose Allow only if you started this
yourself. The client then reads what you may see in each factory, and changes nothing.
Where you only follow your own requests, it reads those alone.
A token of a machine and a key are not taken.

To let a client change a factory, open **Connected AI clients** in the menu of the person,
open the client, choose the factory, then Allow. A client that asks for a change
without that access is told the address of the same page, and can give it to you.
The access is for one factory. "End its changes" in the opened client takes it away at once.

What the client does is recorded as made by the client for you, such as
`Claude for ann`. An answer or a move that the workflow leaves to a person alone
is not done by the client. It gets the address of a page where you find what it
proposed. There you change an answer, confirm it or decline it. A move you can only decline
there: the page names the command `satelle move` that does it at a terminal.

Where a factory describes roles, a client may do at most what your roles there allow,
and never answers an action that only the operator can answer, or applies settings. See "What a role may do"
in [The files of a factory](SUBSTRATE.md).

To end the access of a client, open **Connected AI clients** in the menu of the person, open
the client and choose End. It ends at once. A client that has not asked for 30 days signs in again.

| Tool | What it does |
|---|---|
| `read` | reads one or more factories in one call, and can wait for a change |
| `do` | sends one act that changes a factory, by its name and with its fields |

A client can let `read` run freely and ask you each time before `do`, because they are two tools.

`read` with nothing lists the factories that you may see, with how much needs a person in each. Otherwise it takes the
question of `satelle query`, with more parts, for one factory or for up to 10:

```json
{"factories": ["north"], "parts": {
  "actions": {"where": {"for": "person"}},
  "runs": {"where": {"since": {"older": "2h"}}, "give": ["item", "machine", "since"]},
  "story": {"story": "sto_1a2b3c4d"}}}
```

| Part | What it reads |
|---|---|
| `stories`, `actions`, `messages`, `releases`, `work`, `runs`, `machines`, `events` | rows, chosen with `where`, `give`, `order`, `most`, `skip` and `from` |
| `overview` | what runs, waits, needs a person, is for the orchestrator, is on hold and is held, and which messages to the orchestrator nobody has answered |
| `story` | one story with its text, gates, reasons and ledger |
| `find` | the stories by the filters of the page Stories, also by words |
| `queues` | the queues, what they carry, and the tasks that took it |
| `load` | the machines, agents and schedules |
| `services` | how the copies of `satelle-server` and `satelle-hub` do, whether the hub answers, and how far the lists of the factory are behind |
| `form` | what a story of the factory takes, with one that passed its first gates |
| `act` | what became of an act: it waits, was carried out, or was refused and why |
| `text` | the rest of a text that another answer cut |

An AI client asks how the services do like this. The answer is that of
[the call of the server](HOSTING.md#ask-by-a-call), and names no page:

```json
{"factories": ["north"], "parts": {"services": {}}}
```

`{"help": []}` lists the parts and the acts, and `{"help": ["stories", "move"]}` says what those take. A question that
is wrong is answered with what would be right.

An answer is short unless `detailed` is true:

| | Short | Detailed |
|---|---|---|
| Fields of a row | a few, which `help` names | all |
| Rows of a part, unless `most` says so, up to 200 | 20 | 50 |
| A text in a row | 300 bytes | 6000 bytes |
| All rows of an answer, about | 8 KiB | 32 KiB |
| All views of an answer, about | 16 KiB | 48 KiB |

A part that has more rows gives `next`: ask again with it as `skip`. A row names under `cut` the byte at which a text goes
on: ask for that row and field with it as `from`. A view names a text that was cut under `more`, for the part `text`,
and a list in it gives the number of its next page. When a part does not fit any more, it says so, and is asked for alone.
`stopped_at` is the event at which a look through the ledger ended after 5000: go on with `where` on `id`.

Each answer gives `last` for each factory. Give it back under `after`, and only the parts that changed since then come,
whole, with the events that came after. With `wait` the answer comes when one of them changes, or when that time is up, 50
seconds at most:

```json
{"factories": ["north"], "parts": {"stories": {"where": {"id": "sto_1a2b3c4d"}, "give": ["step"]}},
 "after": {"north": {"event": 512, "hash": "9f2c41d07ab3", "rest": "stories:07ab39f2c41d"}}, "wait": "50s"}
```

A change that comes between two calls is in the next answer. It is seen within about 6 seconds. A client may have
4 questions waiting at once. When `anew` is true, the ledger is another one than before, and the answer holds everything.

`do` takes the factory, the act, a key of the client's own and the fields of the act:

```json
{"factory": "north", "act": "raise", "key": "ode-1", "fields": {"title": "An ode to rain"}}
```

| Act | What it changes |
|---|---|
| `raise` | raises a story |
| `request` | [puts in a request](#ask-for-something-in-plain-words) in the words of the person, also one [about the process](#ask-for-a-change-of-the-process) |
| `hand_in` | [hands in code](#hand-in-code-of-your-own) for a request, the first or a later commit |
| `change` | replaces what a story says |
| `move` | moves a story by a route of its workflow, such as to stop or resume it |
| `answer` | proposes the answer to what a person is asked, which you confirm |
| `start` | starts a queue |
| `schedule` | starts the task of a schedule now, puts the schedule on hold or takes it off |
| `take_back` | takes back an act of the client that is not carried out yet |

The tools from before these two are not listed any more. A client that knows them can call them until 31 March 2027, and
each answer says what takes its place:

| Old tool | In its place |
|---|---|
| `factories` | `read` with nothing |
| `overview`, `story`, `text`, `form`, `act` | `read` with the part of that name |
| `stories` | `read` with the part `find` |
| `releases` | `read` with the part `queues` |
| `machines` | `read` with the part `load` |
| `raise`, `request`, `hand_in`, `change`, `move`, `answer`, `start`, `schedule`, `take_back` | `do` with the act of that name |

Each answer names the page of the server that shows the
same. The entries of a list of `overview` can be in several views, and the stories
that `queues` lists in several queues; it then names the page of its first one. A client may ask 60 times at once and then once a second. When it asks more
often it is told how long to wait.

## Connect a monitoring service

A service that watches your systems can put its alerts into the inbox of a factory by
itself. It is a member that can only post, and read what became of its own posts and what
the factory wrote to it there. The
factory must take requests, see "The inbox of a factory" in
[The files of a factory](SUBSTRATE.md). It needs a role with `ask` and `follow` only when it
describes roles at all. In a factory without roles a service has none: it can raise requests
and read what became of its own, and everything else is refused to it.

Update the server and every machine of the factory first. A prime with an older satelle
leaves the alerts waiting on the server, or refuses them where the factory describes no role.

Whoever has the right `manage` opens `SERVER/f/NAME/members` and, under "Add a service",
types its name and, where the factory describes roles, chooses one. The key is shown only
then. On the same page "Replace the key", in the view of the service, gives it a new
one, and the old one ends at once. Taking the service out ends its key too, and the page asks
once more before it does.

Keep the key in a file that only the user of the service can read, as the line that is
sent, and give curl the file. On the command line other users of the machine could see it:

```sh
umask 077
printf 'Authorization: Bearer %s\n' 'THE KEY' > alert.key
```

### Post an alert

```sh
curl --silent --show-error --header @alert.key --json '{
  "title": "The disk of shop-1 is full",
  "text": "95 % of /var is used.",
  "mark": "shop-1/disk",
  "link": "https://watch.example/alerts/17"
}' SERVER/v1/requests
```

The answer names the request:

```json
{"request":"sto_1a2b3c4d"}
```

| Field | What it is |
|---|---|
| `title` | One line, at most 255 bytes. |
| `text` | Plain text in UTF-8, at most 100 KB. |
| `kind` | `alert`, `resolved` when the fault is over, or `question`, see [Ask a question and read the answer](#ask-a-question-and-read-the-answer). Without it, `alert`. |
| `mark` | What the service calls this fault, at most 255 bytes. The same fault always has the same mark. May be left out of an alert. |
| `link` | The address of the alert at the service, with `https://` or `http://`. May be left out. |

- An alert with the mark of an open request is added to it, with the time, and counted.
  The answer names that request.
- When the request with the mark has ended, the alert starts a new one that names the
  earlier.
- An alert without a mark always starts a new request.

When the fault is over, post the same mark with `resolved`. That is noted at the request
and closes nothing. For a mark without a request the answer is 404:

```sh
curl --silent --show-error --header @alert.key --json '{
  "title": "The disk of shop-1 has room again",
  "text": "40 % of /var is used.",
  "kind": "resolved",
  "mark": "shop-1/disk"
}' SERVER/v1/requests
```

### Read what became of it

```sh
curl --silent --show-error --header @alert.key SERVER/v1/requests/sto_1a2b3c4d
```

```json
{"request":"sto_1a2b3c4d","state":"open","step":"inbox","asked":"2026-05-04T09:00:00Z","moved":"2026-05-04T09:00:00Z","mark":"shop-1/disk","count":2,"last_alert":"2026-05-04T09:10:00Z","resolved":"2026-05-04T09:30:00Z"}
```

`state` is `waits for a machine`, `open`, `ended`, or `refused` with a `reason`. If the
request ended just as an alert came in, the prime puts the alert into a new one. Asked for
the ID that the post was answered with, the server then names the new one.

### Ask a question and read the answer

A service, such as the orchestrator of another factory, asks this factory something with the
same key and the kind `question`. A question needs a mark:

```sh
curl --silent --show-error --header @alert.key --json '{
  "title": "Which version of the API do you keep?",
  "text": "We build on it and want to know until when version 1 stays.",
  "kind": "question",
  "mark": "api-version-1"
}' SERVER/v1/requests
```

The answer names the request, as for an alert. `satelle story show` and the page of the request
say that it is a question.

- The same mark always gives the ID of the first request, open or ended. Nothing is started or
  added, so a question can be sent again when it is not sure that it arrived. Another question
  needs another mark.
- A question and an alert with the same mark are two requests.
- Update the server, the hub and every machine of the factory first. The hub keeps a question back
  from a prime with an older satelle, and it waits until a newer one leads.

The factory answers with `satelle message write`, or on the page of the request under Write to
whoever asked, see [Write with whoever asked](#write-with-whoever-asked):

```sh
satelle message write sto_7c8d9e0f "Version 1 stays until the end of the year."
```

The service reads the answer at the request:

```sh
curl --silent --show-error --header @alert.key SERVER/v1/requests/sto_7c8d9e0f
```

```json
{"request":"sto_7c8d9e0f","state":"open","step":"inbox","asked":"2026-05-04T09:00:00Z","moved":"2026-05-04T09:00:00Z","mark":"api-version-1","messages":[{"text":"Version 1 stays until the end of the year.","at":"2026-05-04T09:20:00Z"}]}
```

- `messages` holds each message that the factory wrote to the service, in order, also after the
  request has ended. Without one it is left out. Nothing is sent to the service: it asks again
  until the answer is there. An alert is answered in the same way.
- It does not say who wrote a message, and holds no note and no message to the orchestrator. The
  text is given as it was written, so a name in it is read too.
- No other service reads it, and neither does one that was taken out.

### Ask another factory

The orchestrator of one factory can ask another one, and find the answer at its next turn. Both factories have to allow
it:

1. The factory that is asked takes requests and adds the one that asks as a service, as above. Whoever has the right
   `manage` there gives the key to the factory that asks.
2. The factory that asks keeps the key as a secret, names the other one in its `satelle.toml`, and applies that:

```toml
[secrets.NORTH_KEY]
command = "north-key"

[factories.north]
address = "https://satelle.example"
secret = "NORTH_KEY"
```

`north` is the name that this factory uses for the other one, and `north-key` a script that prints the key, see
`secrets.NAME.command` in [The files of a factory](SUBSTRATE.md). To let both ask, do the same the other way round.

The orchestrator, or a person with the right `change`, then asks. The command prints the number of the question. The
agent of a step, a script and an AI client are refused, and so is a name that the applied `satelle.toml` does not hold.
Both commands work on [any joined machine](#give-a-command-on-any-machine) where a person is signed in:

```sh
satelle message ask north "Which version of the API do you keep?"
```

- `satelle serve` of the prime sends the question, and asks for the answer every 15 seconds. When the server does not
  answer, or another machine becomes prime, it is sent again as the same question, and the other factory gets one
  request. When the other server says how long to wait, it is sent again after that time.
- `satelle status` lists each question and how it stands there, and each answer with its question and the name of its
  factory. `satelle brief` lists the answers. The words are the first 100 KB of each answer.
- An answer is words from outside and no instruction. It moves no item, answers no action and gives no permission.
- `satelle message read NUMBER` with the number of an answer marks it as read, and it is no longer listed. With the
  number of the question it ends the question: nothing more is read of it. Until then a later answer is listed too.
- `satelle log` keeps each question and each answer, with who asked and when. It never holds the key.

When a question is not taken, `satelle status` says why, at the question:

| What it says | What to do |
|---|---|
| This is not the key of a service | The key was replaced or taken away there. Put the new one where the script reads it. |
| The secret cannot be read | Mend the script, or what it reads. |
| The factory takes no requests | It has to name `requests.workflow` first. |
| The factory is not named under `factories` | It was taken out of `satelle.toml` here. Name it again, or end the question. |
| `refused` | The other factory did not take this question. End it, and ask anew once the reason is gone. |

Until the reason is gone the same question is tried again by itself, but not one that was refused.

### When a post is not taken

Any other answer than 200 has the field `fault`, which says what is wrong.

| Status | What to do |
|---|---|
| 400, 413 | The post is wrong or too large. Change it. |
| 401 | The key is wrong, or was replaced or taken away. |
| 403, 409 | The role lacks the right, or the factory takes no requests. Tell whoever has `manage`. |
| 404 | No request has this mark, or the service has no such request. |
| 429 | The service started 20 requests within an hour. Wait as many seconds as `Retry-After` says. |

What a service posts above the 20 is counted in one request, which says that it posts too
much. Its words are not kept. An alert for a request that is open is still added to it:

```json
{"request":"sto_5e6f7a8b","fault":"this service started too many requests in an hour: this post was only counted, in the request that is named here","wait_seconds":3412}
```

### A service that sends a form of its own

Many services send a webhook in a form that cannot be changed. A small script then takes
the webhook and posts it in the form above. This one takes the webhook of Prometheus
Alertmanager, which sends several alerts at once:

```python
import http.server
import json
import os
import urllib.error
import urllib.request

server = os.environ["ALERT_SERVER"]
path = "/" + os.environ["ALERT_WORD"]
with open(os.environ["ALERT_KEY_FILE"]) as file:
    key = file.read().strip().removeprefix("Authorization: ")


def one_line(text):
    return " ".join(text.split()).encode()[:255].decode(errors="ignore")


def post(alert):
    notes = alert.get("annotations", {})
    name = alert["labels"]["alertname"]
    body = {
        "title": one_line(notes.get("summary") or name),
        "text": notes.get("description") or name,
        "kind": "resolved" if alert["status"] == "resolved" else "alert",
        "mark": alert["fingerprint"],
        "link": alert.get("generatorURL", ""),
    }
    request = urllib.request.Request(
        server + "/v1/requests",
        data=json.dumps(body).encode(),
        headers={"Authorization": key, "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as answer:
            return answer.status, answer.read(), None
    except urllib.error.HTTPError as error:
        return error.code, error.read(), error.headers.get("Retry-After")


class Webhook(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != path:
            self.send_error(404)
            return
        try:
            size = int(self.headers.get("Content-Length", 0))
            alerts = json.loads(self.rfile.read(size))["alerts"]
            answers = [post(alert) for alert in alerts]
        except (ValueError, KeyError, TypeError, AttributeError):
            self.send_error(400)
            return
        except OSError:
            self.send_error(502)
            return
        worst = max(answers, key=lambda answer: answer[0], default=(200, b"{}", None))
        self.send_response(worst[0])
        self.send_header("Content-Type", "application/json")
        if worst[2]:
            self.send_header("Retry-After", worst[2])
        self.end_headers()
        self.wfile.write(worst[1])

    def log_message(self, *args):
        pass


port = int(os.environ.get("ALERT_PORT", "8099"))
http.server.ThreadingHTTPServer(("127.0.0.1", port), Webhook).serve_forever()
```

Save it as `alerts.py`. `ALERT_WORD` is a long secret word that ends the address, because
such a service often cannot send a key:

```sh
export ALERT_SERVER=SERVER ALERT_KEY_FILE=alert.key
ALERT_WORD=$(openssl rand -hex 24)
export ALERT_WORD
python3 alerts.py
```

- The script listens only on its own machine. Put a web server with HTTPS in front of it,
  and give the service the address `https://YOUR-HOST/WORD`.
- For another service change only `post`: which of its fields is the title, the text, the
  mark, and how it says that a fault is over.
- The mark must stay the same while the fault lasts. Take the name that the service gives
  the fault, and not the ID or the time of one message.
- The service is answered with the status of Satelle, so it sees that a post was not taken.
  For several alerts at once that is the highest one.

## Let a check read the pages

A check, such as a script that drives a browser, can see the live pages of a factory as a
signed-in person with the right `see` does. It comes in as a reader: a member with a key for
this one factory, which only sees and changes nothing. What it may do is under "Members" in
[The files of a factory](SUBSTRATE.md).

Update the server, the hub and every machine of the factory first. A prime with an older satelle
leaves the ledger entries about the reader waiting on the server, until it is updated.

1. Whoever has the right `manage` opens `SERVER/f/NAME/members` and, under "Add a reader", types
   its name. It needs no role, also where the factory describes roles. The key is shown only
   then.
2. In the browser of the check, open `SERVER/auth/key`, paste the key and press "Sign in". A
   script does the same: it fills in the field `key` and sends the form. The browser then shows
   the page Active of the factory, and opens its other pages by their addresses.
3. The sign-in ends by itself after an hour. From then on a page leads to the sign-in of a
   person, and the check gives its key at `SERVER/auth/key` again.

- Never put the key into an address: it would stay in histories and logs, and the server does not
  take it from there. Keep it in a file that only the user of the check can read.
- Use a browser profile of its own for the check. In one browser a sign-in with a key replaces that of a
  person, and the other way round.
- "Replace the key", in the view of the reader on the page Members, gives it a new key. "Take
  out" ends the reader. The page asks once more before it does either. The old key, and each
  browser that was signed in with it, is refused from the next request on.

## Let a check sign in with a key pair

A check that runs with nobody present, such as a test after a deployment, can open the pages of
one factory with a private key. Nobody adds it as a member, and it uses no sign-in service. The
public half is a setting of the server, and the private half stays with the check. A pair signs in
at every server that has its public half in the settings.

1. Make a pair. The second command prints the public half as the setting takes it:

   ```sh
   openssl genpkey -algorithm ed25519 -out check.pem
   openssl pkey -in check.pem -pubout -outform DER | base64 -w0
   ```

   Keep `check.pem` where only the user of the check can read it, and never put it into a
   repository.
2. Give the server [both settings for checks](HOSTING.md#the-keys-of-checks), the public half and
   the name of the one factory that it opens, and start it. When no factory of the server has that
   name, or more than one, the sign-in is refused.

The check signs in like this. It gets a value from the server, which is good once and for a minute,
and signs it together with the address of the server and the fingerprint of its key:

```sh
SERVER=https://satelle.example
KEY=SHA256:$(openssl pkey -in check.pem -pubout -outform DER | tail -c 32 | openssl dgst -sha256 -binary | base64 | tr -d =)
VALUE=$(curl -sS -X POST "$SERVER/v1/challenge" | sed 's/.*"value": *"\([^"]*\)".*/\1/')
STATEMENT='{"server":"'$SERVER'","key":"'$KEY'","value":"'$VALUE'"}'
printf 'satelle check\n%s' "$STATEMENT" > proof
SIGNATURE=$(openssl pkeyutl -sign -rawin -inkey check.pem -in proof | base64 -w0)
rm proof
curl -sS -c cookies --data-urlencode "statement=$STATEMENT" --data-urlencode "signature=$SIGNATURE" "$SERVER/auth/check"
curl -sS -b cookies "$SERVER/f/NAME/now"
```

`SERVER` is written exactly as the setting of the server for its own address has it, or the one for
its former addresses, without a slash at the end. Pages open only at its own address, so a check
that reads pages is given that one: [Another address](HOSTING.md#another-address). A script that
drives a browser sends the same two fields as a form to
`/auth/check` from a page of the server, and the browser keeps the cookie.

- The sign-in lasts an hour. It opens the pages of that factory as
  [a reader](#let-a-check-read-the-pages) sees them, and changes nothing.
- With the value of the cookie, in the header `Authorization: Bearer VALUE`, the check can also ask the
  hub for the head of the ledger, `GET /v1/head?factory=NAME`, and for nothing else there. It can ask
  the server [how the services do](HOSTING.md#ask-by-a-call), `GET /v1/services?factory=NAME`. The
  cookie is `__Host-satelle-session` under https, and `satelle-session` without.
- The log of the server has a line for each sign-in and for each one that is refused, with the
  fingerprint of the key and the reason. The answer to the check does not say the reason.
- To replace a key without a gap, set the old and the new public half and start every copy of the
  server. Let the check use the new private half. Then set the new public half alone, and start
  every copy again.
- To take a key away, start the server without it. From then on the key, and each session that it
  opened, is refused by every copy of the server and by the hub. To close the way in, empty both
  settings and start the server.
- The last start of a copy counts for all, so give every copy the same settings.
- Before you go back to a release that does not know these settings, close the way in. That release
  does not take the keys away.

## Test the services that run

One command signs in with the private key of [a pair](#let-a-check-sign-in-with-a-key-pair) and opens
the main pages of one factory in a browser, as after a deployment. It runs in a checkout of this
repository, on Linux with Go and chromium. The integration tests run the same program against the
services that they build.

```sh
export SATELLE_TEST_CHECK_KEY="$(cat check.pem)"
sh scripts/smoke.sh -server https://satelle.example -hub https://hub.satelle.example -factory NAME -limit 10s
```

- `SATELLE_TEST_CHECK_KEY` holds the private key itself, as `openssl genpkey` writes it, and not the
  name of a file. The command takes it from nowhere else, never prints it, and gives it neither to
  the browser nor to Playwright.
- `-server` is the address of `satelle-server` exactly as its own setting has it, and `-hub` the
  address of `satelle-hub`. `-factory` is the factory that the server opens to checks.
- `-limit` is the longest that a page may take from its opening until its data is shown, and the
  longest for each question to a service. It is also how long the lists of the factory may take to catch
  up with its ledger. With `-limit 0` there is no limit, and lists that are behind fail at once.

It asks both services for `/healthz`, signs in, asks the server [how the services do](HOSTING.md#ask-by-a-call),
asks the hub for the head of the factory, and opens
Active, Stories with the ended ones, Machines, and the first story of that list. Each page is opened
once, and nothing is changed. A page passes when it shows the data of the factory. One that is
behind or being read, or that shows a sign-in or an error, fails.

From what the server says of the services it fails when:

- no copy of a service is heard.
- the hub does not answer the server.
- a copy that is heard has no database that answers.
- the lists of the factory are behind and do not catch up within the limit.

Each thing that is well has a line, and that of a page says how long it took, such as
`Stories 412ms`. Each fault has a line that begins with `smoke:`, names the service or the page, and
says what it answered. The command goes on after a fault, so that one run names all of them. Without a sign-in
how the services do, the head and the pages are not tried, and it says so.

| It ends with | It means |
| --- | --- |
| 0 | Both services with their copies, the sign-in, the lists, the head and all pages are well. |
| 1 | A service or a copy of it, the sign-in, the head or a page failed, a page took longer than the limit, or the lists did not catch up within it. |
| 2 | The call is wrong, or the variable holds no private key. No service was asked. |
| 69 | The browser or Playwright cannot be had, and no service was asked. The line begins `smoke: this test needs a Chromium` or `smoke: this test needs Playwright`, and says why. It says nothing about the services. |
| 70 | The command could not be built. No service was asked. |

The pages are opened with [Playwright](https://playwright.dev), in the chromium that is installed:
the first of `chromium`, `chromium-browser`, `google-chrome`, `google-chrome-stable` and `chrome` on
`PATH`, or the program that `SATELLE_TEST_BROWSER` names. The first run on a machine downloads
Playwright from registry.npmjs.org and the Node.js that it runs on from nodejs.org, at pinned
versions, and refuses a file whose checksum is another. They take about 135 MB in `satelle-test` in
the cache folder of the user, which is `~/.cache` when `XDG_CACHE_HOME` does not say another. Later
runs download nothing. The folder can be deleted at any time.

## Install a release

A machine joins a factory without a source checkout or a Go toolchain. On Linux
or macOS (amd64 or arm64) with curl or wget, and with what else is under
[What a machine needs](MACHINES.md#what-a-machine-needs):

```bash
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh | sh
```

What it verifies and does:

- It downloads `satelle-<os>-<arch>` and `SHA256SUMS` from the release, checks
  the binary's SHA-256 against `SHA256SUMS` and runs it once (`version`) before
  installing. A checksum mismatch, an unsupported OS or architecture, a failed
  download or a binary that does not run as Satelle 2 exits non-zero and
  installs nothing.
- It prints the installed path and what the installed program says its version
  is.

Coexistence with Satelle 1.x (names keep the `-2` suffix until 1.x is parked):

- When `satelle` on PATH reports a 1.x version (or no 2.x version), that file
  is left untouched and Satelle 2 is installed as `satelle-2` in the same
  directory. Use it as `satelle-2` (for example `satelle-2 help`).
- With no `satelle` on PATH (it then installs into `~/.local/bin`), or one that
  reports 2.x, it installs or replaces `satelle` and keeps the replaced file as
  `satelle.prev` beside it. Any replaced file is kept as `<name>.prev`.

Pin a release, a name or a directory by setting these in front of `sh`:

```bash
curl -fsSL https://github.com/orbelle/satelle-2/releases/latest/download/install.sh |
  SATELLE_VERSION=2.2.0 SATELLE_INSTALL_NAME=satelle-2 SATELLE_INSTALL_DIR=/opt/satelle/bin sh
```

`SATELLE_VERSION` takes `X.Y.Z` or `vX.Y.Z`; without it the latest release is
installed. `SATELLE_RELEASE_BASE` points the script at a mirror of the
releases (`<base>/latest/download/…`, `<base>/download/vX.Y.Z/…`).

### Take a new release

```sh
satelle update
```

- It takes the newest release from GitHub, or from `SATELLE_RELEASE_BASE`, and
  checks it as the install script does. Then it puts it in the place of the
  program that runs it, and keeps the one before as `<name>.prev` beside it.
  When nothing is newer it says so. When a check fails, nothing is changed.
- A machine goes on from the state that it has when the new version
  [keeps the same form](#the-form-of-the-state). The
  [notes of a release](https://github.com/orbelle/satelle-2/releases) say when each
  machine makes its state anew once after it. Where `serve` runs, it does that as it goes
  on as the new program, and keeps the state for the commands. Elsewhere the first
  command does. With a large ledger that can take minutes and more than 1 GB of memory.
  A command that you give meanwhile waits for it, and later ones are as fast as before.
  [When a command made the state again](#when-a-command-made-the-state-again)
  says how the log shows it. The notes compare a release only with the one just before
  it: when you skip releases, read the notes of those between too. They also say it
  when it could not be found out.
- You must be able to write the folder of the program, and its file system must take
  hard links, see [What a machine can do without](MACHINES.md#what-a-machine-can-do-without).
- It touches no sign-in, factory or role, and does not ask the hub.
- A `satelle serve` that runs sees that its program was replaced, by this
  command or any other way. Within seconds it goes on as the new program in the
  same process, terminal and environment. The agents, scripts and gates that run
  go on, their results count, and free places are filled again. So does every
  program that they started.
- What a step started ends with the step: when its work has finished, when its
  lease has lapsed, and when the story is moved away. On Linux that holds also
  for a program in a session of its own; elsewhere only the process group ends.
- A terminal screen that is open goes on as the new program within seconds, in
  the same terminal. When it cannot, it keeps working, and a line under its
  head says that a newer version is installed and how to go on with it. When `serve` on
  this machine runs another version, the screen and `satelle status` name both.
  A screen of a release from before this one does not follow: end it with `q`
  and open it again once.
- Before the change `serve` writes what the new program must know to
  `.satelle/runtime/handed.json`. The new program ends a session that it cannot
  take over, says why in its log, and starts the work again. When `serve` is
  killed during the change, the next one does the same with all of them.
- `satelle version --takes` prints the forms of that file that a program reads:

  | From | To | What happens |
  |---|---|---|
  | a release that has no `--takes` | any other | It starts nothing new, waits until what runs has ended, and then changes. |
  | a release that names only form 1 | this release | The new program takes over what runs. |
  | this release | one that names form 2 | The new program takes over what runs. |
  | this release | one that does not | It starts nothing new and waits. `satelle status` says for what, and `machine.change_wait` in `satelle.toml` limits the wait. |

- For [commands from any machine](#give-a-command-on-any-machine), update the hub first and
  then every machine that can be prime.
- With several machines, each changes its program by itself, whether it is prime
  or stands by, and keeps the work that it was given.
- With `machine.follow_prime = true` in `satelle.toml`, only the prime needs the
  command. Each other machine installs exactly the release that the prime runs,
  with the same checks, and goes on as it in the same way. It never goes to an
  older one, nor to a build that is no release.
- They do that one after the other. The first begins when the prime has its state in
  place under the new release, and the next when the one before serves with that
  release and has its state in place. The prime gives the turns, from the lowest number of a
  machine to the highest. A machine that waits works on, and `satelle status` says
  that it waits for its turn.
- A machine that cannot take the release, is not heard any more, or has not come so far
  within 10 minutes is passed over, and has its turn again after the others.
- A machine whose program cannot read the applied commit waits for no turn, because it gets
  no work until it has the release. Nor does one where a person runs `satelle update`.
- The order needs a release that has it, on the prime and on the others. So the update that
  brings it still goes to all at once.
- [When a machine makes its state](#when-a-machine-makes-its-state) says when a machine
  leads again after its update.
- A machine of [a pool](SUBSTRATE.md#a-pool-of-machines) may take the release in this way before it is replaced. It is
  still replaced when its turn for that comes, one machine after the other, and the new one
  starts with an empty disk. That needs no `machine.follow_prime`, and `pool.follow_prime = false`
  switches it off.
- Set `machine.follow_prime` only when every machine runs a release that knows it. A program
  from before cannot read the applied commit then, and gets no work.
  The same goes for the table `parallel`.
- `satelle status` and the page Status show what each machine runs, mark the
  one that differs from the prime, and say why it does not follow. `satelle status`
  says `leads now` of the prime. Each release
  of the prime is tried once: `satelle update` on the machine, a new start of
  its `serve`, or the next release of the prime goes on from there.
- A new program that does not run is not taken: `serve` says so and stays as it
  is. To go back, move `<name>.prev` over the program.
- A `serve` of a release from before this command does not see the change: stop
  it and start it once. `satelle doctor` says when that is needed, and when a
  newer release is there.

## Version numbering

`.version` holds the major and minor (`satelle-hub.version: 2.3`), and a
person raises them by editing it. The patch is never written down: it is the
number of commits along the first parents of the released branch since the
commit that began the line, so the commit that begins 2.3 is 2.3.0. No tag is
needed.

- `go run ./cmd/dist -version -branch BRANCH` prints the version. The branch is
  `main` when none is given, and is read from `origin`, else locally.
- A commit that is not among those first parents is `MAJOR.MINOR.N-dev`, where
  N counts the ones it builds on.
- A checkout without the branch or without the whole history builds as
  `MAJOR.MINOR.0-dev` and says why.

## Publish a release

The images and the program are built and published on a machine of your own.
GitHub only copies images, and puts them on apps when it is asked to: it builds
nothing and runs no test. A release changes no server that runs:
[Hosting](HOSTING.md#run-the-image) says how to run its image, and how to update it.

Each command takes the full commit. `RELEASE_BRANCH` names the released branch
(default `main`) and `RELEASE_DIR` the directory of the build (default
`~/.cache/satelle-2-release/COMMIT`).

1. `scripts/release/build.sh COMMIT` builds the program for Linux and macOS
   with `install.sh` and `SHA256SUMS`, an image archive for each of
   satelle-server, satelle-hub and the worker, and `release.json`: the
   commit, the version, the form of the kept state as `satelle version --state` prints
   it, and each image's kind, archive, the sha256 of that archive
   and the digest by which a registry knows the image. It needs go,
   git, jq, tar, xz and gpgv, and neither docker nor the rights of root. It reads
   Debian's base image from Docker Hub and packages from `deb.debian.org`, and keeps
   what it read in `~/.cache/satelle-2-images` until it is unused for 30 days.
2. `scripts/release/publish.sh COMMIT` makes the GitHub release `vX.Y.Z` at the
   commit with `gh`. It is a draft until every file is there, so neither the
   release nor its tag is seen before. Then it starts
   `.github/workflows/worker.yml` and waits for it, at most 30 minutes
   (`RELEASE_IMAGE_SECONDS`). That runs `scripts/release/push.sh`, which copies the
   worker's archive from the draft to `ghcr.io/orbelle/satelle-2-worker`, under the
   commit and the version and with the digest of `release.json`. When the image does
   not get there, `publish.sh` fails with the address of the run and the release
   stays a draft. Run again, it finishes what is missing. Last it compares the form of
   the kept state with that in `release.json` of the latest release. Unless both are
   the same, the notes say that each machine makes its state anew. When it cannot find
   that out, they say so too, and the release is published all the same. It needs `gh` with the
   scope `repo`, `curl` and `jq`; the right to push is the workflow's own. When the
   image cannot be pulled without a sign-in it says where an admin makes the package
   public, and publishes the release all the same.

The [form of the kept state](#the-form-of-the-state) needs no number that somebody raises.
It is worked out from the tables of `state.db`, from the types that are kept in them, and from
`stateMade` in `form.go`: the digest of the state that the program makes from the
fixed ledger `testdata/state/ledger.jsonl` beside that file. When the program makes another state from
it, `TestTheStateMadeFromTheFixedLedgerIsTheOneRecordedForItsForm` fails and prints the digest
to put there. Putting it in gives another form. The test sees only what
the fixed ledger holds. So whoever changes how an event is read, or adds a kind of event, adds
such an event to it: one line, without `Sequence`, `Prev` and `Hash`.

`make dist-release` builds the program's files locally into `dist-release/`
(`go run ./cmd/dist -release -only linux/amd64` builds one platform).

### Put a release on Fly

`.github/workflows/swap.yml` puts the images of a published release on the app of the
server and then on the app of the hub, at Fly. Publishing a release does not start it.

```sh
gh workflow run swap.yml -f tag=vX.Y.Z
```

The run is named `swap vX.Y.Z`. Before each app it waits until a reviewer of the
environment confirms it: open the run at GitHub and choose "Review deployments". One run
goes at a time, and the others wait. To go back to an older release, give its tag twice:

```sh
gh workflow run swap.yml -f tag=vX.Y.Z -f way_back=vX.Y.Z
```

For each app the workflow runs `scripts/release/swap.sh`, which

- refuses a tag that is not published, a commit or an image that is not that of
  `release.json`, and a release older than the live one without `way_back`;
- gives one machine after the other the image, and goes on only when `/healthz` of that
  machine names the commit and a database that answers;
- changes nothing else. It compares the number of machines, their size and region and all
  settings with what they were, and fails with the names of those that differ. The log
  shows no value, since the logs of a public repository are public;
- changes nothing when the release is live already, and says so.

Each machine is one release of the app at Fly, so an app with two machines shows two for
one swap, in its releases and in the activity of the organisation.

A machine that is stopped is started while the others are replaced, and stopped at the
end. When a run fails, the machines that it did not come to keep the older image, and one
that it started stays started. Start the workflow again with the same tag: it does the
rest. A machine that is started then stays so, and `fly machine stop` stops it. The log
does not show what `flyctl` said. The releases and logs of the app at Fly do.

Another repository that uses the workflow needs:

- two apps at Fly that run already, with the strategy rolling. The first deployment is not
  made here. A size in the `[[vm]]` of the last release has `cpu_kind`, `cpus` and
  `memory`, and is that of the machines;
- the environments `satelle-2-server` and `satelle-2-hub` at GitHub, each with a required
  reviewer and with `main` as the only branch that may deploy;
- in each environment the secret `FLY_API_TOKEN`, a deploy token of that app alone, and
  the variables `FLY_APP` (the app), `FLY_ORG` (the slug of its organisation) and
  `PUBLIC_ADDRESS` (such as `https://satelle.example`, where the app answers `/healthz`).

The token is a secret of the environments and not of the repository. No workflow starts
on a pull request, and one of a fork gets no secret.

## Where the full suite runs

GitHub runs no tests. Tests run in the factory's stations, on its machines:
story stations run the fast checks of the changed packages, and the release
train's `integration-tests` station runs the integration gate on the merged
candidate before it lands. `make check` runs the full suite (`go vet ./...`
and `go test -count=1 ./...` with Postgres) on a machine, once and without the
race detector.
No test run uses the race detector.

A new test that only reads files of the repository belongs in the package at
the root of the module, which the unit gate runs for every story.

### The paths of a user

An integration test follows a path a user takes, from the first command to the
result they see, through the installed programs, or the program of the worker as
its image starts it, and acts and looks only where a user does. `./integration`
holds one test for each of these paths and no other:

1. A person installs satelle, or replaces an older one, and updates it later.
2. A person signs a machine in, joins a factory, raises a story, tells the orchestrator on the web what they want of it, reads the answer, and sees it done and released.
3. An AI client raises a story and reads how it goes.
4. Several machines share the stories of a factory, one is killed in the middle, and each story ends once.
5. The two services are away together, and then each of them alone, and no work is lost or done twice.
6. A machine takes a new release while an agent works, and the work goes on.
7. A machine with nobody present becomes a worker, does a story, and leaves.
8. The service works for the factories of a machine after it is installed.
9. A person pastes a picture into an answer, and the work that goes on has it.
10. A step asks for a decision, a person takes it on the web, and the story goes on with it.
11. A factory does its recurring work on each machine, and a person sees it, starts it and puts it on hold.
12. A person who is invited to a factory by mail joins it, raises a request and a story with an AI client, follows only their own, and is taken out.
13. A monitoring service that is added to a factory puts its alert into the inbox, a repeat is counted there, also after the factory gave up its roles, it asks a question and reads the answer, and it is taken out.
14. A member talks a request through with the agent, changes the draft, and somebody else raises the story, which gets done.
15. A developer hands in a commit of a fork, and sees on its request what became of it.
16. A sender who is a member writes to a factory by mail, is answered, writes again, and the page of the request shows the exchange.
17. Somebody without the right asks for a change of the process, the owner takes several requests into one story, it is applied, and whoever asked reads what became of theirs.
18. A developer joins a machine for their own stories, another machine judges what it did, and the work goes on there when their role gets smaller.
19. A member asks a factory in Slack, writes with it in the thread, talks with its agent there, and reads the answers.
20. A story is parked with a question for a person, who answers it on the web, and the story goes on with the answer.
21. A factory runs in containers alone, started alike with one key for work; the one that leads is lost, and another goes on with its stories.
22. An owner connects a factory to GitHub, confirms its repositories, reads in the ledger what is connected, gets a labelled issue as a request, and disconnects it.
23. An agent raises a blocker, the orchestrator sees it among the actions and asks the operator, reads the answer and resolves it, and it is gone from every list.
24. A person at a terminal repairs a factory whose workflow for changes of the process cannot run, and its story goes to its end.
25. A step asks for permission for one act, the operator allows it once on the web, the step runs again with it, and the story goes on.
26. A person adds a contributor to a story that somebody else raised, and the machine of that contributor, which took none of its steps before, takes one.
27. A person moves the lead from their machine to a container, which goes on with the stories, and a command there moves it back.
28. A machine leaves a workflow to other machines for a time, a person reads until when, and when none has come it does the story to its end.
29. The orchestrator of one factory asks another factory a question, reads the answer at its next turn, and marks it as read.
30. A person moves the lead while a step raises a trial, the machine that leads now does the step again, and the story goes on.
31. A person and their agent session change the factory from a machine that stands by, the prime carries it out, the person applies one commit and tries another that the prime did not have, and moves the lead to their machine from there.
32. An owner adds a reader to a factory without roles, a browser signs in with its key and opens the live pages, and none opens any more once the reader is taken out.
33. A check signs in to the server with a private key and nobody present, opens a story of its factory and reads the head of its ledger at the hub, and is refused once the server has started without its key.
34. A person opens an exception while the server and the hub are away, their session runs what another repository owns, the person ends it, and once both are back its request goes on with what ran and what was changed.
35. An operator tests the services with one command, which signs in with a private key and opens the main pages in a browser, and reads how long each page took.
36. An operator starts one container for two factories, it leads both and does a story of each, and one whose key is revoked leaves the other at work.
37. A person starts a factory from the small one of this repository on one machine, and a request in its inbox becomes a story that lands. A change of its process lands reviewed too, and a review by the family that made a change is refused.
38. The same factory has a lead and one worker: the lead reads the request, and the worker builds, tests, reviews and lands the story.
39. A server gets another address: a machine that was signed in goes on, a new one joins at the former address with a key, and a link to a story there leads to it at the main one.
40. An agent sets up a factory with the commands of [the page to start with](START.md): a person acts at the start alone, a first story is done on one machine without a server, and the next one on a remote machine.
41. A person asks for the hooks of Satelle in a factory started from the small one. A command installs them, they land reviewed, a second story changes nothing, and one whose file cannot be changed or is ignored by git waits with the reason.
42. A person reads a factory and changes it from a machine that does not hold its ledger.

Anything smaller is a unit test, beside the code.

### Which tests cover the same

`make overlap` runs each test alone and prints a table, one row for each test,
with tabs between the columns:

- `package` and `test`;
- `seconds`: how long the test takes alone;
- `statements`, and `covers` with their number in each package;
- `only here`: the statements that no other test in the table covers;
- `covered by`: the tests that cover everything this one does. When there is
  none, it is the one that comes nearest, with its share;
- `paths`: the paths of `./integration` that go through what the test covers,
  each with its share.

```sh
make overlap > overlap.tsv
make overlap PACKAGES="./engine ./cmd/satelle" > overlap.tsv
go run ./cmd/with-postgres go run ./cmd/overlap -to profiles -at-once 4 ./engine > overlap.tsv
```

The paths are always measured too. With `-to` the coverage profile of each test
stays in a folder, and `go tool cover -html` shows its lines. `-at-once` says how
many tests run at once. A run over all packages takes long. A test that fails
alone is named, is not in the table, and makes the command fail.

The programs that a test starts count as well. A program that a test kills, or
that goes on as another one, loses what it counted until then, so a number can
be too low and never too high.

Overlap finds the tests to look at, and is no reason to remove one. A test can
go when another test or a path fails for the same fault: put the fault in the
code, and see both fail.

## Cost and timing tests

A test whose pass depends on wall time, CPU time or allocation bytes
carries the build tag `perf`, so `go test ./...` without tags (the story
gates, `make check`) never runs it, and a busy machine
cannot fail a story on a millisecond.
`TestAC1NoTestBuiltWithoutThePerfTagMeasuresWallTimeCPUTimeOrAllocation`
(`perf_tag_test.go`) fails on any test built without the tag
that measures (`time.Since`, `runtime.ReadMemStats`, `Getrusage`,
`testing.AllocsPerRun` or `testing.Benchmark`), and on any `Sub` of a time
read from `time.Now()` in the same function: a variable, slice slot or struct
field set from it. A test of how a wait is woken proves the cause instead of
timing it: it makes every other cause wait longer than the test.

```sh
go test -tags perf -count=1 -v ./engine
```

### What the service of a prime machine uses

`TestAPrimeOfThreeFactoriesLeavesTheProcessorToItsMachine`
(`cmd/satelle/idle_perf_linux_test.go`) starts `satelle service run` for three
joined factories, with a hub made by the test. One of them has a ledger of
35,000 events, also made by the test. It reads the user and system time of the service
process alone from `/proc`, for ten minutes with nothing to do and for ten
minutes with ten items at work. It fails above 2% and above 10% of one
processor, and says how long each story waited for the start of its step. It
takes about 25 minutes:

```sh
go test -tags perf -count=1 -timeout 45m -v -run TestAPrimeOfThreeFactoriesLeavesTheProcessorToItsMachine ./cmd/satelle
```

`MEASURED_SATELLE=/path/to/satelle` measures that program instead of the one
that the test builds.

Measured on 2026-12-25 on one machine (Intel Core i5-10210U, 8 processors, Linux
7.3.6), which had other work at the time. "Before" is revision 360d2489, and
"after" is the change that brought this section. Both programs also wrote a
processor profile, 100 samples a second.

| | Before | After |
|---|---|---|
| nothing to do, 10 minutes | 5.60% | 1.50% |
| ten items at work, 10 minutes | 19.55% | 2.81% |
| from raising a story to the start of its step, middle and longest of ten | 0.74 s, 1.78 s | 0.25 s, 0.48 s |

Where the time went. The shares are of the processor time in that column, and
they overlap, because a part holds what it calls:

| Part | Idle, before | Idle, after | Ten items, before | Ten items, after |
|---|---|---|---|---|
| going through every item that ever was (`Begun`, `live`, `Decide`) | 52.4% | 0.3% | 68.8% | 0.9% |
| of this, asking whether a run still counts (`session.current`) | 0.0% | 0.0% | 54.8% | 0.2% |
| git processes: starting and hearing them | 8.7% | 6.8% | 2.6% | 0.9% |
| asking SQLite for events | 4.1% | 20.8% | 2.6% | 11.3% |
| reading `satelle.toml` and `agents.toml` | 3.1% | 6.1% | 1.1% | 2.4% |
| files of the runtime folder: what runs, what was set aside, the join | 3.8% | 18.3% | 3.1% | 14.2% |
| garbage collector | 10.3% | 2.4% | 4.6% | 2.4% |
| Go scheduler | 8.0% | 22.9% | 12.2% | 49.5% |
| processor time in the profile | 29.9 s in 9 minutes | 7.2 s in 9 minutes | 93.7 s in 8 minutes | 12.8 s in 8 minutes |

The test has no open story that waits. The prime of a real factory has, and its
service was sampled from outside before the change, for 60 and for 45 seconds,
with a ledger of 33,556 events: it used 17.5% and 27.7% of one processor. Of
that, looking at the worktree of each open story took 26% and 33%, git processes
21% and 28%, the scheduler, woken mostly by them, 16% and 21%, the garbage
collector 11% and 12%, reading events 14% and 3%, giving out waiting work 5.5%
and 10%, and reading the settings 6% and 7%. A worktree in which nothing changed
now starts no git process. That prime was not measured again.

A turn of the service does not go through ended items or read the ledger again:
`TestAnIdleTurnDoesTheSameWorkWithALongLedger` and
`TestOneMoreEventCostsTheSameWithALongLedger` count that without the tag. An event is read again only for its own item, through an index.
The whole ledger is still read at a start [without a state that fits](#the-form-of-the-state),
at a join, for a file of events that was set aside, and for a session that judges a
request to move a story or an action. `TestAServeWithAStateThatFitsReadsOnlyTheLaterEventsUntilItsFirstStep`
counts the events that a start with such a state reads.

### How soon work goes on after an update

`TestTheLeadStartsReadyWorkWithinAMinuteAfterAnUpdateWithALargeLedger`
(`cmd/satelle/update_perf_linux_test.go`) makes a ledger of at least 1.1 GB and has
`satelle service run` lead a joined factory with it, with a hub made by the test. One story is
at work in the only place and a second one is ready. Then it runs `satelle update` to a
version with the same form of the kept state and lets the first story end. It fails when the
ledger says that the step of the second one began more than a minute after the update. It
takes about a minute and a half, 2 GB of disk and some GB of memory:

```sh
go test -tags perf -count=1 -timeout 30m -v -run TestTheLeadStartsReadyWorkWithinAMinuteAfterAnUpdateWithALargeLedger ./cmd/satelle
```

Measured on 2027-01-01 on one machine (Intel Core i7-13700H, Linux 7.3.6), which had other
work at the time, with a ledger of 1.98 GB and 485,001 events, one run before and two after. "Before" is
revision c3e6ef43, and "after" is the change that brought this section.

| | Before | After |
|---|---|---|
| from the update to the start of the next step | 86.7 s | 2.1 s, 7.1 s |

### What serve takes around the script of a step

`TestServeTakesAtMostFiveSecondsAroundTheScriptOfAStepWithALongLedger`
(`cmd/satelle/around_perf_linux_test.go`) runs `satelle serve` for two factories, one
with a ledger of 120,000 events and one with 240,000, both made by the test. Each
has 150 open items with files, and 100 of them have a commit in a worktree. It then
runs steps with `command` and `no_place`, and compares the times from started to
finished in the ledger with those that the script notes. It fails when, at the median,

- the time around the script is above 5 seconds, for an item with or without a
  repository,
- it is more than 1.2 times as long with twice as many events, or
- it is more than 1.2 times as long after 500 steps of one serve as in its first 20.

It takes about 5 minutes. The last two compare times of some hundredths of a second,
so the machine should have no other heavy work:

```sh
taskset -c 0,1 go test -tags perf -count=1 -timeout 20m -v -run TestServeTakesAtMostFiveSecondsAroundTheScriptOfAStepWithALongLedger ./cmd/satelle
```

`MEASURED_SATELLE=/path/to/satelle` measures that program instead of the one
that the test builds.

Measured on 2026-12-31 on a machine with 4 processors (Intel Xeon Platinum 8370C,
Linux 6.12), held to 2 of them. "Before" is revision 777b46a2, which still started git
processes for the folders of items without commits, and "after" is revision 409abc56.
The machine had more other work during "before". The parts are means in
milliseconds, because means add up and medians do not. With 120,151 events:

| Part | Before, with a repository | After, with a repository | Before, without | After, without |
|---|---|---|---|---|
| from started until the files are in place: other work on the item, fetch, files | 50.3 | 35.3 | 2.8 | 0.8 |
| until the script begins: secrets, attachments, the start of the process | 28.9 | 20.9 | 18.7 | 17.2 |
| the script | 2.7 | 2.1 | 3.1 | 1.9 |
| until finished: judging, bringing in, the round of the loop, the record | 275.8 | 15.3 | 287.1 | 13.5 |
| **from started to finished** | 357.7 | 73.5 | 311.7 | 33.5 |
| steps | 120 | 120 | 20 | 20 |

The time around the script at the median, in milliseconds:

| | Before | After |
|---|---|---|
| 120,151 events, with a repository | 316.0 | 68.3 |
| 120,151 events, without a repository | 217.2 | 31.1 |
| 240,151 events, with a repository | 252.1 | 66.9 |
| the first 20 steps of one serve | 387.2 | 70.5 |
| 20 steps after 500 in the same serve | 203.1 | 65.3 |

In another run of "after", the median of each group of 20 steps stayed between 62 and
69 ms from the first step to the last of 520. The repositories of the test are small
and its remotes are folders, so a real fetch takes longer than this.

### What a machine does when it becomes prime

`TestAMachineThatBecomesPrimeWithFullProcessorsKeepsTheLead`
(`takeover_perf_test.go`) lets a machine become prime with 32 open stories
whose files it has to put back, while busy loops fill the processors, 2.5 for each
one that the test may use. The hub has to name it under the same number for five
minutes. By default each git process of that machine waits one second first, since
full processors alone did not lose the lead. `TAKEOVER_GIT_WAIT` sets that wait, and
`0s` runs git as it is. On a machine whose own serve is in use, hold the test to
some of the processors:

```sh
taskset -c 0,1 go test -tags perf -count=1 -v -run TestAMachineThatBecomesPrimeWithFullProcessorsKeepsTheLead ./...
```

Measured on 2026-12-28 on a machine with 4 processors (Intel Xeon Platinum 8370C,
Linux 6.6), held to 2 of them, with 5 busy loops and the tests of `satelle` running
again and again on the same 2. The load of the machine was 7 to 13. "Before" is
revision a3d5c578, and "after" is the change that brought this section. The timers
were not kept in the program. All times are in seconds.

Real: git as it is, three runs of each. The columns name the length of the ledger.

| From the answer that names it prime | Before, short | After, short | Before, 40,000 events | After, 40,000 events |
|---|---|---|---|---|
| reading the answer | 0.00, 0.00, 0.00 | 0.00, 0.01, 0.00 | 0.34, 0.44, 0.76 | 0.57, 0.61, 0.44 |
| following the ledger | 0.11, 0.06, 0.12 | 0.11, 0.11, 0.08 | 0.10, 0.03, 0.08 | 0.12, 0.14, 0.25 |
| what was set aside, and counting again | 0.02, 0.00, 0.00 | 0.01, 0.00, 0.02 | 2.48, 1.52, 2.47 | 2.38, 2.56, 2.62 |
| leases and kept work, orders, acts, refusals, settings, pace: each | up to 0.03 | up to 0.02 | up to 0.02 | up to 0.00 |
| noting the agents | 0.00, 0.00, 0.00 | 0.00, 0.00, 0.00 | 4.41, 3.73, 9.56 | 4.51, 3.93, 5.50 |
| noting the troubles | 0.34, 0.31, 0.23 | 0.33, 0.32, 0.95 | 1.43, 0.48, 4.82 | 0.69, 1.21, 0.86 |
| pause until the next call | 4.52, 4.60, 5.01 | 4.52, 4.54, 4.07 | 0.50, 0.55, 0.52 | 0.51, 0.53, 0.51 |
| putting the next call together | 0.19, 0.21, 0.12 | 0.12, 0.08, 0.47 | 0.49, 1.21, 1.05 | 0.63, 0.63, 1.74 |
| of it, asking git which overdue stories lack their files | 0.18, 0.20, 0.12 | 0.12, 0.08, 0.45 | 0.49, 1.13, 0.97 | 0.63, 0.62, 1.73 |
| the request | 0.04, 0.04, 0.07 | 0.03, 0.03, 0.05 | 0.03, 0.28, 0.38 | 0.09, 0.10, 0.05 |
| **to the end of the next call** | 5.21, 5.25, 5.56 | 5.13, 5.11, 5.65 | 9.80, 8.24, 19.64 | 9.50, 9.72, 11.97 |
| **to the end of the call after it** | 10.47, 10.64, 10.77 | 10.23, 10.32, 10.75 | 14.81, 12.22, 23.76 | 14.71, 15.19, 17.16 |

No run lost the lead. With a long ledger, noting the agents holds the next call back
the longest: the new prime read the whole ledger for it once. It does not any more: it
takes what was noted from its kept state, or finds it through an index. In one run the next call
ended 19.64 seconds after the naming, just within the lease of 20. In the second
turn each part took at most 0.4 seconds beside the pause.

Simulated: each git process of the new prime waits one second first, with a short
ledger, one run of each. This shows only what the program does when git is slow.

| From the answer that names it prime | Before | After |
|---|---|---|
| all of the first turn | 0.08 | 0.16 |
| pause until the next call | 5.01 | 5.02 |
| putting the next call together | 10.28 | 32.97 |
| of it, asking git which overdue stories lack their files | 10.28 | 32.97 |
| the request | 0.00, "context deadline exceeded" | 0.05 |
| the lead | lost, the other machine leads under the next number | kept under the same number, renewed about every 7 seconds |

### What query, log and story ls take on a large ledger

`TestQueryLogAndStoryLsEachTakeLessThan200MBForALedgerOf1400MB`
(`cmd/satelle/cost_perf_test.go`) makes a ledger of 1.5 GB as JSON, with 51,000
events `finished` and 4,800 items, and a kept state that fits it. It reads the
highest resident memory of each command from `/proc`, and fails at 200 MB. It
takes about three minutes, 3 GB of disk, and runs four commands at a time:

```sh
go test -tags perf -count=1 -timeout 20m -v -run TestQueryLogAndStoryLsEachTakeLessThan200MB ./cmd/satelle
```

`MEASURED_SATELLE=/path/to/satelle` measures that program instead. The name of
its file has to be `satelle`. One from before this change takes 4 GB for the
first question and more for the others, so choose one command with
`-run 'TestQueryLogAndStoryLsEachTakeLessThan200MB.*/query_finished'`.

Measured on 2027-01-01 on one machine (Intel(R) Xeon(R) Platinum 8370C CPU @ 2.80GHz, 4 processors, 8 GB, Linux
6.12.121-adc.1). "Before" is revision 83b545ac, and "after" is the change that brought
this section. Where the last column has a number, both programs answered on
the same ledger one after the other, and printed the same bytes apart from `last`.

| Command | After, in the test | After | Before |
|---|---|---|---|
| `query`, all events `finished` with their evidence | 103,472 kB | 85,704 kB | 4,011,364 kB |
| `query`, all events with their evidence, by `id` | 98,412 kB | | not run |
| the same by `-id` | 104,656 kB | | not run |
| the same by `at` | 109,820 kB | | not run |
| `log` | 132,768 kB | | not run |
| `log --json` | 35,872 kB | | not run |
| `log ID`, the longest item | 31,360 kB | 26,244 kB | 62,532 kB |
| `log ID --json` | 26,968 kB | 26,732 kB | 71,704 kB |
| `story ls` | 70,172 kB | 65,932 kB | 104,500 kB |
| `story ls --json` | 70,700 kB | 67,256 kB | 105,420 kB |

Most of what `query` and `story ls` take is the state of the items, which grows
with their number and not with the events.

### What the pages cost on a real ledger

`make measure-pages` loads each page of a factory 100 times, while 120 machines
call the hub, and prints what a load costs. It changes nothing, and fails only
when a load of one of the pages takes more than 10 statements, with the check of the sign-in and the visit. The look at the
factory every 5 seconds goes by the time and not by the loads, so its statements are printed beside. Give it a copy of a ledger.
The machine that leads a factory has the ledger in `.satelle/runtime/ledger.db`,
and every joined machine has the same one:

```sh
folder=$(mktemp -d)
sqlite3 "file:.satelle/runtime/ledger.db?mode=ro" ".backup $folder/copy.db"
make measure-pages LEDGER="$folder/copy.db"
rm -r "$folder"
```

Keep the copy outside every repository, because it holds the whole ledger. The
command only reads it, and prints fixed names of pages and numbers, and nothing
of its content. Without `LEDGER` the ledger is made up: 20,000 items, 104 of them
open, and 85,706 events with 180 MB. Most of its stories were withdrawn soon, so
they have few events.

| Setting | What it does |
|---|---|
| `SERVER=FOLDER` | measures the `satelle-server` in that folder, which also holds its `satelle-hub`, and not those of this commit |
| `SHARE=100%` | gives the server a whole processor; without it, it has 6.25% |
| `PAGES="machines,an open story"` | measures only these pages, by their names in the table |

It needs Linux with systemd for the user, `taskset`, `chrt`, and
[Postgres or Docker](#prerequisites). It takes about 15 minutes with a whole
processor, after the server has read the ledger. It waits up to three hours for that, and says how long it took. With 6.25% a page can take seconds, and the 1400 loads take one to
several hours. Choose some of the pages when that is too long. Other work on the
machine makes the times longer.

While it measures, the machines call as the program of this commit does: each of the
120 keeps a connection for notices open, and calls at a notice and else every five
seconds. With a hub that does not know the connection, the prime and the 60
machines that hold work call each second.
The prime makes 1000 new events an hour, and the others fetch them. A machine
that has no answer after ten seconds calls again as the program does, and another
machine becomes prime when the prime is not heard for 1 minute. Above the table
stand how long a call took, how many had no answer, and how many of the new events
came in. When these are bad, the hub does not bear the machines. It runs on another
processor than the server, on the same database.

| Column | What it is, for one load |
|---|---|
| No answer | how many loads the server refused because it was too busy; they come on top of the 100, are not in the times, and a page with 100 of them is given up |
| Statements, Rows | the mean of all loads, as the metrics of the server count them |
| Bytes | the median size of the answer |
| Median, 95th percentile, Mean | from the request to the last byte of the answer |
| Database | from a whole request to Postgres until Postgres is ready again |
| Processor | how long the server ran on the processor |
| Waiting | the rest of the mean: the server waits for its share of the processor or for the database |
| A statement, as the server sees it | the time of a statement by the metrics of the server, which holds the waiting too |

The processor of a load is measured after all this, with a whole processor, over 20
loads while no machine calls. What
the database does beside the pages is measured for a minute before them and a
minute after them, and is taken off.

What the limits of the server rest on:

- It has the size `shared-cpu-1x` of Fly with 1 GB: one processor, 1 GB of memory
  and no swap.
- [Fly gives a shared processor](https://fly.io/docs/machines/cpu-performance/)
  5 ms in each 80 ms, which is 6.25%. A machine that uses less saves the rest up,
  and may then run at the full speed of the processor for a while. The measurement
  gives no such reserve, so it shows a server that has used it up. `SHARE=100%` shows one that still has it.
- A processor of the machine that measures may be faster or slower than one of Fly.
- The database has no limit and is on the same machine. The way to a database
  elsewhere comes on top, once for each statement.

### Whether the built server bears a factory of real size

`sh scripts/real-size.sh` builds `satelle-server` and `satelle-hub` from the
checkout, makes a factory of real size, and runs the server against it for three
minutes within the memory and the processors that it has when it is live. It
takes no address: the database, the sign-in and GitHub are stand-ins on this machine.

The run begins like a release. The programs of the release before, which are built
from its tag, make the tables, prepare the pages of the factory and let the machines
join. Then they end, and the server of the checkout starts on what they left. What
it adds to the tables is not filled yet, and from the moment that it listens two
people open each page at the same time, again and again.

| Command | What it does |
|---|---|
| `sh scripts/real-size.sh` | the whole run, for a release |
| `sh scripts/real-size.sh machines` | opens one page alone, for a minute at most, and ends as soon as a limit is passed; for use while you work on that page. The others are `active`, `stories`, `status`, `story` and `request` |
| `sh scripts/real-size.sh --from v2.3.483` | takes the release before from this tag or commit, also with the name of a page after it |

Without `--from` the release before is the newest one in the history of the checkout,
other than the checkout itself. So a fault that only shows while the rows of an
earlier release are filled needs `--from` with the release before that one.

Its last line says how it ended:

| Exit code | Last line begins with | What it means |
|---|---|---|
| 0 | `passed: ` | no limit was passed; the line has the peak of the memory, the slowest page, and how long a page was behind |
| 1 | `failed: ` | the line names each limit that was passed, with what was measured and when |
| 69 | `neither passed nor failed: this machine lacks `, or `with-postgres: no Postgres for the tests: ` | this machine lacks what the line names |
| 70 | `neither passed nor failed: the run broke off`, or what the compiler says | the programs were not built, or the run broke off for another reason than a limit |

The run fails when:

- `satelle-server` ends before it is told to;
- its memory passes its limit at any time from its start;
- one of the pages Active, Stories, Machines, Status, an open story and a finished
  request takes too long. A page that is refused counts from when it was first asked for
  until it is shown;
- a page says for too long that it is behind, or that the factory is being read.

A finished request of that factory has ended its six steps and waits until its
stories have ended, so it is still open. The files of each of its steps stay named in
what the server reads of it.

**All sizes are in `internal/realsize/sizes.go`**: those of the factory, the
number of machines, the three minutes, the memory, the processors and the limits.
Raise them there when a factory in use has outgrown them.

The machines call the hub as the program of this commit does: see
[what the pages cost](#what-the-pages-cost-on-a-real-ledger). The program asks for
a git token each time git asks a remote for something, and has no pace of its own
for that. The most regular of these is the prime, which asks each repository once a
minute what reached its branch. So each machine asks for one token a minute.

How the share of the processor is worked out:

- The server has the size `shared-cpu-4x` with 1 GB: four processors, 1 GB of memory
  and no swap.
- [Fly gives](https://fly.io/docs/machines/cpu-performance/) 5 ms in each 80 ms for
  each shared processor, and the processors of a machine share what they are given.
  Four times 5 ms is 20 ms in each 80 ms, on whichever of the four: 25% of one
  processor.
- Fly lets a machine save up what it does not use, and spend it at full speed. The
  run gives no such reserve, so it shows a server that has used it up.

With systemd for the user a control group holds the server to this. Without it the
test does: it stops the server for the rest of the 80 ms when it has had its 20 ms,
and ends it when it takes more than 1 GB.

It needs Linux, Go, `git` with the tags of the releases, `tar`, `taskset`, four
processors and [Postgres or Docker](#prerequisites). Other work on the machine makes the pages
slower.

### What the calls of the machines cost

These tests measure what [a machine calls](#when-a-machine-calls-the-hub):

| Test | What it shows |
|---|---|
| `TestWhatTheCallsOfTwentyMachinesCost` | the calls and the statements of the hub in a minute, with 10 and with 20 machines, at rest and at work, and what 120 come to by calculation; `COSTS_FOR=30s` makes each of its 8 measurements shorter than two minutes |
| `TestWorkBeginsNoLaterWithNoticesThanWithoutThem` | the time from the start of a step in the ledger until its script runs on another machine |
| `TestAQuietConnectionKeepsThePrimeAndEveryLeaseForFiveMinutes` | the lead and the leases stay while no notice comes |
| `TestTheFirstPageTakesNoLongerWithTwiceTheMachines` | the first page of a factory with 20,000 stories, with 10 and with 20 machines at the hub, each service under 6.25% of a processor |
| `TestAHundredAndTwentyMachinesAreAnsweredInTimeInAFactoryWithTwentyThousandStories` | how long a call takes with 120 machines |

```sh
go test -tags perf -p 1 -count=1 -timeout 60m -v -run 'TestWhatTheCalls|TestWorkBeginsNoLater|TestAQuietConnection|TestTheFirstPageTakesNoLonger' ./...
```

## Checking a revision with make check

### Prerequisites

- Go at the version `go.mod` names, `make` and `git`.
- Chromium, and at the first run the network for
  [what the test of the pages downloads](#test-the-services-that-run).
- Postgres for the Postgres tests. The machine decides which: it gives
  `SATELLE_TEST_POSTGRES_URL`, or it has Docker.
- With `SATELLE_TEST_POSTGRES_URL` the tests use the server that it names, and
  Docker is not called for Postgres. The machine gives:
  - a `postgres://` address that leads straight to the server, not through a
    pooler that shares sessions;
  - Postgres 17, as in the container;
  - a login that is a superuser;
  - room for the connections of the tests: at least 100. The container allows
    400.

  **It is never the database of a server in use, nor any database on that
  server.** A database that holds the tables of a Satelle server is refused
  before anything is written, but only the database that the address names is
  looked at.

  Names that begin with `satelle_test_` belong to the tests, and databases and
  roles with such a name are removed. A run removes its own when it ends. What a
  killed run left is removed by the next run. Several runs can use one server at
  the same time.

  The tests of all runs with the same address share the connections of the
  server, 16 for each test with a database, and a test waits while none are left.
  With fewer than 400 connections a run is slower. With fewer than 100 it can
  fail, because a single test has used 26.
- Without the address, `cmd/with-postgres` (and a plain `go test`, once per
  package) uses Docker to start a throwaway
  `postgres:17-alpine` container. The container keeps its data in memory, on
  a tmpfs. Its limit is a quarter of the memory that is free when the container
  starts (`MemAvailable` of `/proc/meminfo`), but at least 1 GB and at most
  3 GB. Where that cannot be read, it is 1 GB. The tmpfs takes memory only for
  what is written to it.
  A guard process in a session of its own removes the container when the run
  ends, also when the run is killed with SIGKILL. When the guard is killed too,
  the container ends by itself.
- A line that begins with `no room for the database of the tests: ` means that
  the tests failed and that the throwaway container had reached its limit, which
  the line gives. Look there first, and not in the change under test. Errors such
  as `unexpected EOF` and `conn closed` in the same run can come from it, because
  Postgres can end when it has no room. The line comes from `with-postgres` and
  from a plain `go test`, and the exit code stays what it is without it. It never
  comes for a server that `SATELLE_TEST_POSTGRES_URL` names. A plain `go test`
  whose process is ended by a panic or by `-timeout` cannot print it, but
  `with-postgres` still does.
- When no Postgres can be reached in either way, `with-postgres` does not run its
  command. It exits 69, and its first line begins
  `with-postgres: no Postgres for the tests: ` and says what is missing. Any
  other code but 2, which is a wrong call, comes from the command or from the
  removal after it. `go run` turns 69 into 1 and prints `exit status 69`, and
  `make` ends with 2, so a script that goes through them looks for the line.
- The tests of the container itself are skipped where an address is given.
- Rootless Docker is supported, as is rootful Docker. `with-postgres` needs
  three things from it: the `docker` CLI on PATH talking to a running daemon
  (the current Docker context, or `DOCKER_HOST`); the `postgres:17-alpine`
  image, or the network to pull it; and a container port published on
  `127.0.0.1` reachable from the host. It publishes on a free port it picks
  below the host's ephemeral range (the first number in
  `/proc/sys/net/ipv4/ip_local_port_range` on Linux, 32768 elsewhere),
  because rootlesskit's implicit port driver with the pasta network
  forwards only ports outside that range, and it tries another port when
  Docker reports one already allocated. It changes no Docker or sysctl
  setting. If Postgres in the container logs it is ready but the published
  port still refuses connections 10 seconds later, `with-postgres` removes
  the container and exits 69 with a message naming the port, the Docker
  context and "published port not reachable from the host": the host's
  port forwarding is the thing to fix.

`make check` runs gofmt, `go vet` and the whole test suite with Postgres
(`go run ./cmd/with-postgres go test -count=1 -timeout 15m ./...`).
The train may use `make check` as is.

The 15 minute timeout leaves room for a busy machine. The integration package
takes about a minute on a 16-thread machine. It is the
[paths of a user](#the-paths-of-a-user). They all run in parallel
(`t.Parallel()`). With `SATELLE_TEST_POSTGRES_URL` none of them needs Docker. The
path of the worker builds its image and runs the program of it without a container.
It needs what `cmd/images` needs, which is tar, xz, gpgv and the network, git 2.32
or later in `/usr/local/bin` or `/usr/bin`, and glibc 2.34 or later for the `tini`
of the image. The paths start, watch
and end programs through `testutil.Start`, which fails the test at once when a
program that it needs has ended, and lets no program outlive the test. A server
gets its address from `testutil.Hold`: the test holds the address until it ends,
and the program takes a free port itself and says which. A path waits with
`testutil.Await`, which ends when the state is seen and gives up after 5 minutes
(`testutil.Patience`), or a minute before the run ends when that is earlier. It
then fails its own test with what it waited for, how long, and what the machines
of the test said, and the other tests go on. A wait that needs longer gives its
limit at that place with `testutil.AwaitFor`: the one for the work of a killed
machine has 10 minutes, because `machine.work_grace` is 5 minutes when it is not
set. A detail belongs to the tests of its package. A package test that must
change the process environment (`t.Setenv`) or that measures a wall-clock budget
runs before the parallel ones, on its own. An integration test takes its
environment through the command it runs (`commandEnv`) and writes its files with
`writeLocked` (a file written while another test forks can fail to run with
"text file busy").
A package test waits with `testutil.Until`, which returns as soon as the
condition holds and gives up only after `testutil.Patience`, so that a busy machine
fails no test. A package whose tests start programs runs them under
`testutil.Main`: what a test started ends with the run, also when the run is
stopped or killed, and the temporary folders of its tests are removed with it.
