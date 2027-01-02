# From one machine to an enterprise

This page says how a factory grows, in four stages, and by which sign you see that you need the next one. Read
[What a factory is made of](FACTORY.md#what-a-factory-is-made-of) first.

**No stage is a duty.** A small factory is not a bad one: when no sign of the next stage shows, yours is complete. You can
also take a single part of a later stage and leave the rest.

**Satelle stays the same at every stage.** It is one kernel of steps, gates and a ledger. What grows is the files of the
factory, and the machines and people that work for it.

"Role" has two meanings below. The role of a person says what they may do, and the role of a machine says which work it is
given.

## 1. One machine and one person

**The sign.** You give work to an agent, and check by hand each time whether it may land.

**What is added**

- Files: `satelle.toml`, one workflow, `agents.toml` with one agent, a skill that tells it how to work, and a script as the
  gate. [A first story on one machine](START.md#2-a-first-story-on-one-machine) writes them all.
- Roles: none. You raise the stories, and decide when one is stuck.
- Machines: the one that you have.
- Keys: the sign-in of the agent program on that machine.

**What stays.** Your repository and its git remote, and how you sign in to it. The factory is a folder `.satelle` beside
your code.

**What is left out.** A server, a second agent, roles, and a queue for releases. The gate finds only what its script looks for.

**How an agent sees that it is reached.** `satelle story show ID` has a story at the last step of its workflow, and
`satelle log ID` has the gate that passed before it.

## 2. A second judge and a second machine

These are two parts. Take the one whose sign you see.

**The sign for the judge.** Changes pass the script, and you still find faults in them that a reader would have seen.

**The sign for the machine.** `satelle status` often shows work that is ready and has no place, with the load as the reason.
[From one machine to several](MACHINES.md#from-one-machine-to-several) says when a second machine does not help.

**What is added**

- Files: a gate with `review`, a skill for the reader and a second agent in `agents.toml`. With `other_family` its model is
  of another family than the one that did the work: see [Gates](SUBSTRATE.md#gates). With a second machine,
  [`machines.toml`](SUBSTRATE.md#machinestoml) can say how much each one takes.
- Roles: the reader, which is an agent and changes nothing. One machine leads, and the other works.
- Machines: a second one, and a server that both sign in to. Use one that is there, or
  [run your own](HOSTING.md#hosting-satelle-server-and-satelle-hub).
- Keys: the sign-in of the second agent program, a sign-in of each machine at the server, and access to the git remotes
  from both machines. See [Sign a machine in](RUN.md#sign-a-machine-in).

**What stays.** The steps of the workflow, the script, which goes on judging beside the reader, and the first agent. The first
machine keeps its ledger and can go on leading. For the judge alone you need no new machine and no server.

**What is left out.** Roles for people, a repository for the factory alone, and releases of several stories. The machines
are still those of people, and both may do any work.

**How an agent sees that it is reached.** For the judge, `satelle log ID` has the verdict of the reader beside that of the
script. For the machine, `satelle status` lists two, and `satelle machine check MACHINE` passes for the second.

To begin here, take [the starter](RUN.md#start-from-a-factory-that-works). It has a reader of another family, and also an
inbox and a queue for releases, which takes one story at a time as it comes.

## 3. A team

**The sign.** One of these is enough:

- A story for one repository needs the process that lies in another.
- People ask for work in chats and mails, and nobody knows what became of it.
- Each story is tested and landed alone, and stories wait for each other there.
- Somebody must be able to show that no change landed on the word of its author alone.

**What is added**

- Files: the factory becomes a git repository of its own, and `satelle.toml` names the others under
  [`repositories`](SUBSTRATE.md#satelletoml). The workflows get [an inbox](SUBSTRATE.md#the-inbox-of-a-factory), a
  [queue](SUBSTRATE.md#queues) whose `max` lets one release take several stories, with a script that merges them all, and
  a gate that waits for [an approval on a GitHub pull request](SUBSTRATE.md#an-approval-on-a-github-pull-request).
- Roles: `roles` describes what people may do, such as ask, change or manage. See
  [What a role may do](SUBSTRATE.md#what-a-role-may-do). Then you can
  [invite people](RUN.md#invite-people-to-a-factory). Whoever approves a pull request is not the one who opened it.
- Machines: none that are new, unless the sign of stage 2 shows again. Each needs access to every repository that it works on.
- Keys: a sign-in at the server for each person, and a token with which the gate opens and reads pull requests. Let it
  belong to another identity than those who approve. `satelle.toml` names the script that prints it, and never holds it.

**What stays.** The steps that build, the script and the reader. They judge before a person is asked. The machines and their
sign-ins stay too, and so does the server.

**What is left out.** Machines that no person owns, and machines kept for one kind of work. When the machine that leads is
off and no other may lead, nothing new starts.

**How an agent sees that it is reached.** `satelle.toml` names at least two repositories, and has `roles`. The workflows have the
table `inbox`, and a queue with a `max` above 1. `satelle check` passes. `satelle log ID` of a landed story has the gate of the
pull request as passed.

## 4. An enterprise

**The sign.** One of these is enough:

- Work stops when a laptop is closed or a person is away.
- Tests or releases take the places of all other work, or need something that not every machine may have.
- Nobody may keep a lasting key on a machine.
- Several teams need a process of their own.

**What is added**

- Files: `can_run.roles` gives each role of a machine its workflows and gates, such as one for delivery, one for tests and
  one for releases. See [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to). A table `pool` can name
  a script of yours that starts and stops machines: see [A pool of machines](SUBSTRATE.md#a-pool-of-machines).
- Roles: `lead` for the machines that hand out the work, and a name of your choice for each other kind. Some person still
  has the right to manage, and answers what only a person may.
- Machines: [containers that work](RUN.md#a-worker-in-a-container) and [a container that leads](RUN.md#a-container-that-leads).
  With two that can lead, one takes over when the other is lost.
- Keys: each container is given its keys at its start, from the place where you keep secrets: a
  [key for work](RUN.md#sign-a-machine-in) that reaches one factory, and those of the agents whose work it does. Once the
  factory is [connected to GitHub](RUN.md#connect-a-factory-to-github), the server gives the machines git tokens that end
  after an hour.

**Measure the work.** The ledger has the time and the result of each step and gate. So
[`satelle query`](RUN.md#ask-for-what-you-need-in-one-answer) gives you what you need to count:

- time: from raising a story to its end, and how much of that it waited
- quality: how often each gate failed
- waste: steps that were done again, and stories that were cancelled after work on them

Satelle has no finished report of these three. Write a script that counts them, and let a
[schedule](SUBSTRATE.md#schedules) run it.

**Several factories side by side.** Each has its own repository, ledger, people and keys, and the server shows all that you
may see on [one page](RUN.md#the-page-factories). [One container](RUN.md#several-factories-in-one-container) can work for
several. That part also says what it does not keep apart, and when to take separate ones.

**What stays.** The repository of the factory, its inbox, its queue, and every gate with what it judges. The roles of the
people stay, and so does the server. Machines of people can go on working beside the containers.

**What is left out.** Satelle rents no machine and keeps no store of secrets: the script of the pool and the store are yours.

**How an agent sees that it is reached.** In `satelle status --json` the machine with `"prime": true` has
`"for_work": true`: it signed in with a key for work, not as a person's. Satelle does not say whether it is a container.
`satelle status` shows the schedule that measures, with its last run. `satelle role --machine MACHINE` names the roles of a
machine, and `satelle key ls` lists the keys for work that you made.
