# Satelle

Satelle is an AI software factory. Stories go in; reviewed, released changes come out.

Satelle runs factories. A factory is one repository that owns the substrate, and the child repositories its agents work in. The substrate is held once, in the factory, and never copied to a child. Agents are free to think and deliver; Satelle runs the workflow around them. Work is pooled across machines, so an orchestrator directs and any number of workers, local or remote, pull. A factory can also run whole on one machine.

A machine is a computer that works for a factory. A fallback is the agent that takes over from another one while that one is at its limit.

Satelle is the kernel. The ledger is the record. Satelle runs the workflows, tasks, gates and steps it is given; it contains none of its own.

The workflow is all substrate. The kernel never decides what should happen to a story: it reads the workflow, does what it says and records it. If a factory must wait for a new binary to change how it works, the binary is wrong.

A new install is a blank factory: it has no workflow, and the binary carries none, not even as an example. Every workflow, gate, skill, agent and rule is substrate: configuration the factory owns, which Satelle reads and enforces.

This document is the only statement of how Satelle behaves. Where the code, help, a principle or a story disagrees with it, the work stops at one request to the owner.

## Who owns what

| Layer | Owns | Does not own |
|---|---|---|
| Level 0 | Infrastructure, underlying authority and isolation | Development workflow |
| Level 1 | Machines, agent images, installed tools, operating environment | Production policy |
| Level 2 | Factory configuration, workflows, roles, gates | Infrastructure authority |
| Satelle kernel | Generic enforcement and evidence mechanisms | Domain-specific decisions |
| Orchestrator | Scheduling, coordination, recovery and optimisation | Permission to waive obligations |
| Agent | Performing assigned work | Certifying its own success |

- Each question is decided by one layer. No layer checks again what another has decided.

## Agents

- Satelle works with any agent program. Claude, Grok and Agy are each supported in every role: orchestrator, worker and reviewer.
- The factory chooses which agent takes which role. Changing the agent changes configuration, not code.
- An agent is what agents.toml defines: a name, a program, a model and its limits. Each one is checked on each machine that would run it, by running it as defined. It is shown as working, failing with the reason, or not checked lately. An old answer is never shown as available.
- What differs between agent programs is held in one adapter for each. Nothing else in the kernel names one.
- An agent working in a child repository is controlled by hooks. The factory defines them once, and each adapter fits them to its agent program.
- Hooks control what an agent may do as it works. Gates decide whether its work moves on. Both read the same substrate.
- The workflow is the authority. An agent does what its step names without asking a person, and the gates judge the result. A person is asked only for a decision the workflow gives to a person, and it goes to Actions.
- A factory can say in plain sentences what its agents may do or read outside of its repositories. They come into an agent program's own settings only when a person has seen each one at a terminal and said yes. Satelle changes there only what it wrote for that factory, and never what refuses something. The sessions that Satelle starts do not read these settings.
- Work never waits at an agent program's own prompt. Satelle itself runs a step's commands and starts its agents and remotes; an agent is not asked to. If an agent program still refuses something the step needs, the session ends and the refusal is recorded with its reason. The item goes where its workflow sends it; if the workflow does not say, it stays at its step and is shown in Actions with the reason. Other work carries on.

## Machine

    satelle (one binary) -- satelle update --> latest release
    satelle login            a person signs the machine in
    satelle login --device   the machine signs in as a device
    satelle login --key      an agent signs the machine in for a person, with a key pair and nobody there
    satelle join FACTORY     the hub records the machine in the factory, and the machine's service is installed, started and works for it
    satelle worker MACHINE   all of this is done on another machine, over ssh, and from then on it works

- A machine has one binary, one service and one sign-in for each hub.
- A new sign-in replaces the last one. Every command on the machine uses it.
- One service serves every factory the machine has joined, each from one checkout.
- A machine is set up by install, login and join. Nothing after that needs a person at the machine, except the yes to what changes that person's own settings there.
- Join sets up the service. One that is there and sound is left as it is, and is given the factory. With --no-service, join only joins.
- Where no service can be installed, as in a container without systemd, the join succeeds and says why, and satelle serve does the work.
- A service that runs another copy of satelle is no fault while that copy can work for the factory. Only satelle service install --replace makes it run this one.
- satelle doctor checks the whole install: binary, service, sign-in, hub, ledger, substrate, hooks, repositories, each agent the factory names, and the auto mode rules it asks for. It changes nothing, and gives the command that fixes each fault or, for a file that only a person can mend, says which file.
- A factory may have its machines follow the prime: each then installs the release that the prime runs by itself, and never an older one.
- An update keeps the machine's sign-in, factories and roles, and does not need the hub to answer.

## One machine

- A factory on one machine needs no hub, sign-in or network. The machine keeps the ledger and is both orchestrator and worker.
- An agent session there acts as the orchestrator, in its own name. It sets up, applies, starts and runs the factory with nobody at the machine. It does not answer what a workflow asks of a person. When the factory names a workflow that applies its substrate, a story applies it and not the session, and the first apply is a person's.
- It uses the same binary, workflows, gates and records as a factory on many machines. There is no second way of working to maintain.
- It becomes a factory on many machines by moving its ledger to a hub once. Nothing recorded is lost.

## Roles

These apply once a factory has a hub.

- Every joined machine is a worker.
- A machine that a person is signed in on is an orchestrator by default. Nobody has to ask for the role, and it can be handed back.
- Several orchestrators may be on deck. The hub names one of them prime.
- When every machine is a worker, the hub names one of them prime, and that one orchestrates. It yields when a person's machine joins.
- An orchestrator that is alone starts a worker on its own machine, so that work is done.
- When the prime leaves or stops, the hub names another within one lease period. There are never two. After an outage of the server the machine that was prime is asked first, for a grace time that the factory sets.
- A remote is a worker started on demand. It signs in as a device, by a code that a person confirms or by a key for work only, joins, works and leaves like any other.
- An agent session on an orchestrator's machine acts in that role, and has its own credential for it. It never acts as the person or as the machine.
- An act only a person may take is confirmed by that person in the browser. What changes the person's own settings on a machine is confirmed at a terminal there.
- Each of these is proven by a test that needs nobody. A made-up person signs in through a stand-in for the sign-in service, by the same path as a real one. The program has no way in that is only for tests.

## What a person sees

The web is where a person sees and runs a factory, across all its machines. It needs no program on the person's own machine. A factory opens on Now, and the views of its work stand on the left, each with a count and an address of its own.

- Most acts are done there, each beside the story or queue it is about: change what a story says; move it by any route its workflow gives a person, such as stop, resume or cancel; answer a decision; start or pause a release; stop a machine taking work; invite a person; propose a change to the substrate. A story is raised by an agent session, at the command line or by an AI client, and not on a page. Setting up a machine is not done there: it is done at that machine, or from another one with satelle worker.
- Each act is a record in the ledger, made as the person signed in, or by an AI client in its own name for that person. A machine then carries it out. The web never runs work itself.
- An AI client changes a factory only where the person has let it, for each factory, in the browser. What a workflow leaves to a person alone waits there for that person.
- Every open story and task, and each queue that waits for a person or the orchestrator, is in exactly one view, by the first of these that holds: Running, when a machine works on it; Actions, when only a person can decide, with what is asked, why, and the choices; Stopped, when it waits for the orchestrator; On hold; a view for each step before the place where stories wait to start; one for each step at that place, the first with how many wait and how many may; one for each queue; and Waiting, for the rest. The count of Actions is also in the list of factories. What waits for the orchestrator and what is on hold are not in that count. A held story shows who raised it and how, and what its gates said. A view with nothing in it is left out, except Now and Running.
- Now shows Actions, Stopped and Running, each with its entries. The other views say what to finish next by their order: the stories that hold the most others back stand first, and then those raised first. Machines starts with the load in each group of steps, the limit of stories and the substrate that is applied, and shows each machine with its load and its running stories. Agents shows each agent and where it works.
- One search looks through all views, by words, status, category and any tag, and groups what it finds by view. It can be shared as a link. The categories and tags of the open work stand under the views with their counts, and each one opens the search. A story shows its behaviour and criteria, its progress, every gate with who judged it and why, and its ledger.
- The ledger is the record, and the story's page is built from it alone. An agent's session may be kept and linked to its record; nothing depends on it.
- A page costs the server the same however large the ledger is, and does no work when nothing has changed.
- Everything opens to its detail: factory, then workflow step, story or machine, then the single event. Detail is not shown until it is opened.
- Steps and names come from the factory's own workflows.

The terminal dashboard shows this machine only: its connections, its factories, the work running here, and its configuration. For anything wider it gives the link to the web. A factory on one machine with no hub has no web pages; there, the terminal and commands do the same acts.

- Each fact is shown in one place.

## Culture

Satelle is a production system for software. The quality is built in at each step, not inspected in at the end. A factory's workflows carry this culture; the kernel gives them the means and has no code for the rules.

- Jidoka: the factory stops itself. When an agent's work goes wrong, only that story stops. The evidence is kept, and the gate or workflow that let it through is fixed. Other stories keep running.
- Andon: a stop is visible at once, with its cause. A person is asked once, and only when needed.
- No one signs off their own work. The one who does it, the one who checks it and the one who schedules it are different.
- Pull: work is taken by a worker with room for it, never pushed. Work in progress is limited, so faults surface early.
- BDD: behaviour is agreed before work starts. A story is done when every criterion is shown on the released revision.
- Kaizen: each finished story is looked at for what the process should learn. A finding becomes a story or is declined on the record.
- Kaikaku: change the whole line, not just a station. When the process itself is wrong it is redesigned, reviewed, and in force only when applied.
- When the factory itself is broken, it is fixed outside the factory, reviewed, and recorded once it returns.

## Workflows

A workflow is substrate. The kernel holds no workflow, step or gate name, and works unchanged when they are replaced. What the kernel enforces for any workflow:

- Only Satelle moves a story, only along a route the workflow has, and only when that route's gates have passed.
- A story that fails a step goes to the step the workflow names, with the evidence.
- A result counts only for the exact revision it judged, so a workflow can require that what it releases is exactly what was tested and approved.

A factory can name the workflow that applies its substrate. The kernel then takes a commit only from the command of a step of an open story in that workflow, and only the change that this story landed on the branch of the factory's repository. The applied setting counts, never the one in the commit. A person whom the factory names can apply without a story in two cases, with a reason that is recorded: the first apply, and a repair when that workflow cannot run. Whether the workflow has a review or an approval is the factory's to decide.

A workflow is built from these and nothing else:

- A step, done by an agent, a command or a person. A step can say that only the prime does its work: it then waits for a place there, and no other machine is given it. A step or a gate can say how long it waits in all for an agent that is at its limit. After that it could not be done, which is no failure of the item.
- A route between steps: where the work goes when it passes, and where it goes when it fails.
- Gates on a route. Any route can have several, run together or in order, and all must pass. A gate is a script, a cold review by an agent that took no part in the work, a person's decision, or the answer of an outside process such as a pull request approval. A gate that asks outside says how often it looks for the answer. While it waits, the item takes no place on the machine and no agent session.
- A queue: it collects the stories that reach a step, and starts a task that takes them on together. The task can send any one of them back. The factory chooses whether it starts by itself, or when the orchestrator or a person says so, and what becomes of its stories when it ends.

Merging, landing, releasing, deploying and risk rules are commands and gates the factory writes. The kernel has no word for them.

Stopping, resuming and cancelling a story are routes like any other. Whether a workflow has them, who may take them, which gates they pass and how many failures lead to one is the operator's design. The kernel has no such step, gate or number of its own.

A hold is not a route: the orchestrator or a person of the factory puts a story on hold at the step where it is, and it goes on there. A hold can end by itself, when a story ends or at a time. A parked step can say for whom its items wait: a person, the orchestrator, or nobody.

A workflow can change while stories run. When a story cannot finish because the process is at fault, the story is stopped, the workflow is fixed by a story of its own and applied, and the story is resumed under it. A story that was not stopped finishes under the workflow it is on.

The orchestrator or a person can start one story on a commit that is not applied. It is a trial: it stays on that commit, ends where the applied factory says, uses only the secrets that allows, enters no queue, and changes nothing for other stories.

The two workflows below are the ones this factory runs. They are an example, not part of the kernel.

    Delivery, parallel per story
      Backlog -> Plan -> Code -> Unit tests -> PR -> Approval
      rework returns to Code

    CI/CD, one shared release task
      Approved PRs -> Merge candidate -> Integration tests -> Release
      a failed story is extracted and returns to Code; the rest is rebuilt and tested again

- Approval is given by an agent of another model family, on the exact revision to be merged. A person approves only where the factory's risk rule says so.
- PR is a Satelle step: the story's branch, its evidence and its review, held in the ledger.
- When the cause of an integration failure is not proven, no story is blamed and nothing is released.

## Stories

- A story has one category, such as feature, bug or substrate. The factory lists the categories, and its rules use the category to choose the workflow.
- A story has tags. The factory's rules can use a tag to choose the workflow, or to add or skip a step or gate, such as a visual check for type:ui. A gate that is skipped is recorded with the rule that skipped it.
- A rule, and the condition on a step, a route or a gate, can also name the repository of the story, so each child repository can have its own workflow. A story can be given another repository until it leaves the step at which its workflow lets it wait, and then takes the workflow that fits.
- Tags also group stories, such as epic:NAME, and order them. The factory names the tag that makes one story wait for another, and the steps that end the wait.
- A workflow can name the step at which its stories wait for a place and for each other. Without it that is the first step. Before that step a story is held: it takes no place there, and goes on when the workflow's own gates and routes let it. A story can be revised until it leaves that step, and a change after it was let in sends it back to the first step.
- The limit of how many stories wait at that step is the factory's, not the kernel's: a gate of its own judges whether there is room, or a table follows the rate at which it finishes them. The kernel counts and orders. The limit is a consideration: the factory can let a story in above it, with the reason on the record. Above it a story that is held stays where it is, with the reason, and a new one with no step to wait at is refused.
- Stories that wait for room are in a line. The orchestrator or a person of the factory can order it, and without an order the oldest is first. When the facts change the gate is asked again, so a story goes on by itself when there is room. A story that is there is never refused by it. A story on hold is not counted, and how many are on hold is shown beside the limit.
- A workflow can have its waiting stories judged again, after a time or after a number of stories were finished in the repository. It names the gate and where each answer leads. The look comes after all other work and one at a time. In such a workflow a story that others wait for is not cancelled while the reason does not say what becomes of them. A route can bring an ended story back with its text as it was.
- The factory gives each step a display group and the load it treats as normal, busy or over. The factory page shows its flow from these.

## Tests

- An integration test follows a path a user takes, from the first command to the result they see, through the installed program.
- Each path is written down first, as the behaviour agreed. A new integration test names its path.
- Anything smaller is a unit test, beside the code.
- A test that costs more machine time than the faults it finds are worth is removed.

## Work and records

- One worker holds a story or task at a time, by a lease.
- A worker runs the story it holds at its own speed. Where there is a hub, what it records reaches the hub when the hub answers.
- Work that was done in an outage of the server counts when the server answers again.
- Finishing comes before starting. Of the work that a free place can go to, tasks come first, then what has begun, then what is new, and within each what holds the most other stories back. None waits without end for that: the factory says how often one can be passed over, and without that number the longest wait is first. The factory can mark stories as urgent, and says how many at once: these take the next free place before all others, and nothing that runs is stopped for them.
- Each machine decides how many stories it runs from its own load, up to its limit. It takes no more while it is under pressure and takes more when that passes.
- A factory can set one hard limit of stories at work, over all its machines, and it is never exceeded. Below it satelle works out the number: the smallest of the hard limit, what the load of the machines allows together, and what the history allows. The history is what the factory finished, from its ledger: only stories of the same workflow are compared, the number is lowered one at a time when more of them at once finished no more, it is raised by one when the history has held it down for a time that the factory sets, and too little history lowers nothing.
- When the number falls, a story is parked at the end of its step and never in the middle of one, and it goes on before a new one starts. While many stories wait that have left the step at which their workflow lets them wait, fewer new ones start.
- Each change of the number is recorded with what decided it: load, history or the hard limit.
- When a worker stops, another continues from the record. Finished steps are not repeated.
- What the ledger records is not changed or lost.
- A secret never enters the ledger, a log or a prompt.

## Hosting

- The CLI is published before any service that needs it. Every service accepts the previous CLI.
- Three services, each one binary and one app: web (public pages), server (sign-in, MCP and factory pages) and hub (the workers' protocol).
- No service keeps data on its machine.
- Each deploys alone. Workers keep working while web or server deploys.
- A release swaps the server first, then the hub, then web. When it starts, the server checks the database, brings its schema up to date and makes the hub's login, and only then listens. Nothing is done to the database by hand. A service of the release before keeps working on the newer schema.
- The owner that the server's settings name is always super admin, whatever the database holds.
- An agent can find the cause of a fault from what a service reports, without trial and error and without a shell on its machine. All three services report through one shared component.
- The report covers the service (requests, time and CPU for each route and background task, errors, database and storage), and its machine (CPU, throttling, memory, disk, restarts, recent logs). It names what is using the most.
- The public health address says only whether the service is up and its version. The full report needs a sign-in, reads only, and holds no secret.
- Tests, builds and releases are Satelle workflows and tasks, run on the factory's own machines. satelle-2 owns its images and their rollout: a rollout swaps the image and nothing else.
- satelle-2-infra owns the apps, their settings, secrets and tokens, and an app's first deploy.
- A Git host stores code and release files. For satelle-2's own services it also delivers the released images to their apps, and builds and tests nothing. Satelle needs nothing else from it. A factory may choose an outside approval as a gate; this factory does not.

## Keeping it simple

- A rule, gate, command or document is added only when it names the statement here that it serves, and what it replaces.
- One that no story used in the review period is reported for removal.
- The code is the documentation. It carries no comments. Names and tests carry the meaning.
- A repository holds no Markdown but this document, a short README and, here, docs/SUBSTRATE.md, which names every key of the substrate; a test holds it to the code. Other documents go stale and mislead the next agent.
- Text given to an agent is substrate. It states facts the agent could not otherwise know, and nothing the code already shows.
